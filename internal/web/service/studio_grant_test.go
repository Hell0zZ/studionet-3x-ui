package service

import (
	"bytes"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

func studioSelectAll(t *testing.T) studioView {
	t.Helper()
	v := studioRequest(t, StudioRequest{Action: "entry", Entry: "edge.example.org"})
	var ids []string
	for _, n := range v.Nodes {
		ids = append(ids, n.ID)
	}
	return studioRequest(t, StudioRequest{Action: "create", Scope: "selected", Name: "All", Filter: strings.Join(ids, ",")})
}

func selectedGrant(t *testing.T, owner int, filter string) (id, token string) {
	t.Helper()
	v, err := StudioAdmin(owner, StudioRequest{Action: "create", Scope: "selected", Name: "Personal", Filter: filter})
	if err != nil || v.Token == "" {
		t.Fatalf("create personal grant: %v", err)
	}
	for _, g := range v.Grants {
		if g.Scope == "selected" && g.Filter == filter && g.Owner == owner {
			return g.ID, v.Token
		}
	}
	t.Fatal("missing personal grant")
	return "", ""
}

func rejectGrantRequest(t *testing.T, owner int, r StudioRequest) {
	t.Helper()
	v, err := StudioAdmin(owner, r)
	if err != errStudio || v.Token != "" || len(v.Grants) != 0 || len(v.Nodes) != 0 {
		t.Fatalf("owner %d: %s accepted an invalid grant request or returned private data", owner, r.Action)
	}
}

func namedStudioFeed(t *testing.T, token, id, name string) ([]studioRow, string) {
	t.Helper()
	feed, err := StudioSnapshot(token, true)
	if err != nil {
		t.Fatal(err)
	}
	data := feed.(map[string]any)
	rev, _ := data["revision"].(string)
	if id == "" || name == "" || rev == "" || data["server_id"] != id ||
		data["server_name"] != name || data["subscription_name"] != name {
		t.Fatal("unexpected subscription ID, name or revision")
	}
	return data["nodes"].([]studioRow), rev
}

func TestStudioFirstGrantEntry(t *testing.T) {
	setupBulkDB(t)
	if _, err := sampleRelay(1).Create(1, nil); err != nil {
		t.Fatal(err)
	}
	r := StudioRequest{Action: "create", Scope: "all_nodes", Name: "香港中转01-李明"}
	rejectGrantRequest(t, 1, r)
	r.Entry = "https://edge.example.org/path"
	rejectGrantRequest(t, 1, r)
	r.Entry = "edge.example.org"
	invalid := r
	invalid.Scope, invalid.Filter = "selected", "missing"
	rejectGrantRequest(t, 1, invalid)

	// Fail after creating the grant, when reserving the first node's port.
	db := studioDB()
	if err := db.Exec("CREATE TRIGGER fail_first_entry BEFORE INSERT ON studio_accesses BEGIN SELECT RAISE(FAIL,'fixture'); END").Error; err != nil {
		t.Fatal(err)
	}
	rejectGrantRequest(t, 1, r)
	if err := db.Exec("DROP TRIGGER fail_first_entry").Error; err != nil {
		t.Fatal(err)
	}
	if v := studioRequest(t, StudioRequest{}); v.Entry != "" || len(v.Grants) != 0 {
		t.Fatal("failed initial creation persisted the entry or a subscription")
	}
	a := studioRequest(t, r)
	if a.Entry != r.Entry || len(a.Grants) != 1 || len(a.Grants[0].Ports) != 1 {
		t.Fatal("first creation did not save the address and assign credentials together")
	}
	b := studioRequest(t, StudioRequest{Action: "create", Name: "香港中转01-张三", Scope: "selected", Filter: a.Nodes[0].ID, Entry: "changed.example.org"})
	if b.Entry != r.Entry || len(b.Grants) != 2 {
		t.Fatal("a subsequent create overwrote the stored entry")
	}
	for _, entry := range []string{r.Entry, "new.example.org"} {
		if entry != r.Entry {
			studioRequest(t, StudioRequest{Action: "entry", Entry: entry})
		}
		for _, token := range []string{a.Token, b.Token} {
			rows := snapshotRows(t, token)
			if len(rows) != 1 || rows[0].ID != a.Nodes[0].ID || rows[0].Connection["server"] != entry {
				t.Fatal("subscription did not use the saved public entry")
			}
		}
	}
}

func TestStudioServerSettingsNeverIssueSubscription(t *testing.T) {
	setupBulkDB(t)
	settings := StudioRequest{Action: "entry", Entry: "edge.example.org"}
	for _, r := range []StudioRequest{settings, {Action: "server"}, {Action: "saveServer", Entry: settings.Entry}} {
		v := studioRequest(t, r)
		if bytes.Contains(mustJSON(t, v), []byte(`"ServerName"`)) || v.Entry != settings.Entry || v.Token != "" || len(v.Grants) != 0 {
			t.Fatal("server settings implicitly authorized an empty or future feed")
		}
		rejectGrantRequest(t, 1, StudioRequest{Action: "link", ID: v.Server})
	}
	for _, request := range []RelayRequest{sampleRelay(1), {Protocol: "direct"}} {
		if _, err := request.Create(1, nil); err != nil {
			t.Fatal(err)
		}
	}
	v := studioSelectAll(t)
	if len(v.Grants) != 1 || v.Grants[0].ID == v.Server || len(v.Grants[0].Ports) != 2 {
		t.Fatal("selecting every node must create a single isolated subscription")
	}
	token, id := v.Token, v.Grants[0].ID
	before := snapshotRows(t, token)
	if len(before) != 2 || before[0].Connection["uuid"] == v.Nodes[0].credentials.UUID || before[1].Kind != "server_direct" {
		t.Fatal("select-all did not include the correct nodes with independent credentials")
	}
	if _, err := sampleRelay(3).Create(1, nil); err != nil {
		t.Fatal(err)
	}
	if saved := studioRequest(t, settings); saved.Token != "" || len(saved.Grants) != 1 || saved.Grants[0].ID != id || saved.Grants[0].Name != "All" {
		t.Fatal("saving the entry changed the subscription")
	}
	if !reflect.DeepEqual(before, snapshotRows(t, token)) {
		t.Fatal("select-all silently authorized a future node or replaced existing credentials")
	}
	studioRequest(t, StudioRequest{Action: "revoke", ID: id})
	if _, err := StudioSnapshot(token, true); err != ErrStudioAuth || len(studioRequest(t, settings).Grants) != 0 {
		t.Fatal("deleted subscription was recreated")
	}
}

func TestStudioLegacyServerGrantManagement(t *testing.T) {
	v := studioTestServer(t, 1, 2)
	before := snapshotRows(t, v.Token)
	if len(before) != 2 || studioRequest(t, StudioRequest{Action: "server"}).Token != "" {
		t.Fatal("legacy link changed or was disclosed on page load")
	}
	for _, action := range []string{"disable", "enable", "revoke"} {
		got := studioRequest(t, StudioRequest{Action: action, ID: v.Server})
		if got.Server != v.Server || got.Token != "" {
			t.Fatal("managing a legacy link changed the server identity or disclosed credentials")
		}
		if action == "enable" {
			if !reflect.DeepEqual(before, snapshotRows(t, v.Token)) {
				t.Fatal("unmodified legacy scope or bindings changed on re-enable")
			}
		} else if _, err := StudioSnapshot(v.Token, true); err != ErrStudioAuth {
			t.Fatalf("old token accepted after %s", action)
		}
	}
	after := studioRequest(t, StudioRequest{Action: "saveServer", Name: "旧版服务器", Entry: v.Entry})
	if len(after.Grants) != 0 || after.Token != "" {
		t.Fatal("legacy subscription revived on save")
	}
}

func TestStudioLegacyServerAssignment(t *testing.T) {
	v := studioTestServer(t, 1, 2)
	id := v.Nodes[0].ID
	before := snapshotRows(t, v.Token)
	rejectGrantRequest(t, 1, StudioRequest{Action: "assign", ID: v.Server, Name: "Mine", Filter: before[1].ID})
	if !reflect.DeepEqual(before, snapshotRows(t, v.Token)) {
		t.Fatal("failed conversion changed the original subscription")
	}
	result := studioRequest(t, StudioRequest{Action: "assign", ID: v.Server, Name: "Mine", Filter: id})
	if len(result.Grants) != 1 || result.Server != v.Server || result.Grants[0].Scope != "selected" || result.Grants[0].Ports[id] == 0 {
		t.Fatal("legacy subscription was not converted in place")
	}
	if link := studioRequest(t, StudioRequest{Action: "link", ID: v.Server}); link.Token != v.Token {
		t.Fatal("conversion changed the existing subscription URL")
	}
	nodes, _ := namedStudioFeed(t, v.Token, v.Server, "Mine")
	if len(nodes) != 1 || nodes[0].ID != id {
		t.Fatal("wrong identity, scope or binding after conversion")
	}
	for _, field := range []string{"uuid", "short_id", "port"} {
		if nodes[0].Connection[field] == nil || nodes[0].Connection[field] == before[0].Connection[field] {
			t.Fatalf("missing or reused %s", field)
		}
	}
	if _, err := sampleRelay(3).Create(1, nil); err != nil {
		t.Fatal(err)
	}
	saved := studioRequest(t, StudioRequest{Action: "saveServer", Name: "New", Entry: v.Entry})
	if len(saved.Grants) != 1 || !reflect.DeepEqual(nodes, snapshotRows(t, v.Token)) {
		t.Fatal("conversion undone by a later server or inventory change")
	}
}

func TestStudioGrantOwnership(t *testing.T) {
	main := studioTestServer(t, 1, 2)
	second, err := StudioAdmin(2, StudioRequest{Action: "entry", Entry: "other.example.org"})
	if err != nil {
		t.Fatal(err)
	}
	a, b := main.Nodes[0].ID, second.Nodes[0].ID
	one, token1 := selectedGrant(t, 1, a)
	two, token2 := selectedGrant(t, 2, b)
	before := snapshotRows(t, main.Token)
	for _, action := range []string{"link", "assign", "rename", "rotate", "toggle", "disable", "enable", "revoke"} {
		for _, req := range []struct {
			owner      int
			id, filter string
		}{{1, two, a}, {2, one, b}, {2, main.Server, b}, {1, "missing", a}} {
			rejectGrantRequest(t, req.owner, StudioRequest{Action: action, ID: req.id, Name: "Changed", Filter: req.filter})
		}
	}
	for _, filter := range []string{"", b, a + "," + b, "missing", a + "," + a, a + ","} {
		rejectGrantRequest(t, 1, StudioRequest{Action: "create", Scope: "selected", Name: "Invalid", Filter: filter})
		rejectGrantRequest(t, 1, StudioRequest{Action: "assign", ID: one, Name: "Changed", Filter: filter})
		rejectGrantRequest(t, 1, StudioRequest{Action: "assign", ID: main.Server, Name: "Changed", Filter: filter})
	}
	for _, scope := range []string{"server", "all_nodes", "all", "country", ""} {
		rejectGrantRequest(t, 1, StudioRequest{Action: "create", Scope: scope, Name: "Fake main", Filter: a})
		if scope != "" {
			rejectGrantRequest(t, 1, StudioRequest{Action: "assign", ID: one, Scope: scope, Name: "Changed", Filter: a})
		}
	}
	for _, tc := range []struct {
		owner           int
		id, token, node string
	}{{1, one, token1, a}, {2, two, token2, b}} {
		v, err := StudioAdmin(tc.owner, StudioRequest{Action: "link", ID: tc.id})
		if err != nil || v.Token != tc.token {
			t.Fatal("rejected request changed a personal link")
		}
		rows := snapshotRows(t, tc.token)
		if len(rows) != 1 || rows[0].ID != tc.node || rows[0].Connection == nil {
			t.Fatal("personal feed escaped its owner or lost its assigned node")
		}
	}
	if len(before) != 2 || !reflect.DeepEqual(snapshotRows(t, main.Token), before) {
		t.Fatal("personal operations changed the main subscription")
	}
}

func TestStudioSubscriptionRenameIsolation(t *testing.T) {
	v := cutoffFixture(t)
	for _, g := range gates {
		g.inbound.StreamSettings = bytes.ReplaceAll(g.inbound.StreamSettings, []byte(defaultRelaySNI+":443"), []byte("127.0.0.1:443"))
	}
	node := v.Nodes[0].ID
	create := func(name string) (string, string) {
		t.Helper()
		created := studioRequest(t, StudioRequest{Action: "create", Name: name, Scope: "selected", Filter: node})
		for _, g := range created.Grants {
			if g.Name == name {
				return g.ID, created.Token
			}
		}
		t.Fatal("subscription missing after creation")
		return "", ""
	}
	const a, b = "香港中转01-李明", "香港中转01-张三"
	idA, tokenA := create(a)
	idB, tokenB := create(b)
	beforeA, revA := namedStudioFeed(t, tokenA, idA, a)
	beforeB, revB := namedStudioFeed(t, tokenB, idB, b)
	if idA == idB || tokenA == tokenB || len(beforeA) != 1 || len(beforeB) != 1 ||
		beforeA[0].ID != node || beforeB[0].ID != node || beforeA[0].Name != beforeB[0].Name ||
		beforeA[0].Connection["uuid"] == beforeB[0].Connection["uuid"] || beforeA[0].Connection["port"] == beforeB[0].Connection["port"] {
		t.Fatal("shared node has inconsistent identity or reused subscription credentials")
	}
	keyA, keyB := accessKey{idA, node}, accessKey{idB, node}
	epA, epB := accessEndpoints[keyA], accessEndpoints[keyB]
	if epA == nil || epB == nil {
		t.Fatal("missing active subscription listeners")
	}
	peerA, peerB := cutoffStream(t, epA.gate, true), cutoffStream(t, epB.gate, true)
	for _, invalid := range []string{b, "  "} {
		rejectGrantRequest(t, 1, StudioRequest{Action: "rename", ID: idA, Name: invalid})
	}
	const renamed = "香港中转02-李明"
	saved := studioRequest(t, StudioRequest{Action: "rename", ID: idA, Name: renamed})
	if saved.Token != "" || saved.Server != v.Server || studioRequest(t, StudioRequest{Action: "link", ID: idA}).Token != tokenA {
		t.Fatal("renaming a subscription changed its link or exposed credentials")
	}
	afterA, nextA := namedStudioFeed(t, tokenA, idA, renamed)
	afterB, nextB := namedStudioFeed(t, tokenB, idB, b)
	if nextA == revA || nextB != revB || !reflect.DeepEqual(afterA, beforeA) || !reflect.DeepEqual(afterB, beforeB) {
		t.Fatal("rename must only change the chosen subscription's name and revision")
	}
	deadline := time.Now().Add(time.Second)
	if accessEndpoints[keyA] != epA || accessEndpoints[keyB] != epB || peerA.SetDeadline(deadline) != nil || peerB.SetDeadline(deadline) != nil {
		t.Fatal("rename interrupted a live subscription")
	}
}

func TestStudioGrantReassignment(t *testing.T) {
	v := studioTestServer(t, 1, 1)
	a, b := v.Nodes[0].ID, v.Nodes[1].ID
	id, token := selectedGrant(t, 1, a+","+b)
	before := snapshotRows(t, token)
	studioRequest(t, StudioRequest{Action: "assign", ID: id, Name: "Personal", Filter: b})
	if rows := snapshotRows(t, token); len(before) != 2 || !reflect.DeepEqual(rows, before[1:]) {
		t.Fatal("removing a membership changed the retained credentials")
	}
	studioRequest(t, StudioRequest{Action: "assign", ID: id, Name: "Personal", Filter: a + "," + b})
	rows := snapshotRows(t, token)
	if len(rows) != 2 || rows[0].ID != a || !reflect.DeepEqual(rows[1], before[1]) {
		t.Fatal("reassignment changed the wrong node")
	}
	main := snapshotRows(t, v.Token)[0].Connection
	for _, field := range []string{"uuid", "short_id"} {
		got := rows[0].Connection[field]
		if got == nil || got == "" || got == before[0].Connection[field] || got == main[field] {
			t.Fatalf("reassignment reused or omitted %s", field)
		}
	}
}

func TestStudioGrantDoesNotFollowRecreatedNode(t *testing.T) {
	v := studioTestServer(t, 1)
	n := v.Nodes[0]
	id, token := selectedGrant(t, 1, n.ID)
	auto := studioRequest(t, StudioRequest{Action: "create", Name: "Automatic", Scope: "all_nodes"})
	old := snapshotRows(t, auto.Token)[0]
	if _, err := new(InboundService).SetPanelInboundEnable(n.InboundID, false); err != nil {
		t.Fatal(err)
	}
	studioRequest(t, StudioRequest{Action: "delete", ID: n.ID})
	if _, err := sampleRelay(1).Create(1, nil); err != nil {
		t.Fatal(err)
	}
	rows := snapshotRows(t, v.Token)
	if len(rows) != 1 || rows[0].Name != n.Name || rows[0].ID == n.ID || rows[0].Connection == nil {
		t.Fatal("expected a fresh node with the same display name")
	}
	replacement := snapshotRows(t, auto.Token)
	if len(replacement) != 1 || replacement[0].ID != rows[0].ID || replacement[0].Connection["uuid"] == nil ||
		replacement[0].Connection["uuid"] == old.Connection["uuid"] || replacement[0].Connection["uuid"] == rows[0].Connection["uuid"] {
		t.Fatal("automatic grant did not receive fresh credentials for the replacement")
	}
	var g model.StudioGrant
	if err := studioDB().Where("id = ?", id).Take(&g).Error; err != nil || g.Filter != "" {
		t.Fatal("removed node retained in selected grant")
	}
	var count int64
	if err := studioDB().Model(&model.StudioAccess{}).Where("grant_id = ?", id).Count(&count).Error; err != nil || count != 0 || len(snapshotRows(t, token)) != 0 {
		t.Fatal("recreated node inherited personal access")
	}
	rejectGrantRequest(t, 1, StudioRequest{Action: "assign", ID: id, Name: "Personal", Filter: n.ID})
}

func TestStudioAutomaticGrantInventory(t *testing.T) {
	setupBulkDB(t)
	studioRequest(t, StudioRequest{Action: "entry", Entry: "edge.example.org"})
	a := studioRequest(t, StudioRequest{Action: "create", Name: "A", Scope: "all_nodes"})
	if a.Token == "" || len(a.Grants) != 1 || a.Grants[0].Scope != "all_nodes" || a.Grants[0].Filter != "" ||
		string(mustJSON(t, snapshotRows(t, a.Token))) != "[]" {
		t.Fatal("expected an empty automatic subscription")
	}
	b := studioRequest(t, StudioRequest{Action: "create", Name: "B", Scope: "all_nodes"})
	if _, err := sampleRelay(9).Create(2, nil); err != nil {
		t.Fatal(err)
	}
	for _, r := range []RelayRequest{sampleRelay(1), {Protocol: "direct"}} {
		if _, err := r.Create(1, nil); err != nil {
			t.Fatal(err)
		}
	}
	// No authenticated feed has been fetched since creation. Both sets
	// of TCP ports must already be available for firewall configuration.
	v := studioRequest(t, StudioRequest{Action: "server"})
	if len(v.Nodes) != 2 || len(v.Grants) != 2 || len(v.Grants[0].Ports) != 2 || len(v.Grants[1].Ports) != 2 {
		t.Fatal("wrong owner or missing automatic port reservations")
	}
	first, second := snapshotRows(t, a.Token), snapshotRows(t, b.Token)
	if len(first) != 2 || len(second) != 2 || first[1].Kind != "server_direct" {
		t.Fatal("all_nodes must include direct and residential nodes for this owner alone")
	}
	for i, node := range v.Nodes {
		ca, cb := first[i].Connection, second[i].Connection
		if ca["port"] != v.Grants[0].Ports[node.ID] || cb["port"] != v.Grants[1].Ports[node.ID] ||
			ca["port"] == cb["port"] || ca["uuid"] == cb["uuid"] ||
			ca["uuid"] == node.credentials.UUID || cb["uuid"] == node.credentials.UUID {
			t.Fatal("automatic subscriptions must use separate reserved ports and credentials")
		}
	}
}

func TestStudioAutomaticGrantRestartAndRollback(t *testing.T) {
	setupBulkDB(t)
	t.Cleanup(closeStudioGates)
	studioRequest(t, StudioRequest{Action: "entry", Entry: "edge.example.org"})
	a := studioRequest(t, StudioRequest{Action: "create", Name: "A", Scope: "all_nodes"})
	id := a.Grants[0].ID
	studioRequest(t, StudioRequest{Action: "create", Name: "B", Scope: "all_nodes"})
	r := sampleRelay(1)
	r.Inbound = "shadowsocks"
	db := studioDB()
	assertEmpty := func() {
		t.Helper()
		var count int64
		if err := db.Model(&model.StudioAccess{}).Count(&count).Error; err != nil || count != 0 ||
			len(studioRequest(t, StudioRequest{}).Nodes) != 0 || len(gates) != 0 || len(accessEndpoints) != 0 {
			t.Fatal("failed creation left a node, credential or listener")
		}
	}
	// Failure after one successful reservation must roll the entire create back.
	if err := db.Exec("CREATE TRIGGER fail_port BEFORE INSERT ON studio_accesses WHEN EXISTS (SELECT 1 FROM studio_accesses) BEGIN SELECT RAISE(FAIL, 'fixture'); END").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := r.Create(1, nil); err == nil {
		t.Fatal("accepted incomplete port reservations")
	}
	assertEmpty()
	if err := db.Exec("DROP TRIGGER fail_port").Error; err != nil {
		t.Fatal(err)
	}
	reload := func() {
		t.Helper()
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
	}
	calls := 0
	_, err := r.Create(1, func() error {
		calls++
		if calls == 1 {
			reload()
			if len(accessEndpoints) != 2 {
				t.Fatal("missing automatic listeners during apply")
			}
			return errors.New("failed after opening ports")
		}
		assertEmpty()
		return nil
	})
	if err == nil || calls != 2 {
		t.Fatal("failed apply was not compensated")
	}
	studioRequest(t, StudioRequest{Action: "disable", ID: id})
	created, err := r.Create(1, nil)
	if err != nil {
		t.Fatal(err)
	}
	v := studioRequest(t, StudioRequest{Action: "server"})
	node := v.Nodes[0].ID
	key, port := accessKey{id, node}, v.Grants[0].Ports[node]
	reload()
	if _, err := StudioSnapshotFor(a.Token, true, "ss"); err != ErrStudioAuth || port == 0 ||
		accessEndpoints[key] != nil || len(accessEndpoints) != 1 {
		t.Fatal("disabled grant lost its reservation or authorized a new SS node")
	}
	studioRequest(t, StudioRequest{Action: "enable", ID: id})
	for range 2 {
		ep := accessEndpoints[key]
		if ep == nil || ep.access.Port != port || ep.access.Secret == created.Password || len(accessEndpoints) != 2 {
			t.Fatal("restore did not use the reserved SS endpoint")
		}
		feed, err := StudioSnapshotFor(a.Token, true, "vless,ss")
		if err != nil {
			t.Fatal(err)
		}
		rows := feed.(map[string]any)["nodes"].([]studioRow)
		if len(rows) != 1 || rows[0].Connection["password"] != ep.access.Secret || rows[0].Connection["port"] != port {
			t.Fatal("feed changed the SS endpoint")
		}
		reload()
	}
}

func TestStudioGrantRollbackKeepsLiveCredentials(t *testing.T) {
	v := cutoffFixture(t)
	for _, g := range gates {
		g.inbound.StreamSettings = bytes.ReplaceAll(g.inbound.StreamSettings, []byte(defaultRelaySNI+":443"), []byte("127.0.0.1:443"))
	}
	a, b := v.Nodes[0].ID, v.Nodes[1].ID
	id, token := selectedGrant(t, 1, a)
	key := accessKey{id, a}
	original := accessEndpoints[key]
	if original == nil {
		t.Fatal("no original personal listener")
	}
	peer := cutoffStream(t, original.gate, true)
	before := snapshotRows(t, token)
	db := studioDB()
	// Profile persistence happens after the new credentials and listeners
	// have been staged. A late failure must leave the old ones intact.
	if err := db.Exec("CREATE TRIGGER fail_grant BEFORE UPDATE ON studio_profiles BEGIN SELECT RAISE(FAIL,'fixture'); END").Error; err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"assign", "rotate", "disable", "revoke"} {
		rejectGrantRequest(t, 1, StudioRequest{Action: action, ID: id, Name: "Changed", Filter: b})
		if len(accessEndpoints) != 1 || accessEndpoints[key] != original || peer.SetDeadline(time.Now().Add(time.Second)) != nil {
			t.Fatalf("failed %s replaced or closed a live endpoint", action)
		}
		var stored []model.StudioAccess
		if err := db.Where("grant_id = ?", id).Find(&stored).Error; err != nil || len(stored) != 1 || stored[0] != original.access {
			t.Fatalf("failed %s left inconsistent credentials", action)
		}
		if studioRequest(t, StudioRequest{Action: "link", ID: id}).Token != token || !reflect.DeepEqual(snapshotRows(t, token), before) {
			t.Fatalf("failed %s changed the original feed", action)
		}
	}
	if err := db.Exec("DROP TRIGGER fail_grant").Error; err != nil {
		t.Fatal(err)
	}
	studioRequest(t, StudioRequest{Action: "assign", ID: id, Name: "Changed", Filter: b})
	if accessEndpoints[key] != nil || accessEndpoints[accessKey{id, b}] == nil {
		t.Fatal("retry did not publish the new membership")
	}
}

