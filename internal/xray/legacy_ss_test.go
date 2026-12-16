package xray

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestStudioLegacyIsolation(t *testing.T) {
	cfg := &Config{InboundConfigs: []InboundConfig{{StudioID: "a", StudioSSPort: 13001, StudioSocket: "/tmp/one", StudioSSPassword: "test-secret", Tag: "one", Protocol: "vless"}, {Tag: "two", Protocol: "vless"}}, RouterConfig: []byte(`{"rules":[{"inboundTag":["one","two"],"outboundTag":"studionet-deny","port":"53"},{"inboundTag":["one"],"outboundTag":"relay-a"},{"inboundTag":["two"],"outboundTag":"direct"}]}`)}
	orig, _ := json.Marshal(cfg)
	raw, e := marshalProcessConfig(cfg)
	if e != nil {
		t.Fatal(e)
	}
	var parsed Config
	if json.Unmarshal(raw, &parsed) != nil || len(parsed.InboundConfigs) != 3 || parsed.InboundConfigs[2].Protocol != "shadowsocks" {
		t.Fatal("missing SS inbound")
	}
	var r struct {
		Rules []struct {
			InboundTag  []string
			OutboundTag string
		}
	}
	if json.Unmarshal(parsed.RouterConfig, &r) != nil || len(r.Rules) != 4 || len(r.Rules[2].InboundTag) != 1 || r.Rules[0].InboundTag[2] != "studionet-ss-a" || r.Rules[1].InboundTag[1] != "studionet-ss-a" || r.Rules[3].OutboundTag != "studionet-deny" {
		t.Fatal("route isolation failed")
	}
	after, _ := json.Marshal(cfg)
	if string(orig) != string(after) || strings.Contains(string(after), "test-secret") {
		t.Fatal("mutated public config")
	}
}
