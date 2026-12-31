package service

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/netip"
	"regexp"
	"strings"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/ipquality"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var royalID = regexp.MustCompile("^[A-Za-z0-9]{8}$")
var dunarRefPattern = regexp.MustCompile("^ipdunar:[A-Za-z0-9_-]{43}$")

// Subscription capabilities must only use recognized server-generated references.
// They are not session IDs to accept from the router or send back to it.
func supportedDynamicSession(ref string) bool {
	return royalID.MatchString(ref) || dunarRefPattern.MatchString(ref)
}

var errRoyal = errors.New("节点或会话已变化，请刷新后重试")

func (r RelayRequest) royalGateway() bool {
	return strings.EqualFold(r.Host, "geo.iproyal.com") && r.Port == 12321 && (r.Protocol == "socks" || r.Protocol == relaySOCKS5H || r.Protocol == "http")
}

func (r RelayRequest) RoyalSession() string {
	if !r.royalGateway() || strings.Count(r.Password, "_session-") != 1 {
		return ""
	}
	_, suffix, _ := strings.Cut(r.Password, "_session-")
	id, _, _ := strings.Cut(suffix, "_")
	if !royalID.MatchString(id) {
		return ""
	}
	return id
}

// IPDunarSession recognizes only an unambiguous username option on a known gateway.
func (r RelayRequest) IPDunarSession() string {
	if (r.Provider != "" && r.Provider != "ipdunar") || r.Port != 7777 ||
		(r.Protocol != "socks" && r.Protocol != relaySOCKS5H) ||
		(!strings.EqualFold(r.Host, "as.ipdunar.com") && !strings.EqualFold(r.Host, "gate.ipdunar.com")) ||
		!strings.HasPrefix(r.Username, "ipdunar_") || strings.Count(strings.ToLower(r.Username), "-session-") != 1 {
		return ""
	}
	_, rest, _ := strings.Cut(r.Username, "-session-")
	id, _, _ := strings.Cut(rest, "-")
	if !royalID.MatchString(id) {
		return ""
	}
	return id
}

