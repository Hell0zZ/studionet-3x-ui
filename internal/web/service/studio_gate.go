package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/xray"
)

// Only the panel owns the public TCP listeners. Xray accepts the original
// byte stream on private Unix sockets. Revocation closes both halves of
// every stream for one node without restarting any unrelated worker.
type studioGate struct {
	listener         net.Listener
	legacy           net.Listener
	socket           string
	mu               sync.Mutex
	blocked, retired bool
	active           map[net.Conn]bool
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
	if g.blocked || g.retired {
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
	g.serveAt(g.listener, "unix", g.socket)
}
func (g *studioGate) serveAt(listener net.Listener, network, socket string) {
	for {
		c, e := listener.Accept()
		if e != nil {
			return
		}
		if !g.track(c) {
			c.Close()
			continue
		}
		go func() {
			defer g.release(c)
			peer, e := net.DialTimeout(network, socket, 3*time.Second)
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

func closeStudioGates() {
	studioLock.Lock()
	defer studioLock.Unlock()
	clearStudioGates()
}
func clearStudioGates() {
	for id, g := range gates {
		g.listener.Close()
		if g.legacy != nil {
			g.legacy.Close()
		}
		g.mu.Lock()
		g.retired = true
		g.mu.Unlock()
		g.setBlocked(true)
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
		if gateDir == "" {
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
		in.StudioSocket = gateDir + "/" + strconv.Itoa(i)
		g := &studioGate{listener: l, socket: in.StudioSocket, blocked: line.PausedAt != "" || line.ResolverCountry == "CN", active: map[net.Conn]bool{}}
		gates[in.StudioID] = g
		go g.serve()
		in.StudioSSPassword = ""
		if ss := p.Legacy[in.StudioID]; ss.Port > 0 && ss.Password != "" {
			if extra, e := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(ss.Port))); e == nil {
				// Xray's SS handler only accepts TCP streams. Never bind the
				// core port externally. All public streams go through the gate.
				local, e := net.Listen("tcp4", "127.0.0.1:0")
				if e != nil {
					extra.Close()
					continue
				}
				defer local.Close()
				in.StudioSSPort = local.Addr().(*net.TCPAddr).Port
				g.legacy = extra
				in.StudioSSPassword = ss.Password
				go g.serveAt(extra, "tcp4", local.Addr().String())
			}
		}
	}
	return nil
}

// Only the panel's authenticated test client uses this temporary local
// adapter. The public listener stays closed to business traffic during probes.
func studioProbeBridge(ctx context.Context, id string) (int, func(), error) {
	studioLock.Lock()
	g := gates[id]
	studioLock.Unlock()
	if g == nil {
		return 0, nil, errors.New("节点检测通道未就绪")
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
				peer, e := new(net.Dialer).DialContext(ctx, "unix", g.socket)
				if e != nil {
					return
				}
				defer peer.Close()
				copyStream(c, peer)
			}()
		}
	}()
	return l.Addr().(*net.TCPAddr).Port, func() { cancel(); l.Close() }, nil
}
