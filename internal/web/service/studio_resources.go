package service

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/xray"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const studioDeny = "studionet-deny"

var errStudioRoute = errors.New("一键中转的入站、专属出站或路由发生冲突，请检查 Xray 模板")

func resourceHash(raw json.RawMessage) string {
	var v any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if dec.Decode(&v) != nil {
		return ""
	}
	b, _ := json.Marshal(v)
	return digest(string(b))
}

// Only the two explicit direct tags can reuse the server's freedom handler.
// A missing hash never turns a residential binding into a direct one.
func studioTarget(b model.StudioBinding) string {
	if b.Tag == "in-server-direct" || b.Tag == "in-hk-direct" {
		if b.OutboundHash == "" {
			return "direct"
		}
	} else if strings.HasPrefix(b.Tag, "in-relay-") && b.OutboundHash != "" {
		return strings.TrimPrefix(b.Tag, "in-")
	}
	return ""
}

type studioRule struct {
	tags   []string
	dest   string
	simple bool
}

func readStudioRule(raw json.RawMessage) (studioRule, error) {
	// Xray decodes into a struct, so a differently cased JSON key can still
	// capture an inbound. Only canonical, unconditional rules can own a route.
	var rule struct {
		InboundTag  any
		OutboundTag string
	}
	var fields map[string]any
	if json.Unmarshal(raw, &rule) != nil || json.Unmarshal(raw, &fields) != nil || fields == nil {
		return studioRule{}, errStudioRoute
	}
	tags := readInboundTags(rule.InboundTag)
	if rule.InboundTag != nil && tags == nil {
		return studioRule{}, errStudioRoute
	}
	delete(fields, "enabled")
	delete(fields, "comment")
	delete(fields, "ruleTag")
	simple := len(fields) == 3 && fields["type"] == "field" && fields["inboundTag"] != nil && fields["outboundTag"] == rule.OutboundTag
	return studioRule{tags, rule.OutboundTag, simple}, nil
}

type studioRoutes struct {
	preResolve bool
	protocols  map[string]string
	outbounds  map[string]json.RawMessage
	reserved   map[string]bool
	rules      []studioRule
}

func parseStudioRoutes(cfg *xray.Config) (*studioRoutes, error) {
	r := &studioRoutes{
		protocols: map[string]string{},
		outbounds: map[string]json.RawMessage{},
		reserved:  map[string]bool{"api": true},
	}
	for _, in := range cfg.InboundConfigs {
		r.reserved[in.Tag] = true
	}
	type tagged struct{ Tag string }
	for _, section := range [][]byte{cfg.API, cfg.Metrics} {
		var ob tagged
		if len(section) > 0 && json.Unmarshal(section, &ob) != nil {
			return nil, errStudioRoute
		}
		if ob.Tag != "" {
			r.reserved[ob.Tag] = true
		}
	}
	var reverse struct{ Bridges, Portals []tagged }
	if len(cfg.Reverse) > 0 && json.Unmarshal(cfg.Reverse, &reverse) != nil {
		return nil, errStudioRoute
	}
	for _, item := range append(reverse.Bridges, reverse.Portals...) {
		r.reserved[item.Tag] = true
	}
	var outs []json.RawMessage
	if len(cfg.OutboundConfigs) != 0 && json.Unmarshal(cfg.OutboundConfigs, &outs) != nil {
		return nil, errStudioRoute
	}
	for _, raw := range outs {
		var ob struct{ Tag, Protocol string }
		if json.Unmarshal(raw, &ob) != nil {
			return nil, errStudioRoute
		}
		if ob.Tag == "" {
			continue
		}
		if _, seen := r.protocols[ob.Tag]; seen || r.reserved[ob.Tag] {
			r.protocols[ob.Tag] = ""
			delete(r.outbounds, ob.Tag)
			continue
		}
		r.protocols[ob.Tag] = ob.Protocol
		r.outbounds[ob.Tag] = raw
	}
	var routing map[string]json.RawMessage
	if len(cfg.RouterConfig) > 0 && json.Unmarshal(stripDisabledRules(cfg.RouterConfig), &routing) != nil {
		return nil, errStudioRoute
	}
	for key, raw := range routing {
		if strings.EqualFold(key, "domainStrategy") {
			var strategy string
			if key != "domainStrategy" || json.Unmarshal(raw, &strategy) != nil || (strategy != "" && !strings.EqualFold(strategy, "AsIs")) {
				r.preResolve = true
			}
		}
		// Reject shadow copies that might replace the checked list when
		// encoding/json matches struct fields case-insensitively.
		if strings.EqualFold(key, "rules") && key != "rules" || strings.EqualFold(key, "script") && string(raw) != `""` && string(raw) != "null" {
			return nil, errStudioRoute
		}
	}
	var rules []json.RawMessage
	if raw := routing["rules"]; len(raw) > 0 && json.Unmarshal(raw, &rules) != nil {
		return nil, errStudioRoute
	}
	for _, raw := range rules {
		rule, err := readStudioRule(raw)
		if err != nil {
			return nil, err
		}
		r.rules = append(r.rules, rule)
	}
	return r, nil
}

