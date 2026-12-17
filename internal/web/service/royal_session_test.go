package service

import (
	"encoding/json"
	"errors"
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
