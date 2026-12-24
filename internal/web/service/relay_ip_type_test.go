package service

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

func TestRelayIPType(t *testing.T) {
	for _, tc := range []struct {
		host, username string
		port           int
		want           string
	}{
		{"isp-eu.quanticdata.io", "user-group-192.0.2.1", 1337, "static"},
		{"ISP-US.QUANTICDATA.IO", "user-198.51.100.4", 8080, "static"},
		{"static.quanticdata.io", "user", 1337, "static"},
		{"GEO.IPROYAL.COM", "user", 12321, "dynamic"},
		{"geo.iproyal.com", "user-192.0.2.1", 12321, "dynamic"},
		{"geo.iproyal.com", "user-192.0.2.1", 8080, "static"},
		{"geo.iproyal.com.example.org", "user-192.0.2.1", 12321, "static"},
		{"static.quanticdata.io.example.org", "user", 1337, "dynamic"},
		{"other.example.org", "user-192.0.2.1", 1337, "static"},
		{"other.example.org", "192.0.2.1", 1337, "static"},
		{"other.example.org", "-192.0.2.1", 1337, "static"},
		{"isp-eu.quanticdata.io", "user", 1337, "dynamic"},
		{"isp-eu.quanticdata.io", "user-192.0.2.256", 1337, "dynamic"},
		{"isp-eu.quanticdata.io", "user-192.0.2.1-pool", 1337, "dynamic"},
		{"isp-eu.quanticdata.io", "user-2001:db8::1", 1337, "unknown"},
		{"192.0.2.1", "user", 1337, "static"},
		{"2001:db8::1", "user", 1337, "static"},
		{"invalid host", "user", 1337, "unknown"},
		{"example.org", "", 1337, "unknown"},
		{"example.org", "user", 0, "unknown"},
	} {
		r := sampleRelay(1)
		r.Host, r.Username, r.Port = tc.host, tc.username, tc.port
		got, override, detected := r.ipTypes()
		wantDetected := tc.want
		if wantDetected == "unknown" {
			wantDetected = ""
		}
		if got != tc.want || override != "" || detected != wantDetected {
			t.Errorf("%s: got %q, want %q", tc.host, got, tc.want)
		}
	}
}

func TestRelayIPTypeRoyalValidation(t *testing.T) {
	r := sampleRelay(1)
	r.Provider, r.Host, r.Port = "iproyal", "geo.iproyal.com", 12321
	for _, password := range []string{"fake", "fake_country-my", "fake_session-Test1234_lifetime-15m"} {
		r.Password = password
		if got, _, _ := r.ipTypes(); !r.valid() || got != "dynamic" {
			t.Fatal("valid IPRoyal configuration rejected")
		}
	}
	for _, password := range []string{"fake_session-", "fake_session-short", "fake_session-Test1234_session-Test1234"} {
		r.Password = password
		if r.valid() || r.RoyalSession() != "" {
			t.Fatal("accepted malformed IPRoyal session")
		}
	}
	r.Password, r.Port = "fake", 443
	if r.valid() {
		t.Fatal("explicit IPRoyal accepted a different port")
	}
}

