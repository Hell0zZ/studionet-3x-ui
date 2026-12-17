package controller

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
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
		Host: "old.example", Port: 1080, Username: "first", Password: "old-secret"}
	if _, err := relay.Create(admin.Id, nil); err != nil {
		t.Fatal(err)
	}
	var binding model.StudioBinding
	if err := database.GetDB().First(&binding).Error; err != nil {
		t.Fatal(err)
	}
	const base = "/panel/api/xray/relay/"
	read, write := base+binding.Node+"/proxy", base+"proxy"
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
		if !authorized {
			if w.Code != http.StatusUnauthorized {
				t.Fatalf("anonymous %s returned %d", method, w.Code)
			}
			return nil
		}
		body := w.Body.String()
		if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" ||
			strings.Contains(body, "secret") || strings.Contains(body, `"password"`) {
			t.Fatalf("unsafe or invalid %s response", method)
		}
		return responseObj(t, body)
	}
	request(read, nil, false)
	request(write, url.Values{}, false)
	info, ok := request(read, nil, true)["obj"].(map[string]any)
	if !ok || info["username"] != relay.Username || info["host"] != relay.Host {
		t.Fatal("proxy details missing")
	}
	rev, ok := info["revision"].(string)
	if !ok || rev == "" {
		t.Fatal("missing proxy revision")
	}
	form := url.Values{
		"node": {binding.Node}, "revision": {rev}, "protocol": {"http"}, "host": {"new.example"},
		"username": {"user+a"}, "password": {""}, "port": {"3128"}, "label": {"renamed"},
		"ip_type": {"auto"}, "provider": {""}, "country": {"BR"},
	}
	if request(write, form, true)["success"] != false {
		t.Fatal("accepted old password for a different proxy")
	}
	form.Set("password", "new-secret+@:&")
	if request(write, form, true)["success"] != true {
		t.Fatal("valid form rejected")
	}
	if request(write, form, true)["success"] != false {
		t.Fatal("accepted stale edit")
	}
	updated, ok := request(read, nil, true)["obj"].(map[string]any)
	if !ok || updated["username"] != "user+a" || updated["protocol"] != "http" || updated["revision"] == rev {
		t.Fatal("updated proxy was not persisted")
	}
}
