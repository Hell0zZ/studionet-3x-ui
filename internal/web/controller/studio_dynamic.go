package controller

import (
	"context"
	"encoding/json/v2"
	"errors"
	"mime"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/mhsanaei/3x-ui/v3/internal/ipquality"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
)

// SkipStudioQueryLog prevents Gin's debug access log from recording a
// subscription token sent in a URL by mistake, even for rejected requests.
func SkipStudioQueryLog(c *gin.Context) bool {
	u := c.Request.URL
	if u.RawQuery == "" {
		return false
	}
	path := strings.TrimRight(u.Path, "/")
	return strings.HasSuffix(path, "/studionet/v1/nodes") || strings.HasSuffix(path, "/studionet/v1/nodes/ip") || strings.HasSuffix(path, StudioEventsPath)
}

// StudioDynamic accepts only subscription credentials. The panel session and
// admin API token middleware do not authorize operations on this route.
func StudioDynamic(c *gin.Context) {
	studioDynamic(c, royalLookup, service.StudioBackup, new(XraySettingController).relayApply())
}

// The service controls when a measurement is authorized. Only a measured
// rotation needs a backup, before committing or applying the new session.
func studioDynamic(c *gin.Context, lookup func(context.Context, int, service.RelayRequest) (*royalInfo, error), backup, apply func() error) {
	c.Header("Cache-Control", "private, no-store")
	token, ok := strings.CutPrefix(c.GetHeader("Authorization"), "Bearer ")
	if !ok || len(c.Request.Header.Values("Authorization")) != 1 || len(token) != 52 {
		studioDynamicError(c, service.ErrStudioAuth)
		return
	}
	var req service.StudioDynamicRequest
	if !readStudioDynamic(c, &req) {
		studioDynamicError(c, service.ErrDynamicInput)
		return
	}
	ctx := c.Request.Context()
	if err := ctx.Err(); err != nil {
		studioDynamicError(c, err)
		return
	}
	var backupError error
	// relayApply returns nil when Xray is offline.
	result, err := req.Run(token, apply != nil, func(owner int, r service.RelayRequest) (string, *ipquality.Report, error) {
		info, err := lookup(ctx, owner, r)
		if err != nil || info == nil || info.IP == "" || ctx.Err() != nil {
			return "", nil, service.ErrDynamicProbe
		}
		if req.Action == "rotate" {
			if backupError = backup(); backupError != nil {
				return "", nil, backupError
			}
		}
		return info.IP, info.Quality, ctx.Err()
	}, apply)
	if backupError != nil {
		err = backupError
	}
	if err != nil {
		studioDynamicError(c, err)
		return
	}
	c.JSON(http.StatusOK, result)
}

func readStudioDynamic(c *gin.Context, req *service.StudioDynamicRequest) bool {
	r := c.Request
	if r.URL.RawQuery != "" || r.URL.ForceQuery || len(r.Header.Values("Content-Type")) != 1 || r.Header.Get("Content-Encoding") != "" {
		return false
	}
	kind, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || kind != "application/json" || len(params) > 0 && (len(params) != 1 || !strings.EqualFold(params["charset"], "utf-8")) {
		return false
	}
	// json/v2 requires one complete document and rejects duplicate or
	// differently cased names. A present field must be a string, never null.
	stringsOnly := json.UnmarshalFunc(func(raw []byte, dst *string) error {
		if raw[0] != '"' {
			return service.ErrDynamicInput
		}
		return json.Unmarshal(raw, dst)
	})
	body := http.MaxBytesReader(c.Writer, r.Body, 2048)
	return json.UnmarshalRead(body, req, json.RejectUnknownMembers(true), json.WithUnmarshalers(stringsOnly)) == nil
}

func studioDynamicError(c *gin.Context, err error) {
	status, code := http.StatusServiceUnavailable, "unavailable"
	switch {
	case errors.Is(err, service.ErrStudioAuth):
		status, code = http.StatusUnauthorized, "unauthorized"
	case errors.Is(err, service.ErrDynamicForbidden):
		status, code = http.StatusForbidden, "forbidden"
	case errors.Is(err, service.ErrDynamicStale):
		status, code = http.StatusConflict, "stale"
	case errors.Is(err, service.ErrDynamicBusy):
		status, code = http.StatusConflict, "busy"
	case errors.Is(err, service.ErrDynamicProbe):
		status, code = http.StatusBadGateway, "probe_failed"
	case errors.Is(err, service.ErrDynamicInput):
		status, code = http.StatusBadRequest, "invalid_request"
	}
	c.JSON(status, gin.H{"error": code})
}
