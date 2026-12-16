package controller

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/mhsanaei/3x-ui/v3/internal/netclass"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
	"github.com/mhsanaei/3x-ui/v3/internal/web/session"
)

func royalProxy(r service.RelayRequest) *url.URL {
	if r.RoyalSession() == "" || len(r.Username) == 0 || len(r.Username) > 255 || len(r.Password) > 255 || strings.ContainsAny(r.Username, ":\r\n") || strings.ContainsAny(r.Password, "\r\n") {
		return nil
	}
	scheme := map[string]string{"socks": "socks5h", "http": "http"}[r.Protocol]
	if scheme == "" {
		return nil
	}
	return &url.URL{Scheme: scheme, Host: "geo.iproyal.com:12321", User: url.UserPassword(r.Username, r.Password)}
}

// The pasted command never controls the destination or the upstream host.
func royalGet(ctx context.Context, endpoint string, proxy *url.URL, limit int64) []byte {
	t := &http.Transport{Proxy: http.ProxyURL(proxy), DisableKeepAlives: true}
	defer t.CloseIdleConnections()
	client := http.Client{Transport: t, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil
	}
	res, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || int64(len(b)) > limit {
		return nil
	}
	return b
}

func (a *XraySettingController) iproyal(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	var r service.RelayRequest
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8192)
	if session.GetLoginUser(c) == nil || c.ShouldBind(&r) != nil || royalProxy(r) == nil {
		jsonObj(c, nil, errors.New("请检查 IPRoyal 地址、端口和会话"))
		return
	}
	info, err := royalLookup(c.Request.Context(), r)
	jsonObj(c, info, err)
}

func (a *XraySettingController) savedRoyal(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2048)
	user := session.GetLoginUser(c)
	var action service.RoyalAction
	if user == nil || c.ShouldBind(&action) != nil {
		jsonObj(c, nil, errors.New("无效请求"))
		return
	}
	if action.Next != "" && !action.Preview && action.ExpectedIP == "" {
		jsonObj(c, nil, errors.New("请先检测新 IP，再确认保存"))
		return
	}
	var info map[string]any
	err := action.Run(user.Id, func(r service.RelayRequest) error {
		var e error
		info, e = royalLookup(c.Request.Context(), r)
		if e == nil && action.Next != "" && !action.Preview {
			if err := confirmRoyalIP(info, action.ExpectedIP); err != nil {
				return err
			}
			if service.StudioBackup() != nil {
				return errors.New("无法备份，未更换会话")
			}
		}
		return e
	}, a.relayApply())
	if err != nil {
		jsonObj(c, nil, err)
		return
	}
	jsonObj(c, info, nil)
}

func royalLookup(parent context.Context, r service.RelayRequest) (map[string]any, error) {
	proxy := royalProxy(r)
	if proxy == nil {
		return nil, errors.New("无效的 IPRoyal 配置")
	}
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	raw := royalGet(ctx, "https://ipv4.icanhazip.com/", proxy, 64)
	ip, err := netip.ParseAddr(strings.TrimSpace(string(raw)))
	if err != nil || !ip.Is4() || !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return nil, errors.New("未获取到出口 IP，请检查代理账号和连接")
	}
	// Only the observed address goes to IP2Location, never the proxy credentials.
	q := url.Values{"ip": {ip.String()}}
	if key := os.Getenv("IP2LOCATION_API_KEY"); key != "" {
		q.Set("key", key)
	}
	lookup, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	data := royalGet(lookup, "https://api.ip2location.io/?"+q.Encode(), nil, 65536)
	var info map[string]any
	if json.Unmarshal(data, &info) != nil || info["ip"] != ip.String() || info["country_code"] == nil {
		info = map[string]any{"ip": ip.String()}
	}
	delete(info, "message")
	info["network"] = netclass.Lookup(ip.String(), info)
	return info, nil
}

func confirmRoyalIP(info map[string]any, expected string) error {
	if expected == "" || info["ip"] != expected {
		return errors.New("出口 IP 已变化，请重新检测后再保存")
	}
	result, ok := info["network"].(netclass.Result)
	if !ok || result.Kind != "isp" {
		return errors.New("新 IP 未通过住宅网络初筛，原会话已保留")
	}
	return nil
}
