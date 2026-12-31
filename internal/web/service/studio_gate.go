package service

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/xray"
	"gorm.io/gorm"
)

// Only the panel owns the public TCP listeners. Xray accepts the original
// byte stream via Unix sockets (VLESS) or loopback TCP (SS). Revocation closes both halves of
// every stream for one node without restarting any unrelated worker.
type studioGate struct {
	inbound          xray.InboundConfig
	disabled         bool
	listener         net.Listener
	network, socket  string
	mu               sync.Mutex
	blocked, retired bool
	active           map[net.Conn]bool
}

func (g *studioGate) retire() {
	if g.listener != nil {
		g.listener.Close()
	}
	g.mu.Lock()
	g.retired = true
	g.mu.Unlock()
	g.setBlocked(true)
}

func retireStudioNodeLocked(id string) {
	manualProbes.Delete(id)
	cutAccess(func(k accessKey) bool { return k.node != id })
	if g := gates[id]; g != nil {
		g.retire()
		delete(gates, id)
	}
}

func setStudioNodeDisabledLocked(id string, disabled bool) {
	if g := gates[id]; g != nil {
		g.mu.Lock()
		g.disabled = disabled
		if disabled {
			for c := range g.active {
				c.Close()
			}
		}
		g.mu.Unlock()
		if disabled {
			cutAccess(func(k accessKey) bool { return k.node != id })
		} else if !g.blocked {
			restoreAccessLocked(id)
		}
	}
}

func setStudioDNSBlockedLocked(id string, blocked bool) {
	if g := gates[id]; g != nil {
		g.setBlocked(blocked)
		if blocked {
			cutAccess(func(k accessKey) bool { return k.node != id })
		} else if !g.disabled {
			restoreAccessLocked(id)
		}
	}
}

func (g *studioGate) setBlocked(block bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.blocked = block
	if block {
		for c := range g.active {
			c.Close()
		}
	}
}

func (g *studioGate) track(c net.Conn) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.blocked || g.retired || g.disabled {
		return false
	}
	g.active[c] = true
	return true
}
func (g *studioGate) release(c net.Conn) {
	g.mu.Lock()
	delete(g.active, c)
	g.mu.Unlock()
	c.Close()
}
func (g *studioGate) serve() {
	for {
		c, e := g.listener.Accept()
		if e != nil {
			return
		}
		if !g.track(c) {
			c.Close()
			continue
		}
		go func() {
			defer g.release(c)
			peer, e := net.DialTimeout(g.network, g.socket, 3*time.Second)
			if e != nil {
				return
			}
			if !g.track(peer) {
				peer.Close()
				return
			}
			defer g.release(peer)
			copyStream(c, peer)
		}()
	}
}
func copyStream(a, b net.Conn) {
	done := make(chan struct{})
	go func() { io.Copy(a, b); a.Close(); b.Close(); close(done) }()
	io.Copy(b, a)
	b.Close()
	a.Close()
	<-done
}

var gates = map[string]*studioGate{} // studioLock
var gateDir string

// A local backend must not take a public port reserved for a disabled grant
// or a listener that has not yet been restored during startup.
func studioLocalSocket(db *gorm.DB) (net.Listener, error) {
	for range 20 {
		l, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			return nil, err
		}
		port := l.Addr().(*net.TCPAddr).Port
		var count int64
		q := db.Model(&model.StudioAccess{}).Where("port = ?", port).Count(&count)
		if q.Error == nil && count == 0 {
			q = db.Model(&model.Inbound{}).Where("port = ? AND node_id IS NULL", port).Count(&count)
		}
		if q.Error == nil && count == 0 {
			return l, nil
		}
		l.Close()
		if q.Error != nil {
			return nil, q.Error
		}
	}
	return nil, errStudio
}

func closeStudioGates() {
	studioLock.Lock()
	defer studioLock.Unlock()
	clearStudioGates()
}
func clearStudioGates() {
	cutAccess(func(accessKey) bool { return false })
	for id, g := range gates {
		g.retire()
		delete(gates, id)
	}
	if gateDir != "" {
		os.RemoveAll(gateDir)
		gateDir = ""
	}
}

