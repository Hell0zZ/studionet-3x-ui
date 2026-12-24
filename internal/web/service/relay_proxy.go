package service

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/xray"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// RelayProxyInfo is only returned to the owner editing a single residential node.
type RelayProxyInfo struct {
	Protocol string `json:"protocol"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"username"`
	Password string `json:"password"`
	Provider string `json:"provider"`
	Revision string `json:"revision"`
}

type RelayProxyChange struct {
	Node     string `form:"node"`
	Revision string `form:"revision"`
	RelayRequest
}

var errProxyChange = errors.New("节点配置已变化或不可编辑，请刷新后重试")
var errProxyParams = errors.New("请检查标签、出口国家、代理协议、地址和凭据")
var errProxyPassword = errors.New("请输入代理密码")
var proxyRevisionKey = []byte(rand.Text() + rand.Text())
var applyingProxyNode string // studioLock protects this through Xray restarts.

type relayProxyState struct {
	preResolve bool
	binding    model.StudioBinding
	in         model.Inbound
	client     model.Client
	method     string
	outbound   json.RawMessage
	profile    profile
	upstream   RelayRequest
	raw        string
}

// The outbound hash includes the password. Never send that hash to the browser.
// A restart discards the key and requires any open editor to refresh.
func (s relayProxyState) revision() string {
	l := s.profile.Lines[s.binding.Node]
	mac := hmac.New(sha256.New, proxyRevisionKey)
	_ = json.NewEncoder(mac).Encode([]any{s.in.UserId, s.binding, s.in.Remark, s.in.Enable, s.in.Protocol,
		s.in.Port, s.in.StreamSettings, l.Country, l.IPTypeOverride, l.RelayProvider})
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (s *relayProxyState) read(tx *gorm.DB, owner int, node string) error {
	var setting model.Setting
	var cfg xray.Config
	b, in := &s.binding, &s.in
	if owner <= 0 || node == "" || tx.First(b, "node = ?", node).Error != nil || b.OutboundHash == "" ||
		tx.First(in, "id = ? AND user_id = ? AND tag = ? AND node_id IS NULL", b.Inbound, owner, b.Tag).Error != nil ||
		(in.Protocol != model.VLESS && in.Protocol != model.Shadowsocks) ||
		tx.First(&setting, "key = ?", "xrayTemplateConfig").Error != nil ||
		json.Unmarshal([]byte(UnwrapXrayTemplateConfig(setting.Value)), &cfg) != nil {
		return errProxyChange
	}
	var clients struct{ Clients []model.Client }
	creds, err := studioCredentials(*in)
	if err != nil || json.Unmarshal([]byte(in.Settings), &clients) != nil ||
		len(clients.Clients) != 1 || b.Email == "" || clients.Clients[0].Email != b.Email {
		return errProxyChange
	}
	routes, err := parseStudioRoutes(&cfg)
	if err != nil || routes.reserved[b.Tag] || !routes.validBinding(*b) {
		return errProxyChange
	}
	s.preResolve = routes.preResolve
	s.raw = setting.Value
	s.client, s.method = clients.Clients[0], creds.Method
	s.outbound = routes.outbounds[studioTarget(*b)]
	s.upstream = routes.relayRequest(studioTarget(*b))
	s.profile, err = getProfile(tx, owner)
	l := s.profile.Lines[node]
	if err != nil || l == nil || l.ID != node || !s.upstream.validEndpoint() {
		return errProxyChange
	}
	return nil
}

func ReadRelayProxy(owner int, node string) (RelayProxyInfo, error) {
	studioLock.Lock()
	defer studioLock.Unlock()
	var s relayProxyState
	err := studioDB().Transaction(func(tx *gorm.DB) error {
		return s.read(tx, owner, node)
	})
	if err != nil || relayApplying(s.binding.Inbound) {
		return RelayProxyInfo{}, errProxyChange
	}
	r := s.upstream
	return RelayProxyInfo{Protocol: r.Protocol, Host: r.Host, Port: r.Port, Username: r.Username,
		Password: r.Password, Provider: s.profile.Lines[node].RelayProvider, Revision: s.revision()}, nil
}

// Only legacy country subscriptions change membership when a label and upstream
// are edited. Remember the removed personal port and secret for rollback, scoped
// to the exact grant token so a revoke or rotation cannot revive an old secret.
func (plan *accessPlan) changeRelayCountry(tx *gorm.DB, in model.Inbound, node, from, to string, saved map[string]model.StudioAccess, pending bool) error {
	if from == to {
		return nil
	}
	var grants []model.StudioGrant
	if err := tx.Where("owner = ? AND scope = ? AND filter IN ?", in.UserId, "country", []string{from, to}).Find(&grants).Error; err != nil {
		return err
	}
	for _, g := range grants {
		var a model.StudioAccess
		if err := tx.Where("grant_id = ? AND node = ?", g.ID, node).Limit(1).Find(&a).Error; err != nil {
			return err
		}
		if g.Filter == from {
			plan.remove = append(plan.remove, accessKey{g.ID, node})
			if a.GrantID != "" {
				saved[g.Digest] = a
				if err := tx.Delete(&a).Error; err != nil {
					return err
				}
			}
			continue
		}
		if a.GrantID == "" {
			var err error
			if old, ok := saved[g.Digest]; ok && old.GrantID == g.ID {
				a = old
				err = tx.Create(&a).Error
			} else {
				a, err = allocateAccess(tx, g.ID, node, in.Protocol)
			}
			if err != nil {
				return err
			}
		}
		if g.Enabled && !pending {
			if err := plan.stage(tx, a, g.Owner); err != nil {
				return err
			}
		}
	}
	return nil
}

// Snapshot only this node. Other nodes, grants and preferences can change
// during a runtime reload and must not be replaced by an old profile.
type relayProxyBackup struct {
	binding     model.StudioBinding
	line        StudioLine
	policy      Policy
	remark, raw string
}

func (s *relayProxyState) edit(tx *gorm.DB, r RelayProxyChange) error {
	old := s.upstream
	if r.Protocol == relaySOCKS5H && s.preResolve {
		return errRelayRemoteDNS
	}
	if strings.TrimSpace(r.Password) == "" {
		return errProxyPassword
	}
	if !r.valid() {
		return errProxyParams
	}

	l := s.profile.Lines[r.Node]
	generation := l.Generation
	n := studioItem{studioRow: studioRow{Kind: "residential", Country: l.Country, DNS: s.profile.policy(l)},
		remoteDNS: old.Protocol == relaySOCKS5H, key: r.Node, remark: s.in.Remark, InboundID: s.in.Id, RoyalSession: old.providerSession(l)}
	// Legacy nodes only recorded the session start in their DNS observation.
	// Keep it before a simultaneous country change clears that observation.
	trusted := n.RoyalSession != "" && l.Fingerprint == l.probeFingerprint(&s.in, &s.client, s.method, s.outbound, n.probePolicy())
	if trusted && l.RoyalStartedAt == 0 && l.LastExit != "" && l.LastExitHash == s.binding.OutboundHash {
		l.RoyalStartedAt = l.royalStart(l.LastExit, l.LastExitHash)
	}
	edit := StudioRequest{Name: r.Label, Country: r.Country, IPType: r.IPType}
	if err := s.profile.editStudioLine(tx, s.in.UserId, n, edit); err != nil {
		return err
	}
	s.in.Remark = r.Label
	l.RelayProvider = r.Provider
	if n.RoyalSession != old.providerSession(l) {
		l.Quality, l.QualityProbeAt = nil, time.Now().UnixMilli()
	}

	next := r.outbound(studioTarget(s.binding))
	hash := resourceHash(next)
	if hash == s.binding.OutboundHash {
		return nil
	}
	if xray.ValidateOutboundConfig(next) != nil {
		return errProxyParams
	}
	raw, err := replaceStudioOutbound(s.raw, s.binding.OutboundHash, next)
	if err != nil || saveStudioOutbound(tx, s.binding, hash, s.raw, raw) != nil {
		return errProxyChange
	}
	oldHash := s.binding.OutboundHash
	s.binding.OutboundHash, s.raw = hash, raw
	if n.RoyalSession != "" && r.providerSession(l) == n.RoyalSession && old.onlyRoyalLifetimeChanged(r.RelayRequest) {
		// A lifetime edit does not start a new session. Only carry a DNS
		// observation that matched the exact pre-edit configuration. A
		// simultaneous country or policy change already invalidated it.
		if l.Generation == generation {
			l.Generation++
			if trusted {
				l.Fingerprint = l.probeFingerprint(&s.in, &s.client, s.method, next, n.probePolicy())
			} else {
				l.Observation = Observation{}
			}
		}
		l.updateRoyalLifetime(oldHash, hash, r.royalMinutes())
		return nil
	}
	// StudioSweep measures a changed configuration once. The old
	// observation cannot clear a DNS suspension or renew its lease.
	if l.Generation == generation {
		l.invalidateProbe()
	}
	l.LastExit, l.LastExitHash, l.RoyalStartedAt = "", "", 0
	l.Quality, l.QualityProbeAt = nil, time.Now().UnixMilli()
	return nil
}

func (s *relayProxyState) restore(tx *gorm.DB, orig relayProxyBackup) error {
	if saveStudioOutbound(tx, s.binding, orig.binding.OutboundHash, s.raw, orig.raw) != nil {
		return errProxyChange
	}
	if s.in.Remark != orig.remark {
		q := tx.Model(&model.Inbound{}).Where("id = ? AND user_id = ? AND remark = ?", s.in.Id, s.in.UserId, s.in.Remark).Update("remark", orig.remark)
		if q.Error != nil || q.RowsAffected != 1 {
			return errProxyChange
		}
	}
	l := s.profile.Lines[s.binding.Node]
	if l.PausedAt != "" {
		orig.line.PausedAt = l.PausedAt
	}
	*l = orig.line
	if s.profile.QualityDisabled {
		l.Quality = nil
	}
	if s.profile.policy(l) != orig.policy {
		l.invalidateProbe()
	}
	return nil
}

// Apply commits the label, metadata and owned outbound together. The runtime
// reload runs outside studioLock because it also builds the forwarding gates.
func (r RelayProxyChange) Apply(owner int, apply func() error) error {
	if owner <= 0 || r.Node == "" || r.Revision == "" || r.Inbound != "" || r.Protocol == "direct" ||
		!utf8.ValidString(r.Username) || !utf8.ValidString(r.Password) {
		return errProxyChange
	}
	relayMutex.Lock()
	defer relayMutex.Unlock()

	var orig relayProxyBackup
	var after string
	var pending bool
	expected := r.Revision
	saved := map[string]model.StudioAccess{}
	write := func(rollback bool) error {
		studioLock.Lock()
		defer studioLock.Unlock()
		var plan accessPlan
		defer plan.rollback()
		err := studioDB().Transaction(func(tx *gorm.DB) error {
			var s relayProxyState
			locked := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Session(&gorm.Session{})
			if s.read(locked, owner, r.Node) != nil || !hmac.Equal([]byte(s.revision()), []byte(expected)) {
				return errProxyChange
			}
			l := s.profile.Lines[r.Node]
			country := l.Country
			if rollback {
				if s.raw != after || s.restore(tx, orig) != nil {
					return errProxyChange
				}
			} else {
				if relayApplying(s.in.Id) {
					return errRelayPending
				}
				orig = relayProxyBackup{binding: s.binding, line: *l, policy: s.profile.policy(l), remark: s.in.Remark, raw: s.raw}
				if err := s.edit(tx, r); err != nil {
					return err
				}
				pending = apply != nil && s.binding.OutboundHash != orig.binding.OutboundHash
				after, expected = s.raw, s.revision()
			}
			if err := plan.changeRelayCountry(tx, s.in, r.Node, country, l.Country, saved, pending); err != nil {
				return err
			}
			return saveProfile(tx, owner, s.profile)
		})
		// Do not expose database, config loader or runtime errors containing credentials.
		switch err {
		case nil:
		case errRelayRemoteDNS, errProxyParams, errProxyPassword, errRelayDuplicate, errRelayPending:
			return err
		default:
			return errProxyChange
		}
		if pending {
			applyingRelayID.Store(int64(orig.binding.Inbound))
			applyingProxyNode = r.Node
			setStudioNodeDisabledLocked(r.Node, true)
		}
		plan.commit()
		InvalidateSettingKey("xrayTemplateConfig")
		InvalidateInboundMeta(orig.binding.Inbound)
		InvalidateSubData()
		return nil
	}

	if err := write(false); err != nil || !pending {
		return err
	}
	applied := false
	defer func() {
		studioLock.Lock()
		defer studioLock.Unlock()
		applyingRelayID.Store(0)
		applyingProxyNode = ""
		if applied && studioGateMatchesLocked(orig.binding) {
			setStudioNodeDisabledLocked(r.Node, false)
		}
	}()
	if apply() == nil {
		applied = true
		return nil
	}
	if write(true) != nil {
		return errors.New("代理应用失败且配置已变化，请检查节点状态")
	}
	if apply() != nil {
		return errors.New("已还原代理配置，请检查 Xray 运行状态")
	}
	applied = true
	return errors.New("代理应用失败，已恢复原配置")
}
