package service

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/xray"
	"github.com/miekg/dns"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func studioRequest(t *testing.T, r StudioRequest) studioView {
	t.Helper()
	v, e := StudioAdmin(1, r)
	if e != nil {
		t.Fatal(r.Action, e)
	}
	return v
}
func sampleRelay(i int) RelayRequest {
	return RelayRequest{Country: "MY", Label: fmt.Sprintf("MY-%02d", i), Host: "example.org", Protocol: "socks", Port: 1080, Username: "test-only", Password: "fake-secret"}
}
func mockReady(t *testing.T, n studioItem) {
	t.Helper()
	if e := storeObservation(1, n, Observation{Fingerprint: n.fp, IP: "192.0.2.2", Country: "MY", Resolver: "192.0.2.3", ResolverCountry: "MY", Checked: time.Now().UTC().Format(time.RFC3339)}); e != nil {
		t.Fatal(e)
	}
}
func snapshotRows(t *testing.T, token string) []studioRow {
	t.Helper()
	s, e := StudioSnapshot(token, true)
	if e != nil {
		t.Fatal(e)
	}
	raw, _ := json.Marshal(s)
	for _, secret := range []string{"fake-secret", "test-only", "privateKey", token, "Digest"} {
		if strings.Contains(string(raw), secret) {
			t.Fatal("secret in snapshot")
		}
	}
	return s.(map[string]any)["nodes"].([]studioRow)
}
func TestStudioLifecycle(t *testing.T) {
	setupBulkDB(t)
	req := sampleRelay(1)
	c, e := req.Create(1, nil)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = (RelayRequest{Protocol: "direct"}).Create(1, nil); e != nil {
		t.Fatal(e)
	}
	v := studioRequest(t, StudioRequest{Action: "entry", Entry: "edge.example.org"})
	if len(v.Nodes) != 2 {
		t.Fatal("inventory", len(v.Nodes))
	}
	n := v.Nodes[0]
	client, stop, e := studioClient(*c, "quad9")
	if e != nil || client == nil {
		t.Fatal(e)
	}
	stop()
	v = legacyStudioGrant(t, "all", "router", "", v.Entry)
	token, id := v.Token, v.Grants[0].ID
	if !v.Grants[0].CanCopy || studioRequest(t, StudioRequest{Action: "link", ID: id}).Token != token {
		t.Fatal("link changed")
	}
	if _, e := StudioAdmin(2, StudioRequest{Action: "link", ID: id}); e == nil {
		t.Fatal("cross-owner read")
	}
	if strings.Contains(string(mustJSON(t, studioRequest(t, StudioRequest{}))), token) {
		t.Fatal("secret in list")
	}
	if a := snapshotRows(t, token); len(a) != 1 || a[0].Connection == nil || a[0].Checked != "" {
		t.Fatal("unchecked node missing")
	}
	mockReady(t, n)
	if a := snapshotRows(t, token); len(a) != 1 || a[0].Connection["uuid"] == nil || a[0].Connection["uuid"] == c.UUID {
		t.Fatal("ready missing", a[0].Health)
	}
	country := legacyStudioGrant(t, "country", "country", "MY", v.Entry)
	selected := studioRequest(t, StudioRequest{Action: "create", Name: "direct", Scope: "selected", Filter: v.Nodes[1].ID})
	if len(snapshotRows(t, country.Token)) != 1 || snapshotRows(t, selected.Token)[0].Kind != "server_direct" {
		t.Fatal("scope")
	}
	if _, e := StudioAdmin(2, StudioRequest{Action: "rotate", ID: id}); e == nil {
		t.Fatal("cross owner")
	}
	v = studioRequest(t, StudioRequest{Action: "rotate", ID: id})
	if _, e = StudioSnapshot(token, true); e != ErrStudioAuth {
		t.Fatal("old grant accepted")
	}
	token = v.Token
	for range 2 {
		studioRequest(t, StudioRequest{Action: "toggle", ID: id})
		if _, e = StudioSnapshot(token, true); e == nil {
			break
		} else if e != ErrStudioAuth {
			t.Fatal(e)
		}
	}
	v = studioRequest(t, StudioRequest{Action: "line", ID: n.ID, Name: "Renamed", Country: "MY"})
	if err := storeObservation(1, v.Nodes[0], Observation{Fingerprint: v.Nodes[0].fp, IP: "192.0.2.9", Country: "TH", Checked: "2020-01-01T00:00:00Z", Failure: "手动检测异常"}); err != nil {
		t.Fatal(err)
	}
	if a := snapshotRows(t, token); a[0].ID != n.ID || a[0].Name != "Renamed" || a[0].Health != "ready" || a[0].Connection == nil {
		t.Fatal("manual results must not block subscription")
	}
	if e = studioDB().Model(&model.Inbound{}).Where("id = ?", n.InboundID).Update("enable", false).Error; e != nil {
		t.Fatal(e)
	}
	if a := snapshotRows(t, token); a[0].Health != "disabled" || a[0].Connection != nil {
		t.Fatal("disabled")
	}
	studioRequest(t, StudioRequest{Action: "delete", ID: n.ID})
	if len(snapshotRows(t, token)) != 0 {
		t.Fatal("not empty")
	}
	if _, e = req.Create(1, nil); e != nil {
		t.Fatal(e)
	}
	if a := snapshotRows(t, token); len(a) != 1 || a[0].ID == n.ID {
		t.Fatal("identity reuse")
	}
	studioRequest(t, StudioRequest{Action: "revoke", ID: id})
	if _, e = StudioSnapshot(token, true); e != ErrStudioAuth {
		t.Fatal("revoked")
	}
}
func TestStudioFifty(t *testing.T) {
	setupBulkDB(t)
	for i := range 50 {
		if _, e := sampleRelay(i).Create(1, nil); e != nil {
			t.Fatal(i, e)
		}
	}
	v := studioRequest(t, StudioRequest{Action: "entry", Entry: "edge.example.org"})
	g := studioSelectAll(t)
	for i, n := range v.Nodes {
		if i != 3 {
			mockReady(t, n)
		}
	}
	var first, last runtime.MemStats
	runtime.ReadMemStats(&first)
	start := time.Now()
	a := snapshotRows(t, g.Token)
	if len(a) != 50 {
		t.Fatal(len(a))
	}
	for i, n := range a {
		if n.Connection == nil || (i == 3) != (n.Checked == "") {
			t.Fatal(i)
		}
	}
	runtime.ReadMemStats(&last)
	t.Log("50 nodes, one unchecked, snapshot", time.Since(start), "allocated bytes", last.TotalAlloc-first.TotalAlloc)
}

