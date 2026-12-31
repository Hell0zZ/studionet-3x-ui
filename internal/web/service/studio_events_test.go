package service

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/ipquality"
	"gorm.io/gorm"
)

const eventProtocols = "vless,ss"
const eventFeatures = "dynamic-ip-v1"

func watchTest(t *testing.T, token, protocols, features string) *StudioWatch {
	t.Helper()
	w, e := WatchStudio(token, protocols, features)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(w.Close)
	if w.Ready != eventRevision(t, "ready", token, protocols, features) {
		t.Fatal("ready differs from the negotiated GET")
	}
	return w
}
func eventRevision(t *testing.T, kind, token, protocols, features string) StudioEvent {
	t.Helper()
	val, err := StudioSnapshotWithFeatures(token, new(XrayService).IsXrayRunning(), protocols, features)
	if err != nil {
		t.Fatal(err)
	}
	v := val.(map[string]any)
	return StudioEvent{Type: kind, ServerID: v["server_id"].(string), Revision: v["revision"].(string)}
}
func nextSignal(t *testing.T, w *StudioWatch) StudioEvent {
	t.Helper()
	select {
	case e, ok := <-w.Events:
		if !ok {
			t.Fatal("event stream closed unexpectedly")
		}
		return e
	case <-time.After(4 * time.Second):
		t.Fatal("missing event")
	}
	return StudioEvent{}
}
func expectChange(t *testing.T, w *StudioWatch, token string) {
	t.Helper()
	got := nextSignal(t, w)
	if got != eventRevision(t, "changed", token, eventProtocols, eventFeatures) {
		t.Fatal("changed differs from GET", got)
	}
}
func expectQuiet(t *testing.T, w *StudioWatch) {
	t.Helper()
	select {
	case e := <-w.Events:
		t.Fatalf("unexpected event %+v", e)
	case <-time.After(2 * studioEventDelay):
	}
}
func TestStudioEventsIsolation(t *testing.T) {
	setupBulkDB(t)
	for i := 1; i <= 2; i++ {
		if _, err := sampleRelay(i).Create(1, nil); err != nil {
			t.Fatal(err)
		}
	}
	view := studioRequest(t, StudioRequest{Action: "entry", Entry: "edge.example.org"})
	a := studioRequest(t, StudioRequest{Action: "create", Name: "A", Scope: "selected", Filter: view.Nodes[0].ID})
	b := studioRequest(t, StudioRequest{Action: "create", Name: "B", Scope: "selected", Filter: view.Nodes[1].ID})
	wa := watchTest(t, a.Token, eventProtocols, eventFeatures)
	wb := watchTest(t, b.Token, eventProtocols, eventFeatures)
	all := studioRequest(t, StudioRequest{Action: "create", Name: "All", Scope: "all_nodes"})
	wc := watchTest(t, all.Token, eventProtocols, eventFeatures)
	legacy := watchTest(t, all.Token, "", "")
	studioRequest(t, StudioRequest{Action: "line", ID: view.Nodes[0].ID, Name: "Renamed", Country: "TH"})
	expectChange(t, wa, a.Token)
	expectChange(t, wc, all.Token)
	nextSignal(t, legacy)
	expectQuiet(t, wb)
	// A failed transaction and an unrelated write must not produce a change.
	rejectGrantRequest(t, 1, StudioRequest{Action: "rename", Name: "A", ID: wb.Ready.ServerID})
	InvalidateSubData()
	expectQuiet(t, wb)
	shared := view.Nodes[0]
	studioRequest(t, StudioRequest{Action: "assign", Name: "B", ID: wb.Ready.ServerID, Scope: "selected", Filter: shared.ID})
	expectChange(t, wb, b.Token)
	expectQuiet(t, wa)
	if _, err := new(InboundService).SetPanelInboundEnable(shared.InboundID, false); err != nil {
		t.Fatal(err)
	}
	expectChange(t, wa, a.Token)
	expectChange(t, wb, b.Token)
	expectChange(t, wc, all.Token)
	nextSignal(t, legacy)
	// Only the full SS-capable profile should see a new SS node.
	ss := sampleRelay(3)
	ss.Inbound = "shadowsocks"
	if _, err := ss.Create(1, nil); err != nil {
		t.Fatal(err)
	}
	expectChange(t, wc, all.Token)
	expectQuiet(t, legacy)
	expectQuiet(t, wb)
	studioRequest(t, StudioRequest{Action: "delete", ID: shared.ID})
	expectChange(t, wa, a.Token)
	expectChange(t, wb, b.Token)
	expectChange(t, wc, all.Token)
}

func TestStudioEventsTerminal(t *testing.T) {
	for _, action := range []string{"disable", "toggle", "rotate", "revoke"} {
		t.Run(action, func(t *testing.T) {
			setupBulkDB(t)
			a := studioRequest(t, StudioRequest{Action: "create", Name: "A", Scope: "all_nodes", Entry: "edge.example.org"})
			wa := watchTest(t, a.Token, eventProtocols, eventFeatures)
			old := watchTest(t, a.Token, "", "")
			id := wa.Ready.ServerID
			studioRequest(t, StudioRequest{Action: "rename", ID: id, Name: "pending"})
			time.Sleep(2 * studioEventDelay)
			v := studioRequest(t, StudioRequest{Action: action, ID: id})
			if action == "rotate" {
				watchTest(t, v.Token, eventProtocols, eventFeatures)
			}
			if _, err := WatchStudio(a.Token, eventProtocols, eventFeatures); !errors.Is(err, ErrStudioAuth) {
				t.Fatal("stale handshake accepted", err)
			}
			if action == "disable" || action == "toggle" {
				studioRequest(t, StudioRequest{Action: "enable", ID: id})
				watchTest(t, a.Token, eventProtocols, eventFeatures)
			}
			for _, w := range []*StudioWatch{wa, old} {
				if e := nextSignal(t, w); e != (StudioEvent{Type: "revoked", ServerID: id}) {
					t.Fatal("missed revocation", e)
				}
				if _, ok := <-w.Events; ok {
					t.Fatal("post-revocation message")
				}
				w.Close()
			}
		})
	}
}

