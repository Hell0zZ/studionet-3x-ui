// Package netclass labels network ownership. It cannot establish whether a subscriber is a household.
package netclass

import (
	_ "embed"
	"encoding/binary"
	"fmt"
	"net/netip"
	"sort"
	"strconv"
	"strings"
)

// OpenASN release 2026-07-04. Records: inclusive low/high IPv4, ASN (big endian), category.
//
//go:embed ipv4.dat
var index []byte

type Result struct {
	Kind   string `json:"kind"`
	ASN    uint32 `json:"asn,omitempty"`
	Reason string `json:"reason"`
}

func Lookup(address string, info map[string]any) Result {
	unknown := Result{Kind: "unknown", Reason: "缺少可靠的住宅网络分类"}
	ip, err := netip.ParseAddr(address)
	if err != nil || !ip.Is4() || !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return unknown
	}
	b := ip.As4()
	u := binary.BigEndian.Uint32
	key := u(b[:])
	const width = 13
	pos := sort.Search(len(index)/width, func(i int) bool { return u(index[i*width+4:]) >= key }) * width
	var asn uint32
	var kind byte
	if pos+width <= len(index) && u(index[pos:]) <= key {
		asn = u(index[pos+8:])
		kind = index[pos+12]
	}
	unknown.ASN = asn
	if kind == 1 {
		return Result{"hosting", asn, "OpenASN 标记为托管或数据中心网络"}
	}
	if info != nil {
		if info["ip"] != address {
			return unknown
		}
		as, _ := info["as_info"].(map[string]any)
		proxy, _ := info["proxy"].(map[string]any)
		for _, fields := range []map[string]any{info, as, proxy} {
			if fields["is_data_center"] == true {
				return Result{"hosting", asn, "IP2Location 标记为数据中心"}
			}
			for _, key := range []string{"usage_type", "as_usage_type", "proxy_type"} {
				for _, code := range strings.FieldsFunc(strings.ToUpper(fmt.Sprint(fields[key])), func(c rune) bool { return c < 'A' || c > 'Z' }) {
					if code == "DCH" || code == "HOSTING" {
						return Result{"hosting", asn, "IP2Location 标记为 Hosting / DCH"}
					}
				}
			}
		}
		for _, fields := range []map[string]any{info, as} {
			if raw, exists := fields["asn"]; exists {
				n, e := strconv.ParseUint(strings.TrimPrefix(strings.ToUpper(fmt.Sprint(raw)), "AS"), 10, 32)
				if e != nil || uint32(n) != asn {
					return Result{"unknown", asn, "两份数据的 ASN 不一致，请人工核实"}
				}
			}
		}
	}
	if kind == 2 && asn != 0 {
		return Result{"isp", asn, "未发现 Hosting 标记，无法证明是家庭宽带"}
	}
	return unknown
}
