package controller

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/mhsanaei/3x-ui/v3/internal/database/dbtest"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
)

const studioNodesURL = "/test/studionet/v1/nodes"

func dynamicSubscription(t *testing.T) (string, service.StudioDynamicRequest) {
	t.Helper()
	// Other controller tests leave a stopped core with its own config.
	// This fixture supplies its own apply callback and an isolated database.
	t.Cleanup(service.SetXrayProcessForTest(nil))
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	r := service.RelayRequest{Label: "Dynamic", Country: "MY", Protocol: "socks", Provider: "iproyal",
		Host: "geo.iproyal.com", Port: 12321, Username: "mock-user", Password: "mock-secret_session-Abcd1234_lifetime-30m"}
	if _, err := r.Create(1, nil); err != nil {
		t.Fatal(err)
	}
	v, err := service.StudioAdmin(1, service.StudioRequest{Action: "create", Scope: "all_nodes", Name: "Test", Entry: "edge.example.org"})
	if err != nil || len(v.Grants) != 1 || len(v.Nodes) != 1 {
		t.Fatal("missing subscription", err)
	}
	return v.Token, service.StudioDynamicRequest{ServerID: v.Grants[0].ID, NodeID: v.Nodes[0].ID, Action: "status"}
}

func dynamicJSON(t *testing.T, r service.StudioDynamicRequest) string {
	t.Helper()
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func dynamicPost(token, body string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, studioNodesURL+"/ip", strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("Content-Type", "application/json; charset=utf-8")
	return r
}

func dynamicResponse(t *testing.T, router http.Handler, r *http.Request, want int, code string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	router.ServeHTTP(w, r)
	if w.Code != want || w.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("unexpected HTTP %d, expected %d without caching", w.Code, want)
	}
	if code != "" && w.Body.String() != `{"error":"`+code+`"}` {
		t.Fatalf("expected only a sanitized %s error", code)
	}
	for _, secret := range []string{"mock-user", "mock-secret", "Abcd1234", "geo.iproyal.com", `"password"`, `"connection"`, r.Header.Get("Authorization")} {
		if secret != "" && strings.Contains(w.Body.String(), secret) {
			t.Fatal("sensitive data in HTTP response")
		}
	}
	return w
}

func TestStudioDynamicFeedHTTP(t *testing.T) {
	token, input := dynamicSubscription(t)
	router := gin.New()
	router.GET(studioNodesURL, StudioFeed)
	router.POST(studioNodesURL+"/ip", StudioDynamic)
	var version string
	for _, headers := range [][]string{nil, {"unknown"}, {"dynamic-ip-v1", "other"}, {"dynamic-ip-v1"}} {
		r := httptest.NewRequest(http.MethodGet, studioNodesURL, nil)
		r.Header.Set("Authorization", "Bearer "+token)
		for _, value := range headers {
			r.Header.Add("X-StudioNet-Features", value)
		}
		w := dynamicResponse(t, router, r, http.StatusOK, "")
		vary := strings.Join(w.Header().Values("Vary"), ",")
		if !strings.Contains(vary, "X-StudioNet-Features") || !strings.Contains(vary, "X-StudioNet-Protocols") {
			t.Fatal("missing cache variation")
		}
		var feed struct {
			Nodes []service.StudioDynamicResult `json:"nodes"`
		}
		if json.Unmarshal(w.Body.Bytes(), &feed) != nil || len(feed.Nodes) != 1 || feed.Nodes[0].NodeID != input.NodeID {
			t.Fatal("missing assigned node")
		}
		optedIn := len(headers) == 1 && headers[0] == "dynamic-ip-v1"
		if (feed.Nodes[0].Dynamic != nil) != optedIn {
			t.Fatal("unexpected dynamic metadata")
		}
		if optedIn {
			version = feed.Nodes[0].Dynamic.Version
		}
	}
	w := dynamicResponse(t, router, dynamicPost(token, dynamicJSON(t, input)), http.StatusOK, "")
	var result service.StudioDynamicResult
	if json.Unmarshal(w.Body.Bytes(), &result) != nil || result.ServerID != input.ServerID || result.NodeID != input.NodeID ||
		result.Dynamic == nil || result.Dynamic.Version != version || len(version) != 64 || strings.Contains(w.Body.String(), token) {
		t.Fatal("status and opted-in subscription disagree")
	}
}

