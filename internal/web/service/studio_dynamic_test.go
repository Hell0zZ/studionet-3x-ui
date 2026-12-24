package service

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/ipquality"
)

func dynamicFixture(t *testing.T, inbound string) (RelayRequest, studioView) {
	t.Helper()
	return dynamicFixtureProvider(t, inbound, "iproyal")
}

func dynamicFixtureProvider(t *testing.T, inbound, provider string) (RelayRequest, studioView) {
	t.Helper()
	setupBulkDB(t)
	r := royalQualityRelay()
	r.Inbound = inbound
	if inbound == "shadowsocks" {
		r.Protocol = "http"
	}
	if provider == "ipdunar" {
		r.Protocol, r.Host, r.Port, r.Provider = "socks", "gate.ipdunar.com", 7777, provider
		if inbound == "vless" {
			r.Protocol, r.Host = "socks5h", "as.ipdunar.com"
		}
		r.Username, r.Password = "ipdunar_demo-type-mob-region-any-session-mock1234-sesstime-15", "fake-only"
	}
	if _, err := r.Create(1, nil); err != nil {
		t.Fatal(err)
	}
	mockReady(t, studioRequest(t, StudioRequest{}).Nodes[0])
	return r, studioRequest(t, StudioRequest{Action: "create", Scope: "all_nodes", Entry: "edge.example.org", Name: "Automatic"})
}

func dynamicRow(t *testing.T, token string) studioRow {
	t.Helper()
	feed, err := StudioSnapshotWithFeatures(token, true, "vless,ss", "dynamic-ip-v1")
	if err != nil {
		t.Fatal(err)
	}
	rows := feed.(map[string]any)["nodes"].([]studioRow)
	if len(rows) != 1 {
		t.Fatalf("want one assigned node, got %d", len(rows))
	}
	return rows[0]
}

func rejectDynamic(t *testing.T, req StudioDynamicRequest, token string) error {
	t.Helper()
	_, err := req.Run(token, true, func(int, RelayRequest) (string, *ipquality.Report, error) {
		t.Fatal("rejected request reached the proxy")
		return "", nil, nil
	}, func() error {
		t.Fatal("rejected request reloaded Xray")
		return nil
	})
	if err == nil {
		t.Fatalf("unexpected success for %s", req.Action)
	}
	return err
}

