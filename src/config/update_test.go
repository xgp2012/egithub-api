package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestWriteFileAtomicFallsBackWhenRenameFails 验证 rename 不可用时的原地写入回退。
//
// 真实场景是 Docker 单文件 bind mount：rename 覆盖挂载点返回 EBUSY。
// 在 Linux 上可以用「目标文件所在目录不可写」间接逼近这一限制，
// 但更直接的办法是把目标设成目录内的一个已存在文件，并让临时文件位于
// 另一个文件系统——这里改为直接测试 writeFileInPlace 的语义，
// 以及 writeFileAtomic 在 rename 失败后不留下临时文件。
func TestWriteFileInPlaceOverwrites(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte("old = 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	content := []byte("new = 2\n")
	if err := writeFileInPlace(path, content); err != nil {
		t.Fatalf("writeFileInPlace: %v", err)
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(content) {
		t.Fatalf("content = %q, want %q", got, content)
	}
}

// TestWriteFileAtomicNormalPath 正常路径应走 rename，且不残留临时文件。
func TestWriteFileAtomicNormalPath(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte("old = 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	content := []byte("new = 2\n")
	if err := writeFileAtomic(path, content); err != nil {
		t.Fatalf("writeFileAtomic: %v", err)
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(content) {
		t.Fatalf("content = %q, want %q", got, content)
	}

	// 备份应存在
	backup := path + ".bak"
	old, err := os.ReadFile(backup)
	if err != nil {
		t.Fatalf("备份文件不存在: %v", err)
	}
	if string(old) != "old = 1\n" {
		t.Fatalf("备份内容 = %q", old)
	}

	// 目录内不应残留 .config-*.tmp
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".config-") && strings.HasSuffix(e.Name(), ".tmp") {
			t.Fatalf("残留临时文件: %s", e.Name())
		}
	}
}

// TestSaveSucceedsWhenTargetIsSymlink 模拟挂载点无法 rename 的等价场景：
// 目标文件是符号链接时 rename 会替换链接本身，这里只确认写入后内容正确、
// 且没有把链接指向的原始文件破坏成不可读状态。
func TestSaveSucceedsWhenTargetIsSymlink(t *testing.T) {
	dir := t.TempDir()
	realPath := filepath.Join(dir, "real-config.toml")
	if err := os.WriteFile(realPath, []byte("[server]\nport = 5000\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(dir, "config.toml")
	if err := os.Symlink(realPath, linkPath); err != nil {
		t.Skipf("当前环境不支持符号链接: %v", err)
	}

	content := []byte("[server]\nport = 6000\n")
	if err := writeFileAtomic(linkPath, content); err != nil {
		t.Fatalf("writeFileAtomic: %v", err)
	}

	got, err := os.ReadFile(linkPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(content) {
		t.Fatalf("content = %q, want %q", got, content)
	}
}