func (r *studioRoutes) outboundHash(tag string) string {
	if r == nil {
		return ""
	}
	return resourceHash(r.outbounds[tag])
}

// Reconstruct the single-server outbound accepted at creation. This also
// rejects previously imported chains, alternative servers and dialerProxy,
// even if a legacy migration hashed that modified object as its baseline.
func (r *studioRoutes) validOutbound(b model.StudioBinding) bool {
	target := studioTarget(b)
	if target == "direct" {
		return r.protocols[target] == "freedom"
	}
	protocol := r.protocols[target]
	if (protocol != "http" && protocol != "socks") || r.outboundHash(target) != b.OutboundHash {
		return false
	}
	req := r.relayRequest(target)
	if req.Protocol == relaySOCKS5H && r.preResolve {
		return false
	}
	return req.Username != "" && req.Password != "" && resourceHash(req.outbound(target)) == b.OutboundHash
}

func (r *studioRoutes) relayRequest(target string) RelayRequest {
	protocol := r.protocols[target]
	var ob struct {
		TargetStrategy string
		Settings       struct {
			Servers []struct {
				Address string
				Port    int
				Users   []struct{ User, Pass string }
			}
		}
	}
	if json.Unmarshal(r.outbounds[target], &ob) != nil || len(ob.Settings.Servers) != 1 {
		return RelayRequest{}
	}
	server := ob.Settings.Servers[0]
	if len(server.Users) != 1 || server.Address == "" || server.Port < 1 || server.Port > 65535 {
		return RelayRequest{}
	}
	if protocol == "socks" && ob.TargetStrategy == "AsIs" {
		protocol = relaySOCKS5H
	}
	user := server.Users[0]
	req := RelayRequest{Protocol: protocol, Host: server.Address, Port: server.Port, Username: user.User, Password: user.Pass}
	return req
}

// Walk active rules in Xray order. Before the dedicated catch-all only
// unrelated inbounds and real blackholes are safe. A shared, conditional,
// duplicate or diverted binding cannot be used, even as a later rule.
func (r *studioRoutes) validBinding(b model.StudioBinding) bool {
	if r == nil || !r.validOutbound(b) {
		return false
	}
	target := studioTarget(b)
	found := false
	for _, rule := range r.rules {
		if r.protocols[rule.dest] == "blackhole" {
			continue
		}
		if slices.Contains(rule.tags, b.Tag) {
			if found || !rule.simple || len(rule.tags) != 1 || rule.dest != target {
				return false
			}
			found = true
		} else if !found && len(rule.tags) == 0 || target != "direct" && rule.dest == target {
			return false
		}
	}
	return found
}

// Validate the template in the same transaction as its write, including
// disabled nodes so that re-enabling cannot revive an unguarded route.
func validateStudioTemplate(tx *gorm.DB, raw string) error {
	var bindings []model.StudioBinding
	if e := tx.Find(&bindings).Error; e != nil || len(bindings) == 0 {
		return e
	}
	var cfg xray.Config
	if json.Unmarshal([]byte(UnwrapXrayTemplateConfig(raw)), &cfg) != nil {
		return errStudioRoute
	}
	routes, err := parseStudioRoutes(&cfg)
	if err != nil {
		return err
	}
	if _, exists := routes.protocols[studioDeny]; exists || routes.reserved[studioDeny] {
		return errStudioRoute
	}
	for _, b := range bindings {
		if routes.reserved[b.Tag] || !routes.validBinding(b) {
			return errStudioRoute
		}
	}
	return nil
}

