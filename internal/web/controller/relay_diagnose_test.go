package controller

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
)

func TestRelayDiagnoseRejectsInvalidRequests(t *testing.T) {
	engine, api := newAPIAuthTestEngine(t)
	group := engine.Group("/panel/api")
	group.Use(api.checkAPIAuth, api.enforceTokenScope)
	NewXraySettingController(group)
	admin, err := api.userService.GetFirstUser()
	if err != nil {
		t.Fatal(err)
	}
	other := model.User{Username: "second-owner", Password: "example"}
	if err := database.GetDB().Create(&other).Error; err != nil {
		t.Fatal(err)
	}
	// Real bindings with synthetic credentials, no running Xray or public listener.
	addDisabled := func(owner int, label, provider string) string {
		t.Helper()
		r := service.RelayRequest{Label: label, Provider: provider, Country: "MY", Protocol: "socks",
			Host: "geo.iproyal.com", Port: 12321, Username: "test-proxy-user", Password: "secret-only_session-AbCd1234_lifetime-30m"}
		if _, err := r.Create(owner, nil); err != nil {
			t.Fatal(err)
		}
		var binding model.StudioBinding
		if err := database.GetDB().Where("tag = ?", "in-relay-"+label).First(&binding).Error; err != nil {
			t.Fatal(err)
		}
		if _, err := new(service.InboundService).SetInboundEnable(binding.Inbound, false); err != nil {
			t.Fatal(err)
		}
		return binding.Node
	}
	dynamic := addDisabled(admin.Id, "dynamic", "iproyal")
	foreign := addDisabled(other.Id, "other", "iproyal")
	// An explicit generic provider must not gain access to the disabled-node probe
	// even with a gateway and password resembling IPRoyal.
	fixed := addDisabled(admin.Id, "ordinary", "generic")

	const path = "/panel/api/xray/relay/diagnose"
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, path, nil)
	req.Header.Set("X-Requested-With", "XMLHttpRequest")
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous request returned %d", w.Code)
	}
	login := httptest.NewRecorder()
	engine.ServeHTTP(login, httptest.NewRequest(http.MethodGet, "/test-login", nil))
	const form = "application/x-www-form-urlencoded"
	for _, tc := range []struct {
		name, contentType, body string
		invalidInput            bool
	}{
		{"invalid JSON", "application/json", `{"kind":`, true},
		{"missing node", form, "kind=dns", true},
		{"invalid operation", form, "kind=change&node=" + dynamic + "&current=AbCd1234", true},
		{"oversized", form, "kind=latency&node=" + fixed + "&unused=" + strings.Repeat("x", 512), true},
		{"unknown node", form, "kind=latency&node=00000000-0000-4000-8000-000000000000", false},
		{"other owner", form, "kind=dns&node=" + foreign + "&current=AbCd1234", false},
		{"stale session", "application/json", `{"kind":"latency","node":"` + dynamic + `","current":"OldAbc12"}`, false},
		{"missing session", form, "kind=dns&node=" + dynamic, false},
		{"disabled ordinary", form, "kind=latency&node=" + fixed, false},
		{"forged provider", form, "kind=dns&node=" + fixed + "&current=AbCd1234", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", tc.contentType)
			for _, cookie := range login.Result().Cookies() {
				req.AddCookie(cookie)
			}
			w := httptest.NewRecorder()
			engine.ServeHTTP(w, req)
			body := w.Body.String()
			for _, secret := range []string{"test-proxy-user", "secret-only", "AbCd1234", "OldAbc12"} {
				if strings.Contains(body, secret) {
					t.Fatal("diagnostic failure exposed proxy credentials or a session")
				}
			}
			res := responseObj(t, body)
			if tc.invalidInput && res["obj"] != nil {
				t.Fatal("invalid request passed controller validation")
			}
			if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" || res["success"] != false {
				t.Fatalf("expected a non-cacheable rejection, status %d", w.Code)
			}
		})
	}
}
