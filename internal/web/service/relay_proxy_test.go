package service

import (
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

// The owner editor must return the exact credentials in this node's saved outbound.
func checkRelayProxy(t *testing.T, n studioItem, want RelayRequest) RelayProxyInfo {
	t.Helper()
	info, err := ReadRelayProxy(1, n.ID)
	if err != nil || info.Revision == "" {
		t.Fatal("cannot read proxy for editing", err)
	}
	var fields map[string]any
	expected := map[string]any{
		"protocol": want.Protocol, "host": want.Host, "port": float64(want.Port),
		"username": want.Username, "password": want.Password, "provider": want.Provider, "revision": info.Revision,
	}
	if json.Unmarshal(mustJSON(t, info), &fields) != nil || !reflect.DeepEqual(fields, expected) ||
		strings.Contains(info.Revision, want.Password) {
		t.Fatal("unexpected proxy fields or credentials in edit response")
	}
	b, err := studioBindingFor(studioDB(), n.InboundID)
	if err != nil || b.Node != n.ID || b.OutboundHash != resourceHash(want.outbound(studioTarget(b))) {
		t.Fatal("saved outbound does not match the requested endpoint and credentials")
	}
	return info
}

func TestRelayProxyPreservesLinks(t *testing.T) {
	for _, inbound := range []string{"vless", "shadowsocks"} {
		t.Run(inbound, func(t *testing.T) {
			setupBulkDB(t)
			r, neighbor := sampleRelay(1), sampleRelay(2)
			r.Inbound, r.Provider, r.IPType = inbound, "generic", "dynamic"
			created, err := r.Create(1, nil)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := neighbor.Create(1, nil); err != nil {
				t.Fatal(err)
			}
			view := studioSelectAll(t)
			n, other := view.Nodes[0], view.Nodes[1]
			feed := func() []studioRow {
				t.Helper()
				data, err := StudioSnapshotFor(view.Token, true, "vless,ss")
				if err != nil {
					t.Fatal(err)
				}
				return data.(map[string]any)["nodes"].([]studioRow)
			}
			before := feed()
			if len(before) != 2 || before[0].Connection == nil || before[1].Connection == nil {
				t.Fatal("missing original personal credentials")
			}
			info := checkRelayProxy(t, n, r)
			next := r
			next.Inbound = ""
			next.Protocol, next.Host, next.Port = "http", "198.51.100.12", 8080
			next.Username, next.Password = "new-user", "mock-secret:@abc"
			change := RelayProxyChange{Node: n.ID, Revision: info.Revision, RelayRequest: next}
			calls := 0
			if err := change.Apply(1, func() error { calls++; return nil }); err != nil || calls != 1 {
				t.Fatal("proxy change did not apply exactly once", err)
			}
			updated := checkRelayProxy(t, n, next)
			if updated.Revision == info.Revision {
				t.Fatal("proxy edit did not change revision")
			}
			checkRelayProxy(t, other, neighbor)
			if detail, err := ReadRelays(1, n.InboundID); err != nil || detail != *created {
				t.Fatal("administrator credentials or manual IP type changed")
			}
			if !reflect.DeepEqual(feed(), before) {
				t.Fatal("existing subscription changed after upstream replacement")
			}
			list, err := ReadRelays(1, 0)
			if err != nil {
				t.Fatal(err)
			}
			row := list.([]RelaySummary)[1]
			if row.NodeID != n.ID || row.Label != r.Label || row.Country != r.Country || row.Protocol != next.Protocol ||
				row.IPTypeOverride != "dynamic" || row.IPTypeDetected != "static" {
				t.Fatal("incorrect relay metadata after replacement")
			}
			if raw := string(mustJSON(t, list)); strings.Contains(raw, next.Password) || strings.Contains(raw, next.Username) {
				t.Fatal("upstream credentials leaked into the relay list")
			}
			change.Username = "stale-user"
			if change.Apply(1, nil) == nil {
				t.Fatal("old revision overwrote a newer upstream")
			}
			change.Revision = updated.Revision
			change.Username, change.Password = "updated-user", updated.Password
			if err := change.Apply(1, nil); err != nil {
				t.Fatal(err)
			}
			next.Username = change.Username
			checkRelayProxy(t, n, next)
		})
	}
}

func TestRelayProxyMetadataOnly(t *testing.T) {
	setupBulkDB(t)
	r, n, _ := createRoyalQualityNode(t)
	before := studioRequest(t, StudioRequest{}).Nodes[0]
	rev := checkRelayProxy(t, n, r).Revision
	rename := RelayProxyChange{Node: n.ID, Revision: rev, RelayRequest: r}
	rename.Label = "renamed"
	if err := rename.Apply(1, func() error { t.Fatal("rename reloaded Xray"); return nil }); err != nil {
		t.Fatal(err)
	}
	after := studioRequest(t, StudioRequest{}).Nodes[0]
	if after.Name != rename.Label || checkRelayProxy(t, n, r).Revision == rev ||
		before.Checked == "" || after.Checked != before.Checked || after.fp != before.fp ||
		before.Quality == nil || !reflect.DeepEqual(after.Quality, before.Quality) ||
		after.RoyalExpiresAt != before.RoyalExpiresAt {
		t.Fatal("rename lost an existing measurement or did not invalidate the edit revision")
	}
}

func TestRelayProxyApplyGates(t *testing.T) {
	v := cutoffFixture(t)
	n, sibling := v.Nodes[0], v.Nodes[1]
	r := sampleRelay(1)
	active := cutoffStream(t, gates[n.ID], true)
	if err := active.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	for _, stage := range []string{"rollback", "success", "paused"} {
		if stage == "paused" {
			n = studioRequest(t, StudioRequest{}).Nodes[0]
			if err := storeObservation(1, n, Observation{Fingerprint: n.fp, Resolver: "192.0.2.3", ResolverCountry: "CN"}); err != nil {
				t.Fatal(err)
			}
		}
		edit := RelayProxyChange{Node: n.ID, Revision: checkRelayProxy(t, n, r).Revision, RelayRequest: r}
		edit.Username = "mock-" + stage
		calls := 0
		err := edit.Apply(1, func() error {
			calls++
			if stage == "rollback" && calls == 1 {
				if _, err := active.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
					t.Fatal("existing stream was not closed before applying")
				}
			}
			cutoffStream(t, gates[n.ID], false)
			cutoffStream(t, gates[sibling.ID], true)
			// Rebuild the loopback listeners just as a core restart would.
			cfg, err := new(XrayService).GetXrayConfig()
			if err != nil {
				t.Fatal(err)
			}
			for i := range cfg.InboundConfigs {
				cfg.InboundConfigs[i].Listen = []byte(`"127.0.0.1"`)
			}
			if err := prepareStudioGates(cfg); err != nil {
				t.Fatal(err)
			}
			cutoffStream(t, gates[n.ID], false)
			cutoffStream(t, gates[sibling.ID], true)
			if stage == "rollback" && calls == 1 {
				return errors.New("mock restart failure")
			}
			return nil
		})
		if stage == "rollback" {
			if err == nil || calls != 2 {
				t.Fatal("expected rollback and a second reload")
			}
		} else {
			if err != nil || calls != 1 {
				t.Fatal("expected one successful reload", err)
			}
			r = edit.RelayRequest
		}
		cutoffStream(t, gates[n.ID], stage != "paused")
		cutoffStream(t, gates[sibling.ID], true)
	}
}