// Replace exactly one owned outbound. Keep unknown template sections and
// the ordering of outbounds and routing rules intact.
func replaceStudioOutbound(raw, from string, next json.RawMessage) (string, error) {
	var cfg map[string]json.RawMessage
	var outs []json.RawMessage
	if json.Unmarshal([]byte(UnwrapXrayTemplateConfig(raw)), &cfg) != nil || json.Unmarshal(cfg["outbounds"], &outs) != nil {
		return "", errStudioRoute
	}
	found := false
	for i, v := range outs {
		if resourceHash(v) == from {
			if found {
				return "", errStudioRoute
			}
			outs[i] = next
			found = true
		}
	}
	if !found {
		return "", errStudioRoute
	}
	var err error
	if cfg["outbounds"], err = json.Marshal(outs); err != nil {
		return "", errStudioRoute
	}
	data, err := json.Marshal(cfg)
	if err != nil {
		return "", errStudioRoute
	}
	return string(data), nil
}

// The binding and the matching template must advance together, including
// when restoring a failed runtime apply. Called within a write transaction.
func saveStudioOutbound(tx *gorm.DB, b model.StudioBinding, hash, old, value string) error {
	q := tx.Model(&model.StudioBinding{}).
		Where("inbound = ? AND node = ? AND tag = ? AND email = ? AND outbound_hash = ?", b.Inbound, b.Node, b.Tag, b.Email, b.OutboundHash).
		Update("outbound_hash", hash)
	if q.Error != nil || q.RowsAffected != 1 || validateStudioTemplate(tx, value) != nil {
		return errStudioRoute
	}
	q = tx.Model(&model.Setting{}).Where("key = ? AND value = ?", "xrayTemplateConfig", old).Update("value", value)
	if q.Error != nil || q.RowsAffected != 1 {
		return errStudioRoute
	}
	return nil
}

func bindStudio(tx *gorm.DB, in model.Inbound, email, raw string, r RelayRequest) error {
	b := model.StudioBinding{Inbound: in.Id, Tag: in.Tag, Email: email, Node: uuid.NewString()}
	var cfg struct{ Outbounds []json.RawMessage }
	if json.Unmarshal([]byte(raw), &cfg) != nil {
		return errStudio
	}
	for _, ob := range cfg.Outbounds {
		var o struct{ Tag string }
		if json.Unmarshal(ob, &o) != nil {
			return errStudio
		}
		if "in-"+o.Tag == in.Tag {
			b.OutboundHash = resourceHash(ob)
		}
	}
	if studioTarget(b) == "" {
		return errStudio
	}
	if err := tx.Create(&b).Error; err != nil {
		return err
	}
	if err := allocateAutomaticAccess(tx, in, b.Node); err != nil {
		return err
	}
	p, err := getProfile(tx, in.UserId)
	if err != nil {
		return err
	}
	line := &StudioLine{ID: b.Node, Country: r.Country, RelayProvider: r.Provider}
	line.IPTypeOverride, _ = relayIPTypeOverride(r.IPType)
	if r.providerSession(line) != "" {
		if preview, ok := r.royalPreview(in.UserId); ok {
			line.recordExit(preview.ip, b.OutboundHash, preview.start)
			if !p.QualityDisabled && preview.quality != nil && preview.quality.ExpectedCountry == line.Country {
				line.Quality = preview.quality
				line.QualityProbeAt = preview.measured
			}
		}
	}
	p.Lines[b.Node] = line
	return saveProfile(tx, in.UserId, p)
}

