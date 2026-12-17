package service

import (
	"errors"
	"io"
	"net"
	"os"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/xray"
)

func cutoffFixture(t *testing.T) studioView {
	t.Helper()
	v := studioTestServer(t, 1, 1)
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
	t.Cleanup(closeStudioGates)
	return v
}

func cutoffStream(t *testing.T, g *studioGate, allowed bool) net.Conn {
	t.Helper()
	local, peer := net.Pipe()
	t.Cleanup(func() { g.release(local); peer.Close() })
	if g.track(local) != allowed {
		t.Fatalf("expected gate admission %v", allowed)
	}
	return peer
}

func TestStudioCutoffRetainsGate(t *testing.T) {
	v := cutoffFixture(t)
	n, sibling := v.Nodes[0], v.Nodes[1]
	g := gates[n.ID]
	old := cutoffStream(t, g, true)
	other := cutoffStream(t, gates[sibling.ID], true)
	s := new(InboundService)
	toggle := func(enable bool) {
		t.Helper()
		if restart, err := s.SetPanelInboundEnable(n.InboundID, enable); err != nil || restart {
			t.Fatalf("enable=%v restart=%v error=%v", enable, restart, err)
		}
	}
	db := studioDB()
	if err := db.Exec("CREATE TRIGGER cutoff_failure BEFORE UPDATE ON studio_profiles BEGIN SELECT RAISE(FAIL,'test'); END").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetPanelInboundEnable(n.InboundID, false); err == nil {
		t.Fatal("ignored failed transaction")
	}
	if err := db.Exec("DROP TRIGGER cutoff_failure").Error; err != nil {
		t.Fatal(err)
	}
	if err := old.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal("failed transaction closed the stream")
	}
	toggle(false)
	if _, err := old.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Fatalf("existing stream not closed: %v", err)
	}
	cutoffStream(t, g, false)
	if row := snapshotRows(t, v.Token)[0]; row.Enabled || row.Connection != nil {
		t.Fatal("published disabled node")
	}
	toggle(true)
	if gates[n.ID] != g {
		t.Fatal("replaced a retained listener")
	}
	cutoffStream(t, g, true)
	n = studioRequest(t, StudioRequest{}).Nodes[0]
	if err := storeObservation(1, n, Observation{Fingerprint: n.fp, Resolver: "192.0.2.2", ResolverCountry: "CN"}); err != nil {
		t.Fatal(err)
	}
	toggle(false)
	toggle(true)
	cutoffStream(t, g, false)
	if row := snapshotRows(t, v.Token)[0]; !row.Enabled || row.Health != "paused" || row.Connection != nil {
		t.Fatal("manual switch cleared a DNS block")
	}
	mockReady(t, studioRequest(t, StudioRequest{}).Nodes[0])
	cutoffStream(t, g, true)
	toggle(false)
	studioRequest(t, StudioRequest{Action: "delete", ID: n.ID})
	cutoffStream(t, g, false)
	if err := other.SetDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal("unrelated connection was interrupted")
	}
	if rows := snapshotRows(t, v.Token); len(rows) != 1 || rows[0].ID != sibling.ID || rows[0].Connection == nil {
		t.Fatal("unrelated subscription changed")
	}
}

func TestStudioCutoffRejectsStaleConfiguration(t *testing.T) {
	n := cutoffFixture(t).Nodes[0]
	s := new(InboundService)
	if restart, err := s.SetInboundEnable(n.InboundID, false); err != nil || restart {
		t.Fatalf("disable: restart=%v error=%v", restart, err)
	}
	b, err := studioBindingFor(studioDB(), n.InboundID)
	if err != nil {
		t.Fatal(err)
	}
	// An independently disabled client must not become available when
	// the operator turns its parent inbound back on.
	if err := studioDB().Model(&model.ClientRecord{}).Where("email = ?", b.Email).Update("enable", false).Error; err != nil {
		t.Fatal(err)
	}
	if restart, err := s.SetInboundEnable(n.InboundID, true); err != nil || !restart {
		t.Fatalf("stale listener: restart=%v error=%v", restart, err)
	}
	cutoffStream(t, gates[n.ID], false)
}

func TestStudioCutoffConcurrentSwitches(t *testing.T) {
	n := cutoffFixture(t).Nodes[0]
	s := new(InboundService)
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Go(func() {
			if restart, err := s.SetInboundEnable(n.InboundID, i%2 == 0); err != nil || restart {
				t.Errorf("concurrent switch: restart=%v error=%v", restart, err)
			}
		})
	}
	wg.Wait()
	in, err := s.GetInbound(n.InboundID)
	if err != nil {
		t.Fatal(err)
	}
	cutoffStream(t, gates[n.ID], in.Enable)
}

func TestStudioCutoffStartsMissingGateOnlyOnce(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake core is a shell script")
	}
	n := studioTestServer(t, 1).Nodes[0]
	if err := studioDB().Model(&model.Inbound{}).Where("id = ?", n.InboundID).Update("listen", "127.0.0.1").Error; err != nil {
		t.Fatal(err)
	}
	t.Setenv("XUI_BIN_FOLDER", t.TempDir())
	t.Setenv("XUI_LOG_FOLDER", t.TempDir())
	if err := os.WriteFile(xray.GetBinaryPath(), []byte(fakeXrayCore("26.10.21", true)), 0o755); err != nil {
		t.Fatal(err)
	}
	useFreeXrayAPIPort(t)
	restore := SetXrayProcessForTest(nil)
	stopped := isManuallyStopped.Swap(false)
	pending := pendingXrayRestart.Swap(nil)
	t.Cleanup(func() {
		if p := currentXrayProcess(); p != nil {
			_ = p.Stop()
		}
		closeStudioGates()
		restore()
		isManuallyStopped.Store(stopped)
		pendingXrayRestart.Store(pending)
	})
	toggle := func(enable bool) {
		t.Helper()
		if restart, err := new(InboundService).SetPanelInboundEnable(n.InboundID, enable); restart || err != nil {
			t.Fatalf("enable=%v restart=%v error=%v", enable, restart, err)
		}
	}
	toggle(false)
	if currentXrayProcess() != nil {
		t.Fatal("disable started Xray")
	}
	toggle(true)
	p := currentXrayProcess()
	if p == nil || !p.IsRunning() || gates[n.ID] == nil {
		t.Fatal("first enable did not start Xray and its public listener")
	}
	toggle(false)
	toggle(true)
	cutoffStream(t, gates[n.ID], true)
	toggle(false)
	studioRequest(t, StudioRequest{Action: "delete", ID: n.ID})
	if p != currentXrayProcess() || !p.IsRunning() || pendingXrayRestart.Load() != nil {
		t.Fatal("managed switch or deletion triggered a global restart")
	}
}
