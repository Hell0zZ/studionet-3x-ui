package service

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/miekg/dns"
	"golang.org/x/text/language"
	// Xray builds an inbound manager even for a probe with no listeners.
	_ "github.com/xtls/xray-core/app/proxyman/inbound"
	xnet "github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/infra/conf"
	_ "github.com/xtls/xray-core/proxy/http"
	_ "github.com/xtls/xray-core/proxy/socks"
	_ "github.com/xtls/xray-core/transport/internet/reality"
	"gorm.io/gorm"
)

const dnsRegionUnverified = "DNS 地区检测失败，点击重试"

var providers = map[string]string{"quad9": "dns.quad9.net", "google": "dns.google", "cloudflare": "cloudflare-dns.com"}
var bootstrap = map[string]string{"quad9": "9.9.9.9", "google": "8.8.8.8", "cloudflare": "1.1.1.1"}

// The only destination for an authenticated personal endpoint or probe is
// the matching managed listener. There is no direct outbound.
func studioOutbound(c RelayResult) (map[string]any, error) {
	var ob map[string]any
	if c.Method == relaySSMethod && c.Password != "" {
		server := map[string]any{"address": "127.0.0.1", "port": c.Port, "method": c.Method, "password": c.Password}
		ob = map[string]any{"protocol": "shadowsocks", "settings": map[string]any{"servers": []any{server}}}
	} else if c.UUID != "" && c.Method == "" {
		ob = map[string]any{"protocol": "vless", "settings": map[string]any{"vnext": []any{map[string]any{"address": "127.0.0.1", "port": c.Port, "users": []any{map[string]any{"id": c.UUID, "encryption": "none", "flow": "xtls-rprx-vision"}}}}}, "streamSettings": map[string]any{"network": "tcp", "security": "reality", "realitySettings": map[string]any{"serverName": c.SNI, "publicKey": c.PublicKey, "shortId": c.ShortID, "fingerprint": "chrome"}}}
	} else {
		return nil, errStudio
	}
	return ob, nil
}

// Use a client-only Xray instance. No listeners, fallback dialer or system proxy.
func studioClient(c RelayResult, provider string) (*http.Client, func(), error) {
	ob, e := studioOutbound(c)
	if e != nil {
		return nil, nil, e
	}
	return studioOutboundClient(ob, provider)
}