type studioTransport func(*http.Request) (*http.Response, error)

func (f studioTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestStudioDNS(t *testing.T) {
	for _, cc := range []string{"MY", "TH", ""} {
		c := &http.Client{Transport: studioTransport(func(r *http.Request) (*http.Response, error) {
			raw := []byte("ip=192.0.2.20\nloc=US\n")
			if r.Method == "POST" {
				if r.URL.Host != "dns.quad9.net" {
					t.Fatal("wrong DoH")
				}
				var q, a dns.Msg
				b, _ := io.ReadAll(r.Body)
				if q.Unpack(b) != nil || !strings.HasSuffix(q.Question[0].Name, ".test.dnscheck.tools.") {
					t.Fatal("question")
				}
				a.SetReply(&q)
				a.Answer = []dns.RR{&dns.TXT{Hdr: dns.RR_Header{Name: q.Question[0].Name, Rrtype: dns.TypeTXT, Class: dns.ClassINET}, Txt: []string{"FROM: 192.0.2.4#4321 - Example, " + cc}}}
				raw, _ = a.Pack()
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(raw)))}, nil
		})}
		o := probeEndpoints(context.Background(), c, studioItem{studioRow: studioRow{Country: "MY", DNS: Policy{"quad9", true}}}, &Observation{})
		if (o.Failure == "") != (cc == "MY") {
			t.Fatal(cc, o.Failure)
		}
	}
}
func TestStudioRecovery(t *testing.T) {
	setupBulkDB(t)
	if e := InitStudio(""); e != nil {
		t.Fatal(e)
	}
	if _, e := sampleRelay(1).Create(1, nil); e != nil {
		t.Fatal(e)
	}
	v := studioRequest(t, StudioRequest{Action: "entry", Entry: "edge.example.org"})
	g := studioSelectAll(t)
	if e := StudioBackup(); e != nil {
		t.Fatal(e)
	}
	files, err := filepath.Glob(filepath.Join(os.Getenv("XUI_DB_FOLDER"), "studio-backups", "*.db"))
	if err != nil || len(files) != 1 {
		t.Fatal("missing snapshot")
	}
	st, err := os.Stat(files[0])
	if err != nil || st.Mode().Perm() != 0600 {
		t.Fatal("unsafe snapshot")
	}
	studioRequest(t, StudioRequest{Action: "revoke", ID: g.Grants[0].ID})
	if err = database.CloseDB(); err != nil {
		t.Fatal(err)
	}
	if err = database.InitDB(files[0]); err != nil {
		t.Fatal(err)
	}
	if studioRequest(t, StudioRequest{}).Server != v.Server {
		t.Fatal("server id changed on restore")
	}
	if e := InitStudio(""); e != nil {
		t.Fatal(e)
	}
	if a := snapshotRows(t, g.Token); a[0].ID != v.Nodes[0].ID {
		t.Fatal("restart changed identity")
	}
	if e := InitStudio(v.Server); e != nil {
		t.Fatal(e)
	}
	next := studioRequest(t, StudioRequest{})
	if next.Server == v.Server || len(next.Grants) != 0 || next.Entry != "" {
		t.Fatal("clone inherited grant")
	}
	if e := InitStudio(v.Server); e != nil || studioRequest(t, StudioRequest{}).Server != next.Server {
		t.Fatal("clone reset twice")
	}
	if _, e := StudioSnapshot(g.Token, true); e != ErrStudioAuth {
		t.Fatal("old clone token")
	}
}
func TestStudioGuard(t *testing.T) {
	setupBulkDB(t)
	if _, e := sampleRelay(1).Create(1, nil); e != nil {
		t.Fatal(e)
	}
	cfg, e := new(XrayService).GetXrayConfig()
	if e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(string(cfg.RouterConfig), "studionet-deny") {
		t.Fatal("missing DNS guard")
	}
	cfg.RouterConfig = []byte(`{"rules":[{"type":"field","network":"tcp","outboundTag":"direct"}]}`)
	cfg.OutboundConfigs = []byte(`[{"tag":"direct","protocol":"freedom"},{"tag":"relay-MY-01","protocol":"socks"}]`)
	cfg.InboundConfigs = append(cfg.InboundConfigs, xray.InboundConfig{Tag: "unrelated"})
	if e = protectStudio(cfg); e != nil {
		t.Fatal(e)
	}
	ok := false
	for _, i := range cfg.InboundConfigs {
		if i.Tag == "in-relay-MY-01" {
			t.Fatal("would fall back to direct")
		}
		if i.Tag == "unrelated" {
			ok = true
		}
	}
	if !ok {
		t.Fatal("unrelated removed")
	}
}

