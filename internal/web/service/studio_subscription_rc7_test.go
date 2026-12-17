package service

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/xray"
)

// Exercise historical links from existing installations without allowing
// the current API to issue new implicit or automatically expanding grants.
func legacyStudioGrant(t *testing.T, scope, name, filter, entry string) studioView {
	t.Helper()
	db := studioDB()
	v := studioRequest(t, StudioRequest{})
	p, err := getProfile(db, 1)
	if err != nil {
		t.Fatal(err)
	}
	p.Entry = entry
	g := model.StudioGrant{ID: uuid.NewString(), Owner: 1, Scope: scope, Name: name, Filter: filter, Enabled: true}
	if scope == "server" {
		g.ID = v.Server
	}
	token := p.newLink(&g)
	if err := db.Create(&g).Error; err != nil {
		t.Fatal(err)
	}
	if err := saveProfile(db, 1, p); err != nil {
		t.Fatal(err)
	}
	v = studioRequest(t, StudioRequest{Action: "server"})
	v.Token = token
	return v
}

func studioTestServer(t *testing.T, owners ...int) studioView {
	t.Helper()
	setupBulkDB(t)
	for i, owner := range owners {
		if _, err := sampleRelay(i+1).Create(owner, nil); err != nil {
			t.Fatal(err)
		}
	}
	return legacyStudioGrant(t, "server", "test", "", "edge.example.org")
}

func TestStudioPreviewIncludesAllOwners(t *testing.T) {
	v := studioTestServer(t, 1, 2)
	for _, view := range []studioView{
		v,
		studioRequest(t, StudioRequest{Action: "server"}),
		studioRequest(t, StudioRequest{Action: "saveServer", Name: "new", Entry: v.Entry}),
		studioRequest(t, StudioRequest{Action: "rotate", ID: v.Server}),
	} {
		if len(view.Nodes) != 1 || len(view.PreviewNodes) != 2 || view.PreviewNodes[1].Name != "MY-02" {
			t.Fatal("editable and preview scopes differ from owner and server")
		}
		raw := string(mustJSON(t, view.PreviewNodes))
		for _, field := range []string{"connection", "uuid", "privateKey", "public_key", "fake-secret", "test-only"} {
			if strings.Contains(raw, field) {
				t.Fatal("sensitive field in preview")
			}
		}
	}
	next := studioRequest(t, StudioRequest{Action: "server"})
	feed, err := StudioSnapshot(studioRequest(t, StudioRequest{Action: "link", ID: v.Server}).Token, next.Running)
	if err != nil || !reflect.DeepEqual(next.PreviewNodes, feed.(map[string]any)["nodes"]) {
		t.Fatal("offline feed/preview mismatch")
	}
	other, err := StudioAdmin(2, StudioRequest{})
	if err != nil || len(other.Nodes) != 1 || len(other.PreviewNodes) != 0 {
		t.Fatal("server preview leaked to second owner")
	}
	if _, err = StudioAdmin(2, StudioRequest{Action: "server"}); err == nil {
		t.Fatal("non-admin obtained server grant")
	}
}

func TestStudioEmptyPreview(t *testing.T) {
	v := studioTestServer(t)
	for _, view := range []studioView{v, studioRequest(t, StudioRequest{Action: "server"}), studioRequest(t, StudioRequest{Action: "rotate", ID: v.Server})} {
		if string(mustJSON(t, view.PreviewNodes)) != "[]" {
			t.Fatal("missing empty preview array")
		}
	}
}

