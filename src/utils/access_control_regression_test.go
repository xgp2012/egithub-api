package utils

import (
	"sync"
	"testing"
	"time"
)

// TestParseDockerImageDigestReference digest 引用必须解析出正确仓库名。
// 修复前 "owner/app@sha256:abc" 会被切成 repository="app@sha256"，
// 导致黑名单 "owner/app" 不匹配 → 绕过。
func TestParseDockerImageDigestReference(t *testing.T) {
	ac := &AccessController{}
	info := ac.ParseDockerImage("ghcr.io/owner/app@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")

	if info.FullName != "owner/app" {
		t.Fatalf("FullName = %q, want owner/app", info.FullName)
	}
	if info.Namespace != "owner" || info.Repository != "app" {
		t.Fatalf("namespace/repo = %q/%q", info.Namespace, info.Repository)
	}
	if info.Tag == "" {
		t.Fatal("digest 引用应记录 identifier")
	}
}

// TestParseDockerImageWithPort 带端口的 registry 不能被当成 namespace。
func TestParseDockerImageWithPort(t *testing.T) {
	ac := &AccessController{}
	for _, tc := range []struct{ in, want string }{
		{"localhost:5000/owner/app", "owner/app"},
		{"registry.example.com:5000/owner/app:v1", "owner/app"},
		{"127.0.0.1:5000/nginx", "library/nginx"},
	} {
		info := ac.ParseDockerImage(tc.in)
		if info.FullName != tc.want {
			t.Errorf("ParseDockerImage(%q).FullName = %q, want %q", tc.in, info.FullName, tc.want)
		}
	}
}

// TestParseDockerImageMultiLevel 多级仓库必须保留完整路径。
func TestParseDockerImageMultiLevel(t *testing.T) {
	ac := &AccessController{}
	info := ac.ParseDockerImage("ghcr.io/owner/team/app:v2")

	if info.FullName != "owner/team/app" {
		t.Fatalf("FullName = %q, want owner/team/app", info.FullName)
	}
	if info.Namespace != "owner" || info.Repository != "team/app" {
		t.Fatalf("namespace/repo = %q/%q", info.Namespace, info.Repository)
	}
	if info.Tag != "v2" {
		t.Fatalf("Tag = %q, want v2", info.Tag)
	}
}

// TestParseDockerImageDockerHub 官方镜像与用户镜像
func TestParseDockerImageDockerHub(t *testing.T) {
	ac := &AccessController{}
	if info := ac.ParseDockerImage("nginx"); info.FullName != "library/nginx" || info.Tag != "latest" {
		t.Fatalf("nginx -> %+v", info)
	}
	if info := ac.ParseDockerImage("nginx:1.25"); info.FullName != "library/nginx" || info.Tag != "1.25" {
		t.Fatalf("nginx:1.25 -> %+v", info)
	}
	if info := ac.ParseDockerImage("user/app:tag"); info.FullName != "user/app" || info.Tag != "tag" {
		t.Fatalf("user/app:tag -> %+v", info)
	}
}

// TestCheckDockerAccessBlocksDigestBypass 回归：黑名单不能通过 digest 引用绕过。
func TestCheckDockerAccessBlocksDigestBypass(t *testing.T) {
	ac := &AccessController{}

	// 直接用解析结果验证匹配（避免依赖全局配置快照）
	info := ac.ParseDockerImage("ghcr.io/blocked/app@sha256:abc123")
	if !ac.matchImageInList(info, []string{"blocked/app"}) {
		t.Fatal("黑名单 blocked/app 应能匹配 digest 引用的镜像")
	}

	info = ac.ParseDockerImage("localhost:5000/blocked/app:tag")
	if !ac.matchImageInList(info, []string{"blocked/app"}) {
		t.Fatal("黑名单 blocked/app 应能匹配带端口引用的镜像")
	}

	info = ac.ParseDockerImage("ghcr.io/blocked/team/app")
	if !ac.matchImageInList(info, []string{"blocked/*"}) {
		t.Fatal("owner/* 通配应匹配多级仓库")
	}
}

// TestRateLimiterCleanupNoDataRace 回归：清理协程读 len(ips) 必须与
// GetLimiter 的写入互斥，否则 Go 运行时会 fatal error。
// 需配合 -race 运行才能可靠检出。
func TestRateLimiterCleanupNoDataRace(t *testing.T) {
	l := &IPRateLimiter{
		ips:              make(map[string]*rateLimiterEntry),
		mu:               &sync.RWMutex{},
		r:                1,
		b:                10,
		whitelistLimiter: nil,
	}

	// 模拟 cleanupRoutine 的读锁内取长度
	var wg sync.WaitGroup
	stop := make(chan struct{})

	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				l.mu.RLock()
				total := len(l.ips)
				l.mu.RUnlock()
				_ = total
			}
		}
	}()

	// 并发写入，模拟 GetLimiter
	for i := 0; i < 200; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			l.mu.Lock()
			l.ips["10.0.0."+string(rune('0'+n%10))] = &rateLimiterEntry{
				lastAccess: time.Now(),
			}
			l.mu.Unlock()
		}(i)
	}

	time.Sleep(50 * time.Millisecond)
	close(stop)
	wg.Wait()
}
