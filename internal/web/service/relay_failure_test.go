package service

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestDiagnosisStageMessages(t *testing.T) {
	for _, tc := range []struct {
		name   string
		dns    bool
		status int
		err    error
		msg    string
	}{
		{"blocked", false, 403, nil, "测试网站访问失败（HTTP 403）"},
		{"limited", false, 429, nil, "测试网站访问失败（HTTP 429）"},
		{"bad body", false, 200, nil, invalidProbeIP},
		{"timeout", false, 0, context.DeadlineExceeded, probeTimeout},
		{"tls", false, 0, &tls.CertificateVerificationError{Err: errors.New("secret")}, "测试网站证书验证失败"},
		{"entry", false, 0, errProbeEntry, "节点入口连接失败"},
		{"body", false, 0, errProbeBody, "测试网站响应中断"},
		{"disconnected", false, 0, io.EOF, probeDropped},
		{"dns timeout", true, 0, context.DeadlineExceeded, "DNS 查询超时"},
		{"dns service", true, 503, nil, "DNS 查询失败（HTTP 503）"},
		{"dns unknown", true, 200, nil, dnsRegionUnverified},
		{"distinct dns fault", true, 0, errors.New("private-token"), "DNS 查询失败"},
		{"unknown", false, 0, errors.New("socks://user:secret@host"), probeUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			client := &http.Client{Transport: studioTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				if tc.dns && calls == 1 {
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("ip=192.0.2.77\n"))}, nil
				}
				if tc.err != nil {
					return nil, tc.err
				}
				return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader("unknown page"))}, nil
			})}
			n := studioItem{studioRow: studioRow{DNS: Policy{"quad9", true}}}
			o := probeEndpoints(t.Context(), client, n, &Observation{})
			if o.Failure != tc.msg || (o.IP != "") != tc.dns || calls != map[bool]int{true: 2, false: 1}[tc.dns] {
				t.Fatalf("unexpected diagnosis %q calls=%d", o.Failure, calls)
			}
			if !tc.dns {
				_, err := (RelayDiagnosis{Kind: "latency"}).measure(t.Context(), 1, n, client)
				if err == nil || err.Error() != tc.msg {
					t.Fatal("wrong latency result", err)
				}
			}
		})
	}
}

func TestDiagnosisBridgeEvidence(t *testing.T) {
	o := measureStudio(t.Context(), studioItem{studioRow: studioRow{ID: "nonexistent-gate"}})
	if o.Failure != errProbeEntry.Error() || o.IP != "" {
		t.Fatal("missing gate not diagnosed")
	}
	tr := new(bridgeTransport)
	tr.RoundTripper = studioTransport(func(_ *http.Request) (*http.Response, error) {
		tr.failed.Store(true)
		return nil, io.EOF
	})
	_, err := probeExit(t.Context(), &http.Client{Transport: tr}, false)
	if !errors.Is(err, errProbeEntry) {
		t.Fatal("bridge failure lost")
	}
	tr.RoundTripper = studioTransport(func(_ *http.Request) (*http.Response, error) { return nil, io.EOF })
	_, err = probeExit(t.Context(), &http.Client{Transport: tr}, false)
	if errors.Is(err, errProbeEntry) {
		t.Fatal("stale bridge failure")
	}
}

func TestDiagnosisHTTPProxy(t *testing.T) {
	for _, s := range []struct {
		code int
		want error
	}{{407, errProxyAuth}, {403, errProxyDenied}, {502, errProxyDial}} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "CONNECT" || r.Host != "1.1.1.1:443" || r.Header.Get("Proxy-Authorization") == "" {
				t.Error("not an authenticated CONNECT to the pinned test endpoint")
			}
			w.WriteHeader(s.code)
		}))
		addr := srv.Listener.Addr().(*net.TCPAddr)
		r := sampleRelay(1)
		r.Protocol, r.Host, r.Port = "http", "127.0.0.1", addr.Port
		client := comparisonClient(t.Context(), r, &studioGate{active: make(map[net.Conn]bool)})
		ip, err := probeExit(t.Context(), client, false)
		srv.Close()
		if got := comparisonMessage(ip, err, probeUnknown); got != s.want.Error() {
			t.Fatalf("HTTP %d: %q", s.code, got)
		}
		tr := client.Transport.(*http.Transport)
		if c, err := tr.DialContext(t.Context(), "tcp", "1.1.1.1:443"); c != nil || !errors.Is(err, errProxyDial) {
			t.Fatal("proxy-only dial not enforced")
		}
	}
}