func TestStudioDynamicSharedNode(t *testing.T) {
	for _, provider := range []string{"iproyal", "ipdunar"} {
		t.Run(provider, func(t *testing.T) {
			testDynamicSharedNode(t, provider)
		})
	}
}
func testDynamicSharedNode(t *testing.T, provider string) {
	for _, inbound := range []string{"vless", "shadowsocks"} {
		for _, action := range []string{"check", "rotate"} {
			t.Run(inbound+"/"+action, func(t *testing.T) {
				r, v := dynamicFixtureProvider(t, inbound, provider)
				n := v.Nodes[0]
				server, token := v.Grants[0].ID, v.Token
				other, otherToken := selectedGrant(t, 1, n.ID)
				if inbound == "shadowsocks" {
					server, other = other, server
					token, otherToken = otherToken, token
				}
				first, second := dynamicRow(t, token), dynamicRow(t, otherToken)
				for _, row := range []studioRow{first, second} {
					d := row.Dynamic
					if row.ID != n.ID || row.Connection == nil || d == nil || d.Version == "" ||
						!d.CanCheck || !d.CanRotate || d.QualityResult != "unchecked" || d.QualityExpiresAt != 0 || d.LifetimeMinutes != 15 || d.ExpiresAt != n.RoyalExpiresAt {
						t.Fatal("shared node missing its connection, permissions or session deadline")
					}
				}
				if first.Connection["port"] == second.Connection["port"] {
					t.Fatal("shared node reused a subscription endpoint")
				}
				if first.Dynamic.Version == second.Dynamic.Version {
					t.Fatal("shared node reused a grant-specific action version")
				}

				req := StudioDynamicRequest{ServerID: server, NodeID: n.ID, Action: "status"}
				rejectDynamic(t, req, otherToken)
				status, err := req.Run(token, true, nil, nil)
				if err != nil || status.ExitIP != n.IP || status.ServerTime <= 0 || status.ServerTime >= n.RoyalExpiresAt ||
					!reflect.DeepEqual(status.Dynamic, first.Dynamic) || !reflect.DeepEqual(first, dynamicRow(t, token)) {
					t.Fatal("status did not match the feed or modified the node", err)
				}
				req.Action, req.Version = action, status.Dynamic.Version
				cross := req
				cross.Version = second.Dynamic.Version
				rejectDynamic(t, cross, token)
				ip, wantApplies := n.IP, 0
				if action == "rotate" {
					ip, wantApplies = "198.51.100.8", 1
				}
				want := r
				probes, applies := 0, 0
				got, err := req.Run(token, true, func(owner int, candidate RelayRequest) (string, *ipquality.Report, error) {
					probes++
					session, original := candidate.RoyalSession(), r.RoyalSession()
					if provider == "ipdunar" {
						session, original = candidate.IPDunarSession(), r.IPDunarSession()
						want.Username = strings.Replace(r.Username, "-session-"+original, "-session-"+session, 1)
						if strings.ToLower(session) != session {
							t.Fatal("expected lowercase session")
						}
					} else {
						want.Password = strings.Replace(r.Password, original, session, 1)
					}
					if session == "" || (session != original) != (action == "rotate") {
						t.Fatal("unexpected session change")
					}
					if owner != 1 || candidate.Password != want.Password || candidate.Username != want.Username ||
						candidate.Host != r.Host || candidate.Port != r.Port || candidate.Protocol != r.Protocol || candidate.Country != r.Country {
						t.Fatal("probe used the wrong proxy, country or credentials")
					}
					return ip, royalTestReport(ip, r.Country), nil
				}, func() error { applies++; return nil })
				if err != nil || probes != 1 || applies != wantApplies || got.ServerID != server || got.NodeID != n.ID ||
					got.ExitIP != ip || got.Dynamic == nil || got.Dynamic.QualityResult != "failed" || got.Dynamic.QualityExpiresAt <= got.ServerTime {
					t.Fatal("wrong operation, identity, exit or quality after probe", err)
				}
				checkRelayProxy(t, n, want)
				after, otherAfter := dynamicRow(t, token), dynamicRow(t, otherToken)
				if after.ID != n.ID || otherAfter.ID != n.ID || after.IP != ip || otherAfter.IP != ip ||
					!reflect.DeepEqual(first.Connection, after.Connection) || !reflect.DeepEqual(second.Connection, otherAfter.Connection) {
					t.Fatal("updating a shared exit changed a grant's credentials or missed an assignment")
				}
				wire := string(mustJSON(t, []any{status, got, after.Dynamic, otherAfter.Dynamic}))
				for _, secret := range []string{r.Host, r.Username, r.Password, n.RoyalSession, want.RoyalSession(), token, otherToken,
					"ipdunar", "iproyal", "ip2location", "fraud_score", "quality_source", r.IPDunarSession(), want.IPDunarSession(), n.royalHash, n.credentials.UUID, n.credentials.Password, `"connection"`, `"password"`, `"uuid"`} {
					if secret != "" && strings.Contains(strings.ToLower(wire), strings.ToLower(secret)) {
						t.Fatal("dynamic API exposed credentials, a session or an outbound hash")
					}
				}
				if action == "rotate" {
					if after.Dynamic == nil || otherAfter.Dynamic == nil || after.Dynamic.Version == req.Version || otherAfter.Dynamic.Version == second.Dynamic.Version {
						t.Fatal("rotation did not invalidate both grants' old versions")
					}
					rejectDynamic(t, req, token)
					req.ServerID, req.Version = other, second.Dynamic.Version
					rejectDynamic(t, req, otherToken)
				} else if after.Checked != first.Checked || after.Observed != first.Observed || got.Dynamic.ExpiresAt != n.RoyalExpiresAt {
					t.Fatal("same-IP check renewed the lease or erased DNS")
				}
			})
		}
	}
}

