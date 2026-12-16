package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestRoyalDNSRetryKeepsFirstExitTime(t *testing.T) {
	var firstDone int64
	got := retryStudioProbe(t.Context(), studioItem{royalHash: "session"}, func(context.Context, studioItem) Observation {
		o := Observation{IP: "192.0.2.2"}
		if firstDone == 0 {
			firstDone = time.Now().UnixMilli()
			o.Failure = "DNS timeout"
		}
		return o
	})
	if got.Failure != "" || got.exitStartedAt <= 0 || got.exitStartedAt > firstDone {
		t.Fatal("DNS retry moved the start of the session")
	}
}

func TestRoyalMinuteOptions(t *testing.T) {
	r := sampleRelay(1)
	r.Host, r.Port = "geo.iproyal.com", 12321
	for option, want := range map[string]int{
		"_lifetime-1m": 1, "_lifetime-15m": 15, "_lifetime-30m_streaming-1": 30, "_lifetime-59m": 59,
		"": 0, "_lifetime-0m": 0, "_lifetime-60m": 0, "_lifetime-15h": 0, "_lifetime-15ms": 0,
		"_lifetime-30m_lifetime-15m": 0, "_lifetime-30m_session-ABCDEFGH": 0,
	} {
		r.Password = "dummy_country-my_city-kualalumpur_session-Abcd1234" + option
		if got := r.royalMinutes(); got != want {
			t.Errorf("option %q: got %d, want %d", option, got, want)
		}
	}
	r.Host, r.Password = "other.example.org", "dummy_session-Abcd1234_lifetime-30m"
	if r.royalMinutes() != 0 {
		t.Fatal("matched another gateway")
	}
}

func TestRoyalCountdownPersists(t *testing.T) {
	setupBulkDB(t)
	r := sampleRelay(1)
	r.Host, r.Port, r.Provider, r.Inbound = "geo.iproyal.com", 12321, "iproyal", "shadowsocks"
	r.Password = "dummy_country-my_city-kualalumpur_session-Test1234_lifetime-15m_streaming-1"
	start := time.Now().Add(-5 * time.Minute)
	const ip = "192.0.2.2"
	t.Cleanup(func() {
		royalPreviews.Lock()
		defer royalPreviews.Unlock()
		delete(royalPreviews.byKey, r.previewKey(1))
	})
	r.RememberRoyalPreview(1, ip, start)
	r.RememberRoyalPreview(1, ip, start.Add(2*time.Minute))
	if _, ok := r.royalPreview(2); ok {
		t.Fatal("preview shared between owners")
	}
	if _, e := r.Create(1, nil); e != nil {
		t.Fatal(e)
	}
	v := studioRequest(t, StudioRequest{Action: "saveServer", Name: "test", Entry: "edge.example.org"})
	n := v.Nodes[0]
	want := start.Add(15 * time.Minute).UnixMilli()
	if n.IP != ip || n.RoyalMinutes != 15 || n.RoyalExpiresAt != want || v.ServerTime < start.UnixMilli() || v.ServerTime >= want || n.Checked != "" {
		t.Fatal("preview time was lost or counted as a full probe")
	}
	b, _ := json.Marshal(v)
	if !strings.Contains(string(b), "\"royal_expires_at\"") || !strings.Contains(string(b), "\"server_time\"") || strings.Contains(string(b), r.Password) || strings.Contains(string(b), r.Username) {
		t.Fatal("invalid admin response")
	}
	read := func() studioItem { return studioRequest(t, StudioRequest{}).Nodes[0] }
	mockReady(t, n)
	a := RoyalAction{Current: "Test1234", Node: n.ID}
	same := func(RelayRequest) (string, error) { return ip, nil }
	if err := a.Run(1, same, nil); err != nil || read().RoyalExpiresAt != want {
		t.Fatal("checking unchanged exit extended the countdown", err)
	}
	b, _ = json.Marshal(snapshotRows(t, v.Token))
	if strings.Contains(string(b), "royal_") {
		t.Fatal("admin timer in subscription")
	}
	a.Next = "NewS1234"
	if err := a.Run(1, same, func() error { return nil }); err != nil || read().RoyalExpiresAt <= want {
		t.Fatal("new session with same IP must restart countdown", err)
	}
}

func TestRoyalCountdownLegacyAndExpiry(t *testing.T) {
	start := time.Now().Add(-2 * time.Hour).Truncate(time.Second)
	const ip = "192.0.2.2"
	l := &StudioLine{LastExit: ip, LastExitHash: "a", Observation: Observation{IP: ip, Checked: start.Format(time.RFC3339)}}
	if l.royalStart(ip, "a") != start.UnixMilli() || l.royalStart(ip, "b") != 0 {
		t.Fatal("invalid estimate from prior version")
	}
	now := time.Now().UnixMilli()
	l.recordExit(ip, "a", now)
	l.invalidateProbe()
	if l.royalStart(ip, "a") != start.UnixMilli() {
		t.Fatal("expired timer was renewed")
	}
	l.recordExit("192.0.2.3", "a", now)
	if l.RoyalStartedAt != now {
		t.Fatal("changed exit did not reset clock")
	}
	l.recordExit("192.0.2.3", "", now)
	if l.RoyalStartedAt != 0 {
		t.Fatal("timer for non-IPRoyal proxy")
	}
}
