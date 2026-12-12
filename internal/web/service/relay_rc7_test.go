package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/xray"
	"github.com/xtls/xray-core/infra/conf"
)

func TestRelayRC7XrayTags(t *testing.T) {
	for _, raw := range []string{`"other,in-relay-demo"`, `"other, in-relay-demo,"`, `["other,in-relay-demo"]`, `["other","in-relay-demo"]`, `""`, `[]`, `null`} {
		var panel any
		var core conf.StringList
		if json.Unmarshal([]byte(raw), &panel) != nil || json.Unmarshal([]byte(raw), &core) != nil || !slices.Equal(readInboundTags(panel), []string(core)) {
			t.Fatalf("inboundTag diverges from Xray for %s", raw)
		}
	}
}

func TestRelayRC7CreateConflicts(t *testing.T) {
	setupBulkDB(t)
	svc := new(SettingService)
	req := sampleRelay(1)
	for _, section := range []string{
		`"inbounds":[{"tag":"in-relay-MY-01","port":47000}]`,
		`"api":{"tag":"in-relay-MY-01"}`,
		`"api":{"tag":"relay-MY-01"}`,
		`"routing":{"rules":[{"type":"field","inboundTag":"unrelated,in-relay-MY-01","outboundTag":"direct"}]}`,
		`"routing":{"rules":[{"type":"field","inboundTag":["unrelated","in-relay-MY-01"],"outboundTag":"direct"}]}`,
		`"routing":{"rules":[{"type":"field","InboundTag":"unrelated,in-relay-MY-01","outboundTag":"direct"}]}`,
		`"routing":{"rules":[{"type":"field","network":"tcp","outboundTag":"direct"},{"ip":["127.0.0.1"],"outboundTag":"custom-deny"}]}`,
	} {
		raw := `{"outbounds":[{"tag":"direct","protocol":"freedom"},{"tag":"custom-deny","protocol":"blackhole"}],` + section + `}`
		if err := svc.saveSetting("xrayTemplateConfig", raw); err != nil {
			t.Fatal(err)
		}
		if _, err := req.Create(1, nil); err == nil {
			t.Fatalf("created conflicting relay with %s", section)
		}
		if after, err := svc.GetXrayConfigTemplate(); err != nil || after != raw {
			t.Fatal("failed create mutated template")
		}
	}
	for _, table := range []string{"inbounds", "studio_bindings", "clients", "client_inbounds", "client_traffics"} {
		var count int64
		if err := studioDB().Table(table).Count(&count).Error; err != nil || count != 0 {
			t.Fatalf("residual %s count=%d err=%v", table, count, err)
		}
	}
}

