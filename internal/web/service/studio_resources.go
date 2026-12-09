package service

import (
	"encoding/json"
	"github.com/google/uuid"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/xray"
	"gorm.io/gorm"
	"slices"
	"strings"
)

func resourceHash(raw json.RawMessage) string {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return ""
	}
	b, _ := json.Marshal(v)
	return digest(string(b))
}
func bindStudio(tx *gorm.DB, in model.Inbound, email, raw, country string) error {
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
	if b.OutboundHash == "" && in.Tag != "in-server-direct" {
		return errStudio
	}
	if err := tx.Create(&b).Error; err != nil || country == "" {
		return err
	}
	p, err := getProfile(tx, in.UserId)
	if err != nil {
		return err
	}
	p.Lines[b.Node] = &StudioLine{ID: b.Node, Country: country}
	return saveProfile(tx, in.UserId, p)
}

// Only disabled, exclusively owned resources can be removed. Refuse external references.
func removeStudio(db *gorm.DB, owner int, n studioItem) error {
	var b model.StudioBinding
	if db.First(&b, "inbound = ? AND node = ?", n.InboundID, n.ID).Error != nil {
		return errStudio
	}
	var in model.Inbound
	if db.First(&in, "id = ? AND user_id = ? AND enable = ? AND tag = ?", n.InboundID, owner, false, b.Tag).Error != nil {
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
	target := strings.TrimPrefix(b.Tag, "in-")
	if b.OutboundHash == "" {
		target = "direct"
	}
	idx := -1
	for i, raw := range rules {
		var r struct {
			InboundTag  []string
			OutboundTag string
		}
		if json.Unmarshal(raw, &r) != nil {
			return errStudio
		}
		if slices.Contains(r.InboundTag, b.Tag) {
			var fields map[string]any
			if json.Unmarshal(raw, &fields) != nil || len(fields) != 3 || fields["type"] != "field" {
				return errStudio
			}
			if idx != -1 || len(r.InboundTag) != 1 || r.OutboundTag != target {
				return errStudio
			}
			idx = i
		} else if r.OutboundTag == target && target != "direct" {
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
	if e := new(InboundService).deleteInboundRow(db, in.Id); e != nil {
		return e
	}
	return nil
}
func strconvQuote(s string) string { b, _ := json.Marshal(s); return string(b) }

// Quarantine orphaned or diverted managed inbounds. Keep existing security rules first.
func protectStudio(cfg *xray.Config) error {
	var bindings []model.StudioBinding
	if e := studioDB().Find(&bindings).Error; e != nil {
		return e
	}
	if len(bindings) == 0 {
		return nil
	}
	var routing map[string]json.RawMessage
	var rules, outs []json.RawMessage
	if json.Unmarshal(cfg.RouterConfig, &routing) != nil || json.Unmarshal(routing["rules"], &rules) != nil || json.Unmarshal(cfg.OutboundConfigs, &outs) != nil {
		return errStudio
	}
	protocols := map[string]string{}
	for _, raw := range outs {
		var ob struct{ Tag, Protocol string }
		if json.Unmarshal(raw, &ob) != nil {
			return errStudio
		}
		protocols[ob.Tag] = ob.Protocol
	}
	owned := map[string]string{}
	for _, b := range bindings {
		target := strings.TrimPrefix(b.Tag, "in-")
		if b.OutboundHash == "" {
			target = "direct"
		}
		owned[b.Tag] = target
	}
	var tags []string
	cfg.InboundConfigs = slices.DeleteFunc(cfg.InboundConfigs, func(in xray.InboundConfig) bool {
		target, ok := owned[in.Tag]
		if !ok {
			return false
		}
		if target == "direct" {
			if protocols[target] != "freedom" {
				return true
			}
		} else if protocols[target] != "http" && protocols[target] != "socks" {
			return true
		}
		for _, raw := range rules {
			var r map[string]any
			if json.Unmarshal(raw, &r) != nil {
				return true
			}
			t := readInboundTags(r["inboundTag"])
			if len(t) > 0 && !slices.Contains(t, in.Tag) {
				continue
			}
			dest, _ := r["outboundTag"].(string)
			if protocols[dest] == "blackhole" {
				continue
			}
			if dest != target || len(t) != 1 || len(r) != 3 || r["type"] != "field" {
				return true
			}
			tags = append(tags, in.Tag)
			return false
		}
		return true
	})
	if len(tags) == 0 {
		return nil
	}
	const block = "studionet-deny"
	if protocols[block] != "" {
		return errStudio
	}
	outs = append(outs, json.RawMessage(`{"tag":"studionet-deny","protocol":"blackhole"}`))
	deny := func(k, v string) json.RawMessage {
		b, _ := json.Marshal(map[string]any{"type": "field", "inboundTag": tags, "outboundTag": block, k: v})
		return b
	}
	rules = append([]json.RawMessage{deny("network", "udp"), deny("port", "53")}, rules...)
	routing["rules"], _ = json.Marshal(rules)
	cfg.RouterConfig, _ = json.Marshal(routing)
	cfg.OutboundConfigs, _ = json.Marshal(outs)
	return nil
}