func TestRelayProxyKeepsSuspension(t *testing.T) {
	setupBulkDB(t)
	r, n, q := createRoyalQualityNode(t)
	cn := Observation{IP: q.IP, Fingerprint: n.fp, Resolver: "192.0.2.3", ResolverCountry: "CN", Checked: time.Now().UTC().Format(time.RFC3339)}
	if err := storeObservation(1, n, cn); err != nil {
		t.Fatal(err)
	}
	view := studioSelectAll(t)
	old := view.Nodes[0]
	if old.PausedAt == "" || old.Quality == nil || old.RoyalExpiresAt == 0 {
		t.Fatal("expected a paused node with prior exit measurements")
	}
	next := sampleRelay(1)
	next.Provider = "generic"
	change := RelayProxyChange{Node: n.ID, Revision: checkRelayProxy(t, n, r).Revision, RelayRequest: next}
	if err := change.Apply(1, nil); err != nil {
		t.Fatal(err)
	}
	p, err := getProfile(studioDB(), 1)
	if err != nil {
		t.Fatal(err)
	}
	line := p.Lines[n.ID]
	if line == nil || line.Observation != (Observation{}) || line.LastExit != "" || line.LastExitHash != "" ||
		line.RoyalStartedAt != 0 || line.Quality != nil || line.Generation <= old.generation {
		t.Fatal("old DNS, quality or exit state survived the proxy change")
	}
	cn.ResolverCountry = "MY"
	if storeObservation(1, old, cn) == nil {
		t.Fatal("a late result for the old upstream cleared the suspension")
	}
	paused := snapshotRows(t, view.Token)[0]
	if paused.Health != "paused" || paused.PausedAt != old.PausedAt || paused.BlockReason != "dns_cn" || paused.Connection != nil {
		t.Fatal("upstream edit bypassed the DNS suspension")
	}
	if err := studioDB().Model(&model.Inbound{}).Where("id = ?", n.InboundID).Update("enable", false).Error; err != nil {
		t.Fatal(err)
	}
	change.Revision, change.RelayRequest = checkRelayProxy(t, n, next).Revision, r
	if err := change.Apply(1, nil); err != nil {
		t.Fatal(err)
	}
	checkRelayProxy(t, n, r)
	disabled := studioRequest(t, StudioRequest{}).Nodes[0]
	if disabled.Enabled || disabled.PausedAt != old.PausedAt || disabled.RoyalSession != r.RoyalSession() ||
		disabled.RoyalMinutes != 15 || disabled.RoyalExpiresAt != 0 || disabled.IP != "" || disabled.Quality != nil {
		t.Fatal("changing back to IPRoyal revived an old lease or enabled a blocked node")
	}
}

