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
	"github.com/mhsanaei/3x-ui/v3/internal/web/session"
)

func TestStudioCreateAutomaticSubscription(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	router := gin.New()
	router.GET("/studionet/v1/nodes", StudioFeed)
	router.Use(func(c *gin.Context) { session.SetAPIAuthUser(c, &model.User{Id: 1}) })
	NewXraySettingController(router.Group("/panel/api"))
	req := httptest.NewRequest(http.MethodPost, "/panel/api/xray/studio", strings.NewReader("Action=create&Name=Automatic&Scope=all_nodes&Filter=&Entry=edge.example.org"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	var result struct {
		Success bool
		Obj     struct {
			Token  string
			Entry  string
			Grants []model.StudioGrant
		}
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &result) != nil || !result.Success || result.Obj.Token == "" ||
		result.Obj.Entry != "edge.example.org" || len(result.Obj.Grants) != 1 || result.Obj.Grants[0].Scope != "all_nodes" || result.Obj.Grants[0].Filter != "" {
		t.Fatal("panel did not create an automatic subscription before the first node")
	}
	req = httptest.NewRequest(http.MethodGet, "/studionet/v1/nodes", nil)
	req.Header.Set("Authorization", "Bearer "+result.Obj.Token)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	var feed struct {
		ID       string `json:"server_id"`
		Legacy   string `json:"server_name"`
		Name     string `json:"subscription_name"`
		Revision string `json:"revision"`
		Nodes    []any  `json:"nodes"`
	}
	if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "private, no-store" || json.Unmarshal(w.Body.Bytes(), &feed) != nil ||
		feed.ID == "" || feed.ID != result.Obj.Grants[0].ID || feed.Name != "Automatic" || feed.Legacy != feed.Name ||
		feed.Revision == "" || feed.Nodes == nil || len(feed.Nodes) != 0 {
		t.Fatal("unexpected identity or inventory in the initial subscription")
	}
}
