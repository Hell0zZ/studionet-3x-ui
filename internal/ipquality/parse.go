package ipquality

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"net/netip"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// MaxPageSize bounds both HTTP reads and HTML parsing, after decompression.
const MaxPageSize = 512 << 10

// Data keeps the two display tables separate from the typed API example.
// Missing measurements must not be mistaken for zero or false.
type Data struct {
	Geo         map[string]string `json:"geo"`
	Proxy       map[string]string `json:"proxy"`
	CountryCode string            `json:"country_code,omitempty"`
	CountryName string            `json:"country_name,omitempty"`
	RegionName  string            `json:"region_name,omitempty"`
	CityName    string            `json:"city_name,omitempty"`
	ISP         string            `json:"isp,omitempty"`
	ASN         string            `json:"asn,omitempty"`
	AS          string            `json:"as,omitempty"`
	UsageType   string            `json:"usage_type,omitempty"`
	ASUsageType string            `json:"as_usage_type,omitempty"`
	Threat      string            `json:"threat,omitempty"`
	ProxyType   string            `json:"proxy_type,omitempty"`
	Provider    string            `json:"provider,omitempty"`
	IsProxy     *bool             `json:"is_proxy,omitempty"`
	FraudScore  *int              `json:"fraud_score,omitempty"`
	LastSeen    *int              `json:"last_seen,omitempty"`
	Flags       map[string]bool   `json:"flags"`
}

var errInvalidLookup = errors.New("invalid or inconsistent IP2Location result")

// Parse accepts a single lookup. The two tables and JSON must refer to the
// requested address independently. Never include untrusted page text in errors.
func Parse(page []byte, ip string) (Data, error) {
	want, err := netip.ParseAddr(ip)
	if err != nil || want.Zone() != "" || len(page) > MaxPageSize || !utf8.Valid(page) {
		return Data{}, errInvalidLookup
	}
	doc, err := html.Parse(bytes.NewReader(page))
	if err != nil {
		return Data{}, errInvalidLookup
	}
	removeHidden(doc)
	var data Data
	var code string
	for n := range doc.Descendants() {
		switch n.DataAtom {
		case atom.Code:
			if n.Parent.DataAtom != atom.Pre {
				continue
			}
			s := strings.TrimSpace(nodeText(n))
			if !strings.HasPrefix(s, "{") { // Other examples contain curl commands.
				continue
			}
			if code != "" || len(s) > 64<<10 {
				return Data{}, errInvalidLookup
			}
			code = s
		case atom.Table:
			if err := data.readTable(n); err != nil {
				return Data{}, err
			}
		}
	}
	if code == "" || data.Geo["Country"] == "" || (data.Proxy["Anonymous Proxy"] == "" && data.Proxy["Fraud Score"] == "") {
		return Data{}, errInvalidLookup
	}
	if err := data.readJSON(code, want); err != nil || !data.consistent() {
		return Data{}, errInvalidLookup
	}
	return data, nil
}

func removeHidden(n *html.Node) {
	for c := n.FirstChild; c != nil; {
		next := c.NextSibling
		if hidden(c) {
			n.RemoveChild(c)
		} else {
			removeHidden(c)
		}
		c = next
	}
}

func hidden(n *html.Node) bool {
	switch n.DataAtom {
	case atom.Script, atom.Style, atom.Noscript, atom.Template, atom.Iframe, atom.Svg, atom.Head:
		return true
	}
	for _, a := range n.Attr {
		switch a.Key {
		case "hidden":
			return true
		case "aria-hidden":
			if strings.EqualFold(a.Val, "true") {
				return true
			}
		case "style":
			css := strings.Join(strings.Fields(strings.ToLower(a.Val)), "")
			if strings.Contains(css, "display:none") || strings.Contains(css, "visibility:hidden") {
				return true
			}
		case "class":
			for c := range strings.FieldsSeq(a.Val) {
				if c == "d-none" || c == "invisible" || c == "hidden" {
					return true
				}
			}
		}
	}
	return false
}