func TestRelayProxyRejectsInvalidEdits(t *testing.T) {
	setupBulkDB(t)
	r := sampleRelay(1)
	if _, err := r.Create(1, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := (RelayRequest{Protocol: "direct"}).Create(1, nil); err != nil {
		t.Fatal(err)
	}
	nodes := studioRequest(t, StudioRequest{}).Nodes
	n, direct := nodes[0], nodes[1]
	info := checkRelayProxy(t, n, r)
	if got, err := ReadRelayProxy(2, n.ID); err == nil || got != (RelayProxyInfo{}) {
		t.Fatal("foreign owner read a proxy")
	}
	if _, err := ReadRelayProxy(1, direct.ID); err == nil {
		t.Fatal("server direct offered for editing")
	}
	change := RelayProxyChange{Node: n.ID, Revision: info.Revision, RelayRequest: r}
	change.Username = "new-user"
	reject := func(t *testing.T, owner int, edit RelayProxyChange) {
		t.Helper()
		err := edit.Apply(owner, func() error { t.Fatal("invalid edit reached Xray"); return nil })
		if err == nil || strings.Contains(err.Error(), r.Password) || strings.Contains(err.Error(), change.Username) {
			t.Fatal("invalid edit succeeded or exposed credentials")
		}
	}
	reject(t, 2, change)
	for name, mutate := range map[string]func(*RelayProxyChange){
		"direct":           func(c *RelayProxyChange) { c.Node = direct.ID },
		"missing revision": func(c *RelayProxyChange) { c.Revision = "" },
		"invalid protocol": func(c *RelayProxyChange) { c.Protocol = "direct" },
		"invalid address":  func(c *RelayProxyChange) { c.Host = "bad host" },
		"invalid port":     func(c *RelayProxyChange) { c.Port = 65536 },
		"invalid username": func(c *RelayProxyChange) { c.Username = "user:pass" },
		"invalid provider": func(c *RelayProxyChange) { c.Provider = "iproyal" },
		"missing password": func(c *RelayProxyChange) { c.Password = "" },
		"blank password":   func(c *RelayProxyChange) { c.Password = "   " },
		"rename only":      func(c *RelayProxyChange) { c.Label, c.Username, c.Password = "new-label", r.Username, "" },
		"changed host":     func(c *RelayProxyChange) { c.Host, c.Password = "other.example.org", "" },
		"changed port":     func(c *RelayProxyChange) { c.Port, c.Password = 1081, "" },
		"changed protocol": func(c *RelayProxyChange) { c.Protocol, c.Password = "http", "" },
	} {
		t.Run(name, func(t *testing.T) {
			edit := change
			mutate(&edit)
			reject(t, 1, edit)
		})
	}
	if checkRelayProxy(t, n, r) != info {
		t.Fatal("rejected edits changed the stored proxy")
	}
	studioRequest(t, StudioRequest{Action: "line", ID: n.ID, Name: "renamed", Country: "TH"})
	reject(t, 1, change)
}

func TestRelayProxyRollback(t *testing.T) {
	setupBulkDB(t)
	r, n, _ := createRoyalQualityNode(t)
	my := legacyStudioGrant(t, "country", "Malaysia", r.Country, "edge.example.org")
	th := legacyStudioGrant(t, "country", "Thailand", "TH", "edge.example.org")
	before := snapshotRows(t, my.Token)
	if len(before) != 1 || before[0].Connection == nil {
		t.Fatal("missing pre-existing country grant")
	}
	next := sampleRelay(2)
	next.Country, next.Provider = "TH", "generic"
	edit := RelayProxyChange{Node: n.ID, Revision: checkRelayProxy(t, n, r).Revision, RelayRequest: next}
	// Warm the setting cache. Both reloads must see the matching committed template.
	svc := new(SettingService)
	original, err := svc.GetXrayConfigTemplate()
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	err = edit.Apply(1, func() error {
		calls++
		raw, err := svc.GetXrayConfigTemplate()
		if err != nil || validateStudioTemplate(studioDB(), raw) != nil {
			t.Fatal("reload saw a template inconsistent with the bindings")
		}
		if calls == 1 {
			if !strings.Contains(raw, next.Password) || strings.Contains(raw, r.Password) {
				t.Fatal("reload did not see the replacement outbound")
			}
			return errors.New("mock reload error containing " + next.Password)
		}
		if raw != original {
			t.Fatal("rollback reload did not see the original template")
		}
		return nil
	})
	if err == nil || calls != 2 || strings.Contains(err.Error(), next.Password) {
		t.Fatal("failed reload did not restore runtime or exposed a secret")
	}
	checkRelayProxy(t, n, r)
	if restored := studioRequest(t, StudioRequest{}).Nodes[0]; !reflect.DeepEqual(restored, th.Nodes[0]) {
		t.Fatal("failed reload did not restore node metadata and measurements")
	}
	if !reflect.DeepEqual(snapshotRows(t, my.Token), before) || len(snapshotRows(t, th.Token)) != 0 {
		t.Fatal("failed reload changed personal credentials or country membership")
	}
}

func TestRelayProxyLifetimePreservesSession(t *testing.T) {
	setupBulkDB(t)
	r := royalQualityRelay()
	const base = "mock_country-my_session-Test1234"
	r.Password = base + "_lifetime-30m_streaming-1"
	start := time.Now().UTC().Add(-6 * time.Minute)
	q := royalTestReport("192.0.2.2", r.Country)
	q.CheckedAt, q.Passed, q.Reasons = start, true, nil
	key := r.previewKey(1)
	t.Cleanup(func() {
		royalPreviews.Lock()
		defer royalPreviews.Unlock()
		delete(royalPreviews.byKey, key)
	})
	r.RememberRoyalQuality(1, q.IP, start, q)
	if _, err := r.Create(1, nil); err != nil {
		t.Fatal(err)
	}
	mockReady(t, studioRequest(t, StudioRequest{}).Nodes[0])
	view := studioSelectAll(t)
	original := view.Nodes[0]
	before := snapshotRows(t, view.Token)
	if len(before) != 1 || before[0].Connection == nil || original.Quality == nil || original.Checked == "" ||
		original.RoyalExpiresAt != start.Add(30*time.Minute).UnixMilli() {
		t.Fatal("missing original credentials or measurements")
	}
	previous := original
	for _, tc := range []struct {
		option  string
		minutes int
	}{
		{"_lifetime-15m", 15}, {"_lifetime-45m", 45}, {"_lifetime-1m", 1}, {"", 0}, {"_lifetime-30m", 30},
	} {
		info := checkRelayProxy(t, original, r)
		r.Password = base + tc.option + "_streaming-1"
		edit := RelayProxyChange{Node: original.ID, Revision: info.Revision, RelayRequest: r}
		calls := 0
		if err := edit.Apply(1, func() error { calls++; return nil }); err != nil || calls != 1 {
			t.Fatal("lifetime edit failed to reload exactly once", err)
		}
		checkRelayProxy(t, original, r)
		v := studioRequest(t, StudioRequest{})
		got := v.Nodes[0]
		if got.ID != original.ID || got.InboundID != original.InboundID || got.RoyalSession != original.RoyalSession ||
			got.IP != q.IP || got.Checked != original.Checked || got.Resolver != original.Resolver ||
			got.ResolverCountry != original.ResolverCountry || !reflect.DeepEqual(snapshotRows(t, view.Token), before) {
			t.Fatal("lifetime edit changed the identity, subscription, IP or DNS observation")
		}
		if got.royalHash == previous.royalHash || got.generation <= previous.generation || got.fp == previous.fp ||
			storeObservation(1, previous, Observation{Fingerprint: previous.fp, IP: "192.0.2.9"}) == nil {
			t.Fatal("stale probe was not invalidated")
		}
		var want int64
		if tc.minutes > 0 {
			want = start.Add(time.Duration(tc.minutes) * time.Minute).UnixMilli()
		}
		if got.RoyalMinutes != tc.minutes || got.RoyalExpiresAt != want || tc.minutes == 1 && want >= v.ServerTime {
			t.Fatal("lifetime edit changed the session start or renewed an expired lease")
		}
		if tc.minutes == 15 || tc.minutes == 45 {
			if got.Quality == nil || !got.Quality.Passed || got.Quality.ExpiresAt.UnixMilli() != want {
				t.Fatal("quality report did not follow the lease")
			}
		} else if got.Quality != nil && (got.Quality.Passed || got.Quality.ExpiresAt.UnixMilli() != want) {
			t.Fatal("expired or removed lifetime retained stale quality")
		}
		list, err := ReadRelays(1, 0)
		if err != nil || strings.Contains(string(mustJSON(t, []any{v, list, before})), base) {
			t.Fatal("lifetime edit exposed a password outside the owner editor")
		}
		previous = got
	}
}

func TestRelayProxyLifetimeSuspension(t *testing.T) {
	setupBulkDB(t)
	r := royalQualityRelay()
	r.Inbound = "shadowsocks"
	if _, err := r.Create(1, nil); err != nil {
		t.Fatal(err)
	}
	r.Inbound = ""
	n := studioRequest(t, StudioRequest{}).Nodes[0]
	o := Observation{Fingerprint: n.fp, IP: "192.0.2.2", Resolver: "192.0.2.3", ResolverCountry: "CN", Checked: time.Now().UTC().Format(time.RFC3339)}
	if err := storeObservation(1, n, o); err != nil {
		t.Fatal(err)
	}
	v := studioSelectAll(t)
	paused := v.Nodes[0]
	start := paused.RoyalExpiresAt - 15*time.Minute.Milliseconds()
	for _, country := range []string{"MY", "TH"} {
		info := checkRelayProxy(t, n, r)
		r.Country = country
		r.Password = strings.Replace(info.Password, "_lifetime-15m", "_lifetime-30m", 1)
		if country == "TH" {
			r.Password = strings.Replace(info.Password, "_lifetime-30m", "_lifetime-45m", 1)
		}
		edit := RelayProxyChange{Node: n.ID, Revision: info.Revision, RelayRequest: r}
		if err := edit.Apply(1, nil); err != nil {
			t.Fatal(err)
		}
		o.Fingerprint, o.ResolverCountry = paused.fp, "MY"
		if storeObservation(1, paused, o) == nil {
			t.Fatal("accepted a late unblocking result")
		}
		got := studioRequest(t, StudioRequest{}).Nodes[0]
		if got.PausedAt == "" || got.PausedAt != paused.PausedAt || got.BlockReason != "dns_cn" || got.IP != paused.IP ||
			got.RoyalExpiresAt != start+int64(r.royalMinutes())*time.Minute.Milliseconds() {
			t.Fatal("lifetime edit bypassed suspension or renewed the session")
		}
		if country == "MY" && (got.ResolverCountry != "CN" || got.Checked != paused.Checked) ||
			country == "TH" && (got.ResolverCountry != "" || got.Checked != "") {
			t.Fatal("DNS observation was not tied to the expected country")
		}
		paused = got
	}
}

func TestRelayProxyLifetimeRollback(t *testing.T) {
	setupBulkDB(t)
	r, n, _ := createRoyalQualityNode(t)
	before := studioRequest(t, StudioRequest{}).Nodes[0]
	edit := RelayProxyChange{Node: n.ID, Revision: checkRelayProxy(t, n, r).Revision, RelayRequest: r}
	edit.Password = strings.Replace(r.Password, "_lifetime-15m", "_lifetime-30m", 1)
	calls := 0
	err := edit.Apply(1, func() error {
		calls++
		if calls == 1 {
			return errors.New("mock restart failure")
		}
		return nil
	})
	if err == nil || calls != 2 || !reflect.DeepEqual(studioRequest(t, StudioRequest{}).Nodes[0], before) {
		t.Fatal("lifetime rollback did not restore previous measurements")
	}
	checkRelayProxy(t, n, r)
}

func TestRelayProxyLifetimeOnly(t *testing.T) {
	for name, change := range map[string]func(*RelayRequest){
		"username":  func(r *RelayRequest) { r.Username += "-new" },
		"password":  func(r *RelayRequest) { r.Password = "new-" + r.Password },
		"protocol":  func(r *RelayRequest) { r.Protocol = "http" },
		"gateway":   func(r *RelayRequest) { r.Host, r.Provider = "other.example.org", "generic" },
		"session":   func(r *RelayRequest) { r.Password = strings.Replace(r.Password, "Qual1234", "Next1234", 1) },
		"option":    func(r *RelayRequest) { r.Password += "_streaming-1" },
		"duplicate": func(r *RelayRequest) { r.Password += "_lifetime-5m" },
	} {
		t.Run(name, func(t *testing.T) {
			setupBulkDB(t)
			r, n, _ := createRoyalQualityNode(t)
			info := checkRelayProxy(t, n, r)
			r.Password = strings.Replace(info.Password, "_lifetime-15m", "_lifetime-30m", 1)
			change(&r)
			edit := RelayProxyChange{Node: n.ID, Revision: info.Revision, RelayRequest: r}
			if err := edit.Apply(1, nil); err != nil {
				t.Fatal(err)
			}
			got := studioRequest(t, StudioRequest{}).Nodes[0]
			if got.IP != "" || got.RoyalExpiresAt != 0 || got.Checked != "" || got.Quality != nil {
				t.Fatal("a different upstream inherited the previous measurements")
			}
		})
	}
}

func TestRelayProxyLegacyStartSurvivesCountryAndLifetimeEdit(t *testing.T) {
	setupBulkDB(t)
	r, n, _ := createRoyalQualityNode(t)
	p, err := getProfile(studioDB(), 1)
	if err != nil {
		t.Fatal(err)
	}
	line := p.Lines[n.ID]
	checked := time.Now().Add(-5 * time.Minute).Truncate(time.Second)
	line.RoyalStartedAt = 0
	line.Observation = Observation{Fingerprint: n.fp, IP: line.LastExit, Checked: checked.Format(time.RFC3339), Millis: 250}
	if err := saveProfile(studioDB(), 1, p); err != nil {
		t.Fatal(err)
	}
	edit := RelayProxyChange{Node: n.ID, Revision: checkRelayProxy(t, n, r).Revision, RelayRequest: r}
	edit.Country = "TH"
	edit.Password = strings.Replace(r.Password, "_lifetime-15m", "_lifetime-30m", 1)
	if err := edit.Apply(1, nil); err != nil {
		t.Fatal(err)
	}
	got := studioRequest(t, StudioRequest{}).Nodes[0]
	if got.Checked != "" || got.IP != line.LastExit || got.RoyalExpiresAt != checked.Add(30*time.Minute).UnixMilli()-250 {
		t.Fatal("lost legacy session start when invalidating the old DNS result")
	}
}

func TestRelayProxyLifetimeRejectsStaleMeasurements(t *testing.T) {
	setupBulkDB(t)
	r, n, _ := createRoyalQualityNode(t)
	p, err := getProfile(studioDB(), 1)
	if err != nil {
		t.Fatal(err)
	}
	line := p.Lines[n.ID]
	line.Fingerprint = "obsolete-dns"
	line.Quality.CheckedAt = time.Now().Add(-2 * time.Minute)
	line.Quality.ExpiresAt = time.Now().Add(-time.Minute)
	if err := saveProfile(studioDB(), 1, p); err != nil {
		t.Fatal(err)
	}
	edit := RelayProxyChange{Node: n.ID, Revision: checkRelayProxy(t, n, r).Revision, RelayRequest: r}
	edit.Password = strings.Replace(r.Password, "_lifetime-15m", "_lifetime-30m", 1)
	if err := edit.Apply(1, nil); err != nil {
		t.Fatal(err)
	}
	got := studioRequest(t, StudioRequest{}).Nodes[0]
	if got.Checked != "" || got.Resolver != "" || got.Quality != nil || got.IP != line.LastExit ||
		got.RoyalExpiresAt != line.RoyalStartedAt+30*time.Minute.Milliseconds() {
		t.Fatal("lifetime edit revived stale DNS or quality data, or discarded a valid exit")
	}
}