// Only disabled, exclusively owned resources can be removed. Refuse external references.
func removeStudio(db *gorm.DB, owner int, n studioItem) error {
	var b model.StudioBinding
	if db.First(&b, "inbound = ? AND node = ?", n.InboundID, n.ID).Error != nil || relayApplying(n.InboundID) {
		return errStudio
	}
	var in model.Inbound
	if db.Clauses(clause.Locking{Strength: "UPDATE"}).First(&in, "id = ? AND user_id = ? AND enable = ? AND tag = ?", n.InboundID, owner, false, b.Tag).Error != nil {
		return errStudio
	}
	var old model.Setting
	if db.First(&old, "key = ?", "xrayTemplateConfig").Error != nil {
		return errStudio
	}
	var cfg map[string]json.RawMessage
	var routing map[string]json.RawMessage
	var rules, outs []json.RawMessage
	if json.Unmarshal([]byte(UnwrapXrayTemplateConfig(old.Value)), &cfg) != nil || json.Unmarshal(cfg["routing"], &routing) != nil || json.Unmarshal(routing["rules"], &rules) != nil || json.Unmarshal(cfg["outbounds"], &outs) != nil {
		return errStudio
	}
	target := studioTarget(b)
	if target == "" {
		return errStudio
	}
	idx := -1
	for i, raw := range rules {
		rule, err := readStudioRule(raw)
		if err != nil {
			return errStudio
		}
		if slices.Contains(rule.tags, b.Tag) {
			if idx != -1 || !rule.simple || len(rule.tags) != 1 || rule.dest != target {
				return errStudio
			}
			idx = i
		} else if rule.dest == target && target != "direct" {
			return errStudio
		}
	}
	if idx < 0 {
		return errStudio
	}
	routing["rules"], _ = json.Marshal(slices.Delete(rules, idx, idx+1))
	cfg["routing"], _ = json.Marshal(routing)
	if target != "direct" {
		i := slices.IndexFunc(outs, func(raw json.RawMessage) bool { return resourceHash(raw) == b.OutboundHash })
		if i < 0 {
			return errStudio
		}
		cfg["outbounds"], _ = json.Marshal(slices.Delete(outs, i, i+1))
	}
	next, _ := json.Marshal(cfg)
	if target != "direct" && strings.Contains(string(next), strconvQuote(target)) {
		return errStudio
	}
	q := db.Model(&model.Setting{}).Where("key = ? AND value = ?", old.Key, old.Value).Update("value", string(next))
	if q.Error != nil || q.RowsAffected != 1 {
		return errStudio
	}
	del := db.Where("node = ? AND tag = ? AND email = ? AND outbound_hash = ?", b.Node, b.Tag, b.Email, b.OutboundHash).Delete(&b)
	if del.Error != nil || del.RowsAffected != 1 {
		return errStudio
	}
	if err := new(InboundService).deleteInboundRow(db, in.Id); err != nil {
		return err
	}
	// The ordinary panel keeps detached clients. Remove only the generated
	// credential when it is still the original account and has no other links.
	var settings struct{ Clients []model.Client }
	if json.Unmarshal([]byte(in.Settings), &settings) != nil || len(settings.Clients) != 1 || settings.Clients[0].Email != b.Email {
		return nil
	}
	credential := db.Where("email = ? AND uuid = ? AND NOT EXISTS (SELECT 1 FROM client_inbounds WHERE client_id = clients.id)", b.Email, settings.Clients[0].ID).Delete(&model.ClientRecord{})
	if credential.Error != nil || credential.RowsAffected == 0 {
		return credential.Error
	}
	return db.Where("inbound_id = ? AND email = ?", in.Id, b.Email).Delete(&xray.ClientTraffic{}).Error
}

func strconvQuote(s string) string { b, _ := json.Marshal(s); return string(b) }

