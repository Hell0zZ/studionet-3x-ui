package controller

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-contrib/gzip"
	"github.com/gin-gonic/gin"
	ws "github.com/gorilla/websocket"
	"github.com/mhsanaei/3x-ui/v3/internal/web/middleware"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
)

func studioEventServer(t *testing.T, server context.Context, ping time.Duration, active *atomic.Int32) *httptest.Server {
	t.Helper()
	r := gin.New()
	r.Use(middleware.DatabaseWork(func() (func(), bool) {
		active.Add(1)
		return func() { active.Add(-1) }, true
	}))
	path := "/test" + StudioEventsPath
	r.Use(gzip.Gzip(gzip.DefaultCompression, gzip.WithExcludedPaths([]string{path})))
	r.GET(studioNodesURL, StudioFeed)
	r.GET(path, studioEvents(server, ping))
	s := httptest.NewServer(r)
	t.Cleanup(s.Close)
	return s
}

func studioEventHeaders(token string) http.Header {
	h := http.Header{}
	h.Set("Authorization", "Bearer "+token)
	h.Set("X-StudioNet-Protocols", "vless,ss")
	h.Set("X-StudioNet-Features", "dynamic-ip-v1")
	return h
}

func dialStudioEvents(t *testing.T, s *httptest.Server, h http.Header, want int) *ws.Conn {
	t.Helper()
	d := ws.Dialer{HandshakeTimeout: 5 * time.Second}
	url := "ws" + strings.TrimPrefix(s.URL, "http") + studioNodesURL + "/events"
	conn, resp, err := d.Dial(url, h)
	if conn != nil {
		t.Cleanup(func() { _ = conn.Close() })
	}
	if resp == nil {
		t.Fatal("no handshake response")
	}
	defer resp.Body.Close()
	if resp.StatusCode != want || (err == nil) != (want == http.StatusSwitchingProtocols) || resp.Header.Get("Cache-Control") != "private, no-store" {
		t.Fatalf("handshake status=%d, want %d without caching", resp.StatusCode, want)
	}
	return conn
}

func studioFeedRevision(t *testing.T, s *httptest.Server, h http.Header, serverID string) string {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, s.URL+studioNodesURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header = h.Clone()
	resp, err := s.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var snapshot map[string]any
	if resp.StatusCode != 200 || json.NewDecoder(resp.Body).Decode(&snapshot) != nil || snapshot["server_id"] != serverID {
		t.Fatal("missing subscription feed")
	}
	rev, _ := snapshot["revision"].(string)
	if ok, _ := regexp.MatchString("^[0-9a-f]{64}$", rev); !ok {
		t.Fatal("invalid feed revision")
	}
	return rev
}

func expectStudioEvent(t *testing.T, conn *ws.Conn, kind, serverID, rev string) {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	typ, b, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("reading %s: %v", kind, err)
	}
	var got map[string]string
	want := map[string]string{"type": kind, "server_id": serverID}
	if rev != "" {
		want["revision"] = rev
	}
	if typ != ws.TextMessage || json.Unmarshal(b, &got) != nil || !maps.Equal(got, want) {
		t.Fatalf("wrong %s payload or extra fields", kind)
	}
}

func TestStudioEventsFeedHTTP(t *testing.T) {
	token, id := dynamicSubscription(t)
	var active atomic.Int32
	s := studioEventServer(t, t.Context(), time.Minute, &active)
	h := studioEventHeaders(token)
	first := studioFeedRevision(t, s, h, id.ServerID)
	conn := dialStudioEvents(t, s, h, http.StatusSwitchingProtocols)
	expectStudioEvent(t, conn, "ready", id.ServerID, first)
	if active.Load() != 0 {
		t.Fatal("open watch prevented database drain")
	}

	if _, err := service.StudioAdmin(1, service.StudioRequest{Action: "rename", ID: id.ServerID, Name: "renamed"}); err != nil {
		t.Fatal(err)
	}
	second := studioFeedRevision(t, s, h, id.ServerID)
	if first == second {
		t.Fatal("rename did not change GET revision")
	}
	expectStudioEvent(t, conn, "changed", id.ServerID, second)
	if _, err := service.StudioAdmin(1, service.StudioRequest{Action: "disable", ID: id.ServerID}); err != nil {
		t.Fatal(err)
	}
	expectStudioEvent(t, conn, "revoked", id.ServerID, "")
	if _, _, err := conn.ReadMessage(); !ws.IsCloseError(err, ws.CloseNormalClosure) {
		t.Fatal("revocation did not close the stream")
	}
	dialStudioEvents(t, s, h, http.StatusUnauthorized)
}

func TestStudioEventsPingAndShutdown(t *testing.T) {
	token, id := dynamicSubscription(t)
	var active atomic.Int32
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s := studioEventServer(t, ctx, 25*time.Millisecond, &active)
	h := studioEventHeaders(token)
	first := studioFeedRevision(t, s, h, id.ServerID)
	h.Set("Accept-Encoding", "gzip")
	conn := dialStudioEvents(t, s, h, http.StatusSwitchingProtocols)
	expectStudioEvent(t, conn, "ready", id.ServerID, first)
	pongs := 0
	pong := conn.PingHandler()
	conn.SetPingHandler(func(msg string) error {
		if err := pong(msg); err != nil {
			return err
		}
		pongs++
		if pongs == 2 {
			cancel()
		}
		return nil
	})
	if _, _, err := conn.ReadMessage(); !ws.IsCloseError(err, ws.CloseGoingAway) || pongs < 2 {
		t.Fatal("expected control pings without data frames and shutdown close")
	}
}

func TestStudioEventsRejectHTTP(t *testing.T) {
	token, _ := dynamicSubscription(t)
	var active atomic.Int32
	s := studioEventServer(t, t.Context(), time.Minute, &active)
	h := studioEventHeaders(token)
	dialStudioEvents(t, s, http.Header{"Cookie": {"3x-ui=mock-panel"}}, http.StatusUnauthorized)
	dialStudioEvents(t, s, studioEventHeaders(strings.Repeat("!", 52)), http.StatusUnauthorized)
	duplicate := h.Clone()
	duplicate.Add("Authorization", "Bearer "+token)
	dialStudioEvents(t, s, duplicate, http.StatusUnauthorized)
	h.Set("Origin", "https://foreign.invalid")
	dialStudioEvents(t, s, h, http.StatusForbidden)

	var logs bytes.Buffer
	r := gin.New()
	r.Use(gin.LoggerWithConfig(gin.LoggerConfig{Output: &logs, Skip: SkipStudioQueryLog}))
	r.GET(studioNodesURL+"/events", StudioEvents(t.Context()))
	req := httptest.NewRequest(http.MethodGet, studioNodesURL+"/events?token="+token, nil)
	req.Header = studioEventHeaders(token)
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "websocket")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest || strings.Contains(logs.String()+w.Body.String(), token) {
		t.Fatal("query token accepted or logged")
	}
}
