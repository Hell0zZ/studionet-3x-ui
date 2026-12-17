package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/miekg/dns"
)

func disabledRoyalFixture(t *testing.T, protocol string) (RelayDiagnosis, studioItem, string) {
	t.Helper()
	setupBulkDB(t)
	req := sampleRelay(1)
	req.Host, req.Port, req.Provider, req.Protocol = "geo.iproyal.com", 12321, "iproyal", protocol
	req.Password = "mock_country-my_session-aBcD1234_lifetime-30m"
	if protocol == "http" {
		req.Inbound = "shadowsocks"
	}
	if _, err := req.Create(1, nil); err != nil {
		t.Fatal(err)
	}
	v := studioSelectAll(t)
	t.Cleanup(closeStudioGates)
	if _, err := new(InboundService).SetPanelInboundEnable(v.Nodes[0].InboundID, false); err != nil {
		t.Fatal(err)
	}
	r := RelayDiagnosis{Node: v.Nodes[0].ID, Current: "aBcD1234", Kind: "dns"}
	n, err := r.target(1)
	if err != nil || !n.disabledRoyal() {
		t.Fatal("disabled IPRoyal node missing", err)
	}
	return r, n, v.Token
}

func diagnosticClient(t *testing.T, country string, dnsCalls *int) *http.Client {
	t.Helper()
	return &http.Client{Transport: studioTransport(func(r *http.Request) (*http.Response, error) {
		raw := []byte("ip=192.0.2.25\n")
		switch r.URL.String() {
		case "https://1.1.1.1/cdn-cgi/trace":
			if r.Method != "GET" {
				t.Fatal("expected a single HTTPS GET")
			}
		case "https://dns.quad9.net/dns-query":
			(*dnsCalls)++
			var q, a dns.Msg
			b, err := io.ReadAll(r.Body)
			if err != nil || q.Unpack(b) != nil || r.Method != "POST" {
				t.Fatal("bad DNS question")
			}
			a.SetReply(&q)
			a.Answer = []dns.RR{&dns.TXT{Hdr: dns.RR_Header{Name: q.Question[0].Name, Rrtype: dns.TypeTXT, Class: dns.ClassINET}, Txt: []string{"FROM: 192.0.2.4#1234 - Example, " + country}}}
			raw, err = a.Pack()
			if err != nil {
				t.Fatal(err)
			}
		default:
			t.Fatal("unexpected test destination")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(raw)))}, nil
	})}
}

func TestDisabledRoyalDiagnosis(t *testing.T) {
	for _, protocol := range []string{"http", "socks"} {
		t.Run(protocol, func(t *testing.T) {
			r, n, token := disabledRoyalFixture(t, protocol)
			client, closeClient, err := diagnosisClient(t.Context(), 1, n)
			if err != nil || client == nil {
				t.Fatal("could not initialize proxy-only client", err)
			}
			closeClient()
			if _, _, err := diagnosisClient(t.Context(), 2, n); err == nil {
				t.Fatal("other owner could probe")
			}
			if _, err := r.target(2); err == nil {
				t.Fatal("foreign node")
			}
			if _, _, err := studioProbeBridge(t.Context(), n.ID); err == nil {
				t.Fatal("unexpected inbound")
			}
			calls := 0
			run := func(region string) studioItem {
				t.Helper()
				before := calls
				if _, err := r.measure(t.Context(), 1, n, diagnosticClient(t, region, &calls)); err != nil {
					t.Fatal(err)
				}
				now, err := r.target(1)
				if err != nil || now.Enabled || now.Health != "disabled" || now.ResolverCountry != region || now.IP != "192.0.2.25" || now.RoyalSession != r.Current || calls != before+1 {
					t.Fatal("DNS check did not stay isolated or was retried", region, err)
				}
				feed, err := StudioSnapshotFor(token, true, "vless,ss")
				if err != nil {
					t.Fatal(err)
				}
				nodes := feed.(map[string]any)["nodes"].([]studioRow)
				if len(nodes) != 1 || nodes[0].Enabled || nodes[0].Connection != nil {
					t.Fatal("disabled credentials disclosed")
				}
				return now
			}
			n = run("MY")
			deadline := n.RoyalExpiresAt
			n = run("CN")
			if n.BlockReason != "dns_cn" || n.PausedAt == "" {
				t.Fatal("CN latch missing")
			}
			r.Kind = "latency"
			result, err := r.measure(t.Context(), 1, n, diagnosticClient(t, "MY", &calls))
			if err != nil || result.Millis < 1 || calls != 2 {
				t.Fatal("latency performed a DNS check", err)
			}
			after, err := r.target(1)
			if err != nil || after.PausedAt != n.PausedAt || after.Checked != n.Checked || after.ResolverCountry != "CN" || after.RoyalExpiresAt != deadline {
				t.Fatal("latency changed DNS, pause, or session")
			}
			r.Kind = "dns"
			n = run("MY")
			if n.BlockReason != "dns_cn" || n.RoyalExpiresAt != deadline {
				t.Fatal("disabled test released latch or changed countdown")
			}
			if _, err := new(InboundService).SetInboundEnable(n.InboundID, true); err != nil {
				t.Fatal(err)
			}
			if _, err := r.measure(t.Context(), 1, n, diagnosticClient(t, "MY", &calls)); !errors.Is(err, errDiagnosisChanged) {
				t.Fatal("stale DNS accepted after enable")
			}
		})
	}
}

func TestDiagnosisLatencySafety(t *testing.T) {
	r, n, _ := disabledRoyalFixture(t, "socks")
	r.Kind = "latency"
	if _, err := r.measure(t.Context(), 1, n, &http.Client{Transport: studioTransport(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("private-proxy-error")
	})}); err == nil || strings.Contains(err.Error(), "private-proxy-error") {
		t.Fatal("missing or unredacted error")
	}
	measuringStudio.Store(n.ID, struct{}{})
	defer measuringStudio.Delete(n.ID)
	if _, err := r.Run(t.Context(), 1); err == nil {
		t.Fatal("duplicate request accepted")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	r.Kind = "dns"
	if _, err := r.measure(ctx, 1, n, nil); err == nil {
		t.Fatal("cancelled check accepted")
	}
	if now, err := r.target(1); err != nil || now.Checked != "" || now.IP != "" {
		t.Fatal("failed checks changed state")
	}
}
