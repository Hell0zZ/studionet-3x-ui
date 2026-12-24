package controller

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/mhsanaei/3x-ui/v3/internal/ipquality"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
	"github.com/mhsanaei/3x-ui/v3/internal/web/session"
)

func royalProxy(r service.RelayRequest) *url.URL {
	// An unsaved preview has no StudioLine yet. Respect the same manual
	// overrides as saved nodes before contacting the provider.
	if r.IPType != "" && r.IPType != "auto" && r.IPType != "dynamic" {
		return nil
	}
	host := "geo.iproyal.com:12321"
	if r.IPDunarSession() != "" {
		host = "gate.ipdunar.com:7777"
		if strings.EqualFold(r.Host, "as.ipdunar.com") {
			host = "as.ipdunar.com:7777"
		}
	} else if (r.Provider != "" && r.Provider != "iproyal") || r.RoyalSession() == "" {
		return nil
	}
	if len(r.Password) == 0 || len(r.Username) == 0 || len(r.Username) > 255 || len(r.Password) > 255 || strings.ContainsAny(r.Username, ":\r\n") || strings.ContainsAny(r.Password, "\r\n") {
		return nil
	}
	scheme := map[string]string{"socks": "socks5h", "socks5h": "socks5h", "http": "http"}[r.Protocol]
	if scheme == "" {
		return nil
	}
	return &url.URL{Scheme: scheme, Host: host, User: url.UserPassword(r.Username, r.Password)}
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

func (a *XraySettingController) royalQuality(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 512)
	user := session.GetLoginUser(c)
	var input struct {
		Enabled *bool `json:"enabled" form:"enabled"`
	}
	if user == nil || (c.Request.ContentLength != 0 && c.ShouldBind(&input) != nil) {
		jsonObj(c, nil, errors.New("无效请求"))
		return
	}
	enabled, err := service.RoyalQualityEnabled(user.Id, input.Enabled)
	jsonObj(c, gin.H{"enabled": enabled, "quality_source": ipquality.AdminSource()}, err)
}

type royalInfo struct {
	IPDunarRef     string            `json:"ipdunar_ref,omitempty"`
	QualitySource  *ipquality.Source `json:"quality_source"`
	IP             string            `json:"ip"`
	ServerTime     int64             `json:"server_time"`
	QualityEnabled bool              `json:"quality_enabled"`
	Quality        *ipquality.Report `json:"quality,omitempty"`
	CountryName    string            `json:"country_name,omitempty"`
	CityName       string            `json:"city_name,omitempty"`
	AS             string            `json:"as,omitempty"`
}

func (a *XraySettingController) iproyal(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	var r service.RelayRequest
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8192)
	user := session.GetLoginUser(c)
	if user == nil || c.ShouldBind(&r) != nil || royalProxy(r) == nil {
		jsonObj(c, nil, errors.New("请检查动态代理地址、端口和会话"))
		return
	}
	start := time.Now()
	info, err := royalLookup(c.Request.Context(), user.Id, r)
	if err == nil {
		r.RememberRoyalQuality(user.Id, info.IP, start, info.Quality)
		info.ServerTime = time.Now().UnixMilli()
	}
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
	var info *royalInfo
	err := action.RunWithQuality(user.Id, func(r service.RelayRequest) (string, *ipquality.Report, error) {
		var e error
		info, e = royalLookup(c.Request.Context(), user.Id, r)
		if e != nil {
			return "", nil, e
		}
		info.IPDunarRef = r.IPDunarRef()
		if action.Next != "" && service.StudioBackup() != nil {
			return "", nil, errors.New("无法备份，未更换会话")
		}
		return info.IP, info.Quality, nil
	}, a.relayApply())
	if err != nil {
		jsonObj(c, nil, err)
		return
	}
	info.ServerTime = time.Now().UnixMilli()
	jsonObj(c, info, nil)
}

func royalLookup(parent context.Context, owner int, r service.RelayRequest) (*royalInfo, error) {
	proxy := royalProxy(r)
	if proxy == nil {
		return nil, errors.New("无效的动态代理配置")
	}
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	raw := royalGet(ctx, "https://ipv4.icanhazip.com/", proxy, 64)
	ip, err := netip.ParseAddr(strings.TrimSpace(string(raw)))
	if err != nil || !ip.Is4() || !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return nil, errors.New("未获取到出口 IP，请检查代理账号和连接")
	}
	return royalResult(ctx, owner, ip.String(), r.Country, ipquality.Check)
}

func royalResult(ctx context.Context, owner int, ip, country string, lookup func(context.Context, string, string) *ipquality.Report) (*royalInfo, error) {
	// Failure to read the preference must never imply consent to a lookup.
	enabled, err := service.RoyalQualityEnabled(owner, nil)
	if err != nil {
		return nil, errors.New("无法读取 IP 质量查询设置，请重试")
	}
	info := &royalInfo{IP: ip, QualityEnabled: enabled, QualitySource: ipquality.AdminSource()}
	if enabled {
		q := lookup(ctx, ip, country)
		info.Quality = q
		info.CountryName, info.CityName, info.AS = q.CountryName, q.CityName, q.AS
	}
	return info, nil
}
