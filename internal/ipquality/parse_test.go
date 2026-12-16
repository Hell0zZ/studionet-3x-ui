package ipquality

import (
	"encoding/json"
	"strings"
	"testing"
)

const fixtureIP = "192.0.2.41"

const fixtureGeo = `<table>
<tr><th>Permalink</th><td>https://www.ip2location.com/192.0.2.41</td></tr>
<tr><th><label><input checked>&nbsp;<strong>IP Address</strong></label></th><td><a href="/x">192.0.2.41</a></td></tr>
<tr><th>Country</th><td><span class="flag"></span> <a>Malaysia</a> [MY]</td></tr>
<tr><th>Region</th><td>Selangor</td></tr>
<tr><th>City</th><td>Klang</td></tr>
<tr><th>ISP</th><td>A &amp; B<script>ignored</script> <span hidden>ignored</span>Telecom</td></tr>
<tr><th>ASN</th><td><a>AS64500 Test Network</a></td></tr>
<tr><th>Usage Type</th><td>(ISP) Fixed Line ISP</td></tr>
<tr><th>AS Usage Type</th><td>(ISP) Fixed Line ISP</td></tr>
<tr><th>IDD &amp; Area Code</th><td>(60)&nbsp; 03</td></tr>
<tr><th>Untrusted Field</th><td>ignored</td></tr>
</table>`

const fixtureProxy = `<table>
<tr><td>IP Address</td><td>192.0.2.41</td></tr>
<tr><td>Anonymous Proxy</td><td>No</td></tr>
<tr><td>Proxy Type</td><td>-</td></tr>
<tr><td>Last Seen</td><td>-</td></tr>
<tr><td>Provider</td><td>-</td></tr>
<tr><td>Threat</td><td>-</td></tr>
<tr><td>Fraud Score</td><td>0</td></tr>
</table>`

const fixtureCode = `<pre><code class="language-json">{
	<span>&quot;ip&quot;</span>: <span>"192.0.2.41"</span>,
	"country_name": "Malaysia", "country_code": "MY", "region_name": "Selangor",
	"city_name": "Klang", "isp": "A &amp; B Telecom", "asn": "64500", "as": "Test Network",
	"usage_type": "ISP", "as_info": {"as_usage_type": "ISP"},
	"is_proxy": false, "fraud_score": 0, "proxy": {
		"proxy_type": "-", "last_seen": 0, "threat": "-", "provider": "-",
		"is_vpn": false, "is_tor": false, "is_data_center": false, "is_public_proxy": false,
		"is_web_proxy": false, "is_web_crawler": false, "is_ai_crawler": false,
		"is_residential_proxy": false, "is_consumer_privacy_network": false,
		"is_enterprise_private_network": false, "is_spammer": false, "is_scanner": false,
		"is_botnet": false, "is_bogon": false, "is_injected": true
	},
	"provider": "ignored", "geo": {"IP Address":"ignored"}, "flags": {"is_botnet":true}
}</code></pre>`

const fixturePage = fixtureGeo + fixtureProxy + fixtureCode

func TestParseLookup(t *testing.T) {
	noise := `<pre><code>curl "https://example.invalid/"</code></pre>
	<script>ignored</script><pre hidden><code>{}</code></pre>
	<div style="display: none !important">` + fixtureGeo + `</div>
	<div aria-hidden="true">` + fixtureProxy + `</div>
	<template>` + fixtureCode + `</template>`
	d, err := Parse([]byte(noise+fixtureProxy+fixtureCode+fixtureGeo), fixtureIP)
	if err != nil {
		t.Fatal(err)
	}
	if d.Geo["Country"] != "Malaysia [MY]" || d.Geo["ISP"] != "A & B Telecom" ||
		d.Geo["IDD & Area Code"] != "(60) 03" || d.Geo["IP Address"] != fixtureIP ||
		d.Proxy["IP Address"] != fixtureIP || d.Proxy["Fraud Score"] != "0" || d.Proxy["Last Seen"] != "-" {
		t.Fatalf("visible table values lost: %+v", d)
	}
	if d.CountryCode != "MY" || d.CountryName != "Malaysia" || d.RegionName != "Selangor" ||
		d.CityName != "Klang" || d.ISP != "A & B Telecom" || d.ASN != "64500" || d.AS != "Test Network" ||
		d.UsageType != "ISP" || d.ASUsageType != "ISP" || d.Provider != "-" || d.ProxyType != "-" || d.Threat != "-" {
		t.Fatalf("typed fields lost: %+v", d)
	}
	if d.IsProxy == nil || *d.IsProxy || d.FraudScore == nil || *d.FraudScore != 0 ||
		d.LastSeen == nil || *d.LastSeen != 0 || len(d.Flags) != 14 || d.Flags["is_botnet"] {
		t.Fatalf("bad measurements: %+v", d)
	}
	b, err := json.Marshal(d)
	if err != nil || !strings.Contains(string(b), `"fraud_score":0`) || !strings.Contains(string(b), `"is_proxy":false`) ||
		strings.Contains(string(b), "ignored") || strings.Contains(string(b), "is_injected") {
		t.Fatalf("unexpected report: %s, %v", b, err)
	}
}

