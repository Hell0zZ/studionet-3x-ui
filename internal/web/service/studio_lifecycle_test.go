package service

import (
	"errors"
	"github.com/mhsanaei/3x-ui/v3/internal/xray"
	"testing"
)

func TestStudioManagedLifecycle(t *testing.T) {
	setupBulkDB(t)
	r := sampleRelay(1)
	if _, err := r.Create(1, nil); err != nil {
		t.Fatal(err)
	}
	n := studioRequest(t, StudioRequest{}).Nodes[0]
	s := new(InboundService)
	in, err := s.GetInbound(n.InboundID)
	if err != nil {
		t.Fatal(err)
	}
	in.Tag = "renamed"
	if _, _, err = s.UpdateInbound(in); !errors.Is(err, errManagedRelay) {
		t.Fatalf("generic edit: %v", err)
	}
	if _, err = s.DelInbound(in.Id); !errors.Is(err, errManagedRelay) {
		t.Fatalf("generic delete: %v", err)
	}
	db := studioDB()
	if err = db.Exec("CREATE TRIGGER simulate_disk_full BEFORE UPDATE ON studio_profiles BEGIN SELECT RAISE(FAIL,'fixture'); END").Error; err != nil {
		t.Fatal(err)
	}
	if _, err = s.SetInboundEnable(in.Id, false); err == nil {
		t.Fatal("ignored write failure")
	}
	if err = db.Exec("DROP TRIGGER simulate_disk_full").Error; err != nil {
		t.Fatal(err)
	}
	if current, err := s.GetInbound(in.Id); err != nil || !current.Enable || current.Tag == "renamed" {
		t.Fatal("inbound changed after failed write")
	}
	for _, v := range []bool{false, true} {
		if restart, err := s.SetInboundEnable(in.Id, v); err != nil || !restart {
			t.Fatal(v, err)
		}
	}
	if storeObservation(1, n, Observation{Fingerprint: n.fp}) == nil {
		t.Fatal("accepted a stale check")
	}
	if _, err = s.SetInboundEnable(in.Id, false); err != nil {
		t.Fatal(err)
	}
	if len(studioRequest(t, StudioRequest{Action: "delete", ID: n.ID}).Nodes) != 0 {
		t.Fatal("orphan")
	}
	if _, err := r.Create(1, nil); err != nil {
		t.Fatal("recreate", err)
	}
}

func TestStudioPendingLifecycle(t *testing.T) {
	setupBulkDB(t)
	calls := 0
	r := sampleRelay(2)
	_, err := r.Create(1, func() error {
		calls++
		if calls != 1 {
			return nil
		}
		n := studioRequest(t, StudioRequest{}).Nodes[0]
		if _, e := StudioAdmin(1, StudioRequest{Action: "line", Name: "pending", Country: "TH", ID: n.ID}); e == nil {
			t.Fatal("edited during apply")
		}
		if _, e := new(InboundService).SetPanelInboundEnable(n.InboundID, false); !errors.Is(e, errRelayPending) {
			t.Fatal("toggled during apply")
		}
		svc := new(SettingService)
		raw, e := svc.GetXrayConfigTemplate()
		if e != nil || !errors.Is(svc.saveSetting("xrayTemplateConfig", raw), errRelayPending) {
			t.Fatal("rewrote template during apply")
		}
		return errors.New("fixture")
	})
	if err == nil || calls != 2 || len(studioRequest(t, StudioRequest{}).Nodes) != 0 {
		t.Fatal("incomplete rollback", calls, err)
	}
	if _, err := r.Create(1, nil); err != nil {
		t.Fatal("recreate after rollback", err)
	}
}

func TestStudioRestartBarrier(t *testing.T) {
	cfg := &xray.Config{InboundConfigs: []xray.InboundConfig{{Tag: "in-relay-test"}}}
	plain := &xray.Config{}
	diff := &xray.HotDiff{RemovedInboundTags: []string{"in-relay-test"}}
	if !studioRequiresRestart(plain, cfg, diff) || !studioRequiresRestart(cfg, plain, diff) || studioRequiresRestart(plain, plain, diff) || studioRequiresRestart(cfg, cfg, &xray.HotDiff{}) {
		t.Fatal("unsafe hot apply barrier")
	}
}