// Use a revision instead of publishing any part of the ipdunar username.
// A lifetime-only edit does not create a new session.
func (r RelayRequest) IPDunarRef() string {
	if r.IPDunarSession() == "" {
		return ""
	}
	mac := hmac.New(sha256.New, proxyRevisionKey)
	_ = json.NewEncoder(mac).Encode([]any{"ipdunar", r.Protocol, strings.ToLower(r.Host), r.Port, r.dunarWithoutLifetime(), r.Password})
	return "ipdunar:" + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (r RelayRequest) providerSession(l *StudioLine) string {
	if l == nil || l.IPTypeOverride == "static" {
		return ""
	}
	// Legacy nodes predate the selector. Only infer a provider for the exact gateway.
	if l.RelayProvider == "" || l.RelayProvider == "ipdunar" {
		if ref := r.IPDunarRef(); ref != "" {
			return ref
		}
	}
	if l.RelayProvider == "" || l.RelayProvider == "iproyal" {
		return r.RoyalSession()
	}
	return ""
}

type RoyalAction struct {
	Node    string `form:"node"`
	Current string `form:"current"`
	Next    string `form:"next"`
	// Subscription operations revalidate the grant and node in the same
	// transaction as the write. The administrator flow authenticates separately.
	authorize func(tx *gorm.DB, appliedRef string) error
}

func (a RoyalAction) read(tx *gorm.DB, owner int) (model.StudioBinding, string, RelayRequest, error) {
	var state relayProxyState
	fail := func() (model.StudioBinding, string, RelayRequest, error) {
		return model.StudioBinding{}, "", RelayRequest{}, errRoyal
	}
	if a.Current == "" || (a.authorize != nil && !supportedDynamicSession(a.Current)) || state.read(tx, owner, a.Node) != nil {
		return fail()
	}
	r := state.upstream
	line := state.profile.Lines[a.Node]
	if r.providerSession(line) != a.Current {
		return fail()
	}
	r.Country = line.Country
	return state.binding, state.raw, r, nil
}

// A quick proxy lookup only measures the exit. It does not verify DNS
// and must never clear a suspension. Invalidating the previous observation
// also prevents an in-flight check for the old IP from overwriting the new IP.
func (a RoyalAction) saveExit(owner int, expected model.StudioBinding, ip string, started int64, report *ipquality.Report) error {
	studioLock.Lock()
	defer studioLock.Unlock()
	err := studioDB().Transaction(func(tx *gorm.DB) error {
		if a.authorize != nil {
			if err := a.authorize(tx, a.Next); err != nil {
				return err
			}
		}
		if a.Next != "" {
			a.Current = a.Next
		}
		current, _, req, err := a.read(tx, owner)
		if err != nil || current != expected {
			return errRoyal
		}
		p, err := getProfile(tx, owner)
		if err != nil {
			return errRoyal
		}
		l := p.Lines[a.Node]
		if l == nil || l.ID != a.Node {
			return errRoyal
		}
		if a.Next == "" && l.QualityProbeAt > started {
			return errRoyal
		}
		l.QualityProbeAt = started
		if ip == "" {
			// A failed current-IP test invalidates a previous green result,
			// but it is not a DNS check or a new exit measurement.
			if !p.QualityDisabled && l.LastExit != "" && l.LastExitHash == current.OutboundHash {
				l.Quality = ipquality.Unavailable(l.LastExit, l.Country, "本次出口测量失败，上次 IP 未复核", time.Now().UTC())
			}
			return saveProfile(tx, owner, p)
		}
		changed := a.Next != "" || l.LastExit != ip || (l.LastExitHash != "" && l.LastExitHash != current.OutboundHash)
		l.recordExit(ip, current.OutboundHash, started)
		if a.Next != "" {
			l.RoyalStartedAt = started
		}
		if changed {
			l.invalidateProbe()
		}
		l.Quality = nil
		if !p.QualityDisabled && report != nil && report.IP == ip && report.ExpectedCountry == l.Country {
			if mins := req.royalMinutes(); mins > 0 {
				report.Until(l.RoyalStartedAt + int64(mins)*time.Minute.Milliseconds())
			}
			l.Quality = report
		}
		if saveProfile(tx, owner, p) != nil {
			return errors.New("出口 IP 保存失败，请刷新后重试")
		}
		return nil
	})
	if err == nil {
		dirtyStudioFeeds(owner, "")
	}
	return err
}

// Probe outside the write transaction. Compare the binding and session again before committing.
func (a RoyalAction) Run(owner int, probe func(RelayRequest) (string, error), apply func() error) error {
	return a.RunWithQuality(owner, func(r RelayRequest) (string, *ipquality.Report, error) {
		ip, e := probe(r)
		return ip, nil, e
	}, apply)
}

func (a RoyalAction) begin(owner int) (model.StudioBinding, string, RelayRequest, error) {
	db := studioDB()
	if a.authorize != nil {
		studioLock.Lock()
		defer studioLock.Unlock()
		if err := a.authorize(db, ""); err != nil {
			return model.StudioBinding{}, "", RelayRequest{}, err
		}
	}
	return a.read(db, owner)
}

func (a RoyalAction) RunWithQuality(owner int, probe func(RelayRequest) (string, *ipquality.Report, error), apply func() error) error {
	b, _, r, e := a.begin(owner)
	if e != nil {
		return e
	}
	if a.Next != "" {
		if !royalID.MatchString(a.Next) || a.Next == a.Current || apply == nil {
			return errRoyal
		}
		if current := r.IPDunarSession(); current != "" {
			if strings.EqualFold(current, a.Next) {
				return errors.New("请输入不同的新会话号")
			}
			r.Username = strings.Replace(r.Username, "-session-"+current, "-session-"+a.Next, 1)
			if r.IPDunarSession() != a.Next {
				return errRoyal
			}
		} else {
			r.Password = strings.Replace(r.Password, "_session-"+a.Current, "_session-"+a.Next, 1)
		}
	}
	started := time.Now().UnixMilli()
	ip, report, e := probe(r)
	addr, err := netip.ParseAddr(ip)
	if e == nil && (err != nil || !addr.Is4() || !addr.IsGlobalUnicast() || addr.IsPrivate()) {
		e = errors.New("无效的出口 IP")
	}
	relayMutex.Lock()
	defer relayMutex.Unlock()
	if e != nil {
		if a.Next == "" {
			if saveErr := a.saveExit(owner, b, "", started, nil); saveErr != nil {
				return saveErr
			}
		}
		return e
	}
	if a.Next == "" {
		return a.saveExit(owner, b, ip, started, report)
	}
	const key = "xrayTemplateConfig"
	var before, after string
	next := r.outbound(studioTarget(b))
	hash := resourceHash(next)
	protectSwitch := a.authorize != nil || r.IPDunarSession() != ""
	var denied error
	write := func(rollback bool) error {
		studioLock.Lock()
		defer studioLock.Unlock()
		err := studioDB().Transaction(func(tx *gorm.DB) error {
			var locked model.Setting
			if tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&locked, "key = ?", key).Error != nil {
				return errRoyal
			}
			from, to := b.OutboundHash, hash
			if !rollback {
				if a.authorize != nil {
					if denied = a.authorize(tx, ""); denied != nil {
						return denied
					}
				}
				current, raw, _, err := a.read(tx, owner)
				if err != nil || current != b || raw != locked.Value {
					return errRoyal
				}
				before = raw
				after, err = replaceStudioOutbound(raw, from, next)
				if err != nil {
					return errRoyal
				}
			} else {
				from, to = to, from
			}
			old, value := before, after
			if rollback {
				old, value = after, before
			}
			current := b
			current.OutboundHash = from
			return saveStudioOutbound(tx, current, to, old, value)
		})
		if err == nil && !rollback && protectSwitch {
			// Close this node's existing sessions before switching upstream.
			// A failed application cannot fall back through the old route.
			applyingRelayID.Store(int64(b.Inbound))
			applyingProxyNode = b.Node
			setStudioNodeDisabledLocked(b.Node, true)
		}
		return err
	}
	if write(false) != nil {
		if denied != nil {
			return denied
		}
		return errRoyal
	}
	applied := false
	if protectSwitch {
		defer func() {
			studioLock.Lock()
			defer studioLock.Unlock()
			applyingRelayID.Store(0)
			applyingProxyNode = ""
			if applied && studioGateMatchesLocked(b) {
				setStudioNodeDisabledLocked(b.Node, false)
			}
		}()
	}
	InvalidateSettingKey(key)
	if apply() == nil {
		updated := b
		updated.OutboundHash = hash
		// Re-read the applied configuration using its new revision.
		saved := a
		if ref := r.IPDunarRef(); ref != "" {
			saved.Next = ref
		}
		if e = saved.saveExit(owner, updated, ip, started, report); e == nil {
			applied = true
			return nil
		}
	}
	if write(true) != nil {
		return errors.New("应用失败，配置已变化，请检查节点状态")
	}
	InvalidateSettingKey(key)
	if apply() != nil {
		return errors.New("已还原配置，请检查 Xray 状态")
	}
	applied = true
	if errors.Is(e, ErrStudioAuth) || errors.Is(e, ErrDynamicForbidden) || errors.Is(e, ErrDynamicStale) {
		return e
	}
	return errors.New("应用失败，已恢复原会话")
}
