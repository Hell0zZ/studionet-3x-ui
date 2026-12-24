package service

import (
	"encoding/json"
	"errors"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"strings"
	"testing"
)

func TestRoyalStored(t *testing.T) {
	setupBulkDB(t)
	r := RelayRequest{Host: "geo.iproyal.com", Port: 12321, Username: "test-user", Password: "private_country-my_session-ABCD1234_lifetime-30m_streaming-1", Protocol: "socks", Country: "MY", Label: "Legacy"}
	if _, e := r.Create(1, nil); e != nil {
		t.Fatal(e)
	}
	rows := func() []RelaySummary {
		v, e := ReadRelays(1, 0)
		if e != nil {
			t.Fatal(e)
		}
		b, _ := json.Marshal(v)
		if strings.Contains(string(b), "private") || strings.Contains(string(b), "test-user") {
			t.Fatal("leak")
		}
		return v.([]RelaySummary)
	}
	old := rows()[0]
	if old.Session != "ABCD1234" {
		t.Fatal("not recognized")
	}
	a := RoyalAction{Node: old.NodeID, Current: old.Session, Next: "abcd9999"}
	count := 0
	ok := func(req RelayRequest) (string, error) {
		count++
		if req.Password != "private_country-my_session-abcd9999_lifetime-30m_streaming-1" {
			t.Fatal("other fields changed")
		}
		return "192.0.2.5", nil
	}
	apply := func() error { return nil }
	fail := errors.New("offline")
	if a.Run(2, ok, apply) == nil || count != 0 {
		t.Fatal("foreign access")
	}
	if a.Run(1, func(RelayRequest) (string, error) { return "", fail }, apply) == nil || rows()[0] != old {
		t.Fatal("probe failure")
	}
	calls := 0
	if a.Run(1, ok, func() error {
		calls++
		if calls == 1 {
			return fail
		}
		return nil
	}) == nil || calls != 2 || rows()[0] != old {
		t.Fatal("rollback", calls)
	}
	if err := a.Run(1, ok, apply); err != nil {
		t.Fatal(err)
	}
	old.Session = a.Next
	if rows()[0] != old || a.Run(1, ok, apply) == nil {
		t.Fatal("identity or stale write")
	}
	r.Label = "Generic"
	r.Provider = "generic"
	r.Protocol = "http"
	if _, e := r.Create(1, nil); e != nil {
		t.Fatal(e)
	}
	if rows()[0].Session != "" {
		t.Fatal("provider override ignored")
	}
	a.Node = rows()[0].NodeID
	if a.Run(1, ok, apply) == nil {
		t.Fatal("generic updated")
	}
	r.Provider = "iproyal"
	r.Host = "example.org"
	if r.valid() {
		t.Fatal("accepted other provider")
	}
}

func TestRoyalDeleteDuringProbe(t *testing.T) {
	for _, next := range []string{"", "Next1234"} {
		t.Run("session-"+next, func(t *testing.T) {
			setupBulkDB(t)
			r := sampleRelay(1)
			r.Host, r.Port, r.Provider, r.Protocol = "geo.iproyal.com", 12321, "iproyal", "http"
			r.Password = "mock_country-my_session-Test1234_lifetime-30m"
			if _, err := r.Create(1, nil); err != nil {
				t.Fatal(err)
			}
			n := studioRequest(t, StudioRequest{}).Nodes[0]
			a := RoyalAction{Node: n.ID, Current: n.RoyalSession, Next: next}
			err := a.Run(1, func(RelayRequest) (string, error) {
				// Another admin deletes the node before the measurement returns.
				studioRequest(t, StudioRequest{Action: "delete", ID: n.ID, DisableFirst: true})
				return "192.0.2.5", nil
			}, func() error {
				t.Fatal("applied an obsolete session")
				return nil
			})
			if !errors.Is(err, errRoyal) || len(studioRequest(t, StudioRequest{}).Nodes) != 0 {
				t.Fatal("late result accepted after deletion", err)
			}
		})
	}
}

