package service

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"
)

// Never accept a URL, proxy credentials or a replacement session from a test.
type RelayDiagnosis struct {
	Node    string `form:"node" json:"node"`
	Current string `form:"current" json:"current"`
	Kind    string `form:"kind" json:"kind"`
}

type RelayMeasurement struct {
	Millis int64  `json:"millis,omitempty"`
	ExitIP string `json:"exit_ip,omitempty"`
}

var (
	measuringStudio         sync.Map // node ID, shared with queued checks
	errDiagnosisChanged     = errors.New("节点状态或会话已变化，请刷新后重试")
	errDiagnosisUnavailable = errors.New("节点当前不可检测")
)

func (n studioItem) disabledRoyal() bool {
	return !n.Enabled && n.Health == "disabled" && n.royalHash != "" && n.RoyalSession != ""
}

func (r RelayDiagnosis) target(owner int) (studioItem, error) {
	v, err := StudioAdmin(owner, StudioRequest{})
	if err != nil {
		return studioItem{}, errDiagnosisChanged
	}
	for _, n := range v.Nodes {
		if n.ID != r.Node {
			continue
		}
		if n.RoyalSession != r.Current {
			return studioItem{}, errDiagnosisChanged
		}
		if (!n.canProbe() && !n.disabledRoyal()) || relayApplying(n.InboundID) || (r.Kind == "dns" && (n.RoyalSession == "" || n.remoteDNS)) {
			return studioItem{}, errDiagnosisUnavailable
		}
		return n, nil
	}
	return studioItem{}, errDiagnosisChanged
}

// Active and DNS-paused nodes use the normal private probe path. Only a
// disabled IPRoyal node may bypass a closed inbound for an admin diagnostic.
// Use a client with exactly one verified outbound and no listeners.
func diagnosisClient(ctx context.Context, owner int, n studioItem) (*http.Client, func(), error) {
	if n.canProbe() {
		return liveProbeClient(ctx, n)
	}
	if !n.disabledRoyal() {
		return nil, nil, errDiagnosisUnavailable
	}
	action := RoyalAction{Node: n.ID, Current: n.RoyalSession}
	b, _, req, err := action.read(studioDB(), owner)
	if err != nil || b.OutboundHash != n.royalHash || b.Inbound != n.InboundID {
		return nil, nil, errDiagnosisChanged
	}
	return studioOutboundClient(req.outbound("probe"), n.probePolicy().Provider)
}

func (r RelayDiagnosis) Run(ctx context.Context, owner int) (RelayMeasurement, error) {
	var empty RelayMeasurement
	if owner <= 0 || r.Node == "" || (r.Kind != "dns" && r.Kind != "latency") {
		return empty, errDiagnosisUnavailable
	}
	n, err := r.target(owner)
	if err != nil {
		return empty, err
	}
	if n.Checking {
		return empty, errors.New("正在检测，请稍后再试")
	}
	if _, busy := measuringStudio.LoadOrStore(n.ID, struct{}{}); busy {
		return empty, errors.New("正在检测，请稍后再试")
	}
	defer measuringStudio.Delete(n.ID)
	// Keep synchronous tests inside the web server's 30-second write timeout.
	ctx, cancel := context.WithTimeout(ctx, 26*time.Second)
	defer cancel()
	client, closeClient, err := diagnosisClient(ctx, owner, n)
	if err != nil {
		if n.canProbe() {
			return empty, errors.New(probeSetupMessage(err))
		}
		return empty, errDiagnosisUnavailable
	}
	defer closeClient()
	return r.measure(ctx, owner, n, client)
}

func (r RelayDiagnosis) measure(ctx context.Context, owner int, n studioItem, c *http.Client) (RelayMeasurement, error) {
	var result RelayMeasurement
	if r.Kind == "latency" {
		// No additional request. Only a changed dynamic exit needs a write.
		start := time.Now()
		ip, err := probeExit(ctx, c, n.remoteDNS)
		elapsed := time.Since(start)
		if err != nil {
			return result, errors.New(refineProbeFailure(ctx, owner, n, probeMessage(err, false)))
		}
		if ip == "" {
			return result, errors.New(invalidProbeIP)
		}
		current, err := r.target(owner)
		if err != nil || current.fp != n.fp || current.Enabled != n.Enabled || current.IP != n.IP {
			return result, errDiagnosisChanged
		}
		if n.royalHash != "" && n.IP != "" && ip != n.IP {
			o := Observation{Fingerprint: n.fp, IP: ip, exitStartedAt: start.UnixMilli(), exitOnly: true}
			if storeObservation(owner, n, o) != nil {
				return result, errDiagnosisChanged
			}
			result.ExitIP = ip
		}
		result.Millis = max(1, elapsed.Milliseconds())
		return result, nil
	}
	o := retryStudioProbe(ctx, n, func(ctx context.Context, item studioItem) Observation {
		attempt, cancel := context.WithTimeout(ctx, 7500*time.Millisecond)
		defer cancel()
		start := time.Now()
		o := probeEndpoints(attempt, c, item, &Observation{Fingerprint: item.fp})
		o.Checked = time.Now().UTC().Format(time.RFC3339)
		o.Millis = int(time.Since(start).Milliseconds())
		return o
	})
	o.Failure = refineProbeFailure(ctx, owner, n, o.Failure)
	if ctx.Err() != nil && o.ResolverCountry != "CN" {
		if o.Failure != "" {
			return result, errors.New(o.Failure)
		}
		return result, errors.New("检测中断，请重试")
	}
	if storeObservation(owner, n, o) != nil {
		return result, errDiagnosisChanged
	}
	if o.Resolver == "" {
		if o.Failure != "" {
			return result, errors.New(o.Failure)
		}
		return result, errors.New("未测到 DNS 地区，请检查代理后重试")
	}
	return result, nil
}
