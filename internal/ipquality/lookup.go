package ipquality

import (
	"context"
	"io"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"
)

const (
	lookupBase    = "https://www.ip2location.com/"
	cacheDuration = 10 * time.Minute
	maxEntries    = 256
	limited       = "IP2Location 暂时限制查询，请稍后再测"
	notVerified   = "未能核实 IP2Location 数据，请稍后复测或查看官网"
)

// Source is provided only after panel authentication. Do not embed it
// in public assets or subscription responses.
type Source struct {
	Label    string `json:"label"`
	URL      string `json:"url"`
	Criteria string `json:"criteria"`
}

func AdminSource() *Source {
	return &Source{
		Label: "IP2Location", URL: lookupBase,
		Criteria: "通过条件为出口国家一致、IP 和所属网络均为固定宽带 ISP、风险分为 0、数据完整且无代理或风险标记。结果不影响节点转发或 DNS 检测。",
	}
}

type sample struct {
	data Data
	at   time.Time
}

type lookup struct {
	client       *http.Client
	cache        map[string]sample
	next         time.Time
	blockedUntil time.Time
	// Only one request at a time, also coalescing concurrent reads of the same IP.
	slot chan struct{}
}

func newLookup(transport http.RoundTripper) *lookup {
	return &lookup{
		client: &http.Client{
			Transport: transport, Timeout: 5 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		slot:  make(chan struct{}, 1),
		cache: make(map[string]sample),
	}
}

// Separate client: never share the relay proxy transport, credentials or cookies.
var locations = newLookup(&http.Transport{
	MaxIdleConnsPerHost: 1, IdleConnTimeout: 30 * time.Second,
	MaxResponseHeaderBytes: 32768, ForceAttemptHTTP2: true,
})

// Check is called only after a deliberate current-IP or change-session probe.
func Check(ctx context.Context, ip, country string) *Report {
	return locations.check(ctx, ip, country)
}

func (l *lookup) check(ctx context.Context, ip, country string) *Report {
	failed := func(reason string) *Report { return Unavailable(ip, country, reason, time.Now().UTC()) }
	addr, e := netip.ParseAddr(ip)
	if e != nil || !addr.Is4() || addr.IsPrivate() || !addr.IsGlobalUnicast() {
		return failed("未获取到有效的公网 IPv4")
	}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	select {
	case l.slot <- struct{}{}:
		defer func() { <-l.slot }()
	case <-ctx.Done():
		return failed(notVerified)
	}
	now := time.Now().UTC()
	for key, s := range l.cache {
		if !now.Before(s.at.Add(cacheDuration)) {
			delete(l.cache, key)
		}
	}
	if s, ok := l.cache[ip]; ok {
		return evaluate(ip, country, s.data, s.at)
	}
	if l.blockedUntil.After(now) {
		return failed(limited)
	}
	if wait := time.Until(l.next); wait > 0 {
		timer := time.NewTimer(wait)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return failed(notVerified)
		case <-timer.C:
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, lookupBase+addr.String(), nil)
	if err != nil {
		return failed(notVerified)
	}
	req.Header.Set("Accept", "text/html")
	req.Header.Set("User-Agent", "StudioNet/1.0 (manual exit IP lookup)")
	l.next = time.Now().Add(time.Second)
	resp, err := l.client.Do(req)
	if err != nil {
		return failed(notVerified)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusForbidden, http.StatusTooManyRequests, http.StatusServiceUnavailable, http.StatusUnauthorized:
		l.blockedUntil = backoff(time.Now(), resp.Header.Get("Retry-After"))
		return failed(limited)
	}
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(strings.ToLower(resp.Header.Get("Content-Type")), "text/html") {
		return failed(notVerified)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, MaxPageSize+1))
	if err != nil || len(b) > MaxPageSize {
		return failed(notVerified)
	}
	d, err := Parse(b, ip)
	if err != nil {
		// Challenges and markup changes must never trigger more automatic requests.
		l.blockedUntil = time.Now().Add(5 * time.Minute)
		return failed(notVerified)
	}
	if len(l.cache) >= maxEntries {
		for key := range l.cache {
			delete(l.cache, key)
			break
		}
	}
	at := time.Now().UTC()
	l.cache[ip] = sample{data: d, at: at}
	return evaluate(ip, country, d, at)
}

func backoff(now time.Time, value string) time.Time {
	until := now.Add(15 * time.Minute)
	if seconds, err := strconv.ParseUint(value, 10, 32); err == nil {
		return now.Add(max(15*time.Minute, time.Duration(seconds)*time.Second))
	}
	if retry, err := http.ParseTime(value); err == nil && retry.After(until) {
		return retry
	}
	return until
}
