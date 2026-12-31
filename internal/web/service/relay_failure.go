package service

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"sync/atomic"
	"syscall"
	"time"

	"gorm.io/gorm"
)

// These are panel messages, not subscription fields. Neither a raw network
// error (which may contain a URL or credentials) nor its string is persisted.
const (
	invalidProbeIP = "测试网站未返回有效出口 IP"
	probeTimeout   = "出口检测超时，未定位原因"
	probeDropped   = "出口连接中断，未定位原因"
	probeUnknown   = "出口检测失败，未定位原因"
)

var (
	errProbeEntry  = errors.New("节点入口连接失败")
	errProbeBody   = errors.New("测试网站响应中断")
	errProxyDial   = errors.New("住宅代理连接失败")
	errProxyAuth   = errors.New("住宅代理认证失败")
	errProxyDenied = errors.New("住宅代理拒绝连接")
)

type probeHTTPStatus int

func (s probeHTTPStatus) Error() string { return fmt.Sprintf("HTTP %d", int(s)) }

// The private bridge is per probe client. A local dial failure otherwise
// appears to the HTTP client as an indistinguishable TLS EOF.
type bridgeTransport struct {
	http.RoundTripper
	failed atomic.Bool
}

func (t *bridgeTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	t.failed.Store(false)
	res, err := t.RoundTripper.RoundTrip(r)
	if err != nil && t.failed.Load() {
		return nil, errProbeEntry
	}
	return res, err
}

func probeSetupMessage(err error) string {
	if errors.Is(err, errProbeEntry) {
		return errProbeEntry.Error()
	}
	return "本机检测通道不可用"
}

func probeMessage(err error, dns bool) string {
	var status probeHTTPStatus
	var cert *tls.CertificateVerificationError
	var ne net.Error
	switch {
	case errors.Is(err, errProbeEntry):
		return errProbeEntry.Error()
	case errors.Is(err, context.Canceled):
		return "检测中断，请重试"
	case errors.As(err, &status) && status >= 100 && status <= 599:
		if dns {
			return fmt.Sprintf("DNS 查询失败（HTTP %d）", int(status))
		}
		return fmt.Sprintf("测试网站访问失败（HTTP %d）", int(status))
	case errors.Is(err, context.DeadlineExceeded) || errors.As(err, &ne) && ne.Timeout():
		if dns {
			return "DNS 查询超时"
		}
		return probeTimeout
	case dns:
		return "DNS 查询失败"
	case errors.As(err, &cert):
		return "测试网站证书验证失败"
	case errors.Is(err, errProbeBody):
		return errProbeBody.Error()
	case errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, syscall.ECONNRESET):
		return probeDropped
	default:
		return probeUnknown
	}
}

// The full Xray path hides upstream dial/CONNECT errors. Only after an
// inconclusive final failure, compare once via the exact same saved proxy.
// Never turn a comparison into a successful measurement, extend a session,
// publish an IP, change DNS state, or retry via the server's direct exit.
func refineProbeFailure(ctx context.Context, owner int, n studioItem, message string) string {
	if message != probeDropped && message != probeUnknown && message != probeTimeout {
		return message
	}
	if ctx.Err() != nil || n.Kind != "residential" || !n.Enabled || n.Health != "ready" || n.PausedAt != "" {
		return message
	}
	// Leave room for the original result to be saved within the request budget.
	if d, ok := ctx.Deadline(); ok && time.Until(d) < 4*time.Second {
		return message
	}
	r, gate := comparisonProxy(owner, n)
	if gate == nil || ctx.Err() != nil {
		return message
	}
	limited, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	ip, err := probeExit(limited, comparisonClient(limited, r, gate), n.remoteDNS)
	return comparisonMessage(ip, err, message)
}

func comparisonProxy(owner int, n studioItem) (RelayRequest, *studioGate) {
	// A comparison is optional; never wait behind an in-progress relay change.
	if !studioLock.TryLock() {
		return RelayRequest{}, nil
	}
	defer studioLock.Unlock()
	var s relayProxyState
	if relayApplying(n.InboundID) || studioDB().Transaction(func(tx *gorm.DB) error { return s.read(tx, owner, n.ID) }) != nil ||
		s.binding.Inbound != n.InboundID || !s.in.Enable || !s.client.Enable {
		return RelayRequest{}, nil
	}
	l := s.profile.Lines[n.ID]
	if l.PausedAt != "" || l.probeFingerprint(&s.in, &s.client, s.method, s.outbound, n.probePolicy()) != n.fp || !studioGateMatchesLocked(s.binding) {
		return RelayRequest{}, nil
	}
	g := gates[n.ID]
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.retired || g.disabled || g.blocked {
		return RelayRequest{}, nil
	}
	return s.upstream, g
}

// Only the proxy socket can be dialed. No environment proxy, redirects,
// alternate upstream, or connection reuse; the target comes from probeExit.
func comparisonClient(lifetime context.Context, r RelayRequest, gate *studioGate) *http.Client {
	addr := net.JoinHostPort(r.Host, strconv.Itoa(r.Port))
	scheme := "socks5h"
	if r.Protocol == "http" {
		scheme = "http"
	}
	proxy := &url.URL{Scheme: scheme, Host: addr, User: url.UserPassword(r.Username, r.Password)}
	tr := &http.Transport{
		Proxy: http.ProxyURL(proxy), DisableKeepAlives: true,
		DialContext: func(_ context.Context, _, address string) (net.Conn, error) {
			if address != addr || !r.validEndpoint() {
				return nil, errProxyDial
			}
			// net/http can detach a dial from request cancellation. Bind the
			// socket to both the node gate and the diagnostic deadline.
			dialer := net.Dialer{Timeout: 3 * time.Second}
			c, err := dialer.DialContext(lifetime, "tcp", addr)
			if err != nil {
				return nil, errProxyDial
			}
			if lifetime.Err() != nil || c.SetDeadline(time.Now().Add(3*time.Second)) != nil || !gate.track(c) {
				c.Close()
				return nil, context.Canceled
			}
			context.AfterFunc(lifetime, func() { gate.release(c) })
			return c, nil
		},
		OnProxyConnectResponse: func(_ context.Context, _ *url.URL, _ *http.Request, res *http.Response) error {
			switch res.StatusCode {
			case 200:
				return nil
			case 407:
				return errProxyAuth
			case 403:
				return errProxyDenied
			default:
				return errProxyDial
			}
		},
	}
	return &http.Client{Transport: tr, Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func comparisonMessage(ip string, err error, fallback string) string {
	if err == nil && ip != "" {
		return "节点链路检测失败，代理复测正常"
	}
	for _, cause := range []error{errProxyDial, errProxyAuth, errProxyDenied} {
		if errors.Is(err, cause) {
			return cause.Error()
		}
	}
	// Go's SOCKS implementation has no exported authentication sentinel.
	// Recognize only its exact connect errors, never arbitrary server text.
	var e *net.OpError
	if errors.As(err, &e) && e.Op == "socks connect" && e.Err != nil {
		switch e.Err.Error() {
		case "username/password authentication failed", "no acceptable authentication methods":
			return errProxyAuth.Error()
		case "unknown error connection not allowed by ruleset", "connection not allowed by ruleset":
			return errProxyDenied.Error()
		}
		return errProxyDial.Error()
	}
	return fallback
}