func TestRelayRC7RuleOrderingAndDeletion(t *testing.T) {
	setupBulkDB(t)
	svc := new(SettingService)
	// The name "blocked" is not proof of what the handler does.
	raw := `{"outbounds":[{"tag":"blocked","protocol":"freedom"},{"tag":"quarantine","protocol":"blackhole"}],"routing":{"rules":[
		{"type":"field","inboundTag":"other,more","outboundTag":"blocked"},
		{"type":"field","port":"8080","outboundTag":"quarantine"},
		{"type":"field","network":"tcp","outboundTag":"blocked"}]}}`
	if err := svc.saveSetting("xrayTemplateConfig", raw); err != nil {
		t.Fatal(err)
	}
	if _, err := sampleRelay(1).Create(1, nil); err != nil {
		t.Fatal(err)
	}
	saved, _ := svc.GetXrayConfigTemplate()
	var cfg map[string]any
	if err := json.Unmarshal([]byte(saved), &cfg); err != nil {
		t.Fatal(err)
	}
	rules := routingRulesFromCfg(cfg)
	if len(rules) != 4 || rules[1]["outboundTag"] != "quarantine" || rules[2]["outboundTag"] != "relay-MY-01" || rules[3]["outboundTag"] != "blocked" {
		t.Fatal("incorrect priority")
	}
	rules[2]["inboundTag"] = "in-relay-MY-01"
	rules[2]["comment"] = "local metadata"
	if err := svc.saveSetting("xrayTemplateConfig", string(mustJSON(t, cfg))); err != nil {
		t.Fatal(err)
	}
	node := studioRequest(t, StudioRequest{}).Nodes[0]
	if err := studioDB().Model(&model.Inbound{}).Where("id = ?", node.InboundID).Update("enable", false).Error; err != nil {
		t.Fatal(err)
	}
	rules[0]["inboundTag"] = "other,in-relay-MY-01"
	// A pre-existing shared reference must block deletion even if a
	// legacy writer bypassed the normal settings validation.
	if err := saveSettingOn(studioDB(), "xrayTemplateConfig", string(mustJSON(t, cfg))); err != nil {
		t.Fatal(err)
	}
	if _, err := StudioAdmin(1, StudioRequest{Action: "delete", ID: node.ID}); err == nil {
		t.Fatal("shared route removed")
	}
	rules[0]["inboundTag"] = "other,more"
	if err := svc.saveSetting("xrayTemplateConfig", string(mustJSON(t, cfg))); err != nil {
		t.Fatal(err)
	}
	studioRequest(t, StudioRequest{Action: "delete", ID: node.ID})
	for _, table := range []string{"inbounds", "studio_bindings", "clients", "client_inbounds", "client_traffics"} {
		var count int64
		if err := studioDB().Table(table).Count(&count).Error; err != nil || count != 0 {
			t.Fatalf("residual %s after deletion count=%d err=%v", table, count, err)
		}
	}
	after, err := svc.GetXrayConfigTemplate()
	if err != nil || strings.Contains(after, "relay-MY-01") || !strings.Contains(after, "other,more") {
		t.Fatal("did not remove exactly the owned route and outbound")
	}
}

func TestRelayRC7RuntimeQuarantine(t *testing.T) {
	setupBulkDB(t)
	svc := new(SettingService)
	for _, req := range []RelayRequest{sampleRelay(1), {Protocol: "direct"}} {
		if _, err := req.Create(1, nil); err != nil {
			t.Fatal(err)
		}
	}
	saved, _ := svc.GetXrayConfigTemplate()
	var in, direct model.Inbound
	if studioDB().First(&in, "tag = ?", "in-relay-MY-01").Error != nil || studioDB().First(&direct, "tag = ?", "in-server-direct").Error != nil {
		t.Fatal("fixtures missing")
	}
	for _, fault := range []string{"missing", "freedom", "other protocol", "changed server", "chain", "duplicate outbound", "disabled", "comma", "conditional", "balancer", "shadow", "shared", "later conflict"} {
		t.Run(fault, func(t *testing.T) {
			var template map[string]any
			if err := json.Unmarshal([]byte(saved), &template); err != nil {
				t.Fatal(err)
			}
			outs := outboundsFromCfg(template)
			ob := outs[2].(map[string]any)
			rules := routingRulesFromCfg(template)
			r := rules[len(rules)-2]
			bad := map[string]any{"type": "field", "inboundTag": "other," + in.Tag, "outboundTag": "direct"}
			switch fault {
			case "missing":
				template["outbounds"] = outs[:2]
			case "freedom":
				ob["protocol"] = "freedom"
			case "other protocol":
				ob["protocol"] = "http"
			case "changed server":
				ob["settings"].(map[string]any)["servers"].([]any)[0].(map[string]any)["address"] = "192.0.2.1"
			case "chain":
				ob["streamSettings"] = map[string]any{"sockopt": map[string]any{"dialerProxy": "direct"}}
			case "duplicate outbound":
				template["outbounds"] = append(outs, ob)
			case "disabled":
				r["enabled"] = false
			case "comma":
				setRoutingRulesInCfg(template, append([]map[string]any{bad}, rules...))
			case "conditional":
				r["network"] = "tcp"
			case "balancer":
				r["balancerTag"] = "other"
			case "shadow":
				r["OutboundTag"] = "direct"
			case "shared":
				r["inboundTag"] = "other," + in.Tag
			case "later conflict":
				setRoutingRulesInCfg(template, append(rules, bad))
			}
			raw := mustJSON(t, template)
			if err := svc.saveSetting("xrayTemplateConfig", string(raw)); !errors.Is(err, errStudioRoute) {
				t.Fatal("conflicting settings accepted")
			}
			var cfg xray.Config
			if err := json.Unmarshal(raw, &cfg); err != nil {
				t.Fatal(err)
			}
			cfg.InboundConfigs = append(cfg.InboundConfigs, *in.GenXrayInboundConfig(), *direct.GenXrayInboundConfig())
			if err := protectStudio(&cfg); err != nil {
				t.Fatal(err)
			}
			var tags []string
			for _, ib := range cfg.InboundConfigs {
				tags = append(tags, ib.Tag)
			}
			if !slices.Equal(tags, []string{"api", direct.Tag}) {
				t.Fatalf("quarantine touched unrelated inbounds or kept broken relay: %v", tags)
			}
		})
	}
}