// Preserve exact text across syntax-highlighting spans, including JSON escapes.
func nodeText(n *html.Node) string {
	var b strings.Builder
	for c := range n.Descendants() {
		if c.Type == html.TextNode {
			b.WriteString(c.Data)
		} else if c.DataAtom == atom.Br {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func safeText(s string) bool {
	return len(s) <= 512 && !strings.ContainsAny(s, "<>") && strings.IndexFunc(s, unicode.IsControl) < 0
}

func (d *Data) readTable(table *html.Node) error {
	rows := make(map[string]string)
	var geo, proxy bool
	for row := range table.Descendants() {
		if row.DataAtom == atom.Table {
			return errInvalidLookup
		}
		if row.DataAtom != atom.Tr {
			continue
		}
		var cells []*html.Node
		for c := range row.ChildNodes() {
			if c.DataAtom == atom.Th || c.DataAtom == atom.Td {
				cells = append(cells, c)
			}
		}
		if len(cells) != 2 || cells[1].DataAtom != atom.Td {
			continue
		}
		key := strings.Join(strings.Fields(nodeText(cells[0])), " ")
		switch key {
		case "IP Address": // Shared key, so it does not identify the table.
		case "Permalink", "Country", "Region", "City", "Coordinates of City", "ISP",
			"Local Time", "Domain", "Net Speed", "IDD & Area Code", "ZIP Code", "Weather Station",
			"Mobile Carrier", "Mobile Country Code", "Mobile Network Code", "Elevation",
			"Usage Type", "Address Type", "Category", "District", "ASN", "AS Domain",
			"AS CIDR", "AS Usage Type", "Olson Time Zone":
			geo = true
		case "Anonymous Proxy", "Proxy Country", "Proxy Region", "Proxy City", "Proxy ISP",
			"Proxy Domain", "Proxy Usage Type", "Proxy Type", "Proxy ASN", "Threat",
			"Last Seen", "Provider", "Fraud Score":
			proxy = true
		default:
			continue
		}
		value := strings.Join(strings.Fields(nodeText(cells[1])), " ")
		if _, duplicate := rows[key]; duplicate || !safeText(value) {
			return errInvalidLookup
		}
		rows[key] = value
	}
	switch {
	case geo && proxy, geo && d.Geo != nil, proxy && d.Proxy != nil:
		return errInvalidLookup
	case geo:
		d.Geo = rows
	case proxy:
		d.Proxy = rows
	}
	return nil
}

func (d *Data) readJSON(code string, want netip.Addr) error {
	// The wire type deliberately cannot set output maps or flattened fields.
	// json/v2 rejects duplicate keys and matches field names case-sensitively.
	var in struct {
		IP          string `json:"ip"`
		CountryCode string `json:"country_code"`
		CountryName string `json:"country_name"`
		RegionName  string `json:"region_name"`
		CityName    string `json:"city_name"`
		ISP         string `json:"isp"`
		ASN         string `json:"asn"`
		AS          string `json:"as"`
		UsageType   string `json:"usage_type"`
		IsProxy     *bool  `json:"is_proxy"`
		FraudScore  *int   `json:"fraud_score"`
		ASInfo      struct {
			UsageType string `json:"as_usage_type"`
		} `json:"as_info"`
		Proxy map[string]jsontext.Value `json:"proxy"`
	}
	if json.Unmarshal([]byte(code), &in) != nil {
		return errInvalidLookup
	}
	for _, ip := range []string{in.IP, d.Geo["IP Address"], d.Proxy["IP Address"]} {
		if addr, err := netip.ParseAddr(ip); err != nil || addr != want {
			return errInvalidLookup
		}
	}
	if link := d.Geo["Permalink"]; link != "" && link != "https://www.ip2location.com/"+want.String() {
		return errInvalidLookup
	}
	d.CountryCode, d.CountryName = in.CountryCode, in.CountryName
	d.RegionName, d.CityName = in.RegionName, in.CityName
	d.ISP, d.ASN, d.AS = in.ISP, in.ASN, in.AS
	d.UsageType, d.ASUsageType = in.UsageType, in.ASInfo.UsageType
	d.IsProxy, d.FraudScore = in.IsProxy, in.FraudScore
	for key, target := range map[string]any{
		"proxy_type": &d.ProxyType, "threat": &d.Threat, "provider": &d.Provider, "last_seen": &d.LastSeen,
	} {
		if v, ok := in.Proxy[key]; ok && json.Unmarshal(v, target) != nil {
			return errInvalidLookup
		}
	}
	d.Flags = make(map[string]bool)
	for _, f := range flags {
		v, ok := in.Proxy[f.key]
		if !ok {
			continue
		}
		var flag *bool
		if json.Unmarshal(v, &flag) != nil {
			return errInvalidLookup
		}
		if flag != nil {
			d.Flags[f.key] = *flag
		}
	}
	return nil
}

func (d *Data) consistent() bool {
	for _, s := range []string{d.CountryName, d.RegionName, d.CityName, d.ISP, d.ASN, d.AS,
		d.UsageType, d.ASUsageType, d.Threat, d.ProxyType, d.Provider} {
		if !safeText(s) {
			return false
		}
	}
	if len(d.CountryCode) != 2 || strings.Trim(d.CountryCode, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") != "" {
		return false
	}
	country, suffix, hasCode := strings.Cut(d.Geo["Country"], " [")
	if hasCode && suffix != d.CountryCode+"]" {
		return false
	}
	if d.CountryName != "" && country != d.CountryName && country != d.CountryCode {
		return false
	}
	for key, field := range map[string]string{
		"Region": d.RegionName, "City": d.CityName, "ISP": d.ISP, "ASN": d.ASN,
		"Usage Type": d.UsageType, "AS Usage Type": d.ASUsageType,
	} {
		value := d.Geo[key]
		if value == "" || field == "" {
			continue
		}
		switch key {
		case "ASN": // AS64500 Example Network
			value, _, _ = strings.Cut(strings.TrimPrefix(value, "AS"), " ")
		case "Usage Type", "AS Usage Type": // Multiple uses are encoded as ISP/MOB.
			var codes []string
			for part := range strings.SplitSeq(value, ", ") {
				code, _, _ := strings.Cut(strings.TrimPrefix(part, "("), ")")
				codes = append(codes, code)
			}
			value = strings.Join(codes, "/")
		}
		if value != strings.Join(strings.Fields(field), " ") {
			return false
		}
	}
	// Non-proxy entries display "-" even when last_seen is the number 0.
	if d.LastSeen != nil {
		first, _, _ := strings.Cut(d.Proxy["Last Seen"], " ")
		if days, err := strconv.Atoi(first); *d.LastSeen < 0 || err == nil && days != *d.LastSeen {
			return false
		}
	}
	if d.FraudScore != nil && (*d.FraudScore < 0 || *d.FraudScore > 100) {
		return false
	}
	if score := d.Proxy["Fraud Score"]; score != "" && score != "-" {
		n, err := strconv.Atoi(score)
		if err != nil || n < 0 || n > 100 || d.FraudScore != nil && *d.FraudScore != n {
			return false
		}
	}
	switch value := d.Proxy["Anonymous Proxy"]; value {
	case "", "-":
	case "Yes", "No":
		if d.IsProxy != nil && *d.IsProxy != (value == "Yes") {
			return false
		}
	default:
		return false
	}
	for key, field := range map[string]string{"Proxy Type": d.ProxyType, "Threat": d.Threat, "Provider": d.Provider} {
		value, _, _ := strings.Cut(d.Proxy[key], " [")
		if field != "" && value != "" && value != field {
			return false
		}
	}
	return true
}