func TestStudioDynamicLegacyOwnerBoundary(t *testing.T) {
	setupBulkDB(t)
	r := royalQualityRelay()
	if _, err := r.Create(1, nil); err != nil {
		t.Fatal(err)
	}
	r.Label = "other-owner"
	if _, err := r.Create(2, nil); err != nil {
		t.Fatal(err)
	}
	v := legacyStudioGrant(t, "server", "legacy", "", "edge.example.org")
	feed, err := StudioSnapshotWithFeatures(v.Token, true, "vless,ss", "dynamic-ip-v1")
	if err != nil {
		t.Fatal(err)
	}
	rows := feed.(map[string]any)["nodes"].([]studioRow)
	if len(rows) != 2 || rows[0].Dynamic == nil || rows[1].Dynamic != nil {
		t.Fatal("legacy full feed crossed the account boundary for IP management")
	}
	req := StudioDynamicRequest{ServerID: v.Server, NodeID: rows[1].ID, Action: "status"}
	if !errors.Is(rejectDynamic(t, req, v.Token), ErrDynamicForbidden) {
		t.Fatal("legacy full feed could access another owner's dynamic data")
	}
}

func TestStudioDynamicAuthorization(t *testing.T) {
	for _, provider := range []string{"iproyal", "ipdunar"} {
		t.Run(provider, func(t *testing.T) {
			testDynamicAuthorization(t, provider)
		})
	}
}
func testDynamicAuthorization(t *testing.T, provider string) {
	r, v := dynamicFixtureProvider(t, "vless", provider)
	n := v.Nodes[0]
	first := dynamicRow(t, v.Token)
	if first.Dynamic == nil {
		t.Fatal("missing dynamic node")
	}
	r.Label = "second"
	if provider == "ipdunar" {
		r.Username = strings.Replace(r.Username, "mock1234", "mock5678", 1)
	} else {
		r.Password = strings.Replace(r.Password, n.RoyalSession, "Test5678", 1)
	}
	if _, err := r.Create(1, nil); err != nil {
		t.Fatal(err)
	}
	otherNode := studioRequest(t, StudioRequest{}).Nodes[1]
	otherID, otherToken := selectedGrant(t, 1, otherNode.ID)
	for _, action := range []string{"status", "check", "rotate"} {
		req := StudioDynamicRequest{ServerID: v.Grants[0].ID, NodeID: n.ID, Action: action, Version: first.Dynamic.Version}
		for _, token := range []string{"", strings.Repeat("X", 52)} {
			if !errors.Is(rejectDynamic(t, req, token), ErrStudioAuth) {
				t.Fatal("expected authorization failure for invalid token")
			}
		}
		rejectDynamic(t, req, otherToken) // Token issued for another server ID.
		req.ServerID = otherID
		rejectDynamic(t, req, otherToken) // Valid grant, unassigned node.
	}
	req := StudioDynamicRequest{ServerID: v.Grants[0].ID, NodeID: n.ID, Action: "rotate"}
	rejectDynamic(t, req, v.Token)
	req.Version = first.Dynamic.Version
	// An owner change must invalidate the subscriber's previous confirmation.
	owner := RoyalAction{Node: n.ID, Current: n.RoyalSession, Next: "Next1234"}
	if err := owner.Run(1, func(RelayRequest) (string, error) { return n.IP, nil }, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	rejectDynamic(t, req, v.Token)
}

func TestStudioDynamicAbortedProbe(t *testing.T) {
	for _, action := range []string{"check", "rotate"} {
		for _, stop := range []string{"timeout", "disable", "revoke"} {
			t.Run(action+"/"+stop, func(t *testing.T) {
				r, v := dynamicFixture(t, "vless")
				n := v.Nodes[0]
				previous := royalTestReport(n.IP, n.Country)
				previous.Passed, previous.Reasons = true, nil
				previous.FraudScore = new(int)
				owner := RoyalAction{Node: n.ID, Current: n.RoyalSession}
				if err := owner.RunWithQuality(1, func(RelayRequest) (string, *ipquality.Report, error) {
					return n.IP, previous, nil
				}, nil); err != nil {
					t.Fatal(err)
				}
				before := dynamicRow(t, v.Token)
				if before.Dynamic == nil || before.Dynamic.QualityResult != "passed" {
					t.Fatal("missing previous passing report")
				}
				req := StudioDynamicRequest{ServerID: v.Grants[0].ID, NodeID: n.ID, Action: action, Version: before.Dynamic.Version}
				called := false
				_, err := req.Run(v.Token, true, func(int, RelayRequest) (string, *ipquality.Report, error) {
					called = true
					if stop == "timeout" {
						return "", nil, errors.New("simulated timeout")
					}
					studioRequest(t, StudioRequest{Action: stop, ID: req.ServerID})
					return "198.51.100.8", royalTestReport("198.51.100.8", n.Country), nil
				}, func() error {
					t.Fatal("attempted to apply a failed or unauthorized probe")
					return nil
				})
				if !called || err == nil {
					t.Fatal("expected a failed operation after probing")
				}
				if stop != "timeout" && (!errors.Is(err, ErrStudioAuth) || !errors.Is(rejectDynamic(t, req, v.Token), ErrStudioAuth)) {
					t.Fatal("authorization survived grant removal")
				}
				checkRelayProxy(t, n, r)
				after := studioRequest(t, StudioRequest{}).Nodes[0]
				if after.ID != n.ID || after.fp != n.fp || after.IP != n.IP || after.Checked != n.Checked ||
					after.RoyalExpiresAt != n.RoyalExpiresAt {
					t.Fatal("failed operation changed the session, exit or DNS")
				}
				if action == "check" && stop == "timeout" {
					if q := after.Quality; q == nil || q.IP != n.IP || q.Passed || !q.Unavailable {
						t.Fatal("failed current-IP check did not mark the existing exit as unverified")
					}
				} else if !reflect.DeepEqual(after.Quality, previous) {
					t.Fatal("aborted probe replaced the original quality report")
				}
			})
		}
	}
}

func TestStudioDynamicRevokeDuringApply(t *testing.T) {
	for _, provider := range []string{"iproyal", "ipdunar"} {
		t.Run(provider, func(t *testing.T) {
			testDynamicRevokeDuringApply(t, provider)
		})
	}
}
func testDynamicRevokeDuringApply(t *testing.T, provider string) {
	r, v := dynamicFixtureProvider(t, "shadowsocks", provider)
	n := v.Nodes[0]
	_, otherToken := selectedGrant(t, 1, n.ID)
	before := dynamicRow(t, otherToken)
	current := dynamicRow(t, v.Token)
	if current.Dynamic == nil {
		t.Fatal("missing dynamic node")
	}
	req := StudioDynamicRequest{ServerID: v.Grants[0].ID, NodeID: n.ID, Action: "rotate", Version: current.Dynamic.Version}
	applies := 0
	_, err := req.Run(v.Token, true, func(int, RelayRequest) (string, *ipquality.Report, error) {
		return "198.51.100.8", royalTestReport("198.51.100.8", n.Country), nil
	}, func() error {
		applies++
		if applies == 1 {
			studioRequest(t, StudioRequest{Action: "revoke", ID: req.ServerID})
		}
		return nil
	})
	if !errors.Is(err, ErrStudioAuth) || applies != 2 || relayApplying(n.InboundID) {
		t.Fatal("mid-apply revocation did not roll back and exit the pending state", err)
	}
	checkRelayProxy(t, n, r)
	if !reflect.DeepEqual(before, dynamicRow(t, otherToken)) {
		t.Fatal("rollback changed another grant's session, DNS or credentials")
	}
	if !errors.Is(rejectDynamic(t, req, v.Token), ErrStudioAuth) {
		t.Fatal("rollback revived the revoked grant")
	}
}

func TestStudioDynamicQualityResult(t *testing.T) {
	now := time.Now().UTC()
	valid := func() *ipquality.Report {
		r := royalTestReport("192.0.2.1", "MY")
		r.Passed, r.Reasons, r.FraudScore = true, nil, new(int)
		r.CheckedAt, r.ExpiresAt = now.Add(-time.Minute), now.Add(5*time.Minute)
		return r
	}
	deadline := now.Add(time.Minute).UnixMilli()
	for _, tc := range []struct {
		name  string
		edit  func(*ipquality.Report)
		want  string
		until int64
	}{
		{"current", func(*ipquality.Report) {}, "passed", deadline},
		{"different IP", func(r *ipquality.Report) { r.IP = "192.0.2.2" }, "unchecked", 0},
		{"different country", func(r *ipquality.Report) { r.ExpectedCountry = "TH" }, "unchecked", 0},
		{"missing score", func(r *ipquality.Report) { r.FraudScore = nil }, "unavailable", 0},
		{"inconsistent result", func(r *ipquality.Report) { r.Reasons = []string{"private"} }, "unavailable", 0},
		{"future check", func(r *ipquality.Report) { r.CheckedAt = now.Add(time.Minute) }, "unavailable", 0},
		{"expired", func(r *ipquality.Report) { r.ExpiresAt = now }, "expired", now.UnixMilli()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := valid()
			tc.edit(r)
			n := studioItem{studioRow: studioRow{IP: "192.0.2.1", Country: "MY"}, Quality: r, RoyalExpiresAt: deadline}
			if result, expiry := subscriptionQuality(n, true, now); result != tc.want || expiry != tc.until {
				t.Fatalf("unexpected verdict %q, expiry %d", result, expiry)
			}
		})
	}
}

