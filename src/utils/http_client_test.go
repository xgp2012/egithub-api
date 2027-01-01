package utils

import (
	"net/http"
	"testing"

	"egithubapi/config"
)

// TestParseProxyURL 代理地址解析与校验。
func TestParseProxyURL(t *testing.T) {
	cases := []struct {
		in      string
		wantNil bool
		wantErr bool
	}{
		{"", true, false},
		{"   ", true, false},
		{"socks5://127.0.0.1:1080", false, false},
		{"socks5h://user:pass@127.0.0.1:1080", false, false},
		{"http://127.0.0.1:8080", false, false},
		{"https://proxy.example.com:8443", false, false},
		{"socks5://127.0.0.1:1080", false, false},
		// 非法
		{"127.0.0.1:1080", false, true},   // 缺协议
		{"ftp://127.0.0.1:21", false, true}, // 不支持的协议
		{"socks5://", false, true},         // 缺主机
	}
	for _, tc := range cases {
		u, err := parseProxyURL(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Errorf("parseProxyURL(%q) 期望错误，实际为 nil", tc.in)
			}
			continue
		}
		if err != nil {
			t.Errorf("parseProxyURL(%q) 意外错误: %v", tc.in, err)
			continue
		}
		if tc.wantNil && u != nil {
			t.Errorf("parseProxyURL(%q) 期望 nil，实际 %v", tc.in, u)
		}
		if !tc.wantNil && u == nil {
			t.Errorf("parseProxyURL(%q) 期望非 nil", tc.in)
		}
	}
}

// TestSetProxyAffectsTransport 验证代理热更新对 Proxy 函数立即可见。
//
// 回归背景：旧实现用 http.ProxyFromEnvironment + os.Setenv，标准库的
// envProxyOnce 会缓存首次读取的环境变量，导致「后台修改代理不生效」。
// 新实现用 atomic 持有的 *url.URL，改完立刻生效。
func TestSetProxyAffectsTransport(t *testing.T) {
	config.LoadConfig() // 建立合法默认快照，避免 GetConfig 为 nil

	// 初始：直连（显式设置 nil）
	setProxy(nil)
	fn := proxyFunc()

	req, _ := http.NewRequest(http.MethodGet, "https://example.com", nil)
	got, err := fn(req)
	if err != nil {
		t.Fatalf("直连时 Proxy 返回错误: %v", err)
	}
	// 未配置时回退到环境变量；测试环境通常无代理，故期望 nil
	if got != nil {
		t.Logf("环境变量中存在代理，跳过直连断言: %v", got)
	}

	// 设置代理后应立即生效
	u, err := parseProxyURL("socks5://127.0.0.1:1080")
	if err != nil {
		t.Fatal(err)
	}
	setProxy(u)

	got, err = fn(req)
	if err != nil {
		t.Fatalf("设置代理后 Proxy 返回错误: %v", err)
	}
	if got == nil || got.Host != "127.0.0.1:1080" || got.Scheme != "socks5" {
		t.Fatalf("设置代理后 Proxy = %v, want socks5://127.0.0.1:1080", got)
	}

	// 再改一次，验证可以连续更新（这是环境变量方案做不到的）
	u2, _ := parseProxyURL("http://10.0.0.1:3128")
	setProxy(u2)
	got, _ = fn(req)
	if got == nil || got.Host != "10.0.0.1:3128" || got.Scheme != "http" {
		t.Fatalf("第二次更新后 Proxy = %v, want http://10.0.0.1:3128", got)
	}

	// 清空代理：应回到直连/环境变量语义
	setProxy(nil)
	got, _ = fn(req)
	if got != nil && got.Host == "10.0.0.1:3128" {
		t.Fatal("清空代理后仍在用旧代理")
	}

	t.Cleanup(func() { setProxy(nil) })
}

// TestInitHTTPClientsSwapsWithoutLeak 验证热更新会替换客户端实例。
func TestInitHTTPClientsSwapsWithoutLeak(t *testing.T) {
	config.LoadConfig()

	InitHTTPClients()
	first := GetGlobalHTTPClient()
	if first == nil {
		t.Fatal("InitHTTPClients 后客户端为 nil")
	}

	InitHTTPClients()
	second := GetGlobalHTTPClient()
	if second == nil {
		t.Fatal("第二次 InitHTTPClients 后客户端为 nil")
	}
	if first == second {
		t.Fatal("热更新应替换客户端实例（旧连接池需关闭）")
	}

	if GetSearchHTTPClient() == nil {
		t.Fatal("搜索客户端为 nil")
	}
}
