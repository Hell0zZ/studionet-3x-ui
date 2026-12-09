package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/xray"
	"github.com/xtls/xray-core/infra/conf"
	_ "github.com/xtls/xray-core/proxy/http"
	"golang.org/x/net/proxy"
)

func TestQuickRelay(t *testing.T) {
	setupBulkDB(t)
	db := database.GetDB()
	svc := new(SettingService)
	for _, proto := range []string{"http", "socks"} {
		r := RelayRequest{Country: "MY", Label: "测试-" + proto, Protocol: proto, Host: "example.org", Port: 8080, Username: "demo", Password: "fake@pass:123"}
		before, err := svc.GetXrayConfigTemplate()
		if err != nil {
			t.Fatal(err)
		}
		beforeProfile, _ := getProfile(db, 1)
		calls := 0
		_, err = r.Create(1, func() error {
			calls++
			if calls == 1 {
				return errors.New("mock failure")
			}
			return nil
		})
		afterProfile, errProfile := getProfile(db, 1)
		if errProfile != nil || len(beforeProfile.Lines) != len(afterProfile.Lines) {
			t.Fatal("rollback left country data")
		}
		after, e := svc.GetXrayConfigTemplate()
		if e != nil || err == nil || calls != 2 || after != before {
			t.Fatalf("rollback failed, calls=%d err=%v", calls, err)
		}
		result, err := r.Create(1, nil)
		if err != nil {
			t.Fatal(err)
		}
		if result.Port <= 0 || result.Running || result.UUID == "" || len(result.ShortID) != 16 || len(result.PublicKey) != 43 {
			t.Fatal("invalid credentials or state")
		}
		var in model.Inbound
		if err = db.First(&in, "remark = ?", r.Label).Error; err != nil {
			t.Fatal(err)
		}
		if in.Protocol != model.VLESS || in.Port != result.Port || !strings.Contains(in.Settings, result.UUID) || strings.Contains(in.Settings, r.Password) {
			t.Fatal("wrong inbound")
		}
		var detour conf.InboundDetourConfig
		if err := json.Unmarshal(mustJSON(t, in.GenXrayInboundConfig()), &detour); err != nil {
			t.Fatal(err)
		}
		if _, err := detour.Build(); err != nil {
			t.Fatal(err)
		}
		var count int64
		if err := db.Model(&model.ClientInbound{}).Where("inbound_id = ?", in.Id).Count(&count).Error; err != nil || count != 1 {
			t.Fatal("missing client")
		}
		saved, err := svc.GetXrayConfigTemplate()
		if err != nil {
			t.Fatal(err)
		}
		var cfg struct {
			Outbounds []struct {
				Tag, Protocol string
				Settings      json.RawMessage
			}
			Routing struct {
				Rules []struct {
					InboundTag  []string
					OutboundTag string
				}
			}
		}
		if err = json.Unmarshal([]byte(saved), &cfg); err != nil {
			t.Fatal(err)
		}
		out := cfg.Outbounds[len(cfg.Outbounds)-1]
		rule := cfg.Routing.Rules[len(cfg.Routing.Rules)-1]
		if out.Protocol != proto || !strings.Contains(string(out.Settings), r.Password) || rule.OutboundTag != out.Tag || len(rule.InboundTag) != 1 || rule.InboundTag[0] != in.Tag {
			t.Fatal("wrong relay binding")
		}
		if _, err = r.Create(1, nil); !errors.Is(err, errRelayDuplicate) {
			t.Fatal("duplicate accepted")
		}
		if now, _ := svc.GetXrayConfigTemplate(); now != saved {
			t.Fatal("duplicate changed settings")
		}
	}
}

// A loopback-only Xray instance acts as both the panel and an authenticated upstream.
// The default outbound drops traffic, so a missing binding cannot pass this test.
func TestQuickRelayTraffic(t *testing.T) {
	for _, proto := range []string{"http", "socks"} {
		t.Run(proto, func(t *testing.T) {
			setupBulkDB(t)
			port := freeLoopbackPort(t)
			marker := startTuicRouteMarker(t, proto)
			tmpl := map[string]any{
				"inbounds":  []any{map[string]any{"tag": "mock", "protocol": "mixed", "listen": "127.0.0.1", "port": port, "settings": map[string]any{"auth": "password", "accounts": []any{map[string]string{"user": "demo", "pass": "fake-pass"}}}}},
				"outbounds": []any{map[string]string{"tag": "blocked", "protocol": "blackhole"}, map[string]any{"tag": "marker", "protocol": "freedom", "settings": map[string]string{"redirect": marker}}},
				"routing":   map[string]any{"rules": []any{map[string]any{"type": "field", "inboundTag": []string{"mock"}, "outboundTag": "marker"}}},
			}
			svc := new(SettingService)
			if err := svc.saveSetting("xrayTemplateConfig", string(mustJSON(t, tmpl))); err != nil {
				t.Fatal(err)
			}
			req := RelayRequest{Country: "MY", Label: "demo", Protocol: proto, Host: "127.0.0.1", Port: port, Username: "demo", Password: "fake-pass"}
			res, err := req.Create(1, nil)
			if err != nil {
				t.Fatal(err)
			}
			var in model.Inbound
			if err := database.GetDB().First(&in, "tag = ?", "in-relay-demo").Error; err != nil {
				t.Fatal(err)
			}
			// Exercise the generated routing and outbound through a loopback SOCKS test adapter.
			in.Listen = "127.0.0.1"
			in.Protocol = model.Mixed
			in.StreamSettings = "{}"
			in.Settings = `{"auth":"password","accounts":[{"user":"probe","pass":"local-only"}]}`
			raw, err := svc.GetXrayConfigTemplate()
			if err != nil {
				t.Fatal(err)
			}
			var cfg xray.Config
			if err = json.Unmarshal([]byte(raw), &cfg); err != nil {
				t.Fatal(err)
			}
			cfg.InboundConfigs = append(cfg.InboundConfigs, *in.GenXrayInboundConfig())
			startIsolationInstance(t, &cfg)
			dialer, err := proxy.SOCKS5("tcp", fmt.Sprintf("127.0.0.1:%d", res.Port), &proxy.Auth{User: "probe", Password: "local-only"}, &net.Dialer{Timeout: 3 * time.Second})
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			c, err := dialer.(proxy.ContextDialer).DialContext(ctx, "tcp", "127.0.0.1:12345")
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			c.SetDeadline(time.Now().Add(5 * time.Second))
			if _, err = io.WriteString(c, tuicRoutingProbe); err != nil {
				t.Fatal(err)
			}
			want := proto + ":" + tuicRoutingProbe
			buf := make([]byte, len(want))
			if _, err = io.ReadFull(c, buf); err != nil || string(buf) != want {
				t.Fatalf("relay probe failed: %v", err)
			}
		})
	}
}