func TestDiagnosisSOCKS5(t *testing.T) {
	for _, auth := range []bool{false, true} {
		ln, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		r := sampleRelay(1)
		r.Host, r.Port = "127.0.0.1", ln.Addr().(*net.TCPAddr).Port
		done := make(chan struct{})
		go func() {
			defer close(done)
			c, e := ln.Accept()
			if e != nil {
				return
			}
			defer c.Close()
			_ = c.SetDeadline(time.Now().Add(3 * time.Second))
			buf := make([]byte, 256)
			if _, e = io.ReadFull(c, buf[:2]); e != nil {
				return
			}
			if _, e = io.ReadFull(c, buf[:int(buf[1])]); e != nil {
				return
			}
			if auth {
				c.Write([]byte{5, 2})
				if _, e = io.ReadFull(c, buf[:3+len(r.Username)+len(r.Password)]); e != nil {
					return
				}
				c.Write([]byte{1, 1})
			} else {
				c.Write([]byte{5, 0})
				if _, e = io.ReadFull(c, buf[:10]); e != nil {
					return
				}
				c.Write([]byte{5, 2, 0, 1, 0, 0, 0, 0, 0, 0})
			}
		}()
		ip, err := probeExit(t.Context(), comparisonClient(t.Context(), r, &studioGate{active: make(map[net.Conn]bool)}), false)
		ln.Close()
		<-done
		want := errProxyDenied
		if auth {
			want = errProxyAuth
		}
		if got := comparisonMessage(ip, err, probeUnknown); got != want.Error() {
			t.Fatalf("auth=%v got=%q", auth, got)
		}
	}
}

func TestDiagnosisBoundComparison(t *testing.T) {
	setupBulkDB(t)
	calls := make(chan struct{}, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls <- struct{}{}
		w.WriteHeader(http.StatusProxyAuthRequired)
	}))
	defer srv.Close()
	req := sampleRelay(1)
	req.Protocol, req.Host, req.Port = "http", "127.0.0.1", srv.Listener.Addr().(*net.TCPAddr).Port
	if _, err := req.Create(1, nil); err != nil {
		t.Fatal(err)
	}
	v := studioSelectAll(t)
	n := v.Nodes[0]
	n.Health = "ready"
	g := &studioGate{active: map[net.Conn]bool{}}
	studioLock.Lock()
	gates[n.ID] = g
	studioLock.Unlock()
	t.Cleanup(func() { studioLock.Lock(); delete(gates, n.ID); studioLock.Unlock() })
	g.setBlocked(true)
	if refineProbeFailure(t.Context(), 1, n, probeTimeout) != probeTimeout {
		t.Fatal("blocked gate")
	}
	g.setBlocked(false)
	short, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if refineProbeFailure(short, 1, n, probeTimeout) != probeTimeout {
		t.Fatal("insufficient time for comparison")
	}
	wrong := n
	wrong.fp = "obsolete"
	blocked := n
	blocked.Health = "paused"
	direct := n
	direct.Kind = "server_direct"
	disabled := n
	disabled.Enabled = false
	for _, x := range []studioItem{wrong, blocked, direct, disabled} {
		if refineProbeFailure(t.Context(), 1, x, probeTimeout) != probeTimeout {
			t.Fatal("out-of-scope comparison")
		}
	}
	if refineProbeFailure(t.Context(), 2, n, probeTimeout) != probeTimeout || refineProbeFailure(t.Context(), 1, n, "DNS 查询失败") != "DNS 查询失败" || len(calls) != 0 {
		t.Fatal("unexpected request")
	}
	got := refineProbeFailure(t.Context(), 1, n, probeDropped)
	if got != errProxyAuth.Error() || len(calls) != 1 {
		t.Fatalf("proxy comparison failed %q (%d calls)", got, len(calls))
	}
	if err := storeObservation(1, n, Observation{Fingerprint: n.fp, Failure: got, Checked: time.Now().UTC().Format(time.RFC3339)}); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(dynamicRow(t, v.Token))
	if strings.Contains(string(raw), got) || strings.Contains(string(raw), req.Password) {
		t.Fatal("diagnostics or upstream credentials leaked to router")
	}
	if comparisonMessage("198.51.100.7", nil, probeDropped) != "节点链路检测失败，代理复测正常" {
		t.Fatal("comparison success must not imply node success")
	}
	if comparisonMessage("", &url.Error{Op: "GET", URL: "private", Err: fmt.Errorf("auth failed: private")}, probeTimeout) != probeTimeout {
		t.Fatal("untyped error should remain inconclusive")
	}
}
