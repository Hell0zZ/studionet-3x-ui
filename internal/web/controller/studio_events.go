package controller

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	ws "github.com/gorilla/websocket"
	"github.com/mhsanaei/3x-ui/v3/internal/util/common"
	"github.com/mhsanaei/3x-ui/v3/internal/web/middleware"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
)

const StudioEventsPath = "/studionet/v1/nodes/events"

// StudioEvents is a subscription signal stream, not an authenticated panel
// session. It must never join the panel's traffic and notification hub.
func StudioEvents(server context.Context) gin.HandlerFunc {
	return studioEvents(server, time.Minute)
}

func studioEvents(server context.Context, ping time.Duration) gin.HandlerFunc {
	upgrade := ws.Upgrader{
		HandshakeTimeout: 5 * time.Second,
		ReadBufferSize:   512,
		WriteBufferSize:  512,
		CheckOrigin:      checkSameOrigin,
	}
	return func(c *gin.Context) {
		c.Header("Cache-Control", "private, no-store")
		token, ok := strings.CutPrefix(c.GetHeader("Authorization"), "Bearer ")
		if !ok || len(c.Request.Header.Values("Authorization")) != 1 || len(token) != 52 {
			c.AbortWithStatus(http.StatusUnauthorized)
			return
		}
		if c.Request.URL.RawQuery != "" || !ws.IsWebSocketUpgrade(c.Request) {
			c.AbortWithStatus(http.StatusBadRequest)
			return
		}
		if !checkSameOrigin(c.Request) {
			c.AbortWithStatus(http.StatusForbidden)
			return
		}
		if server.Err() != nil {
			c.AbortWithStatus(http.StatusServiceUnavailable)
			return
		}

		// Match StudioFeed's capability negotiation exactly. The service
		// registers the watch and computes its initial revision atomically.
		watch, err := service.WatchStudio(token, c.GetHeader("X-StudioNet-Protocols"),
			strings.Join(c.Request.Header.Values("X-StudioNet-Features"), ","))
		middleware.ReleaseDatabaseWork(c)
		if err != nil {
			switch {
			case errors.Is(err, service.ErrStudioAuth):
				c.AbortWithStatus(http.StatusUnauthorized)
			case errors.Is(err, service.ErrStudioWatchLimit):
				c.AbortWithStatus(http.StatusTooManyRequests)
			default:
				c.AbortWithStatus(http.StatusServiceUnavailable)
			}
			return
		}
		conn, err := upgrade.Upgrade(c.Writer, c.Request, http.Header{"Cache-Control": {"private, no-store"}})
		if err != nil {
			watch.Close()
			return
		}
		// Hijacked sockets outlive the HTTP request. Retain neither the Gin
		// context nor its bearer token; panel shutdown cancels server.
		common.GoRecover("StudioNet events", func() {
			serveStudioEvents(server, conn, watch, ping)
		})
	}
}

func serveStudioEvents(server context.Context, conn *ws.Conn, watch *service.StudioWatch, ping time.Duration) {
	defer watch.Close()
	defer conn.Close()

	// NextReader processes control frames until disconnect or an unexpected
	// data frame. Routers send no commands on this one-way stream.
	done := make(chan struct{})
	conn.SetReadLimit(512)
	pong := func(string) error { return conn.SetReadDeadline(time.Now().Add(2*ping + 15*time.Second)) }
	conn.SetPongHandler(pong)
	if pong("") != nil {
		return
	}
	common.GoRecover("StudioNet events reader", func() {
		defer close(done)
		_, _, _ = conn.NextReader()
	})

	deadline := func() time.Time { return time.Now().Add(5 * time.Second) }
	send := func(e service.StudioEvent) error {
		if err := conn.SetWriteDeadline(deadline()); err != nil {
			return err
		}
		return conn.WriteJSON(e)
	}
	finish := func(code int) {
		_ = conn.WriteControl(ws.CloseMessage, ws.FormatCloseMessage(code, ""), deadline())
	}
	if send(watch.Ready) != nil {
		return
	}
	ticker := time.NewTicker(ping)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			return
		case <-server.Done():
			finish(ws.CloseGoingAway)
			return
		case event, ok := <-watch.Events:
			if !ok {
				finish(ws.CloseTryAgainLater)
				return
			}
			if send(event) != nil {
				return
			}
			if event.Type == "revoked" {
				finish(ws.CloseNormalClosure)
				return
			}
		case <-ticker.C:
			if conn.WriteControl(ws.PingMessage, nil, deadline()) != nil {
				return
			}
		}
	}
}
