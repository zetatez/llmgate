package outbound

import (
	"testing"
	"time"
)

// 同一进程内的非流式请求必须复用同一个 Transport（连接池），否则每个请求
// 都要重新做 SOCKS5 拨号 + TLS 握手，显著放大延迟。
func TestTransportIsShared(t *testing.T) {
	ResetForTest()
	defer ResetForTest()

	a := Transport()
	b := Transport()
	if a != b {
		t.Fatal("Transport() should return the same shared *http.Transport")
	}
}

// 流式 Transport 按响应头超时分档缓存；默认 0 归一为 60s。
func TestStreamTransportCache(t *testing.T) {
	ResetForTest()
	defer ResetForTest()

	a := StreamTransport(time.Second)
	b := StreamTransport(time.Second)
	if a != b {
		t.Fatal("same header timeout should reuse the same transport")
	}
	if a.ResponseHeaderTimeout != time.Second {
		t.Fatalf("ResponseHeaderTimeout = %v, want 1s", a.ResponseHeaderTimeout)
	}

	d := StreamTransport(0)
	if d.ResponseHeaderTimeout != 60*time.Second {
		t.Fatalf("default ResponseHeaderTimeout = %v, want 60s", d.ResponseHeaderTimeout)
	}
	if d == a {
		t.Fatal("different header timeouts should use different transports")
	}
}

// 代理切换后必须丢弃旧连接池，避免复用按旧代理建立的连接。
func TestSetProxyResetsTransports(t *testing.T) {
	ResetForTest()
	defer ResetForTest()

	before := Transport()
	beforeStream := StreamTransport(time.Second)

	if err := SetProxy("socks5://127.0.0.1:1080"); err != nil {
		t.Fatalf("SetProxy: %v", err)
	}
	after := Transport()
	if after == before {
		t.Fatal("proxy change should rebuild the base transport")
	}
	if got := StreamTransport(time.Second); got == beforeStream {
		t.Fatal("proxy change should rebuild stream transports")
	}
	if SOCKSForTest() == nil {
		t.Fatal("socks dialer should be configured")
	}

	if err := SetProxy(""); err != nil {
		t.Fatalf("SetProxy(empty): %v", err)
	}
	if SOCKSForTest() != nil {
		t.Fatal("empty proxy should clear socks dialer")
	}
	if tr := Transport(); tr.Proxy != nil {
		t.Fatal("empty proxy should clear http proxy")
	}
}
