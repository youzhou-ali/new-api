package service

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"golang.org/x/sync/errgroup"
)

const webFetchDNSHost = "cloudflare-dns.com"

// These fixed diagnostics are safe for the server log. Raw proxy errors
// and CONNECT responses can contain addresses or credentials.
type webFetchProxyError string

func (e webFetchProxyError) Error() string { return string(e) }

const (
	errProxyDial    webFetchProxyError = "proxy_dial"
	errProxyTLS     webFetchProxyError = "proxy_tls"
	errProxyAuth    webFetchProxyError = "proxy_auth"
	errProxyConnect webFetchProxyError = "proxy_connect"
)

// A normal proxy dials the destination itself, so checking the socket to
// the proxy alone would lose Web Fetch's public-address guarantee. Resolve
// through the same exit, then tunnel only to validated numeric addresses.
// The outer Transport still owns the original Host, SNI and TLS verification.
func webFetchProxyTransport(ctx context.Context, base *http.Transport, proxy *url.URL) (*http.Transport, func()) {
	dns := base.Clone()
	// Use the same HTTP/1.1 CONNECT for both paths. An HTTPS proxy may
	// advertise h2 even though the CONNECT request is written as HTTP/1.1.
	// Only the fixed resolver may reuse a connection across redirect hops.
	dns.DisableKeepAlives = false
	dns.DialContext = func(_ context.Context, _, addr string) (net.Conn, error) {
		if addr != webFetchDNSHost+":443" {
			return nil, errWebFetchBlocked
		}
		return webFetchTunnel(ctx, base, proxy, addr)
	}
	transport := base.Clone()
	// net/http can detach the dial context from the request. This transport
	// serves just one fetch, so also bind its tunnels to the fetch deadline.
	transport.DialContext = func(_ context.Context, _, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil || (port != "80" && port != "443") {
			return nil, errWebFetchBlocked
		}
		ips, err := webFetchProxyIPs(ctx, dns, host)
		if err != nil {
			return nil, err
		}
		for _, ip := range ips {
			if !webFetchProtection.IsIPAccessAllowed(ip) {
				return nil, errWebFetchBlocked
			}
		}
		for _, ip := range ips {
			var conn net.Conn
			conn, err = webFetchTunnel(ctx, base, proxy, net.JoinHostPort(ip.String(), port))
			// Only a target CONNECT failure can benefit from a different IP.
			if !errors.Is(err, errProxyConnect) || ctx.Err() != nil {
				return conn, err
			}
		}
		return nil, err
	}
	return transport, func() {
		dns.CloseIdleConnections()
		transport.CloseIdleConnections()
	}
}

func webFetchProxyIPs(ctx context.Context, dns *http.Transport, host string) ([]net.IP, error) {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if ip := net.ParseIP(host); ip != nil {
		return []net.IP{ip}, nil
	}
	if !strings.Contains(host, ".") || strings.ContainsAny(host, ":%") {
		return nil, errWebFetchBlocked
	}
	for _, suffix := range []string{".localhost", ".local", ".localdomain", ".internal", ".lan", ".home", ".home.arpa", ".corp", ".intranet", ".svc", ".onion"} {
		if strings.HasSuffix(host, suffix) {
			return nil, errWebFetchBlocked
		}
	}
	// Only the DNS name goes to the resolver. RoundTrip never follows a
	// redirect to an untrusted resolver or retries via the machine's DNS.
	var answers [2][]net.IP
	group, ctx := errgroup.WithContext(ctx)
	for i, kind := range []string{"A", "AAAA"} {
		group.Go(func() error {
			endpoint := "https://" + webFetchDNSHost + "/dns-query?name=" + url.QueryEscape(host) + "&type=" + kind
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
			if err != nil {
				return err
			}
			req.Header.Set("Accept", "application/dns-json")
			resp, err := dns.RoundTrip(req)
			if err != nil {
				var proxyErr webFetchProxyError
				if errors.As(err, &proxyErr) || errors.Is(err, errWebFetchBlocked) {
					return err
				}
				return &net.DNSError{Err: "DNS transport failed", Name: host}
			}
			defer resp.Body.Close()
			var reply struct {
				Status int
				Answer []struct {
					Type int
					Data string
				}
			}
			if resp.StatusCode != http.StatusOK || common.DecodeJson(io.LimitReader(resp.Body, 64<<10), &reply) != nil || reply.Status != 0 {
				return &net.DNSError{Err: "DNS query failed", Name: host}
			}
			for _, record := range reply.Answer {
				if record.Type == 1 || record.Type == 28 {
					answers[i] = append(answers[i], net.ParseIP(record.Data))
				}
			}
			return nil
		})
	}
	if err := group.Wait(); err != nil {
		return nil, err
	}
	ips := append(answers[0], answers[1]...)
	if len(ips) == 0 {
		return nil, &net.DNSError{Err: "no addresses", Name: host}
	}
	return ips, nil
}

// CONNECT is used even for HTTP targets. A forward proxy could otherwise
// re-resolve the Host header instead of using the address we just checked.
func webFetchTunnel(ctx context.Context, base *http.Transport, proxy *url.URL, target string) (net.Conn, error) {
	// One unresponsive IP must not consume the entire 30-second fetch budget.
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	port := proxy.Port()
	if port == "" {
		port = "443"
	}
	raw, err := base.DialContext(ctx, "tcp", net.JoinHostPort(proxy.Hostname(), port))
	if err != nil {
		if errors.Is(err, errWebFetchBlocked) {
			return nil, errWebFetchBlocked
		}
		return nil, errProxyDial
	}
	stop := context.AfterFunc(ctx, func() { raw.Close() })
	defer stop()
	config := &tls.Config{ServerName: proxy.Hostname(), NextProtos: []string{"http/1.1"}}
	if base.TLSClientConfig != nil {
		config.RootCAs = base.TLSClientConfig.RootCAs
	}
	conn := tls.Client(raw, config)
	if err := conn.HandshakeContext(ctx); err != nil {
		raw.Close()
		return nil, errProxyTLS
	}
	req := &http.Request{Method: http.MethodConnect, URL: &url.URL{Opaque: target}, Host: target, Header: make(http.Header)}
	if proxy.User != nil {
		password, _ := proxy.User.Password()
		auth := base64.StdEncoding.EncodeToString([]byte(proxy.User.Username() + ":" + password))
		req.Header.Set("Proxy-Authorization", "Basic "+auth)
	}
	if err := req.Write(conn); err != nil {
		raw.Close()
		return nil, errProxyConnect
	}
	resp, err := http.ReadResponse(bufio.NewReader(io.LimitReader(conn, 64<<10)), req)
	if err != nil || resp.StatusCode != http.StatusOK {
		raw.Close()
		if err == nil && resp.StatusCode == http.StatusProxyAuthRequired {
			return nil, errProxyAuth
		}
		return nil, errProxyConnect
	}
	return conn, nil
}
