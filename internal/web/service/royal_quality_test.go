package service

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/ipquality"
)

func royalQualityRelay() RelayRequest {
	r := sampleRelay(1)
	r.Host, r.Port, r.Provider = "geo.iproyal.com", 12321, "iproyal"
	r.Password = "dummy_country-my_session-Qual1234_lifetime-15m"
	return r
}

func royalTestReport(ip, country string) *ipquality.Report {
	now := time.Now().UTC()
	return &ipquality.Report{
		IP: ip, ExpectedCountry: country, Data: ipquality.Data{CountryCode: country},
		CheckedAt: now, ExpiresAt: now.Add(5 * time.Minute), Reasons: []string{"测试红叉"},
	}
}

func createRoyalQualityNode(t *testing.T) (RelayRequest, studioItem, *ipquality.Report) {
	t.Helper()
	r := royalQualityRelay()
	if _, err := r.Create(1, nil); err != nil {
		t.Fatal(err)
	}
	n := studioRequest(t, StudioRequest{}).Nodes[0]
	mockReady(t, n)
	a := RoyalAction{Node: n.ID, Current: r.RoyalSession()}
	q := royalTestReport("192.0.2.2", r.Country)
	if err := a.RunWithQuality(1, func(RelayRequest) (string, *ipquality.Report, error) {
		return q.IP, q, nil
	}, nil); err != nil {
		t.Fatal(err)
	}
	return r, n, q
}

func TestRoyalQualityEnabled(t *testing.T) {
	setupBulkDB(t)
	if enabled, err := RoyalQualityEnabled(1, nil); err != nil || !enabled {
		t.Fatal("quality should be enabled by default", err)
	}
	_, n, q := createRoyalQualityNode(t)
	if v := studioRequest(t, StudioRequest{}); !v.QualityEnabled || v.Nodes[0].Quality == nil {
		t.Fatal("missing initial report with default settings")
	}
	for _, want := range []bool{false, true} {
		if enabled, err := RoyalQualityEnabled(1, &want); err != nil || enabled != want {
			t.Fatalf("setting quality to %t: %v", want, err)
		}
		if enabled, err := RoyalQualityEnabled(1, nil); err != nil || enabled != want {
			t.Fatalf("reloading quality setting %t: %v", want, err)
		}
		v := studioRequest(t, StudioRequest{})
		got := v.Nodes[0]
		if v.QualityEnabled != want || got.Quality != nil {
			t.Fatalf("stale setting or report after setting quality to %t", want)
		}
		if got.IP != q.IP || got.fp != n.fp || got.ResolverCountry != "MY" {
			t.Fatal("quality setting changed exit or DNS")
		}
	}
}

func TestRoyalQualityPreviewAndCountry(t *testing.T) {
	setupBulkDB(t)
	r := royalQualityRelay()
	q := royalTestReport("192.0.2.2", r.Country)
	q.Passed, q.Reasons = true, nil
	q.ExpiresAt = q.CheckedAt.Add(time.Hour)
	clearPreview := func() {
		royalPreviews.Lock()
		defer royalPreviews.Unlock()
		delete(royalPreviews.byKey, r.previewKey(1))
	}
	t.Cleanup(clearPreview)
	r.RememberRoyalQuality(1, q.IP, q.CheckedAt, q)
	if _, ok := r.royalPreview(2); ok {
		t.Fatal("preview crossed owner boundary")
	}
	if _, err := r.Create(1, nil); err != nil {
		t.Fatal(err)
	}
	clearPreview()
	n := studioRequest(t, StudioRequest{}).Nodes[0]
	if n.IP != q.IP || n.Quality == nil || !n.Quality.Passed || !n.Quality.CheckedAt.Equal(q.CheckedAt) || n.Checked != "" {
		t.Fatal("saved preview lost its quality report or counted as DNS verification")
	}
	if n.RoyalExpiresAt != q.CheckedAt.Add(15*time.Minute).UnixMilli() || n.Quality.ExpiresAt.UnixMilli() != n.RoyalExpiresAt {
		t.Fatal("quality can outlive the session")
	}
	n = studioRequest(t, StudioRequest{Action: "line", ID: n.ID, Country: "TH"}).Nodes[0]
	if n.Country != "TH" || (n.Quality != nil && n.Quality.Passed) {
		t.Fatal("old country still passed after edit")
	}
	a := RoyalAction{Node: n.ID, Current: r.RoyalSession()}
	if err := a.RunWithQuality(1, func(req RelayRequest) (string, *ipquality.Report, error) {
		if req.Country != "TH" {
			t.Fatal("probe ignored new country")
		}
		return q.IP, royalTestReport(q.IP, req.Country), nil
	}, nil); err != nil {
		t.Fatal(err)
	}
	if got := studioRequest(t, StudioRequest{}).Nodes[0].Quality; got == nil || got.ExpectedCountry != "TH" || got.Passed {
		t.Fatal("recheck did not replace old country report")
	}
}