func TestRelayRC7OrphanAndRename(t *testing.T) {
	setupBulkDB(t)
	if _, err := sampleRelay(1).Create(1, nil); err != nil {
		t.Fatal(err)
	}
	var b model.StudioBinding
	if err := studioDB().First(&b).Error; err != nil {
		t.Fatal(err)
	}
	check := func() {
		t.Helper()
		cfg, err := new(XrayService).GetXrayConfig()
		if err != nil || len(cfg.InboundConfigs) != 1 || cfg.InboundConfigs[0].Tag != "api" {
			t.Fatal("unprotected relay still present")
		}
	}
	q := studioDB().Model(&model.Inbound{}).Where("id = ?", b.Inbound)
	if err := q.Update("tag", "renamed").Error; err != nil {
		t.Fatal(err)
	}
	check()
	if err := q.Update("tag", b.Tag).Error; err != nil {
		t.Fatal(err)
	}
	if err := studioDB().Model(&b).Update("outbound_hash", "").Error; err != nil {
		t.Fatal(err)
	}
	check()
	if err := studioDB().Delete(&b).Error; err != nil {
		t.Fatal(err)
	}
	check()
}

func TestRelayRC7PendingAndRollback(t *testing.T) {
	setupBulkDB(t)
	req := sampleRelay(1)
	calls := 0
	_, err := req.Create(1, func() error {
		calls++
		if calls > 1 {
			return nil
		}
		n := studioRequest(t, StudioRequest{}).Nodes[0]
		if _, e := StudioAdmin(1, StudioRequest{Action: "line", ID: n.ID, Name: "renamed", Country: "TH"}); e == nil {
			t.Fatal("allowed rename during apply")
		}
		return errors.New("synthetic failure")
	})
	if err == nil || calls != 2 || len(studioRequest(t, StudioRequest{}).Nodes) != 0 {
		t.Fatal("rollback did not clean up")
	}
	_, err = req.Create(1, func() error {
		if e := studioDB().Model(&model.Inbound{}).Where("remark = ?", req.Label).Update("remark", "external-writer").Error; e != nil {
			t.Fatal(e)
		}
		return errors.New("synthetic failure")
	})
	var row model.Inbound
	if err == nil || studioDB().First(&row, "remark = ?", "external-writer").Error != nil || relayApplying(row.Id) {
		t.Fatal("lost independent update or did not release pending state")
	}
}