func TestStudioSingleRowValidation(t *testing.T) {
	v := studioTestServer(t, 1, 1, 1)
	db := studioDB()
	var bad model.Inbound
	if err := db.First(&bad, v.Nodes[1].InboundID).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.Inbound{}).Where("id = ?", v.Nodes[0].InboundID).Update("remark", "  ").Error; err != nil {
		t.Fatal(err)
	}
	first := snapshotRows(t, v.Token)
	if strings.TrimSpace(first[0].Name) == "" || first[0].Connection == nil {
		t.Fatal("blank name was not safely substituted")
	}
	creds := v.Nodes[1].credentials
	for _, tc := range []struct{ field, value string }{
		{"stream_settings", strings.Replace(bad.StreamSettings, creds.ShortID, "", 1)},
		{"stream_settings", strings.Replace(bad.StreamSettings, creds.ShortID, "abc", 1)},
		{"stream_settings", strings.Replace(bad.StreamSettings, creds.ShortID, "gg", 1)},
		{"stream_settings", strings.Replace(bad.StreamSettings, creds.ShortID, "ff"+creds.ShortID, 1)},
		{"stream_settings", strings.ReplaceAll(bad.StreamSettings, creds.SNI, "invalid SNI")},
		{"settings", strings.Replace(bad.Settings, creds.UUID, "invalid", 1)},
		{"settings", `{"clients":[]}`},
		{"settings", `{}`},
	} {
		fields := map[string]any{"settings": bad.Settings, "stream_settings": bad.StreamSettings}
		fields[tc.field] = tc.value
		if err := db.Model(&bad).Updates(fields).Error; err != nil {
			t.Fatal(err)
		}
		rows := snapshotRows(t, v.Token)
		if len(rows) != 3 || rows[0].Name != first[0].Name || rows[0].Connection == nil || rows[2].Connection == nil || rows[1].ID != first[1].ID || rows[1].Health != "failed" || rows[1].Connection != nil {
			t.Fatal("malformed record changed unrelated rows or published unusable credentials", tc.field)
		}
	}
	renamed := studioRequest(t, StudioRequest{Action: "line", ID: v.Nodes[0].ID, Country: "MY", Name: "restored"})
	if renamed.Nodes[0].Name != "restored" {
		t.Fatal("could not rename blank row")
	}
	if err := db.Model(&bad).Update("tag", "legacy-renamed").Error; err != nil {
		t.Fatal(err)
	}
	rows := snapshotRows(t, v.Token)
	if len(rows) != 3 || rows[1].ID != first[1].ID || rows[1].Health != "failed" || rows[1].Connection != nil {
		t.Fatal("renamed binding disappeared from the subscription")
	}
}

func TestStudioMatchesGeneratedRuntime(t *testing.T) {
	v := studioTestServer(t, 1)
	if _, err := (RelayRequest{Protocol: "direct"}).Create(1, nil); err != nil {
		t.Fatal(err)
	}
	service := new(XrayService)
	cfg, err := service.GetXrayConfig()
	if err != nil {
		t.Fatal(err)
	}
	prev, result := xrayState.snapshot()
	held := xrayState.heldBackReason()
	t.Cleanup(func() {
		xrayState.replace(prev)
		xrayState.holdBack(held)
		xrayState.storeResult(prev, result)
	})
	proc := xray.NewProcess(cfg)
	xrayState.replace(proc)
	check := func(health string) {
		t.Helper()
		rows := snapshotRows(t, v.Token)
		if len(rows) != 2 {
			t.Fatalf("missing server rows: %d", len(rows))
		}
		if rows[0].Health != health || (rows[0].Connection != nil) != (health == "ready") || rows[1].Connection == nil {
			t.Fatalf("want %s/ready, got %s/%s", health, rows[0].Health, rows[1].Health)
		}
		for _, row := range rows {
			if row.Connection != nil && row.Connection["udp"] != false {
				t.Fatal("unexpected UDP support")
			}
		}
	}
	check("ready")
	// A syntactically valid replacement must wait for the running process to load it.
	var in model.Inbound
	db := studioDB()
	if err := db.First(&in, v.Nodes[0].InboundID).Error; err != nil {
		t.Fatal(err)
	}
	stream := strings.Replace(in.StreamSettings, v.Nodes[0].credentials.ShortID, "ca11", 1)
	if err := db.Model(&in).Update("stream_settings", stream).Error; err != nil {
		t.Fatal(err)
	}
	if storeObservation(1, v.Nodes[0], Observation{Fingerprint: v.Nodes[0].fp}) == nil {
		t.Fatal("accepted a result for a replaced REALITY config")
	}
	check("offline")
	reload := func() {
		t.Helper()
		fresh, err := service.GetXrayConfig()
		if err != nil {
			t.Fatal(err)
		}
		proc.SetConfig(fresh)
	}
	reload()
	check("ready")
	if snapshotRows(t, v.Token)[0].Connection["short_id"] != "ca11" {
		t.Fatal("wrong short id")
	}
	if err := db.Model(&xray.ClientTraffic{}).Where("inbound_id = ?", in.Id).Update("enable", false).Error; err != nil {
		t.Fatal(err)
	}
	check("offline")
	reload()
	check("offline")
	if err := db.Model(&xray.ClientTraffic{}).Where("inbound_id = ?", in.Id).Update("enable", true).Error; err != nil {
		t.Fatal(err)
	}
	check("offline")
	reload()
	check("ready")
	wrong := *proc.GetConfig()
	wrong.InboundConfigs = append([]xray.InboundConfig(nil), wrong.InboundConfigs...)
	for i := range wrong.InboundConfigs {
		live := &wrong.InboundConfigs[i]
		if live.Tag == in.Tag {
			live.Settings = []byte(strings.Replace(string(live.Settings), v.Nodes[0].credentials.UUID, "11111111-1111-1111-1111-111111111111", 1))
		}
	}
	proc.SetConfig(&wrong)
	check("offline")
	reload()
	if err := db.Model(&in).Update("enable", false).Error; err != nil {
		t.Fatal(err)
	}
	check("offline")
	reload()
	check("disabled")
}

