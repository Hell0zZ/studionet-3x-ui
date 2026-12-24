package service

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/xray"
)

// Each authenticated SOCKS exit redirects to its own TLS marker. Even a working
// HTTPS connection must reach the right marker to count as a successful relay.
type abFixture struct {
	t         *testing.T
	nodes     []studioItem
	protocol  string
	target    string
	trust     *tls.Config
	royalPort int
}

func newABFixture(t *testing.T, protocol string, royalNode int) (*abFixture, studioView) {
	t.Helper()
	setupBulkDB(t)
	f := &abFixture{t: t, protocol: protocol}
	target := httptest.NewUnstartedServer(http.NotFoundHandler())
	target.Config.ErrorLog = log.New(io.Discard, "", 0) // Expected REALITY probes against a self-signed certificate.
	target.EnableHTTP2 = true
	target.StartTLS()
	t.Cleanup(target.Close)
	f.target = target.Listener.Addr().String()
	const template = `{"log":{"loglevel":"none"},"outbounds":[{"tag":"blocked","protocol":"blackhole"}],"routing":{"rules":[]}}`
	if err := new(SettingService).saveSetting("xrayTemplateConfig", template); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 5; i++ {
		f.addNode(i, i == royalNode)
	}
	server := legacyStudioGrant(t, "server", "main", "", "127.0.0.1")
	f.nodes = server.Nodes
	if len(f.nodes) != 5 {
		t.Fatal("expected five relay nodes")
	}
	return f, server
}

func (f *abFixture) addNode(i int, dynamic bool) {
	t := f.t
	t.Helper()

	marker := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "%d:%s", i, r.URL.Path)
	}))
	t.Cleanup(marker.Close)
	if i == 1 {
		f.trust = marker.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
		f.trust.ServerName = "127.0.0.1"
		if f.protocol == "ss" {
			// Xray may drain up to 3383 bytes on an invalid SS password.
			// Pad the ClientHello so rejection is observable without a timeout.
			f.trust.NextProtos = []string{"http/1.1"}
			for k := range 18 {
				f.trust.NextProtos = append(f.trust.NextProtos, fmt.Sprintf("test-%0200d", k))
			}
		}
	}
	port := freeLoopbackPort(t)
	req := sampleRelay(i)
	req.Host, req.Port = "127.0.0.1", port
	if dynamic {
		f.royalPort = port
		req.Host, req.Port, req.Provider = "geo.iproyal.com", 12321, "iproyal"
		req.Password = "mock_country-my_city-kualalumpur_session-aBcD1234_lifetime-30m_streaming-1"
	}
	req.Inbound = "vless"
	if f.protocol == "ss" {
		req.Inbound = "shadowsocks"
	}
	mock := &xray.Config{
		LogConfig: []byte(`{"loglevel":"none"}`),
		InboundConfigs: []xray.InboundConfig{{
			Tag: "mock", Protocol: "socks", Listen: mustJSON(t, "127.0.0.1"), Port: port,
			Settings: mustJSON(t, map[string]any{"auth": "password", "accounts": []relayAccount{{User: req.Username, Pass: req.Password}}}),
		}},
		OutboundConfigs: mustJSON(t, []any{map[string]any{"tag": "fixture", "protocol": "freedom", "settings": map[string]string{"redirect": marker.Listener.Addr().String()}}}),
	}
	startIsolationInstance(t, mock)
	if _, err := req.Create(1, nil); err != nil {
		t.Fatal(err)
	}
}