func TestRoyalQualitySessionDeadline(t *testing.T) {
	setupBulkDB(t)
	r := royalQualityRelay()
	start := time.Now().UTC().Add(-2 * time.Minute)
	want := start.Add(15 * time.Minute).UnixMilli()
	q := royalTestReport("192.0.2.2", r.Country)
	q.CheckedAt, q.ExpiresAt = start, start.Add(10*time.Minute)
	q.Passed, q.Reasons = true, nil
	t.Cleanup(func() {
		royalPreviews.Lock()
		defer royalPreviews.Unlock()
		delete(royalPreviews.byKey, r.previewKey(1))
	})
	r.RememberRoyalQuality(1, q.IP, start, q)
	if q.ExpiresAt.UnixMilli() != want {
		t.Fatal("create form returned the lookup cache deadline instead of the session deadline")
	}
	if _, err := r.Create(1, nil); err != nil {
		t.Fatal(err)
	}
	read := func() studioItem { return studioRequest(t, StudioRequest{}).Nodes[0] }
	n := read()
	if n.RoyalExpiresAt != want || n.Quality == nil || !n.Quality.Passed || n.Quality.ExpiresAt.UnixMilli() != want {
		t.Fatal("saved preview does not match the first measured session")
	}
	mockReady(t, n)
	a := RoyalAction{Node: n.ID, Current: r.RoyalSession()}
	recheck := royalTestReport(q.IP, r.Country)
	if err := a.RunWithQuality(1, func(RelayRequest) (string, *ipquality.Report, error) {
		return q.IP, recheck, nil
	}, nil); err != nil {
		t.Fatal(err)
	}
	got := read()
	if got.RoyalExpiresAt != want || recheck.ExpiresAt.UnixMilli() != want || got.Quality == nil || got.Quality.ExpiresAt.UnixMilli() != want || got.Quality.Passed {
		t.Fatal("same-IP recheck changed the clock or lost the new risk result")
	}
}

