package controller

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/util/crypto"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
)

func TestRelayProxyEditAPI(t *testing.T) {
	engine, api := newAPIAuthTestEngine(t)
	group := engine.Group("/panel/api")
	group.Use(api.checkAPIAuth, api.enforceTokenScope)
	NewXraySettingController(group)
	admin, err := api.userService.GetFirstUser()
	if err != nil {
		t.Fatal(err)
	}
	relay := service.RelayRequest{Label: "sample", Country: "MY", Protocol: "socks",
		Host: "geo.iproyal.com", Port: 12321, Username: "first", Password: "old-secret_session-Abcd1234_lifetime-30m"}
	if _, err := relay.Create(admin.Id, nil); err != nil {
		t.Fatal(err)
	}
	var binding model.StudioBinding
	if err := database.GetDB().First(&binding).Error; err != nil {
		t.Fatal(err)
	}
	const base = "/panel/api/xray/relay/"
	read, write := base+binding.Node+"/proxy", base+"proxy"
	for _, scope := range []string{model.ApiScopeMonitor, model.ApiScopeNodeSync, model.ApiScopeNodeAdmin} {
		token := "mock-proxy-" + scope
		if err := database.GetDB().Create(&model.ApiToken{
			Name: scope, Token: crypto.HashTokenSHA256(token), Enabled: true, Scope: scope,
		}).Error; err != nil {
			t.Fatal(err)
		}
		for method, path := range map[string]string{http.MethodGet: read, http.MethodPost: write} {
			req := httptest.NewRequest(method, path, nil)
			req.Header.Set("Authorization", "Bearer "+token)
			w := httptest.NewRecorder()
			engine.ServeHTTP(w, req)
			if w.Code != http.StatusForbidden || strings.Contains(w.Body.String(), "secret") {
				t.Fatalf("restricted %s token was not denied on %s", scope, method)
			}
		}
	}
	login := httptest.NewRecorder()
	engine.ServeHTTP(login, httptest.NewRequest(http.MethodGet, "/test-login", nil))
	request := func(path string, data url.Values, authorized bool) map[string]any {
		t.Helper()
		method := http.MethodGet
		if data != nil {
			method = http.MethodPost
		}
		req := httptest.NewRequest(method, path, strings.NewReader(data.Encode()))
		req.Header.Set("X-Requested-With", "XMLHttpRequest")
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if authorized {
			for _, c := range login.Result().Cookies() {
				req.AddCookie(c)
			}
		}
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, req)
		body := w.Body.String()
		if (!authorized || path != read) && (strings.Contains(body, "secret") || strings.Contains(body, `"password"`)) {
			t.Fatalf("credentials exposed outside the owner edit response on %s", method)
		}
		if !authorized {
			if w.Code != http.StatusUnauthorized {
				t.Fatalf("anonymous %s returned %d", method, w.Code)
			}
			return nil
		}
		var result map[string]any
		if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" ||
			json.Unmarshal(w.Body.Bytes(), &result) != nil {
			t.Fatalf("unsafe or invalid %s response", method)
		}
		return result
	}
	request(read, nil, false)
	request(write, url.Values{}, false)
	if request(base+"missing/proxy", nil, true)["success"] != false {
		t.Fatal("read an unknown proxy")
	}
	info, ok := request(read, nil, true)["obj"].(map[string]any)
	if !ok || info["username"] != relay.Username || info["host"] != relay.Host || info["password"] != relay.Password {
		t.Fatal("proxy details missing")
	}
	rev, ok := info["revision"].(string)
	if !ok || rev == "" {
		t.Fatal("missing proxy revision")
	}
	form := url.Values{
		"node": {binding.Node}, "revision": {rev}, "protocol": {relay.Protocol}, "host": {relay.Host},
		"username": {relay.Username}, "port": {"12321"}, "label": {"renamed"},
		"ip_type": {"auto"}, "provider": {""}, "country": {"BR"},
	}
	if request(write, form, true)["success"] != false {
		t.Fatal("accepted an omitted password for an unchanged proxy")
	}
	form.Set("password", "")
	if request(write, form, true)["success"] != false {
		t.Fatal("accepted an empty password for an unchanged proxy")
	}
	form.Set("protocol", "http")
	form.Set("host", "new.example")
	form.Set("port", "3128")
	form.Set("username", "user+a")
	form.Set("password", "new-secret+@:&")
	if request(write, form, true)["success"] != true {
		t.Fatal("valid form rejected")
	}
	if request(write, form, true)["success"] != false {
		t.Fatal("accepted stale edit")
	}
	updated, ok := request(read, nil, true)["obj"].(map[string]any)
	if !ok || updated["username"] != "user+a" || updated["password"] != form.Get("password") ||
		updated["protocol"] != "http" || updated["revision"] == rev {
		t.Fatal("updated proxy was not persisted")
	}
}
