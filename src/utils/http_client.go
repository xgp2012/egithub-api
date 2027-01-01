package utils

import (
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"egithubapi/config"
)

var (
	globalHTTPClient atomic.Pointer[http.Client]
	searchHTTPClient atomic.Pointer[http.Client]

	// currentProxyURL 保存当前生效的上游代理地址（nil 表示直连）。
	// 以 atomic.Value 持有 *url.URL，供 Transport 的 Proxy 函数在每次
	// 建连时读取，从而无需重建 Transport 即可让代理变更生效。
	currentProxyURL atomic.Value // 存放 *url.URL，nil 用 typed nil 包装
)

// proxyHolder 承载可空的上游代理地址。
type proxyHolder struct {
	u *url.URL
}

// parseProxyURL 解析并校验上游代理地址；空串表示不使用代理。
//
// 支持 http://、https://、socks5://、socks5h://。socks5h 与 socks5 在
// Go 中行为一致（均由本地解析域名），保留是为了兼容常见写法。
func parseProxyURL(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("解析代理地址 %q 失败: %w", raw, err)
	}
	if u.Scheme == "" || u.Host == "" {
		return nil, fmt.Errorf("代理地址 %q 缺少协议或主机", raw)
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "socks5", "socks5h":
	default:
		return nil, fmt.Errorf("不支持的代理协议 %q（支持 http、https、socks5、socks5h）", u.Scheme)
	}
	return u, nil
}

// proxyFunc 返回给 http.Transport 使用的 Proxy 函数。
//
// 关键点：不能依赖 http.ProxyFromEnvironment——标准库用 sync.Once 缓存了
// 首次读取的环境变量，配置热更新后再改环境变量对已创建的 Transport 无效，
// 表现为「后台改了代理但不生效」。
func proxyFunc() func(*http.Request) (*url.URL, error) {
	return func(*http.Request) (*url.URL, error) {
		if v, ok := currentProxyURL.Load().(*proxyHolder); ok && v != nil {
			return v.u, nil
		}
		return nil, nil
	}
}

// setProxy 更新生效的上游代理（nil 表示直连）。
func setProxy(u *url.URL) {
	currentProxyURL.Store(&proxyHolder{u: u})
}

// closeIdleConnections 关闭旧客户端 Transport 的空闲连接，
// 避免热更新时连接池泄漏（旧 Transport 不再被引用但连接仍打开）。
func closeIdleConnections(c *http.Client) {
	if c == nil {
		return
	}
	if t, ok := c.Transport.(*http.Transport); ok && t != nil {
		t.CloseIdleConnections()
	}
}

// InitHTTPClients 初始化 HTTP 客户端。
//
// 该函数会在配置热更新时被再次调用：先按新配置更新代理，再构造新客户端，
// 并关闭旧客户端的空闲连接后原子替换。
func InitHTTPClients() {
	cfg := config.GetConfig()

	proxyURL, err := parseProxyURL(cfg.Access.Proxy)
	if err != nil {
		// 配置校验阶段已拦截非法值，这里兜底为直连并记录
		fmt.Printf("警告: %v，已回退为直连\n", err)
		proxyURL = nil
	}
	setProxy(proxyURL)

	if proxyURL != nil {
		fmt.Printf("出站代理: %s\n", proxyURL.Redacted())
	}

	newGlobal := &http.Client{
		Transport: &http.Transport{
			Proxy: proxyFunc(),
			DialContext: (&net.Dialer{
				Timeout:   30 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			MaxIdleConns:          1000,
			MaxIdleConnsPerHost:   1000,
			IdleConnTimeout:       90 * time.Second,
			TLSHandshakeTimeout:   10 * time.Second,
			ExpectContinueTimeout: 1 * time.Second,
			ResponseHeaderTimeout: 300 * time.Second,
		},
	}

	newSearch := &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			Proxy: proxyFunc(),
			DialContext: (&net.Dialer{
				Timeout:   5 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			MaxIdleConns:        100,
			MaxIdleConnsPerHost: 10,
			IdleConnTimeout:     90 * time.Second,
			TLSHandshakeTimeout: 5 * time.Second,
			DisableCompression:  false,
		},
	}

	// 原子替换，并关闭旧连接池
	oldGlobal := globalHTTPClient.Swap(newGlobal)
	oldSearch := searchHTTPClient.Swap(newSearch)
	closeIdleConnections(oldGlobal)
	closeIdleConnections(oldSearch)
}

// GetGlobalHTTPClient 获取全局HTTP客户端
func GetGlobalHTTPClient() *http.Client {
	return globalHTTPClient.Load()
}

// GetSearchHTTPClient 获取搜索HTTP客户端
func GetSearchHTTPClient() *http.Client {
	return searchHTTPClient.Load()
}
