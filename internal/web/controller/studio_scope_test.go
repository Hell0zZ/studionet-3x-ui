package controller

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/mhsanaei/3x-ui/v3/internal/database/dbtest"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
	"github.com/mhsanaei/3x-ui/v3/internal/web/session"
)

func TestStudioCreateAutomaticSubscription(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	if _, err := service.StudioAdmin(1, service.StudioRequest{Action: "saveServer", Name: "Test", Entry: "edge.example.org"}); err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	router.Use(func(c *gin.Context) { session.SetAPIAuthUser(c, &model.User{Id: 1}) })
	NewXraySettingController(router.Group("/panel/api"))
	req := httptest.NewRequest(http.MethodPost, "/panel/api/xray/studio", strings.NewReader("Action=create&Name=Automatic&Scope=all_nodes&Filter="))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	var result struct {
		Success bool
		Obj     struct {
			Token  string
			Grants []model.StudioGrant
		}
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &result) != nil || !result.Success || result.Obj.Token == "" ||
		len(result.Obj.Grants) != 1 || result.Obj.Grants[0].Scope != "all_nodes" || result.Obj.Grants[0].Filter != "" {
		t.Fatal("panel did not create an automatic subscription before the first node")
	}
}
