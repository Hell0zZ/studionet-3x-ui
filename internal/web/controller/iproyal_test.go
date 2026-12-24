package controller

import (
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
	"testing"
)

func TestRoyalProxy(t *testing.T) {
	r := service.RelayRequest{Protocol: "socks", Host: "geo.iproyal.com", Port: 12321, Username: "test", Password: "demo_country-my_session-Q34abC12_lifetime-30m"}
	if p := royalProxy(r); p == nil || p.Scheme != "socks5h" || p.Host != "geo.iproyal.com:12321" {
		t.Fatal("invalid SOCKS mapping")
	}
	r.Protocol = "socks5h"
	if p := royalProxy(r); p == nil || p.Scheme != "socks5h" {
		t.Fatal("SOCKS5H preview unavailable")
	}
	r.Protocol = "http"
	if p := royalProxy(r); p == nil || p.Scheme != "http" {
		t.Fatal("invalid HTTP mapping")
	}
	for _, bad := range []func(*service.RelayRequest){
		func(r *service.RelayRequest) { r.IPType = "static" },
		func(r *service.RelayRequest) { r.IPType = "unknown" },
		func(r *service.RelayRequest) { r.Provider = "generic" },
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

func TestRoyalIPDunarProxy(t *testing.T) {
	for _, host := range []string{"as.ipdunar.com", "gate.ipdunar.com"} {
		for _, proto := range []string{"socks", "socks5h"} {
			r := service.RelayRequest{Protocol: proto, Host: host, Port: 7777, Username: "ipdunar_demo-type-mob-region-any-session-a1234567-sesstime-30", Password: "fake", Provider: "ipdunar"}
			p := royalProxy(r)
			if p == nil || p.Scheme != "socks5h" || p.Host != host+":7777" || p.User.Username() != r.Username {
				t.Fatal("wrong ipdunar gateway")
			}
			for _, mutate := range []func(*service.RelayRequest){
				func(v *service.RelayRequest) { v.Username += "-session-a1234567" },
				func(v *service.RelayRequest) { v.Username = "ipdunar_demo-session-123456789" },
				func(v *service.RelayRequest) { v.Username = "other-session-a1234567" },
				func(v *service.RelayRequest) { v.Host += ".example" },
				func(v *service.RelayRequest) { v.Port = 1080 },
				func(v *service.RelayRequest) { v.Provider = "generic" },
				func(v *service.RelayRequest) { v.Provider = "iproyal" },
				func(v *service.RelayRequest) { v.IPType = "static" },
				func(v *service.RelayRequest) { v.Protocol = "http" },
				func(v *service.RelayRequest) { v.Password = "" },
			} {
				x := r
				mutate(&x)
				if royalProxy(x) != nil {
					t.Fatal("unsupported proxy accepted")
				}
			}
		}
	}
}