func TestStudioEventsExit(t *testing.T) {
	for _, provider := range []string{"iproyal", "ipdunar"} {
		t.Run(provider, func(t *testing.T) {
			_, v := dynamicFixtureProvider(t, "shadowsocks", provider)
			w := watchTest(t, v.Token, eventProtocols, eventFeatures)
			blind := watchTest(t, v.Token, eventProtocols, "")
			node := v.Nodes[0]
			req := StudioDynamicRequest{ServerID: w.Ready.ServerID, NodeID: node.ID, Action: "rotate", Version: dynamicRow(t, v.Token).Dynamic.Version}
			_, err := req.Run(v.Token, true, func(_ int, r RelayRequest) (string, *ipquality.Report, error) {
				ip := "198.51.100.9"
				return ip, royalTestReport(ip, r.Country), nil
			}, func() error { return nil })
			if err != nil {
				t.Fatal(err)
			}
			expectChange(t, w, v.Token)
			if nextSignal(t, blind) != eventRevision(t, "changed", v.Token, eventProtocols, "") {
				t.Fatal("exit-only revision mismatch")
			}
			off := false
			if _, err = RoyalQualityEnabled(1, &off); err != nil {
				t.Fatal(err)
			}
			expectChange(t, w, v.Token)
			expectQuiet(t, blind)
			n := studioRequest(t, StudioRequest{}).Nodes[0]
			if err = storeObservation(1, n, Observation{Fingerprint: n.fp, IP: "192.0.2.88", Resolver: "192.0.2.9", ResolverCountry: "CN", Checked: time.Now().UTC().Format(time.RFC3339)}); err != nil {
				t.Fatal(err)
			}
			expectChange(t, w, v.Token)
			if dynamicRow(t, v.Token).BlockReason != "dns_cn" {
				t.Fatal("missing DNS pause")
			}
		})
	}
}

func TestStudioEventsOneShotExpiry(t *testing.T) {
	r, v := dynamicFixture(t, "vless")
	w := watchTest(t, v.Token, eventProtocols, eventFeatures)
	action := RoyalAction{Node: v.Nodes[0].ID, Current: r.RoyalSession()}
	if err := action.RunWithQuality(1, func(RelayRequest) (string, *ipquality.Report, error) {
		ip := "198.51.100.29"
		q := royalTestReport(ip, r.Country)
		// Unlike a valid report, an unavailable report can expire before the lease.
		q.Unavailable = true
		q.ExpiresAt = time.Now().Add(time.Second)
		return ip, q, nil
	}, nil); err != nil {
		t.Fatal(err)
	}
	expectChange(t, w, v.Token)
	expectChange(t, w, v.Token)
	if dynamicRow(t, v.Token).Dynamic.QualityResult != "expired" {
		t.Fatal("expiration not reflected")
	}
	expectQuiet(t, w)
}

func TestStudioEventsIdleAndFanout(t *testing.T) {
	setupBulkDB(t)
	v := studioRequest(t, StudioRequest{Action: "create", Name: "Batch", Scope: "all_nodes", Entry: "edge.example.org"})
	var clients []*StudioWatch
	for range maxGrantWatches {
		clients = append(clients, watchTest(t, v.Token, eventProtocols, eventFeatures))
	}
	if _, err := WatchStudio(v.Token, "", ""); !errors.Is(err, ErrStudioWatchLimit) {
		t.Fatal("bypassed limit using different profile")
	}
	var reads atomic.Int32
	db := studioDB()
	if err := db.Callback().Query().Before("gorm:query").Register("test:watch-queries", func(*gorm.DB) { reads.Add(1) }); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Callback().Query().Remove("test:watch-queries") })
	expectQuiet(t, clients[0])
	if reads.Load() != 0 {
		t.Fatal("idle stream queried database")
	}
	eventRevision(t, "changed", v.Token, eventProtocols, eventFeatures)
	one := reads.Swap(0)
	for range 100 {
		InvalidateStudioEvents()
	}
	expectQuiet(t, clients[0])
	if count := reads.Load(); one == 0 || count != one {
		t.Fatalf("100 invalidations, %d clients: %d reads; one snapshot: %d", len(clients), count, one)
	}
	t.Logf("Idle 0 SQL; 100 mutations coalesced, %d sockets shared one snapshot (%d SQL reads)", len(clients), one)
	// A stalled reader must not hold the subscription lock or accumulate messages.
	for i := range 3 {
		studioRequest(t, StudioRequest{Action: "rename", ID: clients[0].Ready.ServerID, Name: fmt.Sprintf("change%d", i)})
		expectChange(t, clients[0], v.Token)
	}
	var wg sync.WaitGroup
	for _, w := range clients[1:] {
		expectChange(t, w, v.Token)
		wg.Go(func() { w.Close(); w.Close() })
	}
	wg.Wait()
	if err := pauseDatabaseWork(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer resumeDatabaseWork()
	if _, ok := <-clients[0].Events; ok {
		t.Fatal("restore left watch open")
	}
}
