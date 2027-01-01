package config

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// withRenameOverride 临时替换 renameFile，返回恢复函数。
func withRenameOverride(t *testing.T, fn func(oldpath, newpath string) error) {
	t.Helper()
	orig := renameFile
	renameFile = fn
	t.Cleanup(func() { renameFile = orig })
}

// TestWriteFileAtomicFallbackOnBusy 模拟 Docker 单文件 bind mount 的 EBUSY：
// rename 失败后应回退为原地写入，并成功保存新内容。
func TestWriteFileAtomicFallbackOnBusy(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")

	old := "[server]\nport = 5000\nhost = \"0.0.0.0\"\n[admin]\nenabled = true\n"
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}

	// 强制 rename 返回 EBUSY（Linux 下 bind mount 的真实错误文本）
	withRenameOverride(t, func(oldpath, newpath string) error {
		return errors.New("rename " + oldpath + " " + newpath + ": device or resource busy")
	})

	content := []byte("[server]\nport = 7000\n")
	if err := writeFileAtomic(path, content); err != nil {
		t.Fatalf("bind mount 场景应回退成功，却失败: %v", err)
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(content) {
		t.Fatalf("content = %q, want %q（应完整替换旧内容）", got, content)
	}

	// .bak 备份应保留旧内容
	backup, err := os.ReadFile(path + ".bak")
	if err != nil {
		t.Fatalf("备份文件应存在: %v", err)
	}
	if string(backup) != old {
		t.Fatalf("备份内容 = %q, want %q", backup, old)
	}

	// 不应残留临时文件
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if filepath.Ext(e.Name()) == ".tmp" {
			t.Fatalf("残留临时文件: %s", e.Name())
		}
	}
}

// TestWriteFileAtomicCrossDeviceFallback 跨设备 rename（EXDEV）同样应回退。
func TestWriteFileAtomicCrossDeviceFallback(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte("old = 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	withRenameOverride(t, func(oldpath, newpath string) error {
		return errors.New("rename " + oldpath + " " + newpath + ": invalid cross-device link")
	})

	content := []byte("new = 2\n")
	if err := writeFileAtomic(path, content); err != nil {
		t.Fatalf("跨设备场景应回退成功，却失败: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(content) {
		t.Fatalf("content = %q, want %q", got, content)
	}
}

// TestWriteFileAtomicPropagatesUnrelatedError 非挂载类错误必须原样报出，
// 不能被回退逻辑掩盖（否则权限/磁盘满等问题会被误判为已保存）。
func TestWriteFileAtomicPropagatesUnrelatedError(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte("old = 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	withRenameOverride(t, func(oldpath, newpath string) error {
		return errors.New("rename: permission denied")
	})

	err := writeFileAtomic(path, []byte("new = 2\n"))
	if err == nil {
		t.Fatal("权限错误应返回 error，而不是静默回退")
	}

	// 原文件不应被改写
	got, readErr := os.ReadFile(path)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if string(got) != "old = 1\n" {
		t.Fatalf("失败时不应修改原文件，实际 = %q", got)
	}
}

// TestRenameUnavailableClassification 错误分类规则。
func TestRenameUnavailableClassification(t *testing.T) {
	cases := []struct {
		msg  string
		want bool
	}{
		{"rename x y: device or resource busy", true},
		{"rename x y: invalid cross-device link", true},
		{"rename x y: permission denied", false},
		{"rename x y: no space left on device", false},
		{"rename x y: file exists", false},
	}
	for _, c := range cases {
		if got := renameUnavailable(errors.New(c.msg)); got != c.want {
			t.Errorf("renameUnavailable(%q) = %v, want %v", c.msg, got, c.want)
		}
	}
	if renameUnavailable(nil) {
		t.Error("nil 应返回 false")
	}
}
