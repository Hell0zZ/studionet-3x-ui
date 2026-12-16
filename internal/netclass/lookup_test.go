package netclass

import "testing"

func TestLookup(t *testing.T) {
	const ip = "61.6.46.233"
	cases := []struct {
		address string
		info    map[string]any
		want    string
	}{
		{"195.86.194.71", map[string]any{"ip": "195.86.194.71", "is_proxy": false, "usage_type": "ISP", "proxy": map[string]any{"proxy_type": "RES"}}, "hosting"},
		{ip, nil, "isp"},
		{ip, map[string]any{"ip": ip, "asn": "9930", "is_proxy": true}, "isp"},
		{ip, map[string]any{"ip": ip, "asn": 984}, "unknown"},
		{ip, map[string]any{"ip": ip, "as_info": map[string]any{"as_usage_type": "DCH"}}, "hosting"},
		{ip, map[string]any{"ip": ip, "proxy": map[string]any{"is_data_center": true}}, "hosting"},
		{"192.168.1.1", nil, "unknown"}, {"not-ip", nil, "unknown"}, {"2001:db8::1", nil, "unknown"},
	}
	for _, c := range cases {
		if v := Lookup(c.address, c.info); v.Kind != c.want {
			t.Errorf("%s: %+v", c.address, v)
		}
	}
}
