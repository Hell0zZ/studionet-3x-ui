package service

import (
	"testing"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

func TestStudioStaticDeleteSharedNode(t *testing.T) {
	testDeleteSharedNode(t, 0)
}

func TestStudioDynamicDeleteSharedNode(t *testing.T) {
	testDeleteSharedNode(t, 3)
}

func testDeleteSharedNode(t *testing.T, royalNode int) {
	t.Helper()
	for _, protocol := range []string{"vless", "ss"} {
		t.Run(protocol, func(t *testing.T) {
			f, server := newABFixture(t, protocol, royalNode)
			node := f.nodes[2]
			if !node.Enabled || (node.RoyalSession != "") != (royalNode == 3) {
				t.Fatal("incorrect shared relay type or state")
			}
			_, aToken := f.create("A", 1, 2, 3)
			f.start()
			_, bToken := f.create("B", 3, 4, 5)
			main := f.feed(server.Token, 1, 2, 3, 4, 5)
			a := f.feed(aToken, 1, 2, 3)
			b := f.feed(bToken, 3, 4, 5)
			shared := []*abStream{f.open(main[3], 3), f.open(a[3], 3), f.open(b[3], 3)}
			other := f.open(b[4], 4)

			req := StudioRequest{Action: "delete", ID: node.ID}
			rejectGrantRequest(t, 1, req)
			req.DisableFirst = true
			rejectGrantRequest(t, 2, req)

			// Fail a write inside the deletion, after the initial disable.
			db := studioDB()
			if err := db.Exec("CREATE TRIGGER fail_shared_delete BEFORE DELETE ON studio_accesses BEGIN SELECT RAISE(FAIL,'fixture'); END").Error; err != nil {
				t.Fatal(err)
			}
			if _, err := StudioAdmin(1, req); err == nil {
				t.Fatal("deletion with a failed access cleanup succeeded")
			}
			if err := db.Exec("DROP TRIGGER fail_shared_delete").Error; err != nil {
				t.Fatal(err)
			}
			if got := studioRequest(t, StudioRequest{}).Nodes[2]; !got.Enabled || got.RoyalSession != node.RoyalSession {
				t.Fatal("failed deletion lost the current session or disabled the node")
			}
			if f.feed(server.Token, 1, 2, 3, 4, 5)[3] != main[3] || f.feed(aToken, 1, 2, 3)[3] != a[3] || f.feed(bToken, 3, 4, 5)[3] != b[3] {
				t.Fatal("failed deletion changed the shared node or its credentials")
			}
			for _, s := range shared {
				s.check(t)
			}
			shared = append(shared, f.open(a[3], 3))

			start := time.Now()
			studioRequest(t, req)
			abDisconnected(t, "delete enabled shared node", start, shared...)
			for _, old := range []RelayResult{main[3], a[3], b[3]} {
				f.reject(old)
			}
			other.check(t)
			f.feed(server.Token, 1, 2, 4, 5)
			if f.feed(aToken, 1, 2)[1] != a[1] || f.feed(bToken, 4, 5)[4] != b[4] {
				t.Fatal("deletion changed an unrelated subscription endpoint")
			}
			var count int64
			if err := db.Model(&model.StudioAccess{}).Where("node = ?", node.ID).Count(&count).Error; err != nil || count != 0 {
				t.Fatal("deleted node retained subscription credentials", err)
			}
			if p, err := getProfile(db, 1); err != nil || p.Lines[node.key] != nil {
				t.Fatal("deleted node retained profile data", err)
			}
			if node.RoyalSession != "" {
				a := RoyalAction{Node: node.ID, Current: node.RoyalSession}
				if _, _, _, err := a.read(db, 1); err != errRoyal {
					t.Fatal("deleted IPRoyal session remains accessible")
				}
			}
		})
	}
}

func TestStudioStaticDeleteDirectAndDisabledDynamic(t *testing.T) {
	setupBulkDB(t)
	direct := RelayRequest{Protocol: "direct"}
	if _, err := direct.Create(1, nil); err != nil {
		t.Fatal(err)
	}
	royal := sampleRelay(1)
	royal.Host, royal.Port, royal.Provider = "geo.iproyal.com", 12321, "iproyal"
	royal.Password = "mock_country-my_session-aBcD1234_lifetime-30m"
	if _, err := royal.Create(1, nil); err != nil {
		t.Fatal(err)
	}
	v := studioSelectAll(t)
	if len(v.Nodes) != 2 || v.Nodes[0].Kind != "server_direct" || v.Nodes[1].RoyalSession != "aBcD1234" {
		t.Fatal("expected direct and dynamic nodes")
	}
	dynamic := v.Nodes[1]
	rejectGrantRequest(t, 1, StudioRequest{Action: "delete", ID: dynamic.ID})
	studioRequest(t, StudioRequest{Action: "delete", ID: v.Nodes[0].ID, DisableFirst: true})
	rows := snapshotRows(t, v.Token)
	if len(rows) != 1 || rows[0].ID != dynamic.ID || !rows[0].Enabled || rows[0].Connection == nil {
		t.Fatal("expected only the original active dynamic node")
	}
	if _, err := direct.Create(1, nil); err != nil {
		t.Fatal("cannot recreate direct node after deletion", err)
	}
	if _, err := new(InboundService).SetPanelInboundEnable(dynamic.InboundID, false); err != nil {
		t.Fatal(err)
	}
	rejectGrantRequest(t, 1, StudioRequest{Action: "delete", ID: dynamic.ID, DisableFirst: true})
	studioRequest(t, StudioRequest{Action: "delete", ID: dynamic.ID})
}
