package douyin

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

const (
	browserUA = "Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 Mobile/15E148 Safari/604.1"

	// Chrome/90 matches the ua_code baked into the a_bogus implementation.
	apiUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/90.0.4430.212 Safari/537.36"

	httpIPCacheTTL = 5 * time.Minute
)

type ipCacheEntry struct {
	ips []net.IP
	err error
	at  time.Time
}

// proxyURL returns the proxy for Douyin API / CDN hosts: the explicit
// Options.ProxyURL, or DOUYIN_HTTP_PROXY read fresh from the environment.
func (r *Resolver) proxyURL() *url.URL {
	if r.proxySet {
		return r.proxy
	}
	u, err := parseProxyURL(os.Getenv("DOUYIN_HTTP_PROXY"))
	if err != nil {
		return nil
	}
	return u
}

func parseProxyURL(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, errors.New("douyin: empty proxy URL")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return nil, errors.New("douyin: invalid proxy URL")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, errors.New("douyin: proxy URL must be http or https")
	}
	return u, nil
}

func (r *Resolver) lookupCachedIPs(host string) ([]net.IP, error) {
	host = strings.ToLower(strings.TrimSpace(host))
	r.ipMu.Lock()
	if e, ok := r.ipCache[host]; ok && time.Since(e.at) < httpIPCacheTTL {
		ips := append([]net.IP(nil), e.ips...)
		err := e.err
		r.ipMu.Unlock()
		return ips, err
	}
	r.ipMu.Unlock()
	lookup := r.lookupIP
	if lookup == nil {
		lookup = net.LookupIP
	}
	ips, err := lookup(host)
	r.ipMu.Lock()
	r.ipCache[host] = ipCacheEntry{ips: append([]net.IP(nil), ips...), err: err, at: time.Now()}
	r.ipMu.Unlock()
	return ips, err
}

func isTrustedPublicHost(host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	if host == "" {
		return false
	}
	for _, suffix := range []string{
		"douyin.com", "iesdouyin.com", "douyinvod.com", "douyinpic.com",
		"snssdk.com", "amemv.com", "byteimg.com", "ibyteimg.com", "bytecdn.com",
	} {
		if host == suffix || strings.HasSuffix(host, "."+suffix) {
			return true
		}
	}
	return false
}

func (r *Resolver) isPublicHTTPURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	host := strings.TrimSpace(u.Hostname())
	if host == "" || strings.EqualFold(host, "localhost") {
		return false
	}
	if ip := net.ParseIP(host); ip != nil {
		return !isRestrictedHTTPIP(ip)
	}
	if isTrustedPublicHost(host) {
		return true
	}
	ips, err := r.lookupCachedIPs(host)
	if err != nil || len(ips) == 0 {
		return false
	}
	for _, ip := range ips {
		if isRestrictedHTTPIP(ip) {
			return false
		}
	}
	return true
}

func isRestrictedHTTPIP(ip net.IP) bool {
	if ip == nil || ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
		return true
	}
	if v4 := ip.To4(); v4 != nil {
		if v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127 {
			return true
		}
		if v4[0] == 192 && v4[1] == 0 && v4[2] == 0 {
			return true
		}
		if v4[0] == 198 && (v4[1] == 18 || v4[1] == 19 || v4[1] == 51) {
			return true
		}
		if v4[0] == 203 && v4[1] == 0 && v4[2] == 113 {
			return true
		}
	}
	return false
}

func (r *Resolver) publicHTTPURLOrEmpty(raw string) string {
	raw = strings.TrimSpace(raw)
	if !r.isPublicHTTPURL(raw) {
		return ""
	}
	return raw
}

func (r *Resolver) filterPublicHTTPURLs(urls []string) []string {
	out := make([]string, 0, len(urls))
	for _, raw := range urls {
		if u := r.publicHTTPURLOrEmpty(raw); u != "" {
			out = append(out, u)
		}
	}
	return out
}

// hostNeedsProxy reports whether requests to host should go through the
// configured proxy. Short-link redirects (v.douyin.com) and the ttwid cookie
// host (live.douyin.com) always connect directly.
func hostNeedsProxy(host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	switch host {
	case "", "v.douyin.com", "live.douyin.com":
		return false
	}
	return isTrustedPublicHost(host)
}

func isLoopbackProxyDial(host string, proxy *url.URL) bool {
	if proxy == nil {
		return false
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return false
	}
	ph := proxy.Hostname()
	if ph == "" {
		return false
	}
	if strings.EqualFold(ph, "localhost") {
		return true
	}
	pip := net.ParseIP(ph)
	return pip != nil && pip.IsLoopback()
}

// newHTTPClient builds an HTTP client whose dialer only connects to public
// IP addresses and whose redirects only follow public HTTP(S) URLs. Requests
// to Douyin API / CDN hosts (except v.douyin.com and live.douyin.com) go
// through the configured proxy when one is set.
func (r *Resolver) newHTTPClient(timeout time.Duration, withJar bool) *http.Client {
	dialTimeout := 8 * time.Second
	if timeout > 0 && timeout < dialTimeout {
		dialTimeout = timeout
	}
	dialer := &net.Dialer{Timeout: dialTimeout}
	proxyURL := r.proxyURL()
	client := &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			Proxy: func(req *http.Request) (*url.URL, error) {
				if proxyURL == nil || req == nil || req.URL == nil || !hostNeedsProxy(req.URL.Hostname()) {
					return nil, nil
				}
				return proxyURL, nil
			},
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				host, port, err := net.SplitHostPort(addr)
				if err != nil {
					return nil, err
				}
				if isLoopbackProxyDial(host, proxyURL) {
					return dialer.DialContext(ctx, network, addr)
				}
				ips, err := r.lookupCachedIPs(host)
				if err != nil {
					return nil, err
				}
				var last error = ErrUnsafeURL
				for _, ip := range ips {
					if isRestrictedHTTPIP(ip) {
						last = ErrUnsafeURL
						continue
					}
					conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
					if err == nil {
						return conn, nil
					}
					last = err
				}
				return nil, last
			},
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return fmt.Errorf("douyin: too many redirects")
			}
			if req.URL == nil || !r.isPublicHTTPURL(req.URL.String()) {
				return ErrUnsafeURL
			}
			return nil
		},
	}
	if withJar {
		client.Jar = r.jar
	}
	return client
}
