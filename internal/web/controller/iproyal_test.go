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