func TestStudioCloneRetainsDNSAndClearsProbes(t *testing.T) {
	v := studioTestServer(t, 1)
	if _, err := (RelayRequest{Protocol: "direct"}).Create(1, nil); err != nil {
		t.Fatal(err)
	}
	for _, code := range relayCountries {
		if v.Policies[code] != (Policy{"quad9", true}) {
			t.Fatal("missing default", code)
		}
	}
	v = studioRequest(t, StudioRequest{Action: "policy", Country: "MY", Provider: "google", Strict: true})
	direct := v.Nodes[1].ID
	studioRequest(t, StudioRequest{Action: "line", ID: direct, Provider: "cloudflare"})
	v = studioRequest(t, StudioRequest{Action: "line", ID: direct, Name: "renamed"})
	if !v.Nodes[1].Override || v.Nodes[1].DNS != (Policy{"cloudflare", false}) {
		t.Fatal("direct override lost on rename")
	}
	n := v.Nodes[0]
	o := Observation{Fingerprint: n.fp, Resolver: "192.0.2.3", ResolverCountry: "TH", Failure: "DNS 提醒", Checked: time.Now().UTC().Format(time.RFC3339)}
	if err := storeObservation(1, n, o); err != nil {
		t.Fatal(err)
	}
	server := studioRequest(t, StudioRequest{Action: "link", ID: v.Server})
	rows := snapshotRows(t, server.Token)
	if rows[0].Country != "MY" || rows[0].Observed != "TH" || rows[0].Connection == nil || rows[1].Observed != "" {
		t.Fatal("resolver measurement overwrote or blocked the configured exit")
	}
	var wire []struct {
		Resolver string `json:"resolver_country"`
	}
	if json.Unmarshal(mustJSON(t, rows), &wire) != nil || wire[0].Resolver != "TH" {
		t.Fatal("missing wire measurement")
	}
	if err := InitStudio(v.Server); err != nil {
		t.Fatal(err)
	}
	after := studioRequest(t, StudioRequest{})
	p, err := getProfile(studioDB(), 1)
	if err != nil || after.Server == v.Server || after.ServerName != "" || after.Entry != "" || len(after.Grants) != 0 || p.LinkKey != "" || len(p.Nonces) > 0 {
		t.Fatal("clone retained identity or keys")
	}
	if after.Nodes[0].Country != "MY" || after.Nodes[0].DNS != (Policy{"google", true}) || after.Policies["TH"] != (Policy{"quad9", true}) || after.Nodes[1].DNS != (Policy{"cloudflare", false}) {
		t.Fatal("clone lost country or policy")
	}
	if after.Nodes[0].Checked != "" || after.Nodes[0].ResolverCountry != "" || storeObservation(1, n, o) == nil {
		t.Fatal("clone inherited stale measurements")
	}
	after = studioRequest(t, StudioRequest{Action: "line", ID: direct, ClearOverride: true})
	if after.Nodes[1].Override || after.Nodes[1].DNS != (Policy{"quad9", true}) {
		t.Fatal("explicit reset ignored")
	}
}

func TestStudioProbeGeneration(t *testing.T) {
	v := studioTestServer(t, 1)
	n := v.Nodes[0]
	mockReady(t, n)
	manualProbes.Store(n.ID, n.fp)
	t.Cleanup(func() { manualProbes.Delete(n.ID) })
	for _, enable := range []bool{false, true} {
		if _, err := new(InboundService).SetInboundEnable(n.InboundID, enable); err != nil {
			t.Fatal(err)
		}
	}
	assertExpired := func(old studioItem) studioItem {
		t.Helper()
		now := studioRequest(t, StudioRequest{}).Nodes[0]
		if old.fp == now.fp || now.Checking || now.Checked != "" || storeObservation(1, old, Observation{Fingerprint: old.fp}) == nil {
			t.Fatal("stale check survived settings round-trip")
		}
		return now
	}
	n = assertExpired(n)
	for _, cc := range []string{"TH", "MY"} {
		studioRequest(t, StudioRequest{Action: "line", ID: n.ID, Country: cc})
	}
	n = assertExpired(n)
	for _, provider := range []string{"google", "quad9"} {
		studioRequest(t, StudioRequest{Action: "policy", Country: "MY", Provider: provider, Strict: true})
	}
	n = assertExpired(n)
	mockReady(t, n)
	if studioRequest(t, StudioRequest{}).Nodes[0].Checked == "" {
		t.Fatal("fresh probe rejected")
	}
}
