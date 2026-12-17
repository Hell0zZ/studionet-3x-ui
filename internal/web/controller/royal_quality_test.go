package controller

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/ipquality"
)

func TestRoyalQualitySwitchHTTP(t *testing.T) {
	engine, api := newAPIAuthTestEngine(t)
	group := engine.Group("/panel/api")
	group.Use(api.checkAPIAuth, api.enforceTokenScope)
	NewXraySettingController(group)
	if err := database.GetDB().FirstOrCreate(&model.User{Username: "testquality", Password: "example"}, "username = ?", "testquality").Error; err != nil {
		t.Fatal(err)
	}
	admin, err := api.userService.GetFirstUser()
	if err != nil {
		t.Fatal(err)
	}
	const path = "/panel/api/xray/relay/iproyal/quality"
	login := httptest.NewRecorder()
	engine.ServeHTTP(login, httptest.NewRequest("GET", "/test-login", nil))
	if login.Code != http.StatusOK || len(login.Result().Cookies()) == 0 {
		t.Fatal("no session")
	}
	post := func(body, kind string, want bool) {
		t.Helper()
		req := httptest.NewRequest("POST", path, strings.NewReader(body))
		req.Header.Set("Content-Type", kind)
		for _, cookie := range login.Result().Cookies() {
			req.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, req)
		v := responseObj(t, w.Body.String())
		if w.Header().Get("Cache-Control") != "no-store" || v["success"] != true || v["obj"].(map[string]any)["enabled"] != want {
			t.Fatalf("wrong setting %d %v", w.Code, v)
		}
		source := v["obj"].(map[string]any)["quality_source"].(map[string]any)
		if source["label"] != ipquality.AdminSource().Label || source["url"] != ipquality.AdminSource().URL || source["criteria"] != ipquality.AdminSource().Criteria {
			t.Fatal("administrator source metadata missing")
		}
	}
	const ip = "192.0.2.20"
	checks := 0
	measure := func(want bool) {
		t.Helper()
		res, e := royalResult(t.Context(), admin.Id, ip, "MY", func(_ context.Context, observed, country string) *ipquality.Report {
			checks++
			if !want || observed != ip || country != "MY" {
				t.Fatal("lookup disabled or wrong IP")
			}
			return ipquality.Unavailable(observed, country, "测试", time.Now().UTC())
		})
		if e != nil || res.IP != ip || res.QualityEnabled != want || (res.Quality != nil) != want {
			t.Fatal("wrong result", e)
		}
	}
	post("{}", "application/json", true)
	measure(true)
	post("enabled=false", "application/x-www-form-urlencoded", false)
	post("", "application/x-www-form-urlencoded", false)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, httptest.NewRequest("POST", path, strings.NewReader("enabled=true")))
	if w.Code == http.StatusOK && strings.Contains(w.Body.String(), `"success":true`) || strings.Contains(w.Body.String(), "quality_source") {
		t.Fatal("unauthenticated toggle")
	}
	measure(false)
	post(`{"enabled":true}`, "application/json", true)
	measure(true)
	if checks != 2 {
		t.Fatal("unexpected quality requests")
	}
}
