package service

import (
	"context"
	"io"
	"net"
	"testing"
	"time"

	"github.com/miekg/dns"
)

func TestStudioCNIsolation(t *testing.T) {
	v := studioTestServer(t, 1, 1)
	n, other := v.Nodes[0], v.Nodes[1]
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
		for _, g := range gates {
			l, e := net.Listen("unix", g.socket)
			if e != nil {
				t.Fatal(e)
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
	}
	t.Cleanup(closeStudioGates)
	start()
	connect := func(id string) net.Conn {
		c, e := net.DialTimeout("tcp", gates[id].listener.Addr().String(), time.Second)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { c.Close() })
		return c
	}
	echo := func(c net.Conn, want bool) {
		t.Helper()
		c.SetDeadline(time.Now().Add(time.Second))
		_, err := c.Write([]byte("X"))
		var b [1]byte
		if err == nil {
			_, err = io.ReadFull(c, b[:])
		}
		if ne, ok := err.(net.Error); ok && ne.Timeout() {
			t.Fatal("connection stalled instead of closing")
		}
		if (err == nil && b[0] == 'X') != want {
			t.Fatalf("want forwarding=%v err=%v", want, err)
		}
	}
	c, d := connect(n.ID), connect(other.ID)
	echo(c, true)
	echo(d, true)
	store := func(cc, fail string) {
		t.Helper()
		o := Observation{Fingerprint: n.fp, IP: "192.0.2.1", Resolver: "192.0.2.2", ResolverCountry: cc, Checked: time.Now().UTC().Format(time.RFC3339), Failure: fail}
		if cc == "" {
			o.Resolver = ""
		}
		if err := storeObservation(1, n, o); err != nil {
			t.Fatal(err)
		}
	}
	store("CN", "DNS 解析器国家与所选国家不同")
	echo(c, false)
	echo(connect(n.ID), false)
	echo(d, true)
	assertPaused := func() {
		t.Helper()
		rows := snapshotRows(t, v.Token)
		if len(rows) != 2 || rows[0].ID != n.ID || rows[0].Health != "paused" || rows[0].BlockReason != "dns_cn" || rows[0].PausedAt == "" || rows[0].Connection != nil || rows[1].Connection == nil {
			t.Fatal("subscription isolation")
		}
	}
	assertPaused()
	for _, cc := range []string{"", "XX", "ZZ", "MY"} {
		store(cc, "DoH 查询失败")
		assertPaused()
	}
	store("ZZ", "")
	assertPaused()
	closeStudioGates()
	start()
	echo(connect(n.ID), false)
	echo(connect(other.ID), true)
	assertPaused()
	store("MY", "")
	echo(connect(n.ID), true)
	if rows := snapshotRows(t, v.Token); rows[0].Connection == nil || rows[0].ID != n.ID || rows[0].BlockReason != "" {
		t.Fatal("failed restore")
	}
}

func TestStudioResolverCountryFormats(t *testing.T) {
	q := new(dns.Msg).SetQuestion("01234567.test.dnscheck.tools.", dns.TypeTXT)
	const br = "FROM: 192.0.2.4#39054 (TLS) - AS64500 - Example, Inc. - BR"
	const us = "FROM: 2001:db8::1#53068 (TLS) - EXAMPLE-NET - Example Networks - US"
	const cn = "FROM: 192.0.2.5#1234 (TLS) - AS64501 - Example - CN"
	for _, tc := range []struct {
		name        string
		answers     []string
		ip, country string
	}{
		{"IPv4", []string{"ID: 12345", br}, "192.0.2.4", "BR"},
		{"IPv6", []string{us}, "2001:db8::1", "US"},
		{"legacy", []string{"FROM: 192.0.2.1#1234 - Network, MY"}, "192.0.2.1", "MY"},
		{"invalid", []string{"FROM: 192.0.2.7#1234 - Example - ZZ"}, "", ""},
		{"private", []string{"FROM: 10.0.0.1#1234 - Example - BR"}, "", ""},
		{"mixed", []string{br, us}, "", ""},
		{"mainland overrides mixed", []string{br, us, cn}, "192.0.2.5", "CN"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := new(dns.Msg).SetReply(q)
			for _, s := range tc.answers {
				a.Answer = append(a.Answer, &dns.TXT{Hdr: dns.RR_Header{Name: q.Question[0].Name, Rrtype: dns.TypeTXT, Class: dns.ClassINET}, Txt: []string{s}})
			}
			wire, err := a.Pack()
			if err != nil {
				t.Fatal(err)
			}
			if ip, cc := observedResolver(q, wire); ip != tc.ip || cc != tc.country {
				t.Fatalf("got %q %q, want %q %q", ip, cc, tc.ip, tc.country)
			}
		})
	}
}

func TestStudioDNSPriority(t *testing.T) {
	q := new(dns.Msg)
	q.SetQuestion("isolated.invalid.", dns.TypeTXT)
	answer := new(dns.Msg)
	answer.SetReply(q)
	for _, cc := range []string{"MY", "CN", "SG"} {
		answer.Answer = append(answer.Answer, &dns.TXT{Hdr: dns.RR_Header{Name: q.Question[0].Name, Rrtype: dns.TypeTXT, Class: dns.ClassINET}, Txt: []string{"FROM: 192.0.2.5#443 - test, " + cc}})
	}
	wire, err := answer.Pack()
	if err != nil {
		t.Fatal(err)
	}
	ip, cc := observedResolver(q, wire)
	if cc != "CN" {
		t.Fatal("CN hidden by earlier non-CN answer")
	}
	attempts := 0
	got := retryStudioProbe(t.Context(), studioItem{}, func(context.Context, studioItem) Observation {
		attempts++
		if attempts > 1 {
			return Observation{ResolverCountry: "MY"}
		}
		return Observation{Resolver: ip, ResolverCountry: cc, Failure: "mismatch"}
	})
	if attempts != 1 || got.ResolverCountry != "CN" {
		t.Fatal("CN overwritten by retry")
	}
}