// A database restore or a missing membership must not strand a live listener.
func TestStudioGrantMissingRowCutoff(t *testing.T) {
	for _, action := range []string{"disable", "revoke", "assign", "rotate"} {
		t.Run(action, func(t *testing.T) {
			v := cutoffFixture(t)
			a, b := v.Nodes[0].ID, v.Nodes[1].ID
			id, token := selectedGrant(t, 1, a)
			key := accessKey{id, a}
			old := accessEndpoints[key]
			if old == nil {
				t.Fatal("missing personal endpoint")
			}
			peer := cutoffStream(t, old.gate, true)
			if err := studioDB().Where("grant_id = ?", id).Delete(&model.StudioAccess{}).Error; err != nil {
				t.Fatal(err)
			}
			studioRequest(t, StudioRequest{Action: action, Name: "Personal", Filter: b, ID: id})
			if accessEndpoints[key] == old || peer.SetDeadline(time.Now().Add(time.Second)) == nil {
				t.Fatal("stranded listener after missing access record")
			}
			if action != "assign" {
				if _, err := StudioSnapshot(token, true); err != ErrStudioAuth {
					t.Fatal("old token allowed")
				}
			}
		})
	}
}

func TestStudioGrantOldSelectionAndStaleRestart(t *testing.T) {
	v := studioTestServer(t, 1, 1)
	node := v.Nodes[0]
	id, token := selectedGrant(t, 1, node.ID)
	db := studioDB()
	if err := db.Where("grant_id = ?", id).Delete(&model.StudioAccess{}).Error; err != nil {
		t.Fatal(err)
	}
	old := snapshotRows(t, token)
	if len(old) != 1 || old[0].Connection == nil || old[0].Connection["uuid"] == node.credentials.UUID {
		t.Fatal("legacy grant did not migrate to an independent credential")
	}
	cfg, err := new(XrayService).GetXrayConfig()
	if err != nil {
		t.Fatal(err)
	}
	for i := range cfg.InboundConfigs {
		cfg.InboundConfigs[i].Listen = []byte(`"127.0.0.1"`)
	}
	if _, err := new(InboundService).SetPanelInboundEnable(node.InboundID, false); err != nil {
		t.Fatal(err)
	}
	if err := prepareStudioGates(cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(closeStudioGates)
	if gates[node.ID] != nil || gates[v.Nodes[1].ID] == nil || len(accessEndpoints) != 0 {
		t.Fatal("stale process config revived the disabled node or dropped an unrelated node")
	}
}
