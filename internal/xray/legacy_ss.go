package xray

import (
	"encoding/json"
	"errors"
)

// Extend only the private process snapshot. Keep the original rules and
// their order, including port 53, UDP and custom blackhole rules.
func attachLegacySS(cfg *Config) error {
	aliases := map[string]string{}
	invalid := errors.New("invalid StudioNet compatibility route")
	for _, in := range cfg.InboundConfigs {
		if in.StudioSSPassword == "" {
			continue
		}
		if in.StudioSSPort <= 0 || in.StudioID == "" || in.StudioSocket == "" || in.Tag == "" || in.Protocol != "vless" {
			return invalid
		}
		tag := "studionet-ss-" + in.StudioID
		for _, existing := range cfg.InboundConfigs {
			if existing.Tag == tag {
				return invalid
			}
		}
		aliases[in.Tag] = tag
		listen, _ := json.Marshal("127.0.0.1")
		settings, _ := json.Marshal(map[string]string{"method": "aes-128-gcm", "password": in.StudioSSPassword, "network": "tcp"})
		cfg.InboundConfigs = append(cfg.InboundConfigs, InboundConfig{Tag: tag, Protocol: "shadowsocks", Listen: listen, Port: in.StudioSSPort, Settings: settings})
	}
	if len(aliases) == 0 {
		return nil
	}
	var routing map[string]json.RawMessage
	var rules []json.RawMessage
	if json.Unmarshal(cfg.RouterConfig, &routing) != nil || json.Unmarshal(routing["rules"], &rules) != nil {
		return invalid
	}
	var tags []string
	for _, tag := range aliases {
		tags = append(tags, tag)
	}
	for i, raw := range rules {
		var rule map[string]json.RawMessage
		if json.Unmarshal(raw, &rule) != nil {
			return invalid
		}
		var src []string
		if v := rule["inboundTag"]; v != nil && json.Unmarshal(v, &src) != nil {
			return invalid
		}
		changed := false
		for _, s := range src {
			for _, tag := range tags {
				if s == tag {
					return invalid
				}
			}
			if alias, ok := aliases[s]; ok {
				src = append(src, alias)
				changed = true
			}
		}
		if changed {
			rule["inboundTag"], _ = json.Marshal(src)
			rules[i], _ = json.Marshal(rule)
		}
	}
	deny, _ := json.Marshal(map[string]any{"type": "field", "inboundTag": tags, "outboundTag": "studionet-deny"})
	routing["rules"], _ = json.Marshal(append(rules, deny))
	cfg.RouterConfig, _ = json.Marshal(routing)
	return nil
}