func studioOutboundClient(ob any, provider string) (*http.Client, func(), error) {
	raw, _ := json.Marshal(map[string]any{"log": map[string]string{"loglevel": "none"}, "outbounds": []any{ob}})
	var cfg conf.Config
	if json.Unmarshal(raw, &cfg) != nil {
		return nil, nil, errStudio
	}
	built, e := cfg.Build()
	if e != nil {
		return nil, nil, e
	}
	x, e := core.New(built)
	if e != nil {
		return nil, nil, e
	}
	if e = x.Start(); e != nil {
		x.Close()
		return nil, nil, e
	}
	tr := &http.Transport{ForceAttemptHTTP2: true, DisableKeepAlives: true, TLSHandshakeTimeout: 8 * time.Second, DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, e := net.SplitHostPort(addr)
		if e != nil || port != "443" {
			return nil, errStudio
		}
		if host == providers[provider] {
			host = bootstrap[provider]
		}
		return core.Dial(ctx, x, xnet.TCPDestination(xnet.ParseAddress(host), 443))
	}}
	return &http.Client{Transport: tr, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, func() { tr.CloseIdleConnections(); x.Close() }, nil
}
func probeRead(ctx context.Context, c *http.Client, url string, body []byte) ([]byte, error) {
	method := "GET"
	if body != nil {
		method = "POST"
	}
	r, e := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(body))
	if e != nil {
		return nil, e
	}
	if body != nil {
		r.Header.Set("Content-Type", "application/dns-message")
		r.Header.Set("Accept", "application/dns-message")
	}
	res, e := c.Do(r)
	if e != nil {
		return nil, e
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, probeHTTPStatus(res.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, 65537))
	if err != nil || len(raw) > 65536 {
		return nil, errProbeBody
	}
	return raw, nil
}
func observedResolver(q *dns.Msg, raw []byte) (string, string) {
	var a dns.Msg
	if a.Unpack(raw) != nil || !a.Response || a.Truncated || a.Id != q.Id || a.Rcode != dns.RcodeSuccess || len(a.Question) != 1 || a.Question[0] != q.Question[0] {
		return "", ""
	}
	var addr, country string
	mixed := false
	for _, rr := range a.Answer {
		t, ok := rr.(*dns.TXT)
		if !ok || t.Hdr.Class != dns.ClassINET || !strings.EqualFold(t.Hdr.Name, q.Question[0].Name) {
			continue
		}
		s := strings.Join(t.Txt, "")
		if !strings.HasPrefix(s, "FROM: ") {
			continue
		}
		ip, details, ok := strings.Cut(strings.TrimPrefix(s, "FROM: "), "#")
		parsed := net.ParseIP(ip)
		if !ok || !parsed.IsGlobalUnicast() || parsed.IsPrivate() {
			continue
		}
		// The final field follows either ", CC" or " - CC". An
		// organization name may itself contain commas and hyphens.
		idx := strings.LastIndexByte(details, ',')
		if dash := strings.LastIndex(details, " - "); dash > idx {
			idx = dash + len(" - ") - 1
		}
		if idx < 0 {
			continue
		}
		cc := strings.ToUpper(strings.TrimSpace(details[idx+1:]))
		if cc == "CN" || cc == "CHN" || cc == "CHINA" || cc == "中国" || cc == "中国大陆" {
			return ip, "CN"
		}
		region, err := language.ParseRegion(cc)
		if err != nil || !countryPattern.MatchString(cc) || !region.IsCountry() || region.IsPrivateUse() {
			mixed = true
			continue
		}
		if country != "" && country != cc {
			mixed = true
		}
		addr, country = ip, cc
	}
	if mixed {
		return "", ""
	}
	return addr, country
}
func liveProbeClient(ctx context.Context, n studioItem) (*http.Client, func(), error) {
	link := new(bridgeTransport)
	port, closeBridge, err := openStudioProbeBridge(ctx, n.ID, func() { link.failed.Store(true) })
	if err != nil {
		return nil, nil, err
	}
	n.credentials.Port = port
	c, closeClient, err := studioClient(n.credentials, n.probePolicy().Provider)
	if err != nil {
		closeBridge()
		return nil, nil, err
	}
	link.RoundTripper = c.Transport
	c.Transport = link
	return c, func() { closeClient(); closeBridge() }, nil
}

func measureStudio(ctx context.Context, n studioItem) (o Observation) {
	start := time.Now()
	o.Fingerprint = n.fp
	defer func() {
		o.Checked = time.Now().UTC().Format(time.RFC3339)
		o.Millis = int(time.Since(start).Milliseconds())
	}()
	c, closeClient, e := liveProbeClient(ctx, n)
	if e != nil {
		o.Failure = probeSetupMessage(e)
		return
	}
	defer closeClient()
	return probeEndpoints(ctx, c, n, &o)
}
func probeExit(ctx context.Context, c *http.Client, remoteDNS bool) (string, error) {
	endpoint := "https://1.1.1.1/cdn-cgi/trace"
	if remoteDNS {
		// Exercise a hostname through the same outbound without a separate DNS service.
		endpoint = "https://www.cloudflare.com/cdn-cgi/trace"
	}
	raw, err := probeRead(ctx, c, endpoint, nil)
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(raw), "\n") {
		k, v, _ := strings.Cut(line, "=")
		if k == "ip" && net.ParseIP(v) != nil {
			return v, nil
		}
	}
	return "", nil
}

