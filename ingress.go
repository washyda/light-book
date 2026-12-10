package main

import (
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"

	"light-book/internal/httpapi"
)

const defaultAddress = "127.0.0.1:28823"

func validateLocalAddress(addr string) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return errors.New("LIGHTBOOK_ADDR 必须是回环 IP 和有效端口")
	}
	number, err := strconv.ParseUint(port, 10, 16)
	if err != nil || number == 0 {
		return errors.New("LIGHTBOOK_ADDR 必须是回环 IP 和有效端口")
	}
	ip, err := netip.ParseAddr(host)
	if err != nil || ip.Zone() != "" || !ip.IsLoopback() {
		return errors.New("LightBook 只允许在本机回环地址监听")
	}
	return nil
}

func localIngress(next http.Handler) http.Handler {
	// The HTTP backend listens only on host loopback, shared with frpc. Do
	// not trust another network peer's forwarding headers or infer TLS from
	// Origin, Host, or the presence of a forwarded client IP.
	proxied := httpapi.TrustedProxyMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if httpapi.RequestHTTPS(r) {
			w.Header().Set("Strict-Transport-Security", "max-age=31536000")
		} else {
			client := httpapi.RequestClientIP(r)
			if !loopbackAuthority(r.Host) || !client.IsValid() || !client.IsLoopback() || httpapi.RequestForwardedPlainHTTP(r) {
				w.Header().Set("Upgrade", "TLS/1.2")
				w.Header().Set("Connection", "Upgrade")
				w.Header().Set("Cache-Control", "no-store")
				http.Error(w, "外部访问请通过 HTTPS 入口", http.StatusUpgradeRequired)
				return
			}
		}
		next.ServeHTTP(w, r)
	}), []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("::1/128")})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		peer, err := netip.ParseAddrPort(r.RemoteAddr)
		if err != nil || !peer.Addr().Unmap().IsLoopback() {
			http.Error(w, "仅接受本机连接", http.StatusForbidden)
			return
		}
		proxied.ServeHTTP(w, r)
	})
}

func loopbackAuthority(authority string) bool {
	host := authority
	if name, _, err := net.SplitHostPort(authority); err == nil {
		host = name
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip, err := netip.ParseAddr(strings.Trim(host, "[]"))
	return err == nil && ip.Unmap().IsLoopback()
}