func TestRoyalMeasuredExit(t *testing.T) {
	for _, protocol := range []string{"vless", "shadowsocks"} {
		t.Run(protocol, func(t *testing.T) {
			setupBulkDB(t)
			r := sampleRelay(1)
			r.Inbound = protocol
			r.Host, r.Port, r.Provider = "geo.iproyal.com", 12321, "iproyal"
			r.Password = "test_country-my_session-ABCD1234_lifetime-30m"
			if _, err := r.Create(1, nil); err != nil {
				t.Fatal(err)
			}
			if _, err := sampleRelay(2).Create(1, nil); err != nil {
				t.Fatal(err)
			}
			v := studioSelectAll(t)
			n := v.Nodes[0]
			action := RoyalAction{Node: n.ID, Current: "ABCD1234"}
			read := func() studioItem {
				t.Helper()
				rows := studioRequest(t, StudioRequest{}).Nodes
				if len(rows) != 2 || rows[0].ID != n.ID || rows[1].IP != "" {
					t.Fatal("wrong row updated")
				}
				return rows[0]
			}
			probe := func(ip string) func(RelayRequest) (string, error) {
				return func(RelayRequest) (string, error) { return ip, nil }
			}
			mockReady(t, n)
			if e := action.Run(1, probe("192.0.2.2"), nil); e != nil {
				t.Fatal(e)
			}
			if row := read(); row.Checked == "" || row.Resolver == "" || row.fp != n.fp {
				t.Fatal("same IP erased DNS")
			}
			if e := action.Run(1, probe("198.51.100.1"), nil); e != nil {
				t.Fatal(e)
			}
			changed := read()
			if changed.IP != "198.51.100.1" || changed.Checked != "" || changed.Resolver != "" || changed.fp == n.fp {
				t.Fatal("new IP must replace old IP without reusing old DNS")
			}
			feed, e := StudioSnapshotFor(v.Token, true, "vless,ss")
			if e != nil || feed.(map[string]any)["nodes"].([]studioRow)[0].IP != changed.IP {
				t.Fatal("subscription has stale exit")
			}
			if storeObservation(1, n, Observation{IP: "192.0.2.2", Fingerprint: n.fp}) == nil {
				t.Fatal("accepted an old full check")
			}
			if e := action.Run(1, probe("bad"), nil); e == nil || read().IP != changed.IP {
				t.Fatal("bad IP replaced known exit")
			}
			if err := storeObservation(1, changed, Observation{IP: changed.IP, Resolver: "192.0.2.3", ResolverCountry: "CN", Fingerprint: changed.fp, Checked: "2026-01-02T00:00:00Z"}); err != nil {
				t.Fatal(err)
			}
			action.Next = "NewIP123"
			calls := 0
			if e := action.Run(1, probe("198.51.100.2"), func() error {
				calls++
				if calls == 1 {
					return errors.New("failed")
				}
				return nil
			}); e == nil || calls != 2 || read().IP != changed.IP || read().Resolver == "" {
				t.Fatal("failed switch changed measurement")
			}
			if e := action.Run(1, probe(changed.IP), func() error { return nil }); e != nil {
				t.Fatal(e)
			}
			if row := read(); row.IP != changed.IP || row.Resolver != "" || row.PausedAt == "" || row.fp == changed.fp {
				t.Fatal("switch did not invalidate DNS or wrongly cleared suspension")
			}
			action.Next = ""
			if e := action.Run(1, probe("198.51.100.3"), nil); e == nil || read().IP != changed.IP {
				t.Fatal("stale session updated exit")
			}
		})
	}
}