func TestParsePositiveProxy(t *testing.T) {
	page := strings.NewReplacer(
		">No<", ">Yes<", `"is_proxy": false`, `"is_proxy": true`,
		"Proxy Type</td><td>-", "Proxy Type</td><td>RES [PX10+ only]", `"proxy_type": "-"`, `"proxy_type": "RES"`,
		"Last Seen</td><td>-", "Last Seen</td><td>14 days ago", `"last_seen": 0`, `"last_seen": 14`,
		"Fraud Score</td><td>0", "Fraud Score</td><td>47", `"fraud_score": 0`, `"fraud_score": 47`,
		`"is_residential_proxy": false`, `"is_residential_proxy": true`,
	).Replace(fixturePage)
	d, err := Parse([]byte(page), fixtureIP)
	if err != nil || d.IsProxy == nil || !*d.IsProxy || d.FraudScore == nil || *d.FraudScore != 47 ||
		d.LastSeen == nil || *d.LastSeen != 14 || !d.Flags["is_residential_proxy"] ||
		d.ProxyType != "RES" || d.Proxy["Proxy Type"] != "RES [PX10+ only]" {
		t.Fatalf("proxy fields: %+v, %v", d, err)
	}
}

func TestParseMissingIsUnknown(t *testing.T) {
	page := strings.NewReplacer(
		`"is_proxy": false, "fraud_score": 0,`, "", `"last_seen": 0`, `"last_seen": null`,
		`"is_tor": false`, `"is_tor": null`, `"provider": "-"`, `"provider": null`,
	).Replace(fixturePage)
	d, err := Parse([]byte(page), fixtureIP)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := d.Flags["is_tor"]; ok || d.IsProxy != nil || d.FraudScore != nil || d.LastSeen != nil || d.Provider != "" {
		t.Fatalf("fabricated measurement: %+v", d)
	}
}

func TestParseRejectsWrongTarget(t *testing.T) {
	for _, ip := range []string{"", "192.0.2.42", "192.0.2.41:443", "fe80::1%eth0", "example.org"} {
		if _, err := Parse([]byte(fixturePage), ip); err == nil {
			t.Fatalf("accepted invalid or unrelated target %q", ip)
		}
	}
}

func TestParseInvalidLookup(t *testing.T) {
	change := func(from, to string) string { return strings.Replace(fixturePage, from, to, 1) }
	for name, page := range map[string]string{
		"challenge":        "<title>Just a moment...</title>",
		"no tables":        fixtureCode,
		"no JSON":          fixtureGeo + fixtureProxy,
		"no proxy":         fixtureGeo + fixtureCode,
		"no geo":           fixtureProxy + fixtureCode,
		"hidden":           `<div class="d-none">` + fixturePage + "</div>",
		"only in script":   "<script>" + fixtureCode + "</script>" + fixtureGeo + fixtureProxy,
		"wrong JSON IP":    fixtureGeo + fixtureProxy + strings.ReplaceAll(fixtureCode, fixtureIP, "192.0.2.42"),
		"wrong geo IP":     change(">"+fixtureIP+"</a>", ">192.0.2.42</a>"),
		"wrong proxy IP":   change(">"+fixtureIP+"</td>", ">192.0.2.42</td>"),
		"missing table IP": change(">"+fixtureIP+"</td>", "></td>"),
		"missing JSON IP":  change("&quot;ip&quot;", "&quot;address&quot;"),
		"bad country code": change(`"country_code": "MY"`, `"country_code": "1?"`),
		"multiple tables":  fixturePage + fixtureGeo,
		"multiple JSON":    fixturePage + fixtureCode,
		"duplicate JSON":   change(`"is_proxy": false`, `"is_proxy": true,"is_proxy": false`),
		"duplicate flag":   change(`"is_tor": false`, `"is_tor": true, "is_tor": false`),
		"bad provider":     change(`"provider": "-"`, `"provider": []`),
		"unknown yes/no":   change(">No<", ">Maybe<"),
		"nested":           change(">Klang<", "><table><tr><td>Klang</td></tr></table><"),
		"too deep":         strings.Repeat("<div>", 520) + fixturePage,
		"duplicate row":    change("</table>", `<tr><th>IP Address</th><td>192.0.2.42</td></tr></table>`),
		"invalid syntax":   change("}</code>", "</code>"),
		"country":          change("[MY]", "[SG]"),
		"permalink":        change("https://www.ip2location.com/192.0.2.41", "javascript:ignored()"),
		"usage type":       change("(ISP)", "(DCH)"),
		"AS usage":         change(`"as_usage_type": "ISP"`, `"as_usage_type": "DCH"`),
		"ASN":              change("AS64500", "AS64501"),
		"last seen":        change("Last Seen</td><td>-", "Last Seen</td><td>2 days ago"),
		"anonymous":        change(">No<", ">Yes<"),
		"score":            change(">0<", ">1<"),
		"out of range":     change(`"fraud_score": 0`, `"fraud_score": 101`),
		"string score":     change(`"fraud_score": 0`, `"fraud_score": "0"`),
		"negative age":     change(`"last_seen": 0`, `"last_seen": -1`),
		"proxy type":       change(`"proxy_type": "-"`, `"proxy_type": "VPN"`),
		"bad boolean":      change(`"is_tor": false`, `"is_tor": 0`),
		"markup":           change(`"as": "Test Network"`, `"as": "\u003cscript\u003e"`),
		"long value":       change("Selangor", strings.Repeat("x", 513)),
		"long JSON":        change(`"geo":`, strings.Repeat(" ", 64<<10)+`"geo":`),
		"long page":        fixturePage + strings.Repeat(" ", MaxPageSize),
		"invalid UTF-8":    fixturePage + "\xff",
	} {
		t.Run(name, func(t *testing.T) {
			d, err := Parse([]byte(page), fixtureIP)
			if err == nil || d.Geo != nil || d.Proxy != nil || d.IsProxy != nil || strings.Contains(err.Error(), fixtureIP) {
				t.Fatalf("accepted invalid page or exposed partial data: %+v, %v", d, err)
			}
		})
	}
}