func (f *abFixture) start() {
	t := f.t
	t.Helper()
	cfg, err := new(XrayService).GetXrayConfig()
	if err != nil {
		t.Fatal(err)
	}
	if f.royalPort != 0 {
		// Keep provider settings in the DB but never contact the real gateway.
		gateway := []byte(`"address":"geo.iproyal.com","port":12321`)
		local := []byte(fmt.Sprintf(`"address":"127.0.0.1","port":%d`, f.royalPort))
		if bytes.Count(cfg.OutboundConfigs, gateway) != 1 {
			t.Fatal("expected one IPRoyal gateway to redirect to loopback")
		}
		cfg.OutboundConfigs = bytes.ReplaceAll(cfg.OutboundConfigs, gateway, local)
	}
	for i := range cfg.InboundConfigs {
		in := &cfg.InboundConfigs[i]
		in.Listen = mustJSON(t, "127.0.0.1")
		if in.Protocol == "vless" {
			replaced := strings.ReplaceAll(string(in.StreamSettings), defaultRelaySNI+":443", f.target)
			if replaced == string(in.StreamSettings) {
				t.Fatal("REALITY target not redirected to loopback")
			}
			in.StreamSettings = []byte(replaced)
		}
	}
	if err := prepareStudioGates(cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(closeStudioGates)
	for i := range cfg.InboundConfigs {
		in := &cfg.InboundConfigs[i]
		if in.Protocol == "shadowsocks" {
			addr, err := netip.ParseAddrPort(in.StudioSocket)
			if err != nil || !addr.Addr().IsLoopback() {
				t.Fatal("invalid private SS listener")
			}
			in.Listen, in.Port = mustJSON(t, addr.Addr().String()), int(addr.Port())
		} else {
			in.Listen = mustJSON(t, in.StudioSocket)
		}
	}
	startIsolationInstance(t, cfg)
}

func (f *abFixture) filter(nodes ...int) string {
	var ids []string
	for _, n := range nodes {
		ids = append(ids, f.nodes[n-1].ID)
	}
	return strings.Join(ids, ",")
}

func (f *abFixture) create(name string, nodes ...int) (id, token string) {
	f.t.Helper()
	v := studioRequest(f.t, StudioRequest{Action: "create", Name: name, Scope: "selected", Filter: f.filter(nodes...)})
	for _, g := range v.Grants {
		if g.Name == name {
			return g.ID, v.Token
		}
	}
	f.t.Fatal("missing grant", name)
	return "", ""
}

func (f *abFixture) rows(token string) []studioRow {
	f.t.Helper()
	s, err := StudioSnapshotFor(token, true, "vless,ss")
	if err != nil {
		f.t.Fatal(err)
	}
	return s.(map[string]any)["nodes"].([]studioRow)
}

func (f *abFixture) blocked(token string, node int, health string) {
	f.t.Helper()
	for _, row := range f.rows(token) {
		if row.ID == f.nodes[node-1].ID && row.Health == health && row.Connection == nil &&
			(health != "paused" || row.BlockReason == "dns_cn" && row.PausedAt != "") {
			return
		}
	}
	f.t.Fatalf("node %d missing %s status or still disclosing credentials", node, health)
}

func (f *abFixture) feed(token string, nodes ...int) map[int]RelayResult {
	t := f.t
	t.Helper()
	rows := f.rows(token)
	if len(rows) != len(nodes) {
		t.Fatalf("expected %d nodes, got %d", len(nodes), len(rows))
	}
	out := map[int]RelayResult{}
	for i, n := range nodes {
		row := rows[i]
		c := row.Connection
		if row.ID != f.nodes[n-1].ID || c["server"] != "127.0.0.1" || c["protocol"] != f.protocol {
			t.Fatalf("wrong or unavailable node %d (health %s)", n, row.Health)
		}
		r := RelayResult{Port: c["port"].(int)}
		if f.protocol == "vless" {
			r.UUID, r.SNI = c["uuid"].(string), c["sni"].(string)
			r.PublicKey, r.ShortID = c["public_key"].(string), c["short_id"].(string)
		} else {
			r.Method, r.Password = c["cipher"].(string), c["password"].(string)
		}
		out[n] = r
	}
	return out
}

// Bypass HTTP connection pooling and retries. All checks on an abStream use
// the original TLS connection, including checks after other grants change.
type abStream struct {
	conn   *tls.Conn
	reader *bufio.Reader
	node   int
	round  int
}

func (f *abFixture) dial(c RelayResult) (*tls.Conn, func(), error) {
	t := f.t
	t.Helper()
	client, stop, err := studioClient(c, "quad9")
	if err != nil {
		t.Fatal("invalid subscription credentials")
	}
	raw, err := client.Transport.(*http.Transport).DialContext(t.Context(), "tcp", "127.0.0.1:443")
	if err != nil {
		stop()
		t.Fatal("could not initialize Xray client stream")
	}
	conn := tls.Client(raw, f.trust)
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	return conn, func() { _ = raw.Close(); stop() }, conn.HandshakeContext(ctx)
}

func (f *abFixture) open(c RelayResult, node int) *abStream {
	f.t.Helper()
	conn, closeConn, err := f.dial(c)
	f.t.Cleanup(closeConn)
	if err != nil {
		f.t.Fatalf("TLS handshake on node %d: %v", node, err)
	}
	s := &abStream{conn: conn, reader: bufio.NewReader(conn), node: node}
	s.check(f.t)
	return s
}

func (s *abStream) check(t *testing.T) {
	t.Helper()
	// Xray core.Dial returns an in-memory connection with no-op deadlines.
	timer := time.AfterFunc(5*time.Second, func() { _ = s.conn.NetConn().Close() })
	defer timer.Stop()
	s.round++
	if _, err := fmt.Fprintf(s.conn, "GET /%d HTTP/1.1\r\nHost: 127.0.0.1\r\n\r\n", s.round); err != nil {
		t.Fatalf("node %d write: %v", s.node, err)
	}
	res, err := http.ReadResponse(s.reader, nil)
	if err != nil {
		t.Fatalf("node %d read: %v", s.node, err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil || string(body) != fmt.Sprintf("%d:/%d", s.node, s.round) {
		t.Fatalf("node %d did not reach its SOCKS exit on the original connection", s.node)
	}
}

func (f *abFixture) reject(c RelayResult) {
	t := f.t
	t.Helper()
	// A retired port may already be gone. Do not let Xray retry a closed
	// listener while a later operation could legitimately re-enable it.
	probe, err := net.DialTimeout("tcp4", "127.0.0.1:"+strconv.Itoa(c.Port), time.Second)
	if errors.Is(err, syscall.ECONNREFUSED) {
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	probe.Close()
	_, closeConn, err := f.dial(c)
	closeConn()
	if err == nil || errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("unauthorized credentials reached an HTTPS marker or rejection timed out")
	}
}

func (f *abFixture) rejectToken(token string) {
	f.t.Helper()
	if _, err := StudioSnapshotFor(token, true, "vless,ss"); err != ErrStudioAuth {
		f.t.Fatal("inactive token still granted a subscription")
	}
}

// Authenticate the REALITY layer with the live destination's parameters,
// then try B's revoked application credential on that listener.
func (f *abFixture) rejectCrossPort(b, target RelayResult) {
	f.t.Helper()
	target.UUID, target.Password = b.UUID, b.Password
	f.reject(target)
}

func abDisconnected(t *testing.T, action string, start time.Time, streams ...*abStream) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for _, s := range streams {
		done := make(chan error, 1)
		go func() {
			_, err := s.reader.ReadByte()
			done <- err
		}()
		select {
		case err := <-done:
			if err == nil {
				t.Fatalf("%s: received business data on node %d after revocation", action, s.node)
			}
		case <-deadline:
			t.Fatalf("%s: node %d left a live connection open", action, s.node)
		}
	}
	t.Logf("%s closed %d existing streams in %s", action, len(streams), time.Since(start))
}

func TestStudioABIsolation(t *testing.T) {
	for _, protocol := range []string{"vless", "ss"} {
		t.Run(protocol, func(t *testing.T) {
			f, server := newABFixture(t, protocol, 0)
			// A is restored from storage at startup. B is added to a running core.
			_, aToken := f.create("A", 1, 2, 3)
			f.start()
			bID, bToken := f.create("B", 3, 4, 5)
			main := f.feed(server.Token, 1, 2, 3, 4, 5)
			a := f.feed(aToken, 1, 2, 3)
			b := f.feed(bToken, 3, 4, 5)
			ports, credentials := map[int]bool{}, map[string]bool{}
			for _, feed := range []map[int]RelayResult{main, a, b} {
				for n, c := range feed {
					secret := c.UUID + c.Password
					if c.Port < 1 || ports[c.Port] || secret == "" || credentials[secret] {
						t.Fatalf("node %d has missing or shared subscription endpoints", n)
					}
					ports[c.Port], credentials[secret] = true, true
				}
			}
			var m, alice, bob [6]*abStream
			for n := 1; n <= 5; n++ {
				m[n] = f.open(main[n], n)
				if n <= 3 {
					alice[n] = f.open(a[n], n)
				}
				if n >= 3 {
					bob[n] = f.open(b[n], n)
				}
			}
			// Disabling the shared node must close all three grants immediately.
			// Re-enable using only the retained listener, never restarting a process.
			three := f.nodes[2]
			toggle := new(InboundService)
			start := time.Now()
			if restart, err := toggle.SetPanelInboundEnable(three.InboundID, false); err != nil || restart {
				t.Fatalf("disable shared node: restart=%v, err=%v", restart, err)
			}
			abDisconnected(t, "disable shared node 3", start, m[3], alice[3], bob[3])
			for _, token := range []string{server.Token, aToken, bToken} {
				f.blocked(token, 3, "disabled")
			}
			for _, old := range []RelayResult{main[3], a[3], b[3]} {
				f.reject(old)
			}
			for _, s := range []*abStream{m[1], m[2], m[4], m[5], alice[1], alice[2], bob[4], bob[5]} {
				s.check(t)
			}
			if restart, err := toggle.SetInboundEnable(three.InboundID, true); err != nil || restart {
				t.Fatalf("enable shared node: restart=%v, err=%v", restart, err)
			}
			m[3], alice[3], bob[3] = f.open(main[3], 3), f.open(a[3], 3), f.open(b[3], 3)
			unaffected := func() {
				t.Helper()
				for _, s := range alice[1:4] {
					s.check(t)
				}
				m[3].check(t)
			}
			denyB := func(token string, old map[int]RelayResult) {
				t.Helper()
				f.rejectToken(token)
				for _, c := range old {
					f.reject(c)
				}
				f.rejectCrossPort(old[3], a[3])
				f.rejectCrossPort(old[3], main[3])
				unaffected()
			}

			start = time.Now()
			studioRequest(t, StudioRequest{Action: "disable", ID: bID})
			abDisconnected(t, "disable B", start, bob[3], bob[4], bob[5])
			denyB(bToken, b)
			studioRequest(t, StudioRequest{Action: "enable", ID: bID})
			b = f.feed(bToken, 3, 4, 5)
			for n := 3; n <= 5; n++ {
				bob[n] = f.open(b[n], n)
			}
			unaffected()

			// A node-wide DNS latch must stop both the shared and personal gates.
			five := f.nodes[4]
			start = time.Now()
			if err := storeObservation(1, five, Observation{Fingerprint: five.fp, Resolver: "192.0.2.8", ResolverCountry: "CN", Checked: start.UTC().Format(time.RFC3339)}); err != nil {
				t.Fatal(err)
			}
			abDisconnected(t, "DNS pause 5", start, m[5], bob[5])
			f.blocked(server.Token, 5, "paused")
			f.blocked(bToken, 5, "paused")
			f.reject(main[5])
			f.reject(b[5])
			unaffected()
			mockReady(t, five)
			m[5] = f.open(main[5], 5)
			bob[5] = f.open(b[5], 5)

			start = time.Now()
			studioRequest(t, StudioRequest{Action: "assign", ID: bID, Name: "B", Filter: f.filter(2, 3, 4)})
			abDisconnected(t, "unassign B5", start, bob[5])
			f.reject(b[5])
			m[5].check(t)
			unaffected()
			b = f.feed(bToken, 2, 3, 4)
			for n := 2; n <= 4; n++ {
				bob[n] = f.open(b[n], n)
			}

			start = time.Now()
			next := studioRequest(t, StudioRequest{Action: "rotate", ID: bID})
			abDisconnected(t, "rotate B", start, bob[2], bob[3], bob[4])
			denyB(bToken, b)
			bToken = next.Token
			b = f.feed(bToken, 2, 3, 4)
			for n := 2; n <= 4; n++ {
				bob[n] = f.open(b[n], n)
			}

			four := f.nodes[3]
			start = time.Now()
			if restart, err := toggle.SetPanelInboundEnable(four.InboundID, false); err != nil || restart {
				t.Fatalf("disable node 4: restart=%v, err=%v", restart, err)
			}
			abDisconnected(t, "disable node 4", start, m[4], bob[4])
			f.reject(main[4])
			f.reject(b[4])
			studioRequest(t, StudioRequest{Action: "delete", ID: four.ID})
			f.reject(main[4])
			f.reject(b[4])
			f.feed(server.Token, 1, 2, 3, 5)
			f.feed(bToken, 2, 3)
			bob[2].check(t)
			bob[3].check(t)
			unaffected()

			start = time.Now()
			studioRequest(t, StudioRequest{Action: "revoke", ID: bID})
			abDisconnected(t, "revoke B", start, bob[2], bob[3])
			denyB(bToken, b)
			f.feed(aToken, 1, 2, 3)
			f.open(a[3], 3)

			// Editing the historical link keeps its URL but gives it a
			// revocable endpoint. Original node credentials issued before
			// conversion are shared, so only a node-wide cutoff can stop them.
			studioRequest(t, StudioRequest{Action: "assign", ID: server.Server, Name: "Mine", Filter: f.filter(3)})
			converted := f.feed(server.Token, 3)[3]
			own := f.open(converted, 3)
			start = time.Now()
			studioRequest(t, StudioRequest{Action: "disable", ID: server.Server})
			abDisconnected(t, "disable converted link", start, own)
			f.rejectToken(server.Token)
			f.reject(converted)
			unaffected()
		})
	}
}

// The same five nodes were available at issue time. Only the explicit
// all_nodes grant may acquire the sixth node without an edit.
func TestStudioAutomaticSubscriptionIsolation(t *testing.T) {
	for _, protocol := range []string{"vless", "ss"} {
		t.Run(protocol, func(t *testing.T) {
			f, server := newABFixture(t, protocol, 0)
			_, fixed := f.create("Fixed", 1, 2, 3, 4, 5)
			auto := studioRequest(t, StudioRequest{Action: "create", Name: "Automatic", Scope: "all_nodes"})
			var id string
			for _, g := range auto.Grants {
				if g.Name == "Automatic" {
					id = g.ID
				}
			}
			if id == "" || auto.Token == "" {
				t.Fatal("missing automatic subscription")
			}
			f.addNode(6, false)
			f.nodes = studioRequest(t, StudioRequest{Action: "server"}).Nodes
			f.start()
			a := f.feed(auto.Token, 1, 2, 3, 4, 5, 6)
			b := f.feed(fixed, 1, 2, 3, 4, 5)
			main := f.feed(server.Token, 1, 2, 3, 4, 5, 6)
			original := f.open(main[6], 6)
			shared := f.open(b[3], 3)
			kept, added := f.open(a[3], 3), f.open(a[6], 6)
			f.rejectCrossPort(a[6], main[6])

			// Narrow the scope in place. Retained credentials and existing
			// streams must continue to work, including the other subscriber's.
			start := time.Now()
			studioRequest(t, StudioRequest{Action: "assign", Name: "Automatic", ID: id, Scope: "selected", Filter: f.filter(3)})
			abDisconnected(t, "narrow automatic grant", start, added)
			f.reject(a[6])
			if f.feed(auto.Token, 3)[3] != a[3] {
				t.Fatal("retained credentials changed")
			}
			original.check(t)
			shared.check(t)
			kept.check(t)

			studioRequest(t, StudioRequest{Action: "assign", Name: "Automatic", ID: id, Scope: "all_nodes"})
			next := f.feed(auto.Token, 1, 2, 3, 4, 5, 6)
			f.rejectCrossPort(a[6], next[6])
			added = f.open(next[6], 6)
			start = time.Now()
			studioRequest(t, StudioRequest{Action: "disable", ID: id})
			abDisconnected(t, "disable automatic grant", start, kept, added)
			f.rejectToken(auto.Token)
			f.reject(next[6])
			original.check(t)
			shared.check(t)
		})
	}
}

// Two real Xray hops, a personal subscription and an authenticated loopback
// SOCKS server. Inspect CONNECT itself, not a config string or TLS SNI.
func TestStudioSOCKS5HWire(t *testing.T) {
	for _, proto := range []string{"vless", "ss"} {
		t.Run(proto, func(t *testing.T) {
			f, _ := newABFixture(t, proto, 0)
			ln, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()
			id := f.nodes[0].ID
			info, err := ReadRelayProxy(1, id)
			if err != nil {
				t.Fatal(err)
			}
			r := sampleRelay(1)
			r.Protocol, r.Host, r.Port = relaySOCKS5H, "127.0.0.1", ln.Addr().(*net.TCPAddr).Port
			r.Username, r.Password = "u", "p"
			change := RelayProxyChange{Node: id, Revision: info.Revision, RelayRequest: r}
			if err := change.Apply(1, nil); err != nil {
				t.Fatal(err)
			}
			f.start()
			_, token := f.create("H", 1)
			client, stop, err := studioClient(f.feed(token, 1)[1], "")
			if err != nil {
				t.Fatal(err)
			}
			defer stop()
			for _, tc := range []struct{ dest, want string }{
				{"demo.invalid:443", "\x03\x0cdemo.invalid"},
				{"192.0.2.7:443", "\x01\xc0\x00\x02\x07"},
			} {
				raw, err := client.Transport.(*http.Transport).DialContext(t.Context(), "tcp", tc.dest)
				if err != nil {
					t.Fatal(err)
				}
				defer raw.Close()
				go func() { _, _ = io.WriteString(raw, "probe") }()
				end := time.Now().Add(10 * time.Second)
				_ = ln.SetDeadline(end)
				c, err := ln.Accept()
				if err != nil {
					t.Fatal(err)
				}
				defer c.Close()
				_ = c.SetDeadline(end)
				read := func(n int) []byte {
					t.Helper()
					b := make([]byte, n)
					if _, err := io.ReadFull(c, b); err != nil {
						t.Fatal(err)
					}
					return b
				}
				hello := read(2)
				if hello[0] != 5 || !bytes.Contains(read(int(hello[1])), []byte{2}) {
					t.Fatal("SOCKS5 authentication not offered")
				}
				if _, err := c.Write([]byte{5, 2}); err != nil {
					t.Fatal(err)
				}
				if string(read(5)) != "\x01\x01u\x01p" {
					t.Fatal("invalid mock authentication")
				}
				if _, err := c.Write([]byte{1, 0}); err != nil {
					t.Fatal(err)
				}
				if string(read(4)) != "\x05\x01\x00"+tc.want[:1] || string(read(len(tc.want)+1)) != tc.want[1:]+"\x01\xbb" {
					t.Fatal("wrong SOCKS CONNECT destination", tc.dest)
				}
				if _, err := c.Write([]byte{5, 0, 0, 1, 127, 0, 0, 1, 0, 80}); err != nil {
					t.Fatal(err)
				}
				if string(read(5)) != "probe" {
					t.Fatal("traffic did not reach SOCKS exit")
				}
				t.Logf("SOCKS CONNECT %s ATYP=%d; payload received", tc.dest, tc.want[0])
			}
		})
	}
}
