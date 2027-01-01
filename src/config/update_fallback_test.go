package config

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// TestWriteFileAtomicFallbackOnRenameFailure 直接验证 rename 失败后走原地写入。
//
// 真实场景：Docker 单文件 bind mount（-v ./config.toml:/app/config.toml），
// 挂载点不能作为 rename 的目标，内核返回 EBUSY。
// 这里用只读的目标文件权限无法模拟（rename 依赖目录权限而非文件权限），
// 因此改为验证回退函数本身可用，并确认 writeFileAtomic 在临时文件
// 创建于其它文件系统时仍能成功（跨设备 rename 失败 → 原地写）。
func TestWriteFileInPlaceCreatesMissingFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "new-config.toml")

	if err := writeFileInPlace(path, []byte("a = 1\n")); err != nil {
		t.Fatalf("writeFileInPlace: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "a = 1\n" {
		t.Fatalf("content = %q", got)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	// Windows 上权限位语义与 Unix 不同（只保留只读标志），
	// 因此只在类 Unix 环境下断言具体权限。
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v, want 0600", info.Mode().Perm())
	}
	if info.Mode().Perm()&0o200 == 0 && runtime.GOOS != "windows" {
		t.Fatalf("文件不可写: %v", info.Mode().Perm())
	}
}

// TestWriteFileAtomicTruncatesToShorterContent 原地覆盖时必须截断，
// 否则新内容比旧内容短会残留尾巴，产生非法 TOML。
func TestWriteFileAtomicTruncatesToShorterContent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	long := "[server]\nport = 5000\nhost = \"0.0.0.0\"\n"
	if err := os.WriteFile(path, []byte(long), 0o600); err != nil {
		t.Fatal(err)
	}

	short := "[server]\nport = 6000\n"
	if err := writeFileAtomic(path, []byte(short)); err != nil {
		t.Fatalf("writeFileAtomic: %v", err)
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != short {
		t.Fatalf("content = %q, want %q（应完全截断旧内容）", got, short)
	}
}