func TestQuickRelayRouteOrder(t *testing.T) {
	r := RelayRequest{Country: "MY", Label: "demo", Protocol: "socks", Host: "example.org", Port: 1080, Username: "user", Password: "fake"}
	raw, err := r.template(`{"outbounds":[{"tag":"direct","protocol":"freedom"}],"routing":{"rules":[{"outboundTag":"blocked","ip":["geoip:private"]},{"outboundTag":"direct","network":"tcp"}]}}`, "relay-demo")
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Routing struct {
			Rules []struct{ OutboundTag string }
		}
	}
	if json.Unmarshal([]byte(raw), &cfg) != nil || len(cfg.Routing.Rules) != 3 || cfg.Routing.Rules[1].OutboundTag != "relay-demo" {
		t.Fatal("wrong rule priority")
	}
}

func TestQuickRelayDirect(t *testing.T) {
	setupBulkDB(t)
	req := RelayRequest{Protocol: "direct"}
	if _, err := req.Create(1, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := req.Create(1, nil); err == nil {
		t.Fatal("duplicate direct")
	}
	var in model.Inbound
	if err := database.GetDB().First(&in, "tag = ?", "in-server-direct").Error; err != nil || in.Protocol != model.VLESS {
		t.Fatal("missing VLESS direct")
	}
	raw, _ := new(SettingService).GetXrayConfigTemplate()
	var cfg struct {
		Outbounds []any
		Routing   struct {
			Rules []struct {
				InboundTag  []string
				OutboundTag string
			}
		}
	}
	if json.Unmarshal([]byte(raw), &cfg) != nil || len(cfg.Outbounds) != 2 {
		t.Fatal("direct outbound should be reused")
	}
	for _, rule := range cfg.Routing.Rules {
		if len(rule.InboundTag) == 1 && rule.InboundTag[0] == in.Tag && rule.OutboundTag == "direct" {
			return
		}
	}
	t.Fatal("missing direct binding")
}

func TestQuickRelayList(t *testing.T) {
	setupBulkDB(t)
	for _, req := range []RelayRequest{{Protocol: "direct"}, {Country: "MY", Label: "proxy", Protocol: "http", Host: "example.org", Username: "demo", Password: "upstream-secret", Port: 8888}, {Country: "MY", Label: "socks", Protocol: "socks", Host: "example.org", Username: "demo", Password: "upstream-secret", Port: 1080}} {
		created, e := req.Create(1, nil)
		if e != nil {
			t.Fatal(e)
		}
		if !slices.Contains(relaySNIs[:], created.SNI) {
			t.Fatal("SNI outside preset pool")
		}
		data, e := ReadRelays(1, 0)
		if e != nil {
			t.Fatal(e)
		}
		list := data.([]RelaySummary)
		if len(list) == 0 || list[0].Protocol != req.Protocol || strings.Contains(string(mustJSON(t, list)), "password") {
			t.Fatal("wrong summary")
		}
		if list[0].NodeID == "" || list[0].Country != req.Country {
			t.Fatal("missing country or stable node ID")
		}
		if req.Protocol != "direct" {
			studioRequest(t, StudioRequest{Action: "line", ID: list[0].NodeID, Country: "TH", Name: req.Label + "-edited"})
			updated, err := ReadRelays(1, 0)
			if err != nil {
				t.Fatal(err)
			}
			row := updated.([]RelaySummary)[0]
			if row.NodeID != list[0].NodeID || row.Country != "TH" || row.Label != req.Label+"-edited" || row.Port != created.Port {
				t.Fatal("edit mismatch")
			}
		}
		id := list[0].ID
		if _, e = ReadRelays(2, id); e == nil {
			t.Fatal("cross-user disclosure")
		}
		obj, e := ReadRelays(1, id)
		if e != nil || obj != *created || strings.Contains(string(mustJSON(t, obj)), "upstream-secret") {
			t.Fatal("incorrect share data")
		}
	}
}

func TestQuickRelayFixedInbound(t *testing.T) {
	setupBulkDB(t)
	if (RelayRequest{Inbound: "mixed", Protocol: "socks", Host: "example.org", Port: 1080, Username: "u", Password: "p", Label: "test"}).valid() {
		t.Fatal("mixed accepted")
	}
	if err := database.GetDB().Create(&model.Inbound{UserId: 1, Tag: "in-hk-direct", Remark: "legacy", Port: 30123, Protocol: model.VLESS}).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := (RelayRequest{Protocol: "direct"}).Create(1, nil); err == nil {
		t.Fatal("duplicate legacy direct")
	}
}