func TestStudioDynamicRejectHTTP(t *testing.T) {
	token, input := dynamicSubscription(t)
	var logs bytes.Buffer
	router := gin.New()
	router.Use(gin.LoggerWithConfig(gin.LoggerConfig{Output: &logs, Skip: SkipStudioQueryLog}))
	router.POST(studioNodesURL+"/ip", StudioDynamic)
	router.GET(studioNodesURL, StudioFeed)
	body := dynamicJSON(t, input)
	for _, auth := range []string{"", "Basic " + token, "Bearer " + strings.Repeat("A", 52), "Bearer " + token + " "} {
		r := dynamicPost(token, body)
		r.Header.Set("Authorization", auth)
		r.AddCookie(&http.Cookie{Name: "3x-ui", Value: "mock-panel-cookie"})
		dynamicResponse(t, router, r, 401, "unauthorized")
	}
	r := dynamicPost(token, body)
	r.Header.Add("Authorization", "Bearer "+token)
	dynamicResponse(t, router, r, 401, "unauthorized")
	for _, contentType := range []string{"", "application/jsonp", "application/x-www-form-urlencoded", "application/json; charset=latin1"} {
		r := dynamicPost(token, body)
		r.Header.Set("Content-Type", contentType)
		dynamicResponse(t, router, r, 400, "invalid_request")
	}
	r = dynamicPost(token, body)
	r.URL.RawQuery = "token=" + token
	dynamicResponse(t, router, r, 400, "invalid_request")
	dynamicResponse(t, router, httptest.NewRequest(http.MethodGet, studioNodesURL+"?token="+token, nil), 401, "unauthorized")
	if logs.Len() == 0 || strings.Contains(logs.String(), token) {
		t.Fatal("credentials logged or normal access logging disabled")
	}
	prefix := strings.TrimSuffix(body, "}")
	for _, malformed := range []string{
		"", "[]", "null", "{}", prefix, body + "{}", body + " garbage",
		prefix + `,"confirm":true}`, prefix + `,"version":null}`, prefix + `,"version":123}`,
		prefix + `,"action":"status"}`, prefix + `,"ac\u0074ion":"status"}`, prefix + `,"ACTION":"status"}`,
		strings.Replace(body, "action", "ACTION", 1), strings.Replace(body, "status", "rotate", 1),
		strings.Replace(body, "status", "check", 1), strings.Replace(body, "status", "unknown", 1),
		prefix + `,"version":"` + strings.Repeat("A", 64) + `"}`,
	} {
		dynamicResponse(t, router, dynamicPost(token, malformed), 400, "invalid_request")
	}
	padded := body + strings.Repeat(" ", 2048-len(body))
	dynamicResponse(t, router, dynamicPost(token, padded), 200, "")
	r = dynamicPost(token, padded+" ")
	r.ContentLength = -1
	dynamicResponse(t, router, r, 400, "invalid_request")
	input.ServerID = input.NodeID
	dynamicResponse(t, router, dynamicPost(token, dynamicJSON(t, input)), 403, "forbidden")
}

func TestStudioDynamicOperationsHTTP(t *testing.T) {
	for _, scenario := range []string{"success", "lookup failure", "cancel", "backup failure"} {
		t.Run(scenario, func(t *testing.T) {
			token, input := dynamicSubscription(t)
			router := gin.New()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var calls []string
			lookup := func(got context.Context, owner int, r service.RelayRequest) (*royalInfo, error) {
				calls = append(calls, "lookup")
				if got != ctx || owner != 1 || r.RoyalSession() == "" {
					t.Fatal("probe lost request context or authorized relay")
				}
				switch scenario {
				case "lookup failure":
					return nil, errors.New("mock-secret")
				case "cancel":
					cancel()
				}
				return &royalInfo{IP: "198.51.100.8"}, nil
			}
			backup := func() error {
				calls = append(calls, "backup")
				if scenario == "backup failure" {
					return errors.New("mock-secret")
				}
				return nil
			}
			router.POST(studioNodesURL+"/ip", func(c *gin.Context) {
				studioDynamic(c, lookup, backup, func() error { calls = append(calls, "apply"); return nil })
			})
			post := func(want int, code string) string {
				t.Helper()
				w := dynamicResponse(t, router, dynamicPost(token, dynamicJSON(t, input)).WithContext(ctx), want, code)
				if want != 200 {
					return ""
				}
				var result service.StudioDynamicResult
				if json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Dynamic == nil || len(result.Dynamic.Version) != 64 {
					t.Fatal("missing dynamic operation result")
				}
				return result.Dynamic.Version
			}
			version := post(200, "")
			input.Action, input.Version = "rotate", strings.Repeat("0", 64)
			post(409, "stale")
			input.Version = version
			expected := "lookup"
			switch scenario {
			case "success":
				input.Action = "check"
				input.Version = post(200, "")
				post(429, "busy")
				input.Action = "rotate"
				if post(200, "") == input.Version {
					t.Fatal("rotation reused version")
				}
				expected = "lookup,lookup,backup,apply"
			case "lookup failure", "cancel":
				post(502, "probe_failed")
			case "backup failure":
				post(503, "unavailable")
				expected = "lookup,backup"
			}
			if strings.Join(calls, ",") != expected {
				t.Fatalf("unexpected calls %v", calls)
			}
		})
	}
}