func TestRoyalIPDunarRotation(t *testing.T) {
	for _, tt := range []struct {
		in, proto, host, provider string
		disabled                  bool
	}{
		{"shadowsocks", "socks", "gate.ipdunar.com", "ipdunar", true},
		{"vless", "socks5h", "as.ipdunar.com", "", false},
		{"shadowsocks", "socks5h", "gate.ipdunar.com", "ipdunar", false},
		{"vless", "socks", "as.ipdunar.com", "ipdunar", true},
	} {
		t.Run(tt.in+"-"+tt.proto, func(t *testing.T) {
			setupBulkDB(t)
			r := sampleRelay(1)
			r.Host, r.Port, r.Protocol, r.Provider, r.Inbound = tt.host, 7777, tt.proto, tt.provider, tt.in
			r.Username = "ipdunar_demo-type-mob-region-any-session-test1234-sesstime-30"
			r.Password = "not-a-password_session-test1234"
			if _, err := r.Create(1, nil); err != nil {
				t.Fatal(err)
			}
			n := studioSelectAll(t).Nodes[0]
			if tt.disabled {
				if err := studioDB().Model(&model.Inbound{}).Where("id = ?", n.InboundID).Update("enable", false).Error; err != nil {
					t.Fatal(err)
				}
			}
			read := func() RelaySummary {
				t.Helper()
				v, err := ReadRelays(1, 0)
				if err != nil {
					t.Fatal(err)
				}
				row := v.([]RelaySummary)[0]
				if row.Enabled == tt.disabled || row.Session != "" || row.IPDunarRef == "" || row.Protocol != tt.proto || row.NodeID != n.ID {
					t.Fatal("node identity/status or action missing")
				}
				return row
			}
			old := read()
			if old.IPDunarRef != n.RoyalSession || strings.Contains(string(mustJSON(t, old)), "test1234") {
				t.Fatal("wrong or exposed revision")
			}
			if d := studioDynamicStatus(n, model.StudioGrant{Enabled: true, Scope: "all"}, true); d == nil || strings.Contains(string(mustJSON(t, d)), old.IPDunarRef) {
				t.Fatal("missing capability or exposed administrative revision")
			}
			if studioDynamicStatus(n, model.StudioGrant{Enabled: true, Scope: "selected", Filter: "another-node"}, true) != nil {
				t.Fatal("capability exposed outside granted nodes")
			}
			a := RoyalAction{Node: n.ID, Current: old.IPDunarRef}
			if err := a.Run(1, func(in RelayRequest) (string, error) {
				if in.Username != r.Username || in.Password != r.Password {
					t.Fatal("check changed credentials")
				}
				return "192.0.2.1", nil
			}, nil); err != nil || read() != old {
				t.Fatal("test current", err)
			}
			const wantUser = "ipdunar_demo-type-mob-region-any-session-next1234-sesstime-30"
			probe := func(in RelayRequest) (string, error) {
				if in.Username != wantUser || in.Password != r.Password || in.Host != r.Host || in.Protocol != r.Protocol || in.Port != r.Port || in.Country != r.Country {
					t.Fatal("changed a non-session field")
				}
				return "198.51.100.7", nil
			}
			bad := func(RelayRequest) (string, error) { t.Fatal("unauthorized probe"); return "", nil }
			apply := func() error {
				if !relayApplying(n.InboundID) {
					t.Fatal("switch not protected")
				}
				return nil
			}
			for _, id := range []string{"bad", "abcd-555", "test1234", "TEST1234", "long-1234"} {
				a.Next = id
				if a.Run(1, bad, apply) == nil {
					t.Fatal("invalid session")
				}
			}
			a.Next = "next1234"
			if a.Run(2, bad, apply) == nil {
				t.Fatal("foreign owner")
			}
			offline := errors.New("offline")
			if a.Run(1, func(RelayRequest) (string, error) { return "", offline }, apply) == nil || read() != old {
				t.Fatal("changed after failed test")
			}
			calls := 0
			if a.Run(1, probe, func() error {
				calls++
				if calls == 1 {
					return offline
				}
				return apply()
			}) == nil || calls != 2 || read() != old {
				t.Fatal("reload rollback failed")
			}
			if err := a.Run(1, probe, apply); err != nil {
				t.Fatal(err)
			}
			now := read()
			if now.IPDunarRef == old.IPDunarRef || now.Port != old.Port || now.ID != old.ID || a.Run(1, bad, apply) == nil {
				t.Fatal("stale revision or identity")
			}
			saved, err := ReadRelayProxy(1, n.ID)
			if err != nil || saved.Username != wantUser || saved.Password != r.Password || saved.Provider != r.Provider || saved.Protocol != r.Protocol {
				t.Fatal("incorrect persisted credentials", err)
			}
			after := studioRequest(t, StudioRequest{}).Nodes[0]
			if after.IP != "198.51.100.7" || after.RoyalSession != now.IPDunarRef || after.RoyalMinutes != 30 || after.RoyalExpiresAt <= 0 || after.Enabled == tt.disabled {
				t.Fatal("incorrect measured IP, countdown or enabled status")
			}
		})
	}
}

func TestRoyalIPDunarLifetime(t *testing.T) {
	r := sampleRelay(1)
	r.Host, r.Port, r.Provider = "gate.ipdunar.com", 7777, "ipdunar"
	r.Username = "ipdunar_demo-region-my-session-1234ABCD-sesstime-30"
	next := r
	next.Username = strings.Replace(r.Username, "-30", "-15", 1)
	if !r.onlyRoyalLifetimeChanged(next) || next.royalMinutes() != 15 || next.IPDunarRef() != r.IPDunarRef() {
		t.Fatal("duration changed session")
	}
	next.Password += "x"
	if r.onlyRoyalLifetimeChanged(next) || next.IPDunarRef() == r.IPDunarRef() {
		t.Fatal("failed to invalidate revision")
	}
	for _, line := range []*StudioLine{{RelayProvider: "generic"}, {RelayProvider: "iproyal"}, {IPTypeOverride: "static"}} {
		if r.providerSession(line) != "" {
			t.Fatal("override ignored")
		}
	}
}
