package ipquality

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func cleanPage() string {
	fill := func(body, keys string) string {
		var b strings.Builder
		for _, k := range strings.Split(keys, "|") {
			b.WriteString("<tr><td>" + k + "</td><td>-</td></tr>")
		}
		return strings.Replace(body, "</table>", b.String()+"</table>", 1)
	}
	return fill(fixtureGeo, "Coordinates of City|Local Time|Domain|Net Speed|ZIP Code|Weather Station|Mobile Carrier|Mobile Country Code|Mobile Network Code|Elevation|Address Type|Category|District|AS Domain|AS CIDR|Olson Time Zone") +
		fill(fixtureProxy, "Proxy Country|Proxy Region|Proxy City|Proxy ISP|Proxy Domain|Proxy Usage Type|Proxy ASN") + fixtureCode
}

func TestSessionExpiryIndependentOfSampleCache(t *testing.T) {
	now := time.Now().UTC()
	checked := now.Add(-12 * time.Minute)
	original := Report{CheckedAt: checked, ExpiresAt: checked.Add(cacheDuration), Passed: true}
	for _, minutes := range []int{1, 15, 30, 59} {
		r := original
		deadline := checked.Add(time.Duration(minutes) * time.Minute).UnixMilli()
		r.Until(deadline)
		if r.ExpiresAt.UnixMilli() != deadline || r.Passed != (minutes > 12) || !r.CheckedAt.Equal(checked) {
			t.Fatalf("unexpected session expiry for %d minutes", minutes)
		}
	}
	original.Until(0)
	if original.Passed || !original.ExpiresAt.Equal(checked.Add(cacheDuration)) {
		t.Fatal("missing lifetime extended an expired sample")
	}
}

func TestStrictQuality(t *testing.T) {
	checked := time.Now().UTC()
	clean := func() Data {
		d, err := Parse([]byte(cleanPage()), fixtureIP)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	ok := evaluate(fixtureIP, "MY", clean(), checked)
	if !ok.Passed || len(ok.Reasons) != 0 {
		t.Fatalf("unexpected rejection: %v", ok.Reasons)
	}
	ok.Until(checked.Add(-time.Second).UnixMilli())
	if ok.Passed {
		t.Fatal("expired green result")
	}
	for _, country := range []string{"", "SG", "my"} {
		if evaluate(fixtureIP, country, clean(), checked).Passed {
			t.Fatal("wrong or missing country passed")
		}
	}
	cases := map[string]func(*Data){
		"missing score":     func(d *Data) { d.FraudScore = nil },
		"one point":         func(d *Data) { *d.FraudScore = 1 },
		"no proxy metadata": func(d *Data) { d.IsProxy = nil },
		"proxy":             func(d *Data) { *d.IsProxy = true },
		"residential proxy": func(d *Data) { d.ProxyType = "RES" },
		"network":           func(d *Data) { d.ASUsageType = "DCH" },
		"mixed category":    func(d *Data) { d.UsageType = "ISP/MOB" },
		"threat":            func(d *Data) { d.Threat = "SCANNER" },
		"incomplete":        func(d *Data) { delete(d.Flags, "is_vpn") },
		"history":           func(d *Data) { *d.LastSeen = 1 },
		"no indicators":     func(d *Data) { d.Provider = "" },
		"mismatch":          func(d *Data) { d.Geo["ISP"] = "Different" },
		"empty field":       func(d *Data) { delete(d.Proxy, "Provider") },
		"bad asn":           func(d *Data) { d.ASN = "-" },
		"provider":          func(d *Data) { d.Provider = "example" },
	}
	for _, f := range flags {
		cases[f.key] = func(d *Data) { d.Flags[f.key] = true }
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			d := clean()
			change(&d)
			r := evaluate(fixtureIP, "MY", d, checked)
			if r.Passed || len(r.Reasons) == 0 {
				t.Fatal("should have a reason for red result")
			}
		})
	}
}

type mockHTTP func(*http.Request) (*http.Response, error)

func (m mockHTTP) RoundTrip(r *http.Request) (*http.Response, error) { return m(r) }
func pageResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"text/html; charset=utf-8"}}, Body: io.NopCloser(strings.NewReader(body))}
}

func TestLookupBoundedAndCountrySpecific(t *testing.T) {
	var calls atomic.Int32
	client := newLookup(mockHTTP(func(req *http.Request) (*http.Response, error) {
		calls.Add(1)
		if req.Method != "GET" || req.URL.String() != "https://www.ip2location.com/"+fixtureIP || req.Header.Get("Authorization") != "" || req.Header.Get("Cookie") != "" {
			t.Error("unexpected destination or credentials")
		}
		return pageResponse(200, cleanPage()), nil
	}))
	for _, bad := range []string{"127.0.0.1", "10.0.0.2", "::1", "https://example.com", "127.0.0.1?key=secret"} {
		if q := client.check(t.Context(), bad, "MY"); q.Passed || !q.Unavailable {
			t.Fatal("unsafe IP accepted")
		}
	}
	if calls.Load() != 0 {
		t.Fatal("unexpected calls")
	}
	var wg sync.WaitGroup
	for _, country := range []string{"SG", "MY", "MY", "SG", "MY"} {
		wg.Go(func() {
			q := client.check(t.Context(), fixtureIP, country)
			if q.Passed != (country == "MY") || q.Unavailable {
				t.Errorf("wrong assessment %v", q.Reasons)
			}
		})
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatal("missing cache", calls.Load())
	}
	s := client.cache[fixtureIP]
	s.at = s.at.Add(-cacheDuration)
	client.cache[fixtureIP] = s
	client.next = time.Time{}
	client.check(t.Context(), fixtureIP, "MY")
	if calls.Load() != 2 {
		t.Fatal("expired lookup reused")
	}
}

func TestProviderFailures(t *testing.T) {
	for _, status := range []int{401, 403, 429, 503, 200} {
		calls := 0
		client := newLookup(mockHTTP(func(req *http.Request) (*http.Response, error) {
			calls++
			r := pageResponse(status, "<html>verification required</html>")
			r.Header.Set("Retry-After", "3600")
			return r, nil
		}))
		for _, ip := range []string{fixtureIP, "192.0.2.42"} {
			q := client.check(t.Context(), ip, "MY")
			if !q.Unavailable || q.Passed || len(q.Reasons) == 0 {
				t.Fatal("challenge or denial passed", status)
			}
		}
		if calls != 1 || len(client.cache) != 0 || status == 429 && time.Until(client.blockedUntil) < 59*time.Minute {
			t.Fatal("failed to respect restriction", status)
		}
	}
	for _, kind := range []string{"size", "redirect", "network", "timeout"} {
		calls := 0
		client := newLookup(mockHTTP(func(*http.Request) (*http.Response, error) {
			calls++
			switch kind {
			case "size":
				return pageResponse(200, cleanPage()+strings.Repeat(" ", MaxPageSize)), nil
			case "redirect":
				r := pageResponse(302, "")
				r.Header.Set("Location", "https://example.invalid/")
				return r, nil
			case "timeout":
				return nil, context.DeadlineExceeded
			default:
				return nil, errors.New("offline")
			}
		}))
		q := client.check(t.Context(), fixtureIP, "MY")
		if q.Passed || !q.Unavailable || calls != 1 {
			t.Fatal("failed to isolate", kind)
		}
	}
}