func TestRelayIPTypeStored(t *testing.T) {
	setupBulkDB(t)
	fixed := sampleRelay(1)
	fixed.Host, fixed.Username = "isp-eu.quanticdata.io", "test-only-192.0.2.12"
	rotating := sampleRelay(2)
	rotating.Provider, rotating.Host, rotating.Port, rotating.Protocol = "iproyal", "geo.iproyal.com", 12321, "http"
	generic := rotating
	generic.Provider, generic.Label, generic.Password, generic.IPType = "generic", "generic", "fake-secret_session-Test1234", "dynamic"
	manual := sampleRelay(4)
	manual.IPType = "static"
	rotating.IPType = "auto"
	for _, tc := range []struct {
		req                      RelayRequest
		want, override, detected string
	}{
		{fixed, "static", "", "static"},
		{rotating, "dynamic", "", "dynamic"},
		{generic, "dynamic", "dynamic", "dynamic"},
		{manual, "static", "static", "dynamic"},
		{RelayRequest{Protocol: "direct"}, "", "", ""},
	} {
		created, err := tc.req.Create(1, nil)
		if err != nil || created.IPType != tc.want {
			t.Fatalf("create %q: %v", tc.want, err)
		}
		if tc.want == "static" {
			if err := studioDB().Model(&model.Inbound{}).Where("port = ?", created.Port).Update("enable", false).Error; err != nil {
				t.Fatal(err)
			}
		}
		value, err := ReadRelays(1, 0)
		if err != nil {
			t.Fatal(err)
		}
		row := value.([]RelaySummary)[0]
		if row.Port != created.Port || row.IPType != tc.want || row.IPTypeDetected != tc.detected ||
			row.IPTypeOverride != tc.override || row.Session != "" || (tc.want == "static" && row.Enabled) {
			t.Fatalf("incorrect stored %q relay or session controls", tc.want)
		}
		raw := string(mustJSON(t, row))
		if strings.Contains(raw, `"ip_type_override"`) != (tc.override != "") || strings.Contains(raw, `"ip_type_detected"`) != (tc.detected != "") {
			t.Fatal("incorrect recommendation or manual override metadata")
		}
		detail, err := ReadRelays(1, row.ID)
		if err != nil || detail != *created {
			t.Fatal("relay detail disagrees with creation result")
		}
		for _, v := range []any{row, created} {
			raw := string(mustJSON(t, v))
			if strings.Contains(raw, "fake-secret") || strings.Contains(raw, "test-only") || strings.Contains(raw, "Test1234") {
				t.Fatal("upstream credentials disclosed")
			}
			if strings.Contains(raw, `"ip_type"`) != (tc.want != "") {
				t.Fatal("unexpected ip_type field presence")
			}
		}
	}
	view := studioSelectAll(t)
	feed := snapshotRows(t, view.Token)
	if len(feed) == 0 || strings.Contains(string(mustJSON(t, feed)), `"ip_type`) {
		t.Fatal("IP type must stay in the admin panel")
	}
}

func TestRelayIPTypeLegacy(t *testing.T) {
	setupBulkDB(t)
	// A pre-binding relay has only an inbound and its Xray template.
	in := model.Inbound{UserId: 1, Tag: "in-relay-old", Remark: "old", Protocol: model.Mixed, Port: 18080, Enable: true}
	if err := studioDB().Create(&in).Error; err != nil {
		t.Fatal(err)
	}
	r := sampleRelay(1)
	r.Host, r.Username = "isp-eu.quanticdata.io", "test-only-192.0.2.3"
	check := func(want string) {
		t.Helper()
		raw, err := r.template(`{"outbounds":[{"tag":"direct","protocol":"freedom"}]}`, "relay-old")
		if err != nil {
			t.Fatal(err)
		}
		if err := new(SettingService).saveSetting("xrayTemplateConfig", raw); err != nil {
			t.Fatal(err)
		}
		rows, err := ReadRelays(1, 0)
		if err != nil || len(rows.([]RelaySummary)) != 1 {
			t.Fatal("expected one legacy relay")
		}
		if row := rows.([]RelaySummary)[0]; row.ID != in.Id || row.IPType != want || row.NodeID != "" || row.Session != "" {
			t.Fatalf("expected original unbound relay with IP type %q", want)
		}
	}
	check("static")
	r.Host, r.Port, r.Password = "geo.iproyal.com", 12321, "fake-secret_session-Test1234"
	check("dynamic")
	r.Host = "example.org"
	check("static")
	r.Username = "test-only"
	check("dynamic")
}