// Both the REALITY target and the business destination are isolated TLS fixtures.
func TestStudioVisionPath(t *testing.T) {
	setupBulkDB(t)
	tlsTarget := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "loopback") }))
	tlsTarget.EnableHTTP2 = true
	tlsTarget.StartTLS()
	defer tlsTarget.Close()
	marker := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor != 2 {
			w.WriteHeader(http.StatusHTTPVersionNotSupported)
			return
		}
		io.WriteString(w, "ip=192.0.2.1\nloc=MY\n")
	}))
	marker.EnableHTTP2 = true
	marker.StartTLS()
	defer marker.Close()
	markerAddr := marker.Listener.Addr().String()
	mockPort := freeLoopbackPort(t)
	tmpl := map[string]any{
		"inbounds":  []any{map[string]any{"tag": "mock", "listen": "127.0.0.1", "port": mockPort, "protocol": "mixed", "settings": map[string]any{"auth": "password", "accounts": []any{map[string]string{"user": "demo", "pass": "synthetic"}}}}},
		"outbounds": []any{map[string]string{"tag": "blocked", "protocol": "blackhole"}, map[string]any{"tag": "fixture", "protocol": "freedom", "settings": map[string]string{"redirect": markerAddr}}},
		"routing":   map[string]any{"rules": []any{map[string]any{"type": "field", "inboundTag": []string{"mock"}, "outboundTag": "fixture"}}}}
	if e := new(SettingService).saveSetting("xrayTemplateConfig", string(mustJSON(t, tmpl))); e != nil {
		t.Fatal(e)
	}
	r := RelayRequest{Country: "MY", Label: "isolation", Protocol: "socks", Host: "127.0.0.1", Port: mockPort, Username: "demo", Password: "synthetic"}
	res, e := r.Create(1, nil)
	if e != nil {
		t.Fatal(e)
	}
	cfg, e := new(XrayService).GetXrayConfig()
	if e != nil {
		t.Fatal(e)
	}
	for i := range cfg.InboundConfigs {
		in := &cfg.InboundConfigs[i]
		if in.Tag == "in-relay-isolation" {
			in.Listen = []byte(`"127.0.0.1"`)
			in.StreamSettings = []byte(strings.ReplaceAll(string(in.StreamSettings), res.SNI+":443", tlsTarget.Listener.Addr().String()))
		}
	}
	if err := prepareStudioGates(cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(closeStudioGates)
	for i := range cfg.InboundConfigs {
		in := &cfg.InboundConfigs[i]
		if in.StudioID != "" {
			in.Listen = mustJSON(t, in.StudioSocket)
		}
	}
	startIsolationInstance(t, cfg)
	c, stop, e := studioClient(*res, "quad9")
	if e != nil {
		t.Fatal(e)
	}
	defer stop()
	c.Transport.(*http.Transport).TLSClientConfig = marker.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	raw, e := probeRead(t.Context(), c, "https://127.0.0.1:443/cdn-cgi/trace", nil)
	if e != nil || !strings.Contains(string(raw), "loc=MY") {
		t.Fatal("VISION fixture", e)
	}
	n := studioRequest(t, StudioRequest{}).Nodes[0]
	if err := storeObservation(1, n, Observation{Fingerprint: n.fp, Resolver: "192.0.2.4", ResolverCountry: "CN", Checked: time.Now().UTC().Format(time.RFC3339)}); err != nil {
		t.Fatal(err)
	}
	if _, err := probeRead(t.Context(), c, "https://127.0.0.1:443/cdn-cgi/trace", nil); err == nil {
		t.Fatal("public route still active")
	}
	port, closeBridge, err := studioProbeBridge(t.Context(), n.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer closeBridge()
	local := *res
	local.Port = port
	check, closeCheck, err := studioClient(local, "quad9")
	if err != nil {
		t.Fatal(err)
	}
	defer closeCheck()
	check.Transport.(*http.Transport).TLSClientConfig = marker.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	if _, err := probeRead(t.Context(), check, "https://127.0.0.1:443/cdn-cgi/trace", nil); err != nil {
		t.Fatal("independent probe", err)
	}
	if !gates[n.ID].blocked {
		t.Fatal("probe opened public gate")
	}
}

func TestStudioLegacyLink(t *testing.T) {
	setupBulkDB(t)
	studioRequest(t, StudioRequest{Action: "entry", Entry: "edge.example.org"})
	token := strings.Repeat("A", 52)
	g := model.StudioGrant{ID: "old", Owner: 1, Name: "legacy", Digest: digest(token), Enabled: true, Scope: "all"}
	if err := studioDB().Create(&g).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := StudioAdmin(1, StudioRequest{Action: "link", ID: g.ID}); err == nil {
		t.Fatal("legacy token reconstructed")
	}
	snapshotRows(t, token)
	v := studioRequest(t, StudioRequest{Action: "rotate", ID: g.ID})
	if v.Token == token || v.Token != studioRequest(t, StudioRequest{Action: "link", ID: g.ID}).Token {
		t.Fatal("rotation")
	}
	if _, err := StudioSnapshot(token, true); err != ErrStudioAuth {
		t.Fatal("old token still valid")
	}
}

func TestStudioAllNodes(t *testing.T) {
	setupBulkDB(t)
	studioRequest(t, StudioRequest{Action: "entry", Entry: "edge.example.org"})
	g := legacyStudioGrant(t, "all_nodes", "new", "", "edge.example.org")
	old := legacyStudioGrant(t, "all", "old", "", "edge.example.org")
	for _, r := range []RelayRequest{sampleRelay(1), {Protocol: "direct"}, sampleRelay(2)} {
		if _, err := r.Create(1, nil); err != nil {
			t.Fatal(err)
		}
	}
	a := snapshotRows(t, g.Token)
	if len(a) != 3 || a[1].Kind != "server_direct" || a[1].Connection == nil || len(snapshotRows(t, old.Token)) != 2 {
		t.Fatal("scope or health gate")
	}
}
func TestStudioLegacyServerDisplayName(t *testing.T) {
	setupBulkDB(t)
	for i, req := range []RelayRequest{sampleRelay(1), {Protocol: "direct"}} {
		if _, e := req.Create(i+1, nil); e != nil {
			t.Fatal(e)
		}
	}
	const original = "香港中转01"
	v := legacyStudioGrant(t, "server", original, "", "edge.example.org")
	// An upgraded database may still have an independent server name.
	if err := studioDB().Exec("UPDATE studio_profiles SET data = json_set(data, '$.ServerName', '旧服务器') WHERE owner = 1").Error; err != nil {
		t.Fatal(err)
	}
	nodes, _ := namedStudioFeed(t, v.Token, v.Server, original)
	if len(nodes) != 2 || nodes[0].Name != "MY-01" || nodes[1].Name != "服务器直连" {
		t.Fatal("incorrect labels")
	}
	r := StudioRequest{Action: "saveServer", Name: "旧版服务器名称", Entry: "new.example.org"}
	rejectGrantRequest(t, 2, r)
	u := studioRequest(t, r)
	updated, rev := namedStudioFeed(t, v.Token, v.Server, original)
	if u.Token != "" || u.Entry != r.Entry || len(u.Grants) != 1 || u.Grants[0].Name != original ||
		len(updated) != len(nodes) || updated[0].Connection["server"] != r.Entry {
		t.Fatal("legacy saveServer should only update the entry")
	}
	const renamed = "香港中转01-李明"
	studioRequest(t, StudioRequest{Action: "rename", ID: v.Server, Name: renamed})
	after, next := namedStudioFeed(t, v.Token, v.Server, renamed)
	if next == rev || len(after) != len(nodes) || after[0].ID != nodes[0].ID || after[1].ID != nodes[1].ID ||
		studioRequest(t, StudioRequest{Action: "link", ID: v.Server}).Token != v.Token {
		t.Fatal("renaming a legacy subscription changed its identity, bindings or link")
	}
	rotated := studioRequest(t, StudioRequest{Action: "rotate", ID: v.Server})
	if _, err := StudioSnapshot(v.Token, true); err != ErrStudioAuth {
		t.Fatal("old link still works")
	}
	rows, _ := namedStudioFeed(t, rotated.Token, v.Server, renamed)
	if rotated.Token == v.Token || len(rows) != len(nodes) || rows[0].ID != nodes[0].ID {
		t.Fatal("reset changed identity")
	}
}

func TestStudioAutomaticCountryDNS(t *testing.T) {
	p := profile{Policies: map[string]Policy{"TH": {"google", true}}}
	line := &StudioLine{Country: "TH", Override: &Policy{"cloudflare", false}}
	if p.policy(line).Provider != "google" {
		t.Fatal("stale line setting replaced country DNS")
	}
	line.Country = "ID"
	if p.policy(line).Provider != "quad9" {
		t.Fatal("previous DNS carried over")
	}
}

func TestStudioExitCountries(t *testing.T) {
	setupBulkDB(t)
	r := sampleRelay(0)
	for _, cc := range []string{"", "XX", "CA", "my"} {
		r.Country = cc
		if r.valid() {
			t.Fatalf("accepted %q", cc)
		}
	}
	want := map[string]string{"MY": "quad9", "TH": "google", "ID": "cloudflare"}
	for i, cc := range []string{"MY", "TH", "ID"} {
		r := sampleRelay(i)
		r.Country = cc
		r.Label = cc
		if _, err := r.Create(1, nil); err != nil {
			t.Fatal(err)
		}
		studioRequest(t, StudioRequest{Action: "policy", Country: cc, Provider: want[cc], Strict: true})
	}
	g := studioSelectAll(t)
	rows := snapshotRows(t, g.Token)
	if len(rows) != 3 {
		t.Fatal(len(rows))
	}
	for _, n := range rows {
		if n.Name != n.Country || n.DNS.Provider != want[n.Country] {
			t.Fatal(n.Name, n.Country, n.DNS)
		}
		if n.Country == "MY" {
			studioRequest(t, StudioRequest{Action: "line", ID: n.ID, Country: "TH"})
		}
	}
	for _, n := range snapshotRows(t, g.Token) {
		if n.Name == "MY" && (n.Country != "TH" || n.DNS.Provider != "google") {
			t.Fatal("country change ignored")
		}
	}
}

func TestStudioSubscriptionNameAndCountrySync(t *testing.T) {
	setupBulkDB(t)
	r := sampleRelay(1)
	if _, err := r.Create(1, nil); err != nil {
		t.Fatal(err)
	}
	g := studioSelectAll(t)
	type node struct {
		ID         string          `json:"node_id"`
		Name       string          `json:"name"`
		Country    string          `json:"country"`
		Connection json.RawMessage `json:"connection"`
	}
	type feed struct {
		Server   string `json:"server_id"`
		Revision string `json:"revision"`
		Nodes    []node `json:"nodes"`
	}
	pull := func() feed {
		t.Helper()
		snap, err := StudioSnapshot(g.Token, true)
		if err != nil {
			t.Fatal(err)
		}
		var f feed
		if json.Unmarshal(mustJSON(t, snap), &f) != nil || len(f.Nodes) != 1 || f.Server == "" || f.Revision == "" || f.Nodes[0].ID == "" || len(f.Nodes[0].Connection) == 0 {
			t.Fatal("invalid subscription")
		}
		return f
	}
	first := pull()
	original := first.Nodes[0]
	if original.Name != r.Label || original.Country != "MY" {
		t.Fatal("initial metadata missing")
	}
	prev := first
	for _, change := range []struct{ name, country string }{{"住宅-01", "MY"}, {"住宅-01", "TH"}, {"新线路-02", "ID"}} {
		studioRequest(t, StudioRequest{Action: "line", ID: original.ID, Name: change.name, Country: change.country})
		next := pull()
		n := next.Nodes[0]
		if next.Revision == prev.Revision || n.Name != change.name || n.Country != change.country {
			t.Fatal("metadata update missing")
		}
		if next.Server != first.Server || n.ID != original.ID || string(n.Connection) != string(original.Connection) {
			t.Fatal("identity or credentials changed")
		}
		prev = next
	}
	if pull().Revision != prev.Revision {
		t.Fatal("revision changed without edits")
	}
}

func TestStudioProbeRetries(t *testing.T) {
	for failures := 0; failures <= 3; failures++ {
		t.Run(fmt.Sprint(failures), func(t *testing.T) {
			calls := 0
			got := retryStudioProbe(t.Context(), studioItem{}, func(ctx context.Context, _ studioItem) Observation {
				calls++
				if _, ok := ctx.Deadline(); !ok || ctx.Err() != nil {
					t.Fatal("missing per-attempt timeout")
				}
				if calls <= failures {
					return Observation{Failure: fmt.Sprint(calls)}
				}
				return Observation{IP: "192.0.2.1"}
			})
			if calls != min(failures+1, 3) || (failures == 3 && got.Failure != "3") || (failures < 3 && (got.Failure != "" || got.IP == "")) {
				t.Fatalf("calls=%d result=%+v", calls, got)
			}
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	retryStudioProbe(ctx, studioItem{}, func(context.Context, studioItem) Observation {
		calls++
		cancel()
		return Observation{Failure: "cancelled"}
	})
	if calls != 1 {
		t.Fatal("retried after cancellation")
	}
}

// The v1 subscription still serves routers that resolve names themselves.
// The panel must not treat router DNS policy as a measurement of the SOCKS server.
func TestStudioSOCKS5HProbe(t *testing.T) {
	setupBulkDB(t)
	t.Cleanup(closeStudioGates)
	r := sampleRelay(1)
	r.Protocol, r.Provider, r.Host, r.Port = relaySOCKS5H, "iproyal", "geo.iproyal.com", 12321
	r.Password = "sample_country-my_session-Test1234_lifetime-30m"
	if _, err := r.Create(1, nil); err != nil {
		t.Fatal(err)
	}
	v := studioSelectAll(t)
	n := v.Nodes[0]
	if !n.remoteDNS || n.RoyalSession != "Test1234" || n.probePolicy().Provider != "" {
		t.Fatal("missing remote DNS or session")
	}
	checkRelayProxy(t, n, r)
	diag := RelayDiagnosis{Node: n.ID, Current: n.RoyalSession, Kind: "dns"}
	if _, err := diag.target(1); err != errDiagnosisUnavailable {
		t.Fatal("DNS-only action must not run on SOCKS5H", err)
	}
	calls := 0
	c := &http.Client{Transport: studioTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.Method != "GET" || req.URL.String() != "https://www.cloudflare.com/cdn-cgi/trace" {
			t.Fatal("unexpected extra DNS service or destination")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("ip=192.0.2.20\n"))}, nil
	})}
	now := time.Now().UTC().Format(time.RFC3339)
	o := probeEndpoints(t.Context(), c, n, &Observation{Fingerprint: n.fp, Checked: now, Failure: "incomplete"})
	if calls != 1 || o.Failure != "" || o.IP != "192.0.2.20" || o.Resolver != "" || o.Evidence != "" || o.ResolverCountry != "" {
		t.Fatal("unexpected remote DNS observation")
	}
	if err := storeObservation(1, n, o); err != nil {
		t.Fatal(err)
	}
	updated := studioRequest(t, StudioRequest{Action: "policy", Country: "MY", Provider: "google", Strict: true}).Nodes[0]
	if updated.fp != n.fp || updated.Checked != now || updated.IP != o.IP {
		t.Fatal("unrelated DoH policy requeued the exit probe")
	}
	row := snapshotRows(t, v.Token)[0]
	if row.Connection == nil || row.DNS.Provider != "google" || row.Observed != "" {
		t.Fatal("v1 router compatibility or DNS evidence changed")
	}
	// No running panel daemon in this fixture. The disabled-session admin
	// path allows latency checks without starting an inbound.
	if _, err := new(InboundService).SetPanelInboundEnable(n.InboundID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := diag.target(1); err != errDiagnosisUnavailable {
		t.Fatal("disabled remote DNS action allowed")
	}
	diag.Kind = "latency"
	disabled, err := diag.target(1)
	if err != nil || !disabled.disabledRoyal() {
		t.Fatal("missing disabled diagnostics", err)
	}
	if _, err := diag.measure(t.Context(), 1, disabled, c); err != nil || calls != 2 {
		t.Fatal("latency probe", err)
	}
	a := RoyalAction{Node: n.ID, Current: n.RoyalSession, Next: "Test5678"}
	if err := a.Run(1, func(req RelayRequest) (string, error) {
		if req.Protocol != relaySOCKS5H {
			t.Fatal("session rotation downgraded protocol")
		}
		return "192.0.2.21", nil
	}, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	list, err := ReadRelays(1, 0)
	if err != nil || list.([]RelaySummary)[0].Protocol != relaySOCKS5H || list.([]RelaySummary)[0].Session != a.Next {
		t.Fatal("protocol lost after rotation", err)
	}
}

func TestStudioSOCKS5HGuard(t *testing.T) {
	setupBulkDB(t)
	t.Cleanup(closeStudioGates)
	r := sampleRelay(1)
	r.Host, r.Port, r.Provider = "as.ipdunar.com", 7777, "ipdunar"
	if _, err := r.Create(1, nil); err != nil {
		t.Fatal(err)
	}
	v := studioSelectAll(t)
	n := v.Nodes[0]
	now := time.Now().UTC().Format(time.RFC3339)
	cn := Observation{Fingerprint: n.fp, IP: "192.0.2.4", Resolver: "192.0.2.6", ResolverCountry: "CN", Checked: now}
	if err := storeObservation(1, n, cn); err != nil {
		t.Fatal(err)
	}
	change := func(protocol string) studioItem {
		t.Helper()
		info := checkRelayProxy(t, n, r)
		r.Protocol = protocol
		req := RelayProxyChange{Node: n.ID, Revision: info.Revision, RelayRequest: r}
		if err := req.Apply(1, nil); err != nil {
			t.Fatal(err)
		}
		state, _, err := studioRead(studioDB(), 1, true, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return state.Nodes[0]
	}
	h := change(relaySOCKS5H)
	if !h.remoteDNS || h.Health != "paused" || h.Checked != "" || h.Resolver != "" || h.fp == n.fp {
		t.Fatal("stale measurement or lost pause")
	}
	cn.ResolverCountry = "MY"
	if storeObservation(1, n, cn) == nil {
		t.Fatal("accepted late observation for previous mode")
	}
	mockReady(t, h)
	if row := snapshotRows(t, v.Token)[0]; row.Health != "paused" || row.Connection != nil || row.Observed != "" {
		t.Fatal("remote probe lifted pause or published bogus DNS")
	}
	regular := change("socks")
	if regular.remoteDNS || regular.Health != "paused" {
		t.Fatal("protocol edit bypassed block")
	}
	mockReady(t, regular)
	if row := snapshotRows(t, v.Token)[0]; row.Connection == nil || row.Health != "ready" {
		t.Fatal("valid regular DNS recheck did not restore access")
	}
}

func TestStudioSOCKS5HRouting(t *testing.T) {
	r := sampleRelay(1)
	r.Protocol = relaySOCKS5H
	const tpl = `{"outbounds":[{"tag":"blocked","protocol":"blackhole"}],"routing":{"domainStrategy":"AsIs","rules":[]}}`
	next, err := r.template(tpl, "relay-example")
	if err != nil {
		t.Fatal(err)
	}
	var cfg xray.Config
	if err = json.Unmarshal([]byte(next), &cfg); err != nil {
		t.Fatal(err)
	}
	routes, err := parseStudioRoutes(&cfg)
	if err != nil || routes.protocols["relay-example"] != "socks" || routes.relayRequest("relay-example").Protocol != relaySOCKS5H {
		t.Fatal("invalid Xray SOCKS mapping")
	}
	for _, override := range []string{`"domainStrategy":"IPOnDemand"`, `"domainStrategy":"IPIfNonMatch"`, `"domainStrategy":"AsIs","DomainStrategy":"IPOnDemand"`} {
		unsafe := strings.Replace(tpl, `"domainStrategy":"AsIs"`, override, 1)
		if _, err := r.template(unsafe, "relay-example"); err != errRelayRemoteDNS {
			t.Fatal("pre-resolving route accepted", err)
		}
		ordinary := sampleRelay(1)
		if _, err := ordinary.template(unsafe, "relay-example"); err != nil {
			t.Fatal("legacy SOCKS behavior changed", err)
		}
	}
}