// Inspect both sides of the ownership link. An old panel may have renamed
// the DB inbound or lost its binding; neither may fall through as ordinary
// traffic simply because the old tag is absent.
func protectStudio(cfg *xray.Config) error {
	type owner struct {
		model.StudioBinding
		CurrentTag string
		Protocol   string
		Owner      int
		Port       int
		Enable     bool
	}
	var owners []owner
	if err := studioDB().Table("studio_bindings AS b").
		Select("b.*, i.tag AS current_tag, i.user_id AS owner, i.port, i.enable, i.protocol").
		Joins("LEFT JOIN inbounds AS i ON i.id = b.inbound AND i.node_id IS NULL").
		Scan(&owners).Error; err != nil {
		return err
	}
	owned := make(map[string]owner, len(owners))
	emails := make(map[string]bool, len(owners))
	invalid := map[string]bool{}
	for _, b := range owners {
		if _, exists := owned[b.Tag]; exists || b.Tag != b.CurrentTag || !b.Enable {
			invalid[b.Tag] = true
			if b.CurrentTag != "" {
				invalid[b.CurrentTag] = true
			}
		}
		owned[b.Tag] = b
		if b.Email != "" {
			emails[b.Email] = true
		}
	}
	seen := make(map[string]bool, len(cfg.InboundConfigs))
	for _, in := range cfg.InboundConfigs {
		if _, managed := owned[in.Tag]; managed && seen[in.Tag] {
			invalid[in.Tag] = true
		}
		seen[in.Tag] = true
	}
	var routes *studioRoutes
	if len(owners) > 0 {
		// Ambiguous template: quarantine the managed listeners only.
		routes, _ = parseStudioRoutes(cfg)
		if routes != nil {
			if _, exists := routes.protocols[studioDeny]; exists || routes.reserved[studioDeny] {
				routes = nil
			}
		}
	}
	var tags []string
	cfg.InboundConfigs = slices.DeleteFunc(cfg.InboundConfigs, func(in xray.InboundConfig) bool {
		if invalid[in.Tag] {
			return true
		}
		b, ok := owned[in.Tag]
		if !ok {
			if in.Protocol == string(model.VLESS) || in.Protocol == string(model.Shadowsocks) {
				var settings struct{ Clients []struct{ Email string } }
				_ = json.Unmarshal(in.Settings, &settings)
				for _, c := range settings.Clients {
					if emails[c.Email] || strings.HasPrefix(in.Tag, "in-relay-") && strings.HasPrefix(c.Email, "relay-") && len(c.Email) == 18 {
						return true
					}
				}
			}
			return false
		}
		if in.Port != b.Port || in.Protocol != b.Protocol || (in.Protocol != string(model.VLESS) && in.Protocol != string(model.Shadowsocks)) || !routes.validBinding(b.StudioBinding) {
			return true
		}
		if in.Protocol == string(model.Shadowsocks) {
			// Never emit a server password fallback or a second user for a managed node.
			var ss struct {
				Method, Password, Network string
				Clients                   []struct{ Email, Method, Password string }
			}
			if json.Unmarshal(in.Settings, &ss) != nil || ss.Method != relaySSMethod || ss.Network != "tcp" || ss.Password != "" || len(ss.Clients) != 1 || ss.Clients[0].Email != b.Email || ss.Clients[0].Password == "" || ss.Clients[0].Method != ss.Method {
				return true
			}
		}
		tags = append(tags, in.Tag)
		return false
	})
	for i := range cfg.InboundConfigs {
		in := &cfg.InboundConfigs[i]
		if b, ok := owned[in.Tag]; ok {
			in.StudioID = b.Node
			in.StudioOwner = b.Owner
		}
	}
	if len(tags) == 0 {
		return nil
	}
	var routing map[string]json.RawMessage
	var rules, outs []json.RawMessage
	if json.Unmarshal(stripDisabledRules(cfg.RouterConfig), &routing) != nil || json.Unmarshal(routing["rules"], &rules) != nil || json.Unmarshal(cfg.OutboundConfigs, &outs) != nil {
		return errStudioRoute
	}
	outs = append(outs, json.RawMessage(`{"tag":"studionet-deny","protocol":"blackhole"}`))
	deny := func(k, v string) json.RawMessage {
		b, _ := json.Marshal(map[string]any{"type": "field", "inboundTag": tags, "outboundTag": studioDeny, k: v})
		return b
	}
	rules = append([]json.RawMessage{deny("network", "udp"), deny("port", "53")}, rules...)
	routing["rules"], _ = json.Marshal(rules)
	cfg.RouterConfig, _ = json.Marshal(routing)
	cfg.OutboundConfigs, _ = json.Marshal(outs)
	return nil
}