func probeEndpoints(ctx context.Context, c *http.Client, n studioItem, o *Observation) Observation {
	ip, err := probeExit(ctx, c, n.remoteDNS)
	if err != nil {
		o.Failure = probeMessage(err, false)
		return *o
	}
	o.IP = ip
	if o.IP == "" {
		o.Failure = invalidProbeIP
		return *o
	}
	if n.remoteDNS {
		o.Failure = ""
		return *o
	}
	var b [4]byte
	rand.Read(b[:])
	host := hex.EncodeToString(b[:]) + ".test.dnscheck.tools."
	q := new(dns.Msg)
	q.SetQuestion(host, dns.TypeTXT)
	wire, _ := q.Pack()
	o.Evidence = host
	raw, e := probeRead(ctx, c, "https://"+providers[n.DNS.Provider]+"/dns-query", wire)
	if e != nil {
		o.Failure = probeMessage(e, true)
		return *o
	}
	o.Resolver, o.ResolverCountry = observedResolver(q, raw)
	o.Failure = ""
	if o.Resolver == "" {
		o.Failure = dnsRegionUnverified
	} else if n.DNS.Strict && n.Country != "" && n.Country != o.ResolverCountry {
		o.Failure = "DNS 解析器国家与所选国家不同"
	}
	return *o
}

// Keep intermediate failures private until the manual check finishes.
func retryStudioProbe(ctx context.Context, n studioItem, probe func(context.Context, studioItem) Observation) (result Observation) {
	var exit string
	var first, changed int64
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return result
			case <-time.After(time.Second):
			}
		}
		if ctx.Err() != nil {
			return result
		}
		child, cancel := context.WithTimeout(ctx, 22*time.Second)
		start := time.Now().UnixMilli()
		result = probe(child, n)
		cancel()
		// DNS retries can take tens of seconds after the proxy was already used.
		if n.royalHash != "" && result.IP != "" {
			if exit != result.IP {
				exit, first = result.IP, start
			}
			result.exitStartedAt = first
			if n.IP != "" && result.IP != n.IP {
				changed = start
			}
		}
		result.exitChangedAt = changed
		if result.ResolverCountry == "CN" || result.Failure == "" {
			break
		}
	}
	return result
}

// Manual checks and one first measurement per configuration share the existing queue.
var manualProbes sync.Map
var studioJobs sync.Mutex
var studioNextRepair time.Time // protected by studioJobs