func TestRoyalQualityLegacyDeadline(t *testing.T) {
	setupBulkDB(t)
	r, n, q := createRoyalQualityNode(t)
	// Reproduce persisted reports from panels that capped quality at ten minutes.
	db := studioDB()
	p, err := getProfile(db, 1)
	if err != nil {
		t.Fatal(err)
	}
	line := p.Lines[n.ID]
	line.Quality.Passed, line.Quality.Reasons = true, nil
	for _, age := range []time.Duration{16 * time.Minute, 12 * time.Minute} {
		start := time.Now().UTC().Add(-age)
		line.RoyalStartedAt, line.QualityProbeAt = start.UnixMilli(), start.UnixMilli()
		line.Quality.CheckedAt, line.Quality.ExpiresAt = start, start.Add(10*time.Minute)
		if err := saveProfile(db, 1, p); err != nil {
			t.Fatal(err)
		}
		got := studioRequest(t, StudioRequest{}).Nodes[0]
		want := start.Add(15 * time.Minute).UnixMilli()
		if got.RoyalExpiresAt != want || got.Quality == nil || got.Quality.Passed != (age < 15*time.Minute) ||
			got.Quality.ExpiresAt.UnixMilli() != want || !got.Quality.CheckedAt.Equal(start) {
			t.Fatalf("unexpected legacy quality result for a session aged %v", age)
		}
	}
	a := RoyalAction{Node: n.ID, Current: r.RoyalSession(), Next: "Next5678"}
	if err := a.Run(1, func(RelayRequest) (string, error) { return q.IP, nil }, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if got := studioRequest(t, StudioRequest{}).Nodes[0]; got.RoyalSession != a.Next || got.IP != q.IP || got.Quality != nil {
		t.Fatal("another session with the same exit inherited an old pass")
	}
}

func TestRoyalQualityAdminOnly(t *testing.T) {
	setupBulkDB(t)
	r, n, q := createRoyalQualityNode(t)
	v := studioSelectAll(t)
	got := studioRequest(t, StudioRequest{}).Nodes[0]
	if got.Quality == nil || got.Quality.IP != q.IP || got.Quality.Passed || !got.Quality.CheckedAt.Equal(q.CheckedAt) {
		t.Fatal("failed quality report missing after reload")
	}
	if got.ResolverCountry != "MY" || got.Checked == "" || got.fp != n.fp || got.Failure != "" || got.PausedAt != "" {
		t.Fatal("quality failure changed DNS or paused the relay")
	}
	admin := string(mustJSON(t, got))
	if !strings.Contains(admin, `"quality"`) || !strings.Contains(admin, q.Reasons[0]) || strings.Contains(admin, r.Password) || strings.Contains(admin, r.Username) {
		t.Fatal("admin JSON missing report or exposing proxy credentials")
	}
	feed, err := StudioSnapshotFor(v.Token, true, "vless,ss")
	if err != nil {
		t.Fatal(err)
	}
	rows := feed.(map[string]any)["nodes"].([]studioRow)
	if len(rows) != 1 || rows[0].ID != n.ID || rows[0].Connection == nil || rows[0].Health != "ready" {
		t.Fatal("quality failure disabled subscription access")
	}
	if raw := string(mustJSON(t, feed)); strings.Contains(raw, `"quality`) || strings.Contains(raw, q.Reasons[0]) || strings.Contains(raw, r.RoyalSession()) {
		t.Fatal("admin quality data leaked into subscription")
	}
	o := Observation{IP: "198.51.100.2", Fingerprint: got.fp, Resolver: "192.0.2.3", ResolverCountry: "CN", Checked: time.Now().UTC().Format(time.RFC3339)}
	if err := storeObservation(1, got, o); err != nil {
		t.Fatal(err)
	}
	if changed := studioRequest(t, StudioRequest{}).Nodes[0]; changed.IP != o.IP || changed.Quality != nil || changed.BlockReason != "dns_cn" {
		t.Fatal("full probe retained quality for an old exit or missed DNS suspension")
	}
	a := RoyalAction{Node: n.ID, Current: r.RoyalSession()}
	if err := a.RunWithQuality(1, func(req RelayRequest) (string, *ipquality.Report, error) {
		pass := royalTestReport(o.IP, req.Country)
		pass.Passed, pass.Reasons = true, nil
		return o.IP, pass, nil
	}, nil); err != nil {
		t.Fatal(err)
	}
	if paused := studioRequest(t, StudioRequest{}).Nodes[0]; paused.Quality == nil || !paused.Quality.Passed || paused.BlockReason != "dns_cn" {
		t.Fatal("quality and DNS suspension must remain independent")
	}
	fail := errors.New("simulated exit timeout")
	if err := a.RunWithQuality(1, func(RelayRequest) (string, *ipquality.Report, error) {
		return "", nil, fail
	}, nil); !errors.Is(err, fail) {
		t.Fatal("missing current exit probe failure")
	}
	paused := studioRequest(t, StudioRequest{}).Nodes[0]
	if paused.IP != o.IP || paused.BlockReason != "dns_cn" || paused.Quality == nil || paused.Quality.Passed || !paused.Quality.Unavailable {
		t.Fatal("probe failure must invalidate the old pass without changing IP or suspension")
	}
}

func TestRoyalQualitySwitchRollback(t *testing.T) {
	setupBulkDB(t)
	r, n, old := createRoyalQualityNode(t)
	read := func() studioItem { return studioRequest(t, StudioRequest{}).Nodes[0] }
	a := RoyalAction{Node: n.ID, Current: r.RoyalSession(), Next: "Next5678"}
	next := ipquality.Unavailable("198.51.100.1", r.Country, "模拟服务超时", time.Now().UTC())
	shortDeadline := next.ExpiresAt
	probe := func(req RelayRequest) (string, *ipquality.Report, error) {
		if req.RoyalSession() != a.Next || req.Country != r.Country {
			t.Fatal("probing wrong session or country")
		}
		return next.IP, next, nil
	}
	calls := 0
	err := a.RunWithQuality(1, probe, func() error {
		calls++
		if calls == 1 {
			return errors.New("simulated reload failure")
		}
		return nil
	})
	got := read()
	if err == nil || calls != 2 || got.RoyalSession != a.Current || got.IP != old.IP || got.fp != n.fp || got.ResolverCountry != "MY" ||
		got.Quality == nil || got.Quality.IP != old.IP || !got.Quality.CheckedAt.Equal(old.CheckedAt) {
		t.Fatal("rollback failed to preserve the previous session, DNS and report")
	}
	if err = a.RunWithQuality(1, probe, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	got = read()
	if got.ID != n.ID || got.RoyalSession != a.Next || got.IP != next.IP || got.Resolver != "" ||
		got.Quality == nil || got.Quality.IP != next.IP || !got.Quality.Unavailable {
		t.Fatal("unavailable quality lookup prevented switch or retained stale data")
	}
	if !next.ExpiresAt.Equal(shortDeadline) || !got.Quality.ExpiresAt.Equal(shortDeadline) {
		t.Fatal("extended a failed lookup to the full session")
	}
	a.Current, a.Next = a.Next, ""
	if err = a.Run(1, func(RelayRequest) (string, error) { return old.IP, nil }, nil); err != nil {
		t.Fatal(err)
	}
	if got = read(); got.IP != old.IP || got.Quality != nil {
		t.Fatal("exit-only lookup exposed a stale quality report")
	}
}