// Called only after the previous process has exited. Read persisted latches
// under the same lock as committing measurements before opening any relay.
func prepareStudioGates(cfg *xray.Config) (err error) {
	studioLock.Lock()
	defer studioLock.Unlock()
	clearStudioGates()
	defer func() {
		if err != nil {
			clearStudioGates()
		}
	}()
	for i := range cfg.InboundConfigs {
		in := &cfg.InboundConfigs[i]
		if in.StudioID == "" {
			continue
		}
		// A concurrent disable/delete may have committed after this configuration
		// was built. Never let that older snapshot revive a public endpoint.
		var count int64
		if e := studioDB().Model(&model.StudioBinding{}).
			Joins("JOIN inbounds i ON i.id = studio_bindings.inbound AND i.tag = studio_bindings.tag").
			Where("studio_bindings.node = ? AND i.user_id = ? AND i.enable = ? AND i.port = ? AND i.tag = ?", in.StudioID, in.StudioOwner, true, in.Port, in.Tag).
			Count(&count).Error; e != nil {
			return errStudio
		}
		if count != 1 {
			continue
		}
		if in.Protocol != "shadowsocks" && gateDir == "" {
			gateDir, err = os.MkdirTemp("", "sn-gate-")
			if err != nil {
				return err
			}
		}
		p, e := getProfile(studioDB(), in.StudioOwner)
		if e != nil {
			return e
		}
		line := p.Lines[in.StudioID]
		if line == nil {
			line = &StudioLine{ID: in.StudioID}
		}
		if line.ID != in.StudioID || gates[in.StudioID] != nil {
			return errStudio
		}
		var host string
		if len(in.Listen) > 0 && json.Unmarshal(in.Listen, &host) != nil {
			return errStudio
		}
		l, e := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(in.Port)))
		if e != nil {
			return e
		}
		g := &studioGate{listener: l, inbound: *in, disabled: applyingProxyNode == in.StudioID, blocked: line.PausedAt != "" || line.ResolverCountry == "CN", active: map[net.Conn]bool{}}
		gates[in.StudioID] = g
	}
	cfg.InboundConfigs = slices.DeleteFunc(cfg.InboundConfigs, func(in xray.InboundConfig) bool {
		return in.StudioID != "" && gates[in.StudioID] == nil
	})
	// Reserve personal listeners before picking ephemeral SS backend ports.
	if len(gates) > 0 {
		restoreAccessLocked("")
	}
	// Reserve all public ports before choosing private ones. Hold each private
	// reservation until the config is complete so no two nodes share a port.
	for i := range cfg.InboundConfigs {
		in := &cfg.InboundConfigs[i]
		if in.StudioID == "" {
			continue
		}
		g := gates[in.StudioID]
		if in.Protocol == "shadowsocks" {
			// Xray's SS handler only supports TCP and UDP, not Unix sockets.
			local, e := studioLocalSocket(studioDB())
			if e != nil {
				return e
			}
			defer local.Close()
			g.network, g.socket = "tcp4", local.Addr().String()
		} else {
			g.network, g.socket = "unix", gateDir+"/"+strconv.Itoa(i)
		}
		in.StudioSocket = g.socket
		go g.serve()
	}
	return nil
}

// Only the panel's authenticated test client uses this temporary local
// adapter. The public listener stays closed to business traffic during probes.
func studioProbeBridge(ctx context.Context, id string) (int, func(), error) {
	return openStudioProbeBridge(ctx, id, nil)
}

func openStudioProbeBridge(ctx context.Context, id string, failed func()) (int, func(), error) {
	studioLock.Lock()
	g := gates[id]
	if g != nil && g.disabled {
		g = nil
	}
	studioLock.Unlock()
	if g == nil {
		return 0, nil, errProbeEntry
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return 0, nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	go func() {
		for {
			c, e := l.Accept()
			if e != nil {
				return
			}
			go func() {
				defer c.Close()
				stop := context.AfterFunc(ctx, func() { c.Close() })
				defer stop()
				peer, e := new(net.Dialer).DialContext(ctx, g.network, g.socket)
				if e != nil {
					if failed != nil && ctx.Err() == nil {
						failed()
					}
					return
				}
				defer peer.Close()
				copyStream(c, peer)
			}()
		}
	}()
	return l.Addr().(*net.TCPAddr).Port, func() { cancel(); l.Close() }, nil
}
