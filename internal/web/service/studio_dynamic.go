package service

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"time"

	"github.com/google/uuid"
	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/ipquality"
	"gorm.io/gorm"
)

type StudioDynamicStatus struct {
	Version          string `json:"version"`
	CanCheck         bool   `json:"can_check"`
	CanRotate        bool   `json:"can_rotate"`
	LifetimeMinutes  int    `json:"lifetime_minutes"`
	ExpiresAt        int64  `json:"expires_at"`
	QualityResult    string `json:"quality_result"`
	QualityExpiresAt int64  `json:"quality_expires_at"`
}

type StudioDynamicRequest struct {
	ServerID string `json:"server_id"`
	NodeID   string `json:"node_id"`
	Action   string `json:"action"`
	Version  string `json:"version,omitempty"`
}

type StudioDynamicResult struct {
	ServerID   string               `json:"server_id"`
	NodeID     string               `json:"node_id"`
	ExitIP     string               `json:"exit_ip"`
	ServerTime int64                `json:"server_time"`
	Dynamic    *StudioDynamicStatus `json:"dynamic_ip"`
}

var (
	ErrDynamicInput       = errors.New("invalid request")
	ErrDynamicForbidden   = errors.New("operation not permitted")
	ErrDynamicStale       = errors.New("node state changed")
	ErrDynamicBusy        = errors.New("try again later")
	ErrDynamicProbe       = errors.New("exit measurement failed")
	dynamicVersionPattern = regexp.MustCompile("^[a-f0-9]{64}$")
	dynamicVersionKey     = []byte(rand.Text() + rand.Text())
)

// An opaque, grant-specific revision prevents a stale confirmation from
// replacing a session already changed by another subscriber or the panel.
// Never expose an outbound hash, session ID or provider credentials.
func studioDynamicStatus(n studioItem, g model.StudioGrant, enabled bool) *StudioDynamicStatus {
	if n.Kind != "residential" || n.RoyalSession == "" || n.royalHash == "" || !inScope(g, n.studioRow) || !g.Enabled {
		return nil
	}
	mac := hmac.New(sha256.New, dynamicVersionKey)
	_ = json.NewEncoder(mac).Encode([]any{g.ID, g.Digest, n.ID, n.fp, n.royalHash, n.IP, n.RoyalExpiresAt, enabled})
	ready := n.Enabled && n.Health == "ready" && n.PausedAt == "" && !relayApplying(n.InboundID)
	s := &StudioDynamicStatus{
		Version: hex.EncodeToString(mac.Sum(nil)), CanCheck: ready, CanRotate: ready,
		LifetimeMinutes: n.RoyalMinutes, ExpiresAt: n.RoyalExpiresAt,
	}
	s.QualityResult, s.QualityExpiresAt = subscriptionQuality(n, enabled, time.Now())
	return s
}

// All subscription responses use this closed set of results. Reports and
// free-form text (including failures) belong only in the admin panel.
func subscriptionQuality(n studioItem, enabled bool, now time.Time) (string, int64) {
	if !enabled {
		return "disabled", 0
	}
	q := n.Quality
	if q == nil || n.IP == "" || q.IP != n.IP || q.ExpectedCountry != n.Country {
		return "unchecked", 0
	}
	if q.CheckedAt.IsZero() || q.CheckedAt.After(now) || !q.ExpiresAt.After(q.CheckedAt) {
		return "unavailable", 0
	}
	until := q.ExpiresAt.UnixMilli()
	if n.RoyalExpiresAt > 0 {
		until = min(until, n.RoyalExpiresAt)
	}
	switch {
	case until <= now.UnixMilli():
		return "expired", until
	case q.Unavailable:
		return "unavailable", until
	case !q.Passed:
		return "failed", until
	case q.FraudScore == nil || *q.FraudScore != 0 || len(q.Reasons) != 0:
		return "unavailable", 0
	default:
		return "passed", until
	}
}

// Fetch a single owned node under studioLock. Never allocate credentials
// or refresh the subscription TTL as a side effect of an IP operation.
func (r StudioDynamicRequest) read(tx *gorm.DB, token string, running bool) (model.StudioGrant, studioItem, error) {
	var g model.StudioGrant
	var n studioItem
	err := tx.Where("digest = ? AND enabled = ?", digest(token), true).First(&g).Error
	if database.IsNotFound(err) {
		return g, n, ErrStudioAuth
	}
	if err != nil {
		return g, n, errStudio
	}
	if g.ID != r.ServerID {
		return g, n, ErrDynamicForbidden
	}
	var row model.Inbound
	binding := tx.Model(&model.StudioBinding{}).Select("inbound").Where("node = ?", r.NodeID)
	err = tx.Where("user_id = ? AND node_id IS NULL AND id IN (?)", g.Owner, binding).First(&row).Error
	if database.IsNotFound(err) {
		return g, n, ErrDynamicForbidden
	}
	if err != nil {
		return g, n, errStudio
	}
	p, err := getProfile(tx, g.Owner)
	if err != nil || !studioHost(p.Entry) {
		return g, n, errStudio
	}
	items, err := p.studioItems(tx, []model.Inbound{row}, running)
	if err != nil || len(items) != 1 {
		return g, n, errStudio
	}
	n = items[0]
	if n.ID != r.NodeID {
		return g, n, ErrDynamicForbidden
	}
	n.Dynamic = studioDynamicStatus(n, g, !p.QualityDisabled)
	if n.Dynamic == nil {
		return g, n, ErrDynamicForbidden
	}
	return g, n, nil
}