func TestStudioDynamicQualityVisibility(t *testing.T) {
	setupBulkDB(t)
	_, n, report := createRoyalQualityNode(t)
	v := studioSelectAll(t)
	if legacy := snapshotRows(t, v.Token)[0]; legacy.Dynamic != nil || strings.Contains(string(mustJSON(t, legacy)), "dynamic_ip") {
		t.Fatal("legacy feed included dynamic metadata without opting in")
	}
	d := dynamicRow(t, v.Token).Dynamic
	if d == nil || d.QualityResult != "failed" || d.QualityExpiresAt <= time.Now().UnixMilli() {
		t.Fatal("current quality result missing from opted-in subscription")
	}
	req := StudioDynamicRequest{ServerID: v.Grants[0].ID, NodeID: n.ID, Action: "status"}
	status, err := req.Run(v.Token, true, nil, nil)
	if err != nil || !reflect.DeepEqual(status.Dynamic, d) {
		t.Fatal("status must only return the same assessment as the subscription", err)
	}
	if admin := studioRequest(t, StudioRequest{}).Nodes[0]; admin.Quality == nil ||
		!reflect.DeepEqual(admin.Quality.Reasons, report.Reasons) {
		t.Fatal("reading the public verdict modified the administrator's report")
	}
	db := studioDB()
	p, err := getProfile(db, 1)
	if err != nil {
		t.Fatal(err)
	}
	line := p.Lines[n.ID]
	start := time.Now().UTC().Add(-20 * time.Minute)
	line.RoyalStartedAt = start.UnixMilli()
	line.Quality.Passed, line.Quality.Reasons = true, nil
	line.Quality.CheckedAt, line.Quality.ExpiresAt = start, start.Add(15*time.Minute)
	if err := saveProfile(db, 1, p); err != nil {
		t.Fatal(err)
	}
	for _, enabled := range []bool{true, false} {
		if !enabled {
			if _, err := RoyalQualityEnabled(1, &enabled); err != nil {
				t.Fatal(err)
			}
		}
		d := dynamicRow(t, v.Token).Dynamic
		status, err := req.Run(v.Token, true, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, current := range []*StudioDynamicStatus{d, status.Dynamic} {
			if current == nil || enabled && current.QualityResult != "expired" ||
				!enabled && (current.QualityResult != "disabled" || current.QualityExpiresAt != 0) {
				t.Fatal("expired quality passed or disabled quality remained visible")
			}
		}
	}
}

func TestStudioDynamicExcludesStaticAndDirect(t *testing.T) {
	static := sampleRelay(1)
	static.Host, static.Inbound = "192.0.2.25", "shadowsocks"
	for _, r := range []RelayRequest{static, {Protocol: "direct"}} {
		t.Run(r.Protocol, func(t *testing.T) {
			setupBulkDB(t)
			if _, err := r.Create(1, nil); err != nil {
				t.Fatal(err)
			}
			mockReady(t, studioRequest(t, StudioRequest{}).Nodes[0])
			v := studioRequest(t, StudioRequest{Action: "create", Scope: "all_nodes", Entry: "edge.example.org", Name: "All"})
			row := dynamicRow(t, v.Token)
			if row.Connection == nil || row.Dynamic != nil || row.IP == "" || row.Observed == "" {
				t.Fatal("ordinary exit should retain its connection and DNS results without dynamic IP controls")
			}
			for _, action := range []string{"status", "check", "rotate"} {
				req := StudioDynamicRequest{ServerID: v.Grants[0].ID, NodeID: row.ID, Action: action, Version: strings.Repeat("0", 64)}
				if !errors.Is(rejectDynamic(t, req, v.Token), ErrDynamicForbidden) {
					t.Fatal("expected forbidden for", action)
				}
			}
		})
	}
}

func TestStudioDynamicStaticOverride(t *testing.T) {
	for _, provider := range []string{"iproyal", "ipdunar"} {
		t.Run(provider, func(t *testing.T) {
			testDynamicStaticOverride(t, provider)
		})
	}
}
func testDynamicStaticOverride(t *testing.T, provider string) {
	r, v := dynamicFixtureProvider(t, "vless", provider)
	n := v.Nodes[0]
	before := dynamicRow(t, v.Token)
	if before.Dynamic == nil {
		t.Fatal("missing dynamic node")
	}
	studioRequest(t, StudioRequest{Action: "line", ID: n.ID, Country: n.Country, IPType: "static"})
	if row := dynamicRow(t, v.Token); row.Dynamic != nil || !reflect.DeepEqual(row.Connection, before.Connection) {
		t.Fatal("static override retained dynamic controls or changed credentials")
	}
	for _, action := range []string{"status", "check", "rotate"} {
		req := StudioDynamicRequest{ServerID: v.Grants[0].ID, NodeID: n.ID, Action: action, Version: before.Dynamic.Version}
		rejectDynamic(t, req, v.Token)
	}
	checkRelayProxy(t, n, r)
}

func TestStudioDynamicDNSPause(t *testing.T) {
	for _, provider := range []string{"iproyal", "ipdunar"} {
		t.Run(provider, func(t *testing.T) {
			testDynamicDNSPause(t, provider)
		})
	}
}
func testDynamicDNSPause(t *testing.T, provider string) {
	r, v := dynamicFixtureProvider(t, "vless", provider)
	n := v.Nodes[0]
	if err := storeObservation(1, n, Observation{Fingerprint: n.fp, IP: n.IP, Resolver: "192.0.2.3",
		ResolverCountry: "CN", Checked: time.Now().UTC().Format(time.RFC3339)}); err != nil {
		t.Fatal(err)
	}
	row := dynamicRow(t, v.Token)
	if row.BlockReason != "dns_cn" || row.Connection != nil || row.Dynamic == nil || row.Dynamic.CanCheck || row.Dynamic.CanRotate {
		t.Fatal("paused subscription retained credentials or dynamic controls")
	}
	for _, action := range []string{"check", "rotate"} {
		req := StudioDynamicRequest{ServerID: v.Grants[0].ID, NodeID: n.ID, Action: action, Version: row.Dynamic.Version}
		rejectDynamic(t, req, v.Token)
	}
	checkRelayProxy(t, n, r)
}
