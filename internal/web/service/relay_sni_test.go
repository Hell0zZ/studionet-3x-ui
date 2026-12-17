package service

import (
	"encoding/json"
	"errors"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"testing"
)

func TestRelaySNIChange(t *testing.T) {
	setupBulkDB(t)
	r := RelayRequest{Protocol: "socks", Country: "MY", Label: "SNI001", Username: "demo", Password: "demo", Host: "example.org", Port: 1080}
	c, e := r.Create(1, nil)
	if e != nil || c.SNI != "www.apple.com" {
		t.Fatal("Apple default", e)
	}
	read := func() RelaySummary {
		v, e := ReadRelays(1, 0)
		if e != nil {
			t.Fatal(e)
		}
		return v.([]RelaySummary)[0]
	}
	row := read()
	a := RelaySNIChange{Node: row.NodeID, Current: c.SNI, Next: "www.intel.com"}
	if a.Apply(2, nil) == nil {
		t.Fatal("foreign owner")
	}
	invalid := a
	invalid.Next = "example.com"
	if invalid.Apply(1, nil) == nil {
		t.Fatal("unlisted")
	}
	calls := 0
	if a.Apply(1, func() error {
		calls++
		if calls == 1 {
			return errors.New("mock failure")
		}
		return nil
	}) == nil || calls != 2 || read() != row {
		t.Fatal("rollback failed")
	}
	if e := a.Apply(1, func() error { return nil }); e != nil {
		t.Fatal(e)
	}
	if a.Apply(1, nil) == nil {
		t.Fatal("stale update")
	}
	row.SNI = a.Next
	if row != read() {
		t.Fatal("unexpected change")
	}
	var in model.Inbound
	if studioDB().First(&in, row.ID).Error != nil {
		t.Fatal("read")
	}
	var stream struct {
		RealitySettings struct {
			Target   string
			Settings struct{ ServerName string }
		}
	}
	if json.Unmarshal([]byte(in.StreamSettings), &stream) != nil || stream.RealitySettings.Target != a.Next+":443" || stream.RealitySettings.Settings.ServerName != a.Next {
		t.Fatal("inconsistent SNI")
	}
	c.SNI = a.Next
	// The admin response includes the outbound IP type. The inbound alone
	// contains only the connection credentials and cannot supply that type.
	if detail, err := ReadRelays(1, row.ID); err != nil || c.IPType != "dynamic" || detail != *c {
		t.Fatal("unexpected relay detail after SNI change")
	}
	expected := *c
	expected.IPType = ""
	if cred, err := studioCredentials(in); err != nil || cred != expected {
		t.Fatal("credentials changed")
	}
}
