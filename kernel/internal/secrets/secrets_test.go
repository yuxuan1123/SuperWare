package secrets

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSetGetDeletePersist(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state", "secrets.json")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Set("home", "CHECKIN_TOKEN", "tok-123"); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if err := s.Set("seat-query", "TOKEN", "other"); err != nil {
		t.Fatalf("Set2: %v", err)
	}
	// 重新打开（模拟 octd 重启）仍可读
	s2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s2.Get("home", "CHECKIN_TOKEN")
	if err != nil || got != "tok-123" {
		t.Fatalf("Get = %q, %v", got, err)
	}
	// 插件隔离：home 取不到 seat-query 的键
	if _, err := s2.Get("home", "TOKEN"); !errors.Is(err, ErrMissing) {
		t.Fatalf("跨插件读取应 ErrMissing: %v", err)
	}
	if names := s2.Names("home"); len(names) != 1 || names[0] != "CHECKIN_TOKEN" {
		t.Fatalf("Names = %v", names)
	}
	// 删除后缺失
	if err := s2.Delete("home", "CHECKIN_TOKEN"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := s2.Get("home", "CHECKIN_TOKEN"); !errors.Is(err, ErrMissing) {
		t.Fatalf("删除后应 ErrMissing: %v", err)
	}
}

func TestFilePermissionsAndNoPlaintextOnWindows(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "secrets.json")
	s, _ := Open(path)
	const secret = "super-secret-token-value-0123456789"
	if err := s.Set("home", "K", secret); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		// DPAPI：文件里不得出现明文
		if strings.Contains(string(b), secret) {
			t.Fatalf("Windows 下凭据明文落盘（应经 DPAPI 加密）")
		}
		if !strings.Contains(string(b), `"alg": "dpapi"`) {
			t.Fatalf("缺少 dpapi 算法标记: %s", b)
		}
		if fi, err := os.Stat(path); err == nil && fi.Mode().Perm()&0o077 != 0 {
			t.Logf("注意：Windows 权限位语义有限（perm=%v）", fi.Mode().Perm())
		}
	} else {
		if !strings.Contains(string(b), `"alg": "plain"`) {
			t.Fatalf("非 Windows 应降级 plain: %s", b)
		}
	}
}

func TestCorruptFileReported(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "secrets.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, _ := Open(path)
	if _, err := s.Get("home", "K"); err == nil {
		t.Fatal("损坏的密钥库应报错，不得静默当空库")
	}
}

func TestEmptyValueRejected(t *testing.T) {
	dir := t.TempDir()
	s, _ := Open(filepath.Join(dir, "secrets.json"))
	if err := s.Set("home", "K", ""); err == nil {
		t.Fatal("空凭据值应拒绝")
	}
}
