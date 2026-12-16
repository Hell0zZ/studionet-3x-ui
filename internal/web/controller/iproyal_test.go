package controller

import (
	"github.com/mhsanaei/3x-ui/v3/internal/netclass"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
	"testing"
)

func TestRoyalProxy(t *testing.T) {
	r := service.RelayRequest{Protocol: "socks", Host: "geo.iproyal.com", Port: 12321, Username: "test", Password: "demo_country-my_session-Q34abC12_lifetime-30m"}
	if p := royalProxy(r); p == nil || p.Scheme != "socks5h" || p.Host != "geo.iproyal.com:12321" {
		t.Fatal("invalid SOCKS mapping")
	}
	r.Protocol = "http"
	if p := royalProxy(r); p == nil || p.Scheme != "http" {
		t.Fatal("invalid HTTP mapping")
	}
	for _, bad := range []func(*service.RelayRequest){
		func(r *service.RelayRequest) { r.Host = "localhost" },
		func(r *service.RelayRequest) { r.Protocol = "direct" },
		func(r *service.RelayRequest) { r.Port = 443 },
		func(r *service.RelayRequest) { r.Password += "_session-ABCDEFGH" },
		func(r *service.RelayRequest) { r.Password = "demo_session-bad" },
	} {
		x := r
		bad(&x)
		if royalProxy(x) != nil {
			t.Fatal("unsafe input")
		}
	}
}

func TestRoyalConfirmIP(t *testing.T) {
	for _, c := range []struct {
		ip, expected string
		pass         bool
	}{
		{"195.86.194.71", "195.86.194.71", false}, {"61.6.46.233", "61.6.46.234", false},
		{"192.0.2.1", "192.0.2.1", false}, {"61.6.46.233", "61.6.46.233", true},
	} {
		info := map[string]any{"ip": c.ip, "network": netclass.Lookup(c.ip, nil)}
		if (confirmRoyalIP(info, c.expected) == nil) != c.pass {
			t.Fatal(c.ip)
		}
	}
}
