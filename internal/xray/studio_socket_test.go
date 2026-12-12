package xray

import (
	"encoding/json"
	"testing"
)

func TestStudioPrivateListener(t *testing.T) {
	cfg := &Config{InboundConfigs: []InboundConfig{
		{Tag: "in-relay-test", StudioID: "node", Port: 32123, Listen: []byte(`"0.0.0.0"`)},
		{Tag: "unrelated", Settings: []byte(`{}`), Port: 12345, Listen: []byte(`"127.0.0.1"`)},
	}}
	if _, e := marshalProcessConfig(cfg); e == nil {
		t.Fatal("missing socket allowed public listener")
	}
	cfg.InboundConfigs[0].StudioSocket = "/tmp/sn-test/0"
	data, e := marshalProcessConfig(cfg)
	if e != nil {
		t.Fatal(e)
	}
	var live Config
	if e = json.Unmarshal(data, &live); e != nil {
		t.Fatal(e)
	}
	if string(live.InboundConfigs[0].Listen) != `"/tmp/sn-test/0"` || string(cfg.InboundConfigs[0].Listen) != `"0.0.0.0"` || !live.InboundConfigs[1].Equals(&cfg.InboundConfigs[1]) {
		t.Fatal("core and panel listener isolation failed")
	}
}