func TestRelayIPTypeRejectInvalid(t *testing.T) {
	setupBulkDB(t)
	r := sampleRelay(1)
	r.IPType = "unknown"
	if _, err := r.Create(1, nil); err == nil {
		t.Fatal("created a relay with an unsupported type")
	}
	direct := RelayRequest{Protocol: "direct", IPType: "dynamic"}
	if _, err := direct.Create(1, nil); err == nil {
		t.Fatal("accepted a manual IP type for a direct connection")
	}
	direct.IPType = "auto"
	if _, err := direct.Create(1, nil); err != nil {
		t.Fatal(err)
	}
	n := studioRequest(t, StudioRequest{}).Nodes[0]
	if _, err := StudioAdmin(1, StudioRequest{Action: "line", ID: n.ID, IPType: "static"}); err == nil {
		t.Fatal("changed type of a direct connection")
	}
}

func TestRelayIPTypeStaticCreate(t *testing.T) {
	setupBulkDB(t)
	r := royalQualityRelay()
	r.Username = "preview-test"
	report := royalTestReport("192.0.2.9", r.Country)
	r.RememberRoyalQuality(1, report.IP, report.CheckedAt, report)
	t.Cleanup(func() {
		royalPreviews.Lock()
		defer royalPreviews.Unlock()
		delete(royalPreviews.byKey, r.previewKey(1))
	})
	r.IPType = "static"
	if result, err := r.Create(1, nil); err != nil || result.IPType != "static" {
		t.Fatal("manual static create failed", err)
	}
	v := studioSelectAll(t)
	n := v.Nodes[0]
	feed := snapshotRows(t, v.Token)
	if n.RoyalSession != "" || n.Quality != nil || n.IP != "" || len(feed) != 1 || feed[0].Connection == nil {
		t.Fatal("static node inherited a preview or lost its subscription")
	}
	restored := studioRequest(t, StudioRequest{Action: "line", ID: n.ID, Country: r.Country, IPType: "auto"}).Nodes[0]
	if restored.RoyalSession != r.RoyalSession() || restored.Quality != nil || restored.IP != "" || !reflect.DeepEqual(snapshotRows(t, v.Token), feed) {
		t.Fatal("automatic type restored an old preview or changed subscription credentials")
	}
}

