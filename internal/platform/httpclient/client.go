package httpclient

import (
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

type ProxySettings struct {
	URL      string
	Username string
	Password string
}

type cacheKey struct {
	proxy    string
	user     string
	pass     string
	timeout  time.Duration
}

var (
	cacheMu sync.RWMutex
	cache   = make(map[cacheKey]*http.Client)
)

// Build 返回对应 (proxy, timeout) 的共享 *http.Client。
// transport 带连接池复用，避免每个请求新建 TCP/TLS 连接。
func Build(proxy *ProxySettings, timeout time.Duration) *http.Client {
	key := cacheKey{timeout: timeout}
	if proxy != nil {
		key.proxy = strings.TrimSpace(proxy.URL)
		key.user = proxy.Username
		key.pass = proxy.Password
	}

	cacheMu.RLock()
	if c, ok := cache[key]; ok {
		cacheMu.RUnlock()
		return c
	}
	cacheMu.RUnlock()

	cacheMu.Lock()
	defer cacheMu.Unlock()
	if c, ok := cache[key]; ok {
		return c
	}

	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = (&net.Dialer{
		Timeout:   15 * time.Second,
		KeepAlive: 30 * time.Second,
	}).DialContext
	transport.ForceAttemptHTTP2 = true
	transport.MaxIdleConns = 256
	transport.MaxIdleConnsPerHost = 32
	transport.IdleConnTimeout = 90 * time.Second

	if key.proxy != "" {
		if proxyURL, err := url.Parse(key.proxy); err == nil {
			if key.user != "" {
				proxyURL.User = url.UserPassword(key.user, key.pass)
			}
			transport.Proxy = http.ProxyURL(proxyURL)
		}
	}

	client := &http.Client{
		Timeout:   timeout,
		Transport: transport,
	}
	cache[key] = client
	return client
}
