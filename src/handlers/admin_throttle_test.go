package handlers

import (
	"testing"
	"time"
)

// TestLoginThrottleSlowBruteForceBlocked 回归 Y11。
//
// 旧实现按「最早一次失败 + 锁定时长」判断锁定是否有效。
// 若 10 次失败分散在超过 2 分钟（lockout）但小于 5 分钟（window）内，
// 计算出的 wait 已为负，锁定形同虚设，慢速爆破可无限尝试。
func TestLoginThrottleSlowBruteForceBlocked(t *testing.T) {
	th := &loginThrottle{attempts: make(map[string][]time.Time)}
	ip := "203.0.113.7"

	// 手工构造 10 次失败，间隔足够大：最早一次在 4 分钟前，
	// 最近一次在 10 秒前。旧逻辑用 recent[0]+2min 判断 → 已过期 → 放行。
	now := time.Now()
	for i := 0; i < loginFailMax; i++ {
		// 从 4 分钟前到 10 秒前均匀分布
		age := 4*time.Minute - time.Duration(i)*(4*time.Minute-10*time.Second)/time.Duration(loginFailMax-1)
		th.attempts[ip] = append(th.attempts[ip], now.Add(-age))
	}

	allowed, retryAfter := th.allow(ip)
	if allowed {
		t.Fatal("慢速分散失败达到上限后仍被放行，锁定被绕过")
	}
	if retryAfter <= 0 {
		t.Fatalf("应返回正的重试等待时间，实际 %d", retryAfter)
	}
}

// TestLoginThrottleLockoutExpires 锁定时间过后应恢复可用。
func TestLoginThrottleLockoutExpires(t *testing.T) {
	th := &loginThrottle{attempts: make(map[string][]time.Time)}
	ip := "203.0.113.8"

	now := time.Now()
	// 10 次失败都发生在很久以前（超出 lockout，但在 window 内）
	for i := 0; i < loginFailMax; i++ {
		th.attempts[ip] = append(th.attempts[ip], now.Add(-loginFailLockout-time.Second))
	}
	allowed, _ := th.allow(ip)
	if !allowed {
		t.Fatal("锁定时间已过，应允许再次尝试")
	}
}

// TestLoginThrottleCapacityBounded 失败记录不得无限增长。
func TestLoginThrottleCapacityBounded(t *testing.T) {
	th := &loginThrottle{attempts: make(map[string][]time.Time)}

	// 写入远超上限的不同 IP
	for i := 0; i < maxLoginThrottleEntries+500; i++ {
		th.attempts[ipKey(i)] = []time.Time{time.Now()}
	}
	// 触发一次 fail，应做容量清理
	th.fail("198.51.100.1")

	th.mu.Lock()
	size := len(th.attempts)
	th.mu.Unlock()
	if size > maxLoginThrottleEntries {
		t.Fatalf("失败记录 %d 条，超过上限 %d", size, maxLoginThrottleEntries)
	}
}

// TestLoginThrottlePruneAll 过期记录会被整体清理。
func TestLoginThrottlePruneAll(t *testing.T) {
	th := &loginThrottle{attempts: make(map[string][]time.Time)}
	old := time.Now().Add(-2 * loginFailWindow)
	for i := 0; i < 100; i++ {
		th.attempts[ipKey(i)] = []time.Time{old}
	}

	th.mu.Lock()
	th.pruneAllLocked(time.Now())
	size := len(th.attempts)
	th.mu.Unlock()

	if size != 0 {
		t.Fatalf("过期的失败记录应被清空，剩余 %d 条", size)
	}
}

// ipKey 生成测试用的唯一 IP 字符串。
func ipKey(i int) string {
	return "10." + string(rune('0'+i%10)) + "." + string(rune('0'+(i/10)%10)) + "." + string(rune('0'+(i/100)%10)) + "-" + strconvItoa(i)
}

func strconvItoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
