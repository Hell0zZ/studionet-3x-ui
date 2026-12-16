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
	ok := func(req RelayRequest) error {
		count++
		if req.Password != "private_country-my_session-abcd9999_lifetime-30m_streaming-1" {
			t.Fatal("other fields changed")
		}
		return nil
	}
	apply := func() error { return nil }
	preview := a
	preview.Preview = true
	if e := preview.Run(1, ok, func() error { t.Fatal("preview applied"); return nil }); e != nil || rows()[0] != old {
		t.Fatal("preview changed node")
	}
	count = 0
	fail := errors.New("offline")
	if a.Run(2, ok, apply) == nil || count != 0 {
		t.Fatal("foreign access")
	}
	if a.Run(1, func(RelayRequest) error { return fail }, apply) == nil || rows()[0] != old {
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
