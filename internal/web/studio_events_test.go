package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	ws "github.com/gorilla/websocket"
	"github.com/mhsanaei/3x-ui/v3/internal/web/controller"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
)

// Exercise the actual middleware chain and registered routes with a local,
// trusted TLS certificate. No real subscriptions or upstreams are used.
func TestStudioEventsRouterTLS(t *testing.T) {
	engine := newTestEngine(t)
	var path string
	for _, r := range engine.Routes() {
		if r.Method == "GET" && strings.HasSuffix(r.Path, controller.StudioEventsPath) {
			path = r.Path
		}
	}
	if path == "" {
		t.Fatal("missing events route")
	}
	sub, err := service.StudioAdmin(1, service.StudioRequest{Action: "create", Name: "Demo", Scope: "all_nodes", Entry: "edge.example.org"})
	if err != nil {
		t.Fatal(err)
	}
	s := httptest.NewTLSServer(engine)
	defer s.Close()
	h := http.Header{}
	h.Set("Authorization", "Bearer "+sub.Token)
	h.Set("X-StudioNet-Protocols", "vless,ss")
	h.Set("X-StudioNet-Features", "dynamic-ip-v1")
	revision := func() string {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), "GET", s.URL+strings.TrimSuffix(path, "/events"), nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header = h.Clone()
		resp, err := s.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var got struct {
			Revision string
			ID       string `json:"server_id"`
		}
		if resp.StatusCode != 200 || json.NewDecoder(resp.Body).Decode(&got) != nil || got.ID != sub.Grants[0].ID || len(got.Revision) != 64 {
			t.Fatalf("bad subscription: HTTP %d", resp.StatusCode)
		}
		return got.Revision
	}
	d := ws.Dialer{TLSClientConfig: s.Client().Transport.(*http.Transport).TLSClientConfig.Clone(), HandshakeTimeout: 5 * time.Second}
	headers := h.Clone()
	headers.Set("Accept-Encoding", "gzip")
	conn, resp, err := d.DialContext(t.Context(), "wss"+strings.TrimPrefix(s.URL, "https")+path, headers)
	if resp != nil {
		defer resp.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	check := func(kind, rev string) {
		t.Helper()
		_ = conn.SetReadDeadline(time.Now().Add(4 * time.Second))
		var e service.StudioEvent
		if err := conn.ReadJSON(&e); err != nil {
			t.Fatal(err)
		}
		if e.Type != kind || e.ServerID != sub.Grants[0].ID || e.Revision != rev {
			t.Fatalf("unexpected %s signal", kind)
		}
	}
	before := revision()
	check("ready", before)
	_, err = service.StudioAdmin(1, service.StudioRequest{Action: "rename", ID: sub.Grants[0].ID, Name: "Renamed"})
	if err != nil {
		t.Fatal(err)
	}
	after := revision()
	if before == after {
		t.Fatal("rename should change revision")
	}
	check("changed", after)
	if _, err = service.StudioAdmin(1, service.StudioRequest{Action: "rotate", ID: sub.Grants[0].ID}); err != nil {
		t.Fatal(err)
	}
	check("revoked", "")
}