func TestRelayIPTypeEdit(t *testing.T) {
	setupBulkDB(t)
	r, n, q := createRoyalQualityNode(t)
	cn := Observation{IP: q.IP, Fingerprint: n.fp, Resolver: "192.0.2.3", ResolverCountry: "CN", Checked: time.Now().UTC().Format(time.RFC3339)}
	if err := storeObservation(1, n, cn); err != nil {
		t.Fatal(err)
	}
	before := studioSelectAll(t)
	original := before.Nodes[0]
	feed := snapshotRows(t, before.Token)
	if original.PausedAt == "" || original.Quality == nil || original.RoyalExpiresAt == 0 || len(feed) != 1 || feed[0].Connection != nil {
		t.Fatal("expected a paused IPRoyal node with a known exit and quality report")
	}
	list := func() RelaySummary {
		t.Helper()
		raw, err := ReadRelays(1, 0)
		if err != nil || len(raw.([]RelaySummary)) != 1 {
			t.Fatal("expected one managed relay")
		}
		return raw.([]RelaySummary)[0]
	}
	edit := StudioRequest{Action: "line", ID: n.ID, Country: r.Country, IPType: "unknown"}
	if _, err := StudioAdmin(1, edit); err == nil {
		t.Fatal("invalid type accepted")
	}
	edit.IPType = "static"
	if _, err := StudioAdmin(2, edit); err == nil {
		t.Fatal("another owner changed the type")
	}
	static := studioRequest(t, edit).Nodes[0]
	row := list()
	if row.IPType != "static" || row.IPTypeDetected != "dynamic" || row.IPTypeOverride != "static" || row.Session != "" ||
		static.RoyalSession != "" || static.RoyalExpiresAt != 0 || static.RoyalMinutes != 0 || static.Quality != nil {
		t.Fatal("manual static override did not suppress session controls or quality")
	}
	if static.fp != original.fp || static.credentials != original.credentials || static.PausedAt != original.PausedAt ||
		!reflect.DeepEqual(snapshotRows(t, before.Token), feed) {
		t.Fatal("editing IP type changed the route, credentials, DNS pause or subscription")
	}
	if detail, err := ReadRelays(1, n.InboundID); err != nil || detail.(RelayResult).IPType != "static" {
		t.Fatal("manual choice missing in relay detail")
	}
	action := RoyalAction{Node: n.ID, Current: r.RoyalSession(), Next: "NewS1234"}
	if err := action.Run(1, func(RelayRequest) (string, error) {
		t.Fatal("static node was probed for a new session")
		return "", nil
	}, func() error { return nil }); err == nil {
		t.Fatal("stale session action was accepted")
	}
	edit.IPType = ""
	studioRequest(t, edit)
	if list() != row {
		t.Fatal("a legacy edit removed the manual override")
	}
	if err := storeObservation(1, static, cn); err != nil {
		t.Fatal(err)
	}
	if err := studioDB().Model(&model.Inbound{}).Where("id = ?", n.InboundID).Update("enable", false).Error; err != nil {
		t.Fatal(err)
	}
	edit.IPType = "dynamic"
	dynamic := studioRequest(t, edit).Nodes[0]
	if !dynamic.disabledRoyal() || dynamic.RoyalExpiresAt != original.RoyalExpiresAt || dynamic.Quality != nil ||
		dynamic.PausedAt != original.PausedAt || dynamic.RoyalSession != r.RoyalSession() || list().IPTypeOverride != "dynamic" {
		t.Fatal("restoring dynamic type lost the original session or revived stale data")
	}
	edit.IPType = "auto"
	studioRequest(t, edit)
	if reset := list(); reset.IPTypeOverride != "" || reset.IPType != "dynamic" || reset.Session != r.RoyalSession() || reset.Enabled {
		t.Fatal("reset failed or changed the disabled state")
	}
}

func TestRelayIPDunarImport(t *testing.T) {
	setupBulkDB(t)
	r := sampleRelay(1)
	r.Provider, r.Host, r.Port = "ipdunar", "as.ipdunar.com", 7777
	r.Username = "ipdunar_demo-type-mob-region-my-session-Abcd3333-sesstime-30"
	for _, host := range []string{"as.ipdunar.com", "GATE.IPDUNAR.COM", "as.ipdunar.com.example", "notipdunar.com", "geo.iproyal.com"} {
		check := r
		check.Host = host
		if check.valid() != (host == "as.ipdunar.com" || host == "GATE.IPDUNAR.COM") {
			t.Errorf("unexpected provider validation for %q", host)
		}
	}
	bad := r
	bad.Port = 12321
	if bad.valid() {
		t.Fatal("accepted unexpected gateway port")
	}
	created, err := r.Create(1, nil)
	if err != nil || created.IPType != "dynamic" {
		t.Fatalf("ipdunar create failed: %v", err)
	}
	rows, err := ReadRelays(1, 0)
	if err != nil {
		t.Fatal(err)
	}
	row := rows.([]RelaySummary)[0]
	if row.Session != "" || row.IPType != "dynamic" || row.Country != "MY" || strings.Contains(string(mustJSON(t, row)), "Abcd3333") {
		t.Fatal("leaked session or incorrect classification")
	}
	got, err := ReadRelayProxy(1, row.NodeID)
	if err != nil || got.Provider != r.Provider || got.Username != r.Username || got.Password != r.Password || got.Protocol != "socks" || got.Host != r.Host || got.Port != r.Port {
		t.Fatal("saved ipdunar proxy did not round-trip through the node editor")
	}
}