func StudioSweep(ctx context.Context) {
	if !studioJobs.TryLock() {
		return
	}
	defer studioJobs.Unlock()

	if !new(XrayService).IsXrayRunning() {
		return
	}
	var owners []int
	if managedStudioInbounds(studioDB()).Distinct("user_id").Pluck("user_id", &owners).Error != nil {
		return
	}
	var wg sync.WaitGroup
	slots := make(chan struct{}, 4)
	for _, owner := range owners {
		v, e := StudioAdmin(owner, StudioRequest{})
		if e != nil {
			continue
		}
		for _, n := range v.Nodes {
			if n.Health == "offline" && v.Running && time.Now().After(studioNextRepair) {
				// Queue through the panel restart coordinator. It compares configs and leaves unchanged cores alone.
				studioNextRepair = time.Now().Add(5 * time.Minute)
				new(XrayService).SetToNeedRestart()
			}
			if _, busy := measuringStudio.Load(n.ID); busy {
				continue
			}
			if n.canProbe() && n.Checked == "" && !n.Checking {
				manualProbes.Store(n.ID, n.fp)
				n.Checking = true
			}
			if !n.Checking {
				continue
			}
			if !n.canProbe() || n.credentials.Port == 0 {
				manualProbes.CompareAndDelete(n.ID, n.fp)
				continue
			}
			select {
			case slots <- struct{}{}:
			case <-ctx.Done():
				wg.Wait()
				return
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer func() { <-slots }()
				if _, busy := measuringStudio.LoadOrStore(n.ID, struct{}{}); busy {
					return
				}
				defer measuringStudio.Delete(n.ID)
				defer manualProbes.CompareAndDelete(n.ID, n.fp)
				if queued, ok := manualProbes.Load(n.ID); !ok || queued != n.fp {
					return
				}
				o := retryStudioProbe(ctx, n, measureStudio)
				o.Failure = refineProbeFailure(ctx, owner, n, o.Failure)
				if ctx.Err() == nil || o.ResolverCountry == "CN" {
					storeObservation(owner, n, o)
				}
			}()
		}
	}
	wg.Wait()
}
func storeObservation(owner int, n studioItem, o Observation) error {
	studioLock.Lock()
	defer studioLock.Unlock()
	resume := false
	err := studioDB().Transaction(func(db *gorm.DB) error {
		p, e := getProfile(db, owner)
		if e != nil {
			return e
		}
		l := p.Lines[n.key]
		if l == nil || l.ID != n.ID || l.Generation != n.generation || n.fp == "" || o.Fingerprint != n.fp {
			return errStudio
		}
		// A replaced inbound, client or outbound may have changed outside the profile.
		var in model.Inbound
		if e := managedStudioInbounds(db).Where("id = ? AND user_id = ?", n.InboundID, owner).First(&in).Error; e != nil {
			return e
		}
		current, err := p.studioItems(db, []model.Inbound{in}, true)
		if err != nil || len(current) != 1 || current[0].ID != n.ID || current[0].fp != n.fp || current[0].Enabled != n.Enabled {
			return errStudio
		}
		if !current[0].canProbe() && !(n.disabledRoyal() && current[0].disabledRoyal()) {
			return errStudio
		}
		// Switching to SOCKS5H or successfully fetching a URL is not evidence
		// that a previously blocked resolver is now outside mainland China.
		if current[0].remoteDNS && o.ResolverCountry != "CN" {
			o.Resolver, o.ResolverCountry, o.Evidence = "", "", ""
		}
		if o.exitOnly {
			if n.royalHash == "" || current[0].royalHash != n.royalHash || current[0].IP != n.IP || o.exitStartedAt < l.QualityProbeAt || net.ParseIP(o.IP) == nil {
				return errStudio
			}
			l.recordExit(o.IP, n.royalHash, o.exitStartedAt)
			l.invalidateProbe()
			return saveProfile(db, owner, p)
		}
		if o.exitChangedAt > 0 && o.exitChangedAt >= l.QualityProbeAt {
			l.Quality = nil
			l.QualityProbeAt = o.exitChangedAt
		}
		if net.ParseIP(o.IP) != nil {
			start := o.exitStartedAt
			if start == 0 {
				start = time.Now().UnixMilli() - int64(o.Millis)
			}
			hash := current[0].royalHash
			// A DNS check while session controls are hidden must not renew
			// the original lease if the same outbound still has the same IP.
			if l.IPTypeOverride == "static" && current[0].IP == o.IP && l.LastExit == o.IP {
				hash = l.LastExitHash
			}
			l.recordExit(o.IP, hash, start)
		}
		if net.ParseIP(o.Resolver) != nil {
			if o.ResolverCountry == "CN" {
				setStudioDNSBlockedLocked(n.ID, true)
				if l.PausedAt == "" {
					l.PausedAt = o.Checked
					if l.PausedAt == "" {
						l.PausedAt = time.Now().UTC().Format(time.RFC3339)
					}
				}
			} else if region, e := language.ParseRegion(o.ResolverCountry); n.Enabled && e == nil && countryPattern.MatchString(o.ResolverCountry) && region.IsCountry() && !region.IsPrivateUse() && net.ParseIP(o.IP) != nil && (o.Failure == "" || o.Failure == "DNS 解析器国家与所选国家不同") {
				l.PausedAt = ""
				resume = true
			}
		}
		l.Observation = o
		return saveProfile(db, owner, p)
	})
	if err == nil {
		dirtyStudioFeeds(owner, "")
	}
	if err == nil && resume {
		setStudioDNSBlockedLocked(n.ID, false)
	}
	return err
}