func (r StudioDynamicRequest) current(token string, running bool) (model.StudioGrant, studioItem, error) {
	studioLock.Lock()
	defer studioLock.Unlock()
	return r.read(studioDB(), token, running)
}

func (r StudioDynamicRequest) result(n studioItem) *StudioDynamicResult {
	return &StudioDynamicResult{ServerID: r.ServerID, NodeID: r.NodeID, ExitIP: n.IP, ServerTime: time.Now().UnixMilli(), Dynamic: n.Dynamic}
}

func (r StudioDynamicRequest) validate(n studioItem) error {
	if !n.Dynamic.CanCheck || (r.Action == "rotate" && !n.Dynamic.CanRotate) {
		return ErrDynamicForbidden
	}
	if !hmac.Equal([]byte(n.Dynamic.Version), []byte(r.Version)) {
		return ErrDynamicStale
	}
	return nil
}

// One in-flight measurement per node across subscriptions, and separate
// cooldowns so an unsatisfactory check can be followed by a rotation.
type dynamicOperation struct{ node, action string }

var dynamicCooldown = map[dynamicOperation]time.Time{}

func (r StudioDynamicRequest) reserve() bool {
	studioLock.Lock()
	defer studioLock.Unlock()
	now := time.Now()
	for k, until := range dynamicCooldown {
		if !now.Before(until) {
			delete(dynamicCooldown, k)
		}
	}
	key := dynamicOperation{r.NodeID, r.Action}
	if _, ok := dynamicCooldown[key]; ok {
		return false
	}
	if _, busy := measuringStudio.LoadOrStore(r.NodeID, struct{}{}); busy {
		return false
	}
	dynamicCooldown[key] = now.Add(5 * time.Second)
	return true
}

func (r StudioDynamicRequest) Run(token string, running bool, probe func(int, RelayRequest) (string, *ipquality.Report, error), apply func() error) (*StudioDynamicResult, error) {
	if len(token) != 52 {
		return nil, ErrStudioAuth
	}
	if len(r.NodeID) != 36 || uuid.Validate(r.NodeID) != nil || len(r.ServerID) != 36 || uuid.Validate(r.ServerID) != nil ||
		(r.Action != "rotate" && r.Action != "check" && r.Action != "status") ||
		(r.Action != "status" || r.Version != "") && !dynamicVersionPattern.MatchString(r.Version) {
		return nil, ErrDynamicInput
	}
	g, n, err := r.current(token, running)
	if err != nil {
		return nil, err
	}
	if r.Action == "status" {
		return r.result(n), nil
	}
	if err = r.validate(n); err != nil {
		return nil, err
	}
	if probe == nil || (r.Action == "rotate" && apply == nil) {
		return nil, errStudio
	}
	if !r.reserve() {
		return nil, ErrDynamicBusy
	}
	defer measuringStudio.Delete(r.NodeID)
	a := RoyalAction{Node: r.NodeID, Current: n.RoyalSession}
	if r.Action == "rotate" {
		for a.Next == "" || a.Next == a.Current {
			a.Next = rand.Text()[:8]
		}
	}
	// The owner may revoke, reassign or disable access while the network
	// request is in progress. Check again in the transaction that writes
	// the result, and roll back a rotation if revoked during application.
	nextSession := a.Next
	a.authorize = func(tx *gorm.DB, applied bool) error {
		grant, live, e := r.read(tx, token, running)
		if e != nil {
			return e
		}
		if grant.Owner != g.Owner || live.InboundID != n.InboundID {
			return ErrDynamicForbidden
		}
		if applied {
			if !live.Enabled || live.PausedAt != "" || live.RoyalSession != nextSession {
				return ErrDynamicStale
			}
			return nil
		}
		return r.validate(live)
	}
	err = a.RunWithQuality(g.Owner, func(req RelayRequest) (string, *ipquality.Report, error) {
		ip, q, e := probe(g.Owner, req)
		if e != nil || ip == "" {
			return "", nil, ErrDynamicProbe
		}
		return ip, q, nil
	}, apply)
	if err != nil {
		if errors.Is(err, errRoyal) {
			return nil, ErrDynamicStale
		}
		return nil, err
	}
	_, updated, err := r.current(token, running)
	if err != nil {
		return nil, err
	}
	return r.result(updated), nil
}