// Both egress paths are real, loopback-only Xray handlers. The default
// handler deliberately reaches a counted TLS server, so a direct fallback
// cannot masquerade as a failed connection.
func TestRelayRC7DisconnectedUpstream(t *testing.T) {
	for _, proto := range []string{"http", "socks"} {
		t.Run(proto, func(t *testing.T) {
			setupBulkDB(t)
			var directConnections atomic.Int64
			fixture := func(label string) *httptest.Server {
				server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, label) }))
				if label == "direct" {
					server.Config.ConnState = func(_ net.Conn, s http.ConnState) {
						if s == http.StateNew {
							directConnections.Add(1)
						}
					}
				}
				server.EnableHTTP2 = true
				server.StartTLS()
				t.Cleanup(server.Close)
				return server
			}
			reality, direct, proxy := fixture("reality"), fixture("direct"), fixture("proxied")
			out := func(tag string, marker *httptest.Server) map[string]any {
				// Xray's default VLESS policy rejects private destinations.
				// Permit only the synthetic loopback destination in this fixture.
				settings := map[string]any{
					"redirect":   marker.Listener.Addr().String(),
					"finalRules": []any{map[string]any{"action": "allow", "ip": []string{"127.0.0.1"}}},
				}
				return map[string]any{"protocol": "freedom", "tag": tag, "settings": settings}
			}
			port := freeLoopbackPort(t)
			template := map[string]any{"outbounds": []any{out("direct", direct)}, "routing": map[string]any{"rules": []any{
				map[string]any{"type": "field", "network": "tcp", "outboundTag": "direct"},
			}}}
			if err := new(SettingService).saveSetting("xrayTemplateConfig", string(mustJSON(t, template))); err != nil {
				t.Fatal(err)
			}
			req := RelayRequest{Label: "isolated", Country: "MY", Protocol: proto, Host: "127.0.0.1", Port: port, Username: "local", Password: "synthetic"}
			res, err := req.Create(1, nil)
			if err != nil {
				t.Fatal(err)
			}
			control, err := (RelayRequest{Protocol: "direct"}).Create(1, nil)
			if err != nil {
				t.Fatal(err)
			}
			cfg, err := new(XrayService).GetXrayConfig()
			if err != nil || len(cfg.InboundConfigs) != 2 {
				t.Fatal("missing managed listeners", err)
			}
			for i := range cfg.InboundConfigs {
				in := &cfg.InboundConfigs[i]
				in.Listen = []byte(`"127.0.0.1"`)
				sni := res.SNI
				if in.Tag == "in-server-direct" {
					sni = control.SNI
				}
				in.StreamSettings = []byte(strings.ReplaceAll(string(in.StreamSettings), sni+":443", reality.Listener.Addr().String()))
			}
			startIsolationInstance(t, cfg)
			read := func(t *testing.T, node *RelayResult) (string, error) {
				t.Helper()
				c, stop, err := studioClient(*node, "quad9")
				if err != nil {
					t.Fatal(err)
				}
				defer stop()
				c.Transport.(*http.Transport).TLSClientConfig = direct.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
				ctx, cancel := context.WithTimeout(t.Context(), 9*time.Second)
				defer cancel()
				response, err := probeRead(ctx, c, "https://127.0.0.1:443/test", nil)
				return string(response), err
			}
			startProxy := func(t *testing.T, password string) {
				mock := &xray.Config{
					InboundConfigs:  []xray.InboundConfig{{Tag: "upstream", Listen: []byte(`"127.0.0.1"`), Protocol: "mixed", Port: port, Settings: mustJSON(t, map[string]any{"auth": "password", "accounts": []map[string]string{{"user": "local", "pass": password}}})}},
					OutboundConfigs: mustJSON(t, []any{out("fixture", proxy)}),
				}
				startIsolationInstance(t, mock)
			}
			t.Run("connected", func(t *testing.T) {
				startProxy(t, "synthetic")
				if got, e := read(t, res); e != nil || got != "proxied" || directConnections.Load() != 0 {
					t.Fatal("relay did not use authenticated fixture", e)
				}
			})
			if got, e := read(t, control); e != nil || got != "direct" || directConnections.Load() == 0 {
				t.Fatal("direct control is unreachable", e)
			}
			before := directConnections.Load()
			t.Run("authentication rejected", func(t *testing.T) {
				startProxy(t, "different-synthetic-password")
				if _, e := read(t, res); e == nil || directConnections.Load() != before {
					t.Fatal("unexpected connection after upstream rejected credentials")
				}
				t.Logf("authentication rejected, additional connections to direct handler: %d", directConnections.Load()-before)
			})
			if _, e := read(t, res); e == nil || directConnections.Load() != before {
				t.Fatal("relay fell back to direct after upstream stopped")
			}
			t.Logf("upstream stopped, additional connections to direct handler: %d", directConnections.Load()-before)
		})
	}
}
