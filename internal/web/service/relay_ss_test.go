package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

func TestStudioStandaloneSS(t *testing.T) {
	setupBulkDB(t)
	r := sampleRelay(1)
	r.Inbound = "shadowsocks"
	attempts := 0
	_, err := r.Create(1, func() error {
		attempts++
		if attempts == 1 {
			return errors.New("test failure")
		}
		return nil
	})
	if err == nil || attempts != 2 {
		t.Fatal("SS rollback failed")
	}
	created, err := r.Create(1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if created.Method != relaySSMethod || created.Password == "" || created.Password == r.Password || created.Port < 1 || created.UUID != "" || created.SNI != "" || created.ShortID != "" || created.PublicKey != "" {
		t.Fatal("wrong SS credentials")
	}
	if _, err = r.Create(1, nil); err == nil {
		t.Fatal("duplicate SS")
	}
	v := studioRequest(t, StudioRequest{Action: "saveServer", Name: "test", Entry: "edge.example.org"})
	if len(v.Nodes) != 1 || len(v.PreviewNodes) != 1 || v.PreviewNodes[0].Protocol != "ss" || v.PreviewNodes[0].Connection != nil || len(snapshotRows(t, v.Token)) != 0 {
		t.Fatal("expected SS in preview, empty feed for legacy client")
	}
	n := v.Nodes[0]
	modern := func() []studioRow {
		t.Helper()
		feed, e := StudioSnapshotFor(v.Token, true, "vless, ss")
		if e != nil {
			t.Fatal(e)
		}
		return feed.(map[string]any)["nodes"].([]studioRow)
	}
	if rows := modern(); len(rows) != 1 || rows[0].Connection["protocol"] != "ss" || rows[0].Connection["password"] != created.Password || rows[0].Connection["cipher"] != relaySSMethod {
		t.Fatal("missing SS connection")
	}
	if e := storeObservation(1, n, Observation{Fingerprint: n.fp, IP: "192.0.2.1", Resolver: "192.0.2.2", ResolverCountry: "CN", Checked: time.Now().UTC().Format(time.RFC3339)}); e != nil {
		t.Fatal(e)
	}
	if rows := modern(); len(rows) != 1 || rows[0].Health != "paused" || rows[0].Connection != nil || rows[0].Protocol != "ss" {
		t.Fatal("paused SS included credentials")
	}
	mockReady(t, n)
	list, err := ReadRelays(1, 0)
	if err != nil || len(list.([]RelaySummary)) != 1 || list.([]RelaySummary)[0].Inbound != model.Shadowsocks {
		t.Fatal("missing SS row")
	}
	for _, payload := range []any{list, v} {
		raw := string(mustJSON(t, payload))
		if strings.Contains(raw, created.Password) || strings.Contains(raw, r.Password) {
			t.Fatal("secret in list")
		}
	}
	if _, err := ReadRelays(2, n.InboundID); err == nil {
		t.Fatal("access across owners")
	}
	detail, err := ReadRelays(1, n.InboundID)
	if err != nil || detail.(RelayResult) != *created {
		t.Fatal("wrong SS share data")
	}
	client, stop, err := studioClient(*created, "quad9")
	if err != nil || client == nil {
		t.Fatal(err)
	}
	stop()
	cfg, err := new(XrayService).GetXrayConfig()
	if err != nil {
		t.Fatal(err)
	}
	var in model.Inbound
	if studioDB().First(&in, n.InboundID).Error != nil || in.Protocol != model.Shadowsocks || strings.Contains(in.StreamSettings, "reality") {
		t.Fatal("unexpected SS storage")
	}
	var data struct{ Clients []model.Client }
	if json.Unmarshal([]byte(in.Settings), &data) != nil || len(data.Clients) != 1 {
		t.Fatal("invalid client")
	}
	var count int
	for _, live := range cfg.InboundConfigs {
		if live.StudioID == n.ID {
			count++
			if !studioApplied(live, in, data.Clients[0]) {
				t.Fatal("running SS must match stored client")
			}
		}
	}
	if count != 1 {
		t.Fatal("wanted one gated inbound")
	}
	studioRequest(t, StudioRequest{Action: "line", ID: n.ID, Name: "renamed", Country: "TH"})
	if _, err := sampleRelay(2).Create(1, nil); err != nil {
		t.Fatal(err)
	}
	if rows := snapshotRows(t, v.Token); len(rows) != 1 || rows[0].Name != "MY-02" || rows[0].Connection["protocol"] != "vless" {
		t.Fatal("mixed feed")
	}
	if err := studioDB().Model(&model.Inbound{}).Where("id = ?", in.Id).Update("enable", false).Error; err != nil {
		t.Fatal(err)
	}
	if rows := modern(); len(rows) != 2 || rows[0].Connection != nil || rows[0].Health != "disabled" || len(snapshotRows(t, v.Token)) != 1 {
		t.Fatal("disabled SS exposed")
	}
	after := studioRequest(t, StudioRequest{Action: "delete", ID: n.ID})
	if len(after.Nodes) != 1 || after.Nodes[0].Name != "MY-02" {
		t.Fatal("SS deletion affected VLESS")
	}
	var clients int64
	if studioDB().Model(&model.ClientRecord{}).Where("email = ?", data.Clients[0].Email).Count(&clients).Error != nil || clients != 0 {
		t.Fatal("orphan client")
	}
}

func TestStudioSSGate(t *testing.T) {
	setupBulkDB(t)
	r := sampleRelay(1)
	r.Inbound = "shadowsocks"
	if _, err := r.Create(1, nil); err != nil {
		t.Fatal(err)
	}
	n := studioRequest(t, StudioRequest{}).Nodes[0]
	cfg, err := new(XrayService).GetXrayConfig()
	if err != nil {
		t.Fatal(err)
	}
	for i := range cfg.InboundConfigs {
		cfg.InboundConfigs[i].Listen = []byte(`"127.0.0.1"`)
	}
	start := func() {
		if err := prepareStudioGates(cfg); err != nil {
			t.Fatal(err)
		}
		g := gates[n.ID]
		if g == nil || g.network != "tcp4" || !strings.HasPrefix(g.socket, "127.0.0.1:") {
			t.Fatal("expected loopback SS backend")
		}
		l, err := net.Listen(g.network, g.socket)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { l.Close() })
		go func() {
			for {
				c, err := l.Accept()
				if err != nil {
					return
				}
				go func() { defer c.Close(); io.Copy(c, c) }()
			}
		}()
	}
	t.Cleanup(closeStudioGates)
	start()
	dial := func(address string) net.Conn {
		c, err := net.DialTimeout("tcp4", address, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		return c
	}
	public := gates[n.ID].listener.Addr().String()
	echo := func(c net.Conn, want bool) {
		t.Helper()
		c.SetDeadline(time.Now().Add(2 * time.Second))
		_, err := c.Write([]byte("s"))
		var b [1]byte
		if err == nil {
			_, err = io.ReadFull(c, b[:])
		}
		if e, ok := err.(net.Error); ok && e.Timeout() {
			t.Fatal("connection stalled")
		}
		if (err == nil && b[0] == 's') != want {
			t.Fatal("unexpected gate state")
		}
	}
	observe := func(cc string) {
		if err := storeObservation(1, n, Observation{Fingerprint: n.fp, IP: "192.0.2.1", Resolver: "192.0.2.2", ResolverCountry: cc, Checked: time.Now().UTC().Format(time.RFC3339)}); err != nil {
			t.Fatal(err)
		}
	}
	c := dial(public)
	echo(c, true)
	observe("CN")
	echo(c, false)
	echo(dial(public), false)
	closeStudioGates()
	start()
	echo(dial(public), false)
	port, closeBridge, err := studioProbeBridge(context.Background(), n.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer closeBridge()
	echo(dial((&net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port}).String()), true)
	observe("MY")
	echo(dial(public), true)
}
