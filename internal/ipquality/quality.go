// Package ipquality evaluates an observed exit IP. Reports are informational
// only, independent of network health, DNS policy and routing decisions.
package ipquality

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

type Report struct {
	Data
	IP              string    `json:"ip"`
	ExpectedCountry string    `json:"expected_country"`
	CheckedAt       time.Time `json:"checked_at"`
	ExpiresAt       time.Time `json:"expires_at"`
	Passed          bool      `json:"passed"`
	Unavailable     bool      `json:"unavailable,omitempty"`
	Reasons         []string  `json:"reasons"`
}

func Unavailable(ip, country, reason string, now time.Time) *Report {
	return &Report{IP: ip, ExpectedCountry: country, Unavailable: true, Reasons: []string{reason},
		CheckedAt: now, ExpiresAt: now.Add(time.Minute)}
}

// Until aligns this assessment with the observed session. The shared lookup
// cache has a separate lifetime. Never extend errors or malformed reports.
func (r *Report) Until(deadline int64) {
	valid := !r.Unavailable && !r.CheckedAt.IsZero() && r.ExpiresAt.After(r.CheckedAt)
	if deadline > 0 && (valid || r.ExpiresAt.UnixMilli() > deadline) {
		r.ExpiresAt = time.UnixMilli(deadline).UTC()
	}
	if !r.ExpiresAt.After(time.Now()) && r.Passed {
		r.Passed = false
		r.Reasons = []string{"检测结果已过期，请重新测 IP"}
	}
}

var flags = []struct{ key, name string }{
	{"is_data_center", "数据中心"}, {"is_residential_proxy", "住宅代理"},
	{"is_vpn", "VPN"}, {"is_tor", "Tor"}, {"is_public_proxy", "公共代理"},
	{"is_web_proxy", "网页代理"}, {"is_web_crawler", "网络爬虫"}, {"is_ai_crawler", "AI 爬虫"},
	{"is_consumer_privacy_network", "隐私网络"}, {"is_enterprise_private_network", "企业专网"},
	{"is_spammer", "垃圾邮件"}, {"is_scanner", "扫描器"}, {"is_botnet", "僵尸网络"}, {"is_bogon", "保留地址"},
}

func missing(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "-", "n/a", "unknown", "null":
		return true
	}
	return false
}

// Require affirmative evidence for a fixed-line ISP on both the IP and AS.
// A zero score alone never outweighs conflicting fields or a missing flag.
func evaluate(ip, country string, d Data, checked time.Time) *Report {
	r := &Report{Data: d, IP: ip, ExpectedCountry: country, CheckedAt: checked,
		ExpiresAt: checked.Add(cacheDuration), Reasons: []string{}}
	add := func(reason string) { r.Reasons = append(r.Reasons, reason) }
	if len(country) != 2 || country[0] < 'A' || country[0] > 'Z' || country[1] < 'A' || country[1] > 'Z' {
		add("尚未指定出口国家")
	} else if d.CountryCode != country {
		add("实测国家与指定出口国家不一致")
	}
	asn, err := strconv.ParseUint(d.ASN, 10, 32)
	if err != nil || asn == 0 || missing(d.AS) || missing(d.ISP) || missing(d.CountryName) || missing(d.CityName) || missing(d.RegionName) {
		add("缺少归属地、运营商或自治系统信息")
	}
	if d.UsageType != "ISP" || d.ASUsageType != "ISP" {
		add("IP 和所属网络未同时确认为固定宽带 ISP")
	}
	switch {
	case d.IsProxy == nil:
		add("缺少匿名代理检测结果")
	case *d.IsProxy:
		add("IP2Location 已标记为匿名代理")
	}
	// The vendor explicitly uses "-" for no matching proxy/threat.
	// A missing key or empty string is not evidence of a clean record.
	for _, item := range []struct{ label, value string }{
		{"代理类型", d.ProxyType}, {"威胁标记", d.Threat}, {"代理服务商", d.Provider},
	} {
		if item.value == "-" {
			continue
		}
		if missing(item.value) {
			add("缺少" + item.label + "数据")
		} else {
			add(item.label + "为 " + item.value)
		}
	}
	if d.LastSeen == nil {
		add("缺少代理活动记录")
	} else if *d.LastSeen != 0 {
		add("存在代理活动记录")
	}
	if d.FraudScore == nil || *d.FraudScore < 0 || *d.FraudScore > 100 {
		add("缺少有效的欺诈评分")
	} else if *d.FraudScore != 0 {
		add(fmt.Sprintf("欺诈评分 %d，严格模式要求为 0", *d.FraudScore))
	}
	var risks []string
	incomplete := false
	for _, f := range flags {
		value, ok := d.Flags[f.key]
		if !ok {
			incomplete = true
		} else if value {
			risks = append(risks, f.name)
		}
	}
	if len(risks) > 0 {
		add("命中风险标记：" + strings.Join(risks, "、"))
	}
	if incomplete {
		add("缺少风险标记数据")
	}
	if len(r.Reasons) == 0 && !cleanTables(d) {
		add("官网表格缺项或与检测数据不一致")
	}
	r.Passed = len(r.Reasons) == 0
	return r
}

// Cross-check the two tables before accepting a clean JSON sample. Optional
// attributes (e.g. a mobile carrier for fixed broadband) may be explicit "-".
func cleanTables(d Data) bool {
	g, p := d.Geo, d.Proxy
	if len(g) != 26 || len(p) != 14 || g["Country"] != d.CountryName+" ["+d.CountryCode+"]" ||
		g["Region"] != d.RegionName || g["City"] != d.CityName || g["ISP"] != d.ISP ||
		g["ASN"] != "AS"+d.ASN+" "+d.AS || g["Usage Type"] != "(ISP) Fixed Line ISP" ||
		g["AS Usage Type"] != "(ISP) Fixed Line ISP" || p["Anonymous Proxy"] != "No" || p["Fraud Score"] != "0" {
		return false
	}
	for k, v := range p {
		if k != "IP Address" && k != "Anonymous Proxy" && k != "Fraud Score" && v != "-" {
			return false
		}
	}
	return true
}
