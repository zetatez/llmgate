// Package outbound 统一管理上游出站代理（HTTP/SOCKS5），供 HTTP 与 WebSocket 共用。
package outbound

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"sync"
	"time"

	"golang.org/x/net/proxy"
)

var (
	mu           sync.RWMutex
	httpProxyURL *url.URL
	socksDialer  proxy.Dialer

	trMu             sync.Mutex
	baseTransport    *http.Transport
	streamTransports = map[time.Duration]*http.Transport{}
)

// SetProxy 配置上游出站代理：socks5:// / socks5h:// / http:// / https://；空=直连。
// 代理变化后重置连接池，避免复用按旧代理建立的连接。
func SetProxy(raw string) error {
	mu.Lock()
	defer mu.Unlock()
	closeTransportsLocked()
	httpProxyURL = nil
	socksDialer = nil
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid LGM_PROXY: %w", err)
	}
	switch u.Scheme {
	case "http", "https":
		httpProxyURL = u
		return nil
	case "socks5", "socks5h":
		var auth *proxy.Auth
		if u.User != nil {
			auth = &proxy.Auth{User: u.User.Username()}
			auth.Password, _ = u.User.Password()
		}
		d, err := proxy.SOCKS5("tcp", u.Host, auth, &net.Dialer{Timeout: 15 * time.Second})
		if err != nil {
			return fmt.Errorf("invalid socks5 proxy: %w", err)
		}
		socksDialer = d
		return nil
	default:
		return fmt.Errorf("unsupported LGM_PROXY scheme: %s (supported: http/https/socks5/socks5h)", u.Scheme)
	}
}

// HTTPProxy 返回 HTTP/HTTPS 代理地址（无则 nil）。
func HTTPProxy() *url.URL {
	mu.RLock()
	defer mu.RUnlock()
	return httpProxyURL
}

// DialContext 通过 SOCKS5 或直连建立 TCP 连接。
func DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	mu.RLock()
	d := socksDialer
	mu.RUnlock()
	if d != nil {
		if cd, ok := d.(proxy.ContextDialer); ok {
			return cd.DialContext(ctx, network, addr)
		}
		return d.Dial(network, addr)
	}
	nd := &net.Dialer{Timeout: 15 * time.Second}
	return nd.DialContext(ctx, network, addr)
}

// ResetForTest 清空代理状态（仅测试使用）。
func ResetForTest() {
	mu.Lock()
	defer mu.Unlock()
	closeTransportsLocked()
	httpProxyURL = nil
	socksDialer = nil
}

// HTTPProxyForTest 返回当前 HTTP 代理（仅测试使用）。
func HTTPProxyForTest() *url.URL { return HTTPProxy() }

// SOCKSForTest 返回当前 SOCKS 拨号器（仅测试使用）。
func SOCKSForTest() proxy.Dialer {
	mu.RLock()
	defer mu.RUnlock()
	return socksDialer
}

// tlsHandshakeTimeout 限制 TLS 握手耗时。
//
// 代理链路正常时握手只需 0.1–0.6s，但代理切换节点（URLTest）时会短暂吊住连接，
// 直到超时才失败。默认 10s 会让每次抖动放大成 10s 无响应；配合 router 的同渠道重试，
// 取 5s：正常情况余量 10 倍，抖动时单渠道最坏耗时与旧的"单次 10s"持平。
const tlsHandshakeTimeout = 5 * time.Second

// newTransport 构造带连接池的上游 Transport；headerTimeout>0 时限制响应头耗时（流式）。
func newTransport(headerTimeout time.Duration) *http.Transport {
	tr := &http.Transport{
		DialContext:           DialContext,
		MaxIdleConns:          256,
		MaxIdleConnsPerHost:   64,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   tlsHandshakeTimeout,
		ExpectContinueTimeout: 1 * time.Second,
		ResponseHeaderTimeout: headerTimeout,
	}
	mu.RLock()
	proxyURL := httpProxyURL
	mu.RUnlock()
	if proxyURL != nil {
		tr.Proxy = http.ProxyURL(proxyURL)
	}
	return tr
}

// Transport 返回共享的 HTTP Transport（非流式）。
// 复用连接池而不是每次请求新建 Transport：后者会导致每个请求都重新做
// SOCKS5 拨号 + TLS 握手，既增加数百毫秒到数秒延迟，也可能被代理限速/断连。
func Transport() *http.Transport {
	trMu.Lock()
	defer trMu.Unlock()
	if baseTransport == nil {
		baseTransport = newTransport(0)
	}
	return baseTransport
}

// StreamTransport 返回按响应头超时分档缓存的共享 Transport（流式）。
// 流式请求不设总超时，只用 ResponseHeaderTimeout 限制"上游迟迟不返回响应头"。
func StreamTransport(headerTimeout time.Duration) *http.Transport {
	if headerTimeout <= 0 {
		headerTimeout = 60 * time.Second
	}
	trMu.Lock()
	defer trMu.Unlock()
	if tr, ok := streamTransports[headerTimeout]; ok {
		return tr
	}
	tr := newTransport(headerTimeout)
	streamTransports[headerTimeout] = tr
	return tr
}

// closeTransportsLocked 关闭现有连接池，调用方需持有 mu。
func closeTransportsLocked() {
	trMu.Lock()
	if baseTransport != nil {
		baseTransport.CloseIdleConnections()
		baseTransport = nil
	}
	for d, tr := range streamTransports {
		tr.CloseIdleConnections()
		delete(streamTransports, d)
	}
	trMu.Unlock()
}
