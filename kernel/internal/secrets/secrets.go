// Package secrets 实现 §13.3 凭据治理的本地密钥库：
//
//   - 存储：state/secrets.json（0600），条目值经 Windows DPAPI
//     （CryptProtectData，绑定当前用户）加密后 base64 落盘；非 Windows
//     平台降级为 base64（仅开发/测试口径，代码注释与 PROBLEMS 登记明示）。
//   - 隔离：按 pluginId 分桶；插件只能取到自己的凭据，且不直接接触明文——
//     经 gate.net_request 的 useSecret 由内核代签（见 lifecycle/gates.go）。
//   - 写入：octctl secret set/rm（开发者 CLI，M5 段 E 落地；宿主设置面板
//     管理入口为后续 deferral，见 docs/PROBLEMS.md）。
//
// 文件格式（version 1）：
//
//	{
//	  "version": 1,
//	  "entries": {
//	    "home": { "CHECKIN_TOKEN": { "alg": "dpapi", "data": "<base64>", "updatedAt": "..." } }
//	  }
//	}
//
// 每次操作都从磁盘读最新内容（量小、频率低），这样 octctl secret set 在
// octd 运行期间写入也能立即生效，无需重启内核。
package secrets

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// ErrMissing 表示密钥库中不存在指定 (pluginId, key)。
var ErrMissing = errors.New("secrets: 凭据不存在")

type entry struct {
	Alg       string `json:"alg"`
	Data      string `json:"data"`
	UpdatedAt string `json:"updatedAt,omitempty"`
}

type fileFormat struct {
	Version int                         `json:"version"`
	Entries map[string]map[string]entry `json:"entries"`
}

// Store 是 state/secrets.json 的读写句柄（并发安全）。
type Store struct {
	path string
	mu   sync.Mutex
}

// Open 打开（不存在则视为空库；不主动创建文件，首次写入时创建）。
func Open(path string) (*Store, error) {
	if path == "" {
		return nil, errors.New("secrets: 路径为空")
	}
	return &Store{path: path}, nil
}

// Path 返回密钥库文件路径。
func (s *Store) Path() string { return s.path }

// load 读取文件（调用方持锁）。不存在或空文件返回空库。
func (s *Store) load() (*fileFormat, error) {
	f := &fileFormat{Version: 1, Entries: map[string]map[string]entry{}}
	b, err := os.ReadFile(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			return f, nil
		}
		return nil, err
	}
	if len(b) == 0 {
		return f, nil
	}
	if err := json.Unmarshal(b, f); err != nil {
		return nil, fmt.Errorf("secrets: 解析 %s: %w", s.path, err)
	}
	if f.Entries == nil {
		f.Entries = map[string]map[string]entry{}
	}
	if f.Version == 0 {
		f.Version = 1
	}
	return f, nil
}

// save 原子写回（tmp + rename，0600）。
func (s *Store) save(f *fileFormat) error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp-" + randHex(4)
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	// Windows 上 rename 保留源文件 ACL；显式收紧权限位（Unix 生效）。
	_ = os.Chmod(s.path, 0o600)
	return nil
}

// Set 写入（覆盖）某插件的一条凭据。
func (s *Store) Set(pluginID, key, value string) error {
	if pluginID == "" || key == "" {
		return errors.New("secrets: pluginID 与 key 均必填")
	}
	alg, data, err := protect([]byte(value))
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.load()
	if err != nil {
		return err
	}
	bucket := f.Entries[pluginID]
	if bucket == nil {
		bucket = map[string]entry{}
		f.Entries[pluginID] = bucket
	}
	bucket[key] = entry{
		Alg:       alg,
		Data:      base64.StdEncoding.EncodeToString(data),
		UpdatedAt: time.Now().Format(time.RFC3339),
	}
	return s.save(f)
}

// Get 读取某插件的一条凭据明文；不存在返回 ErrMissing。
func (s *Store) Get(pluginID, key string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.load()
	if err != nil {
		return "", err
	}
	bucket := f.Entries[pluginID]
	if bucket == nil {
		return "", ErrMissing
	}
	e, ok := bucket[key]
	if !ok {
		return "", ErrMissing
	}
	raw, err := base64.StdEncoding.DecodeString(e.Data)
	if err != nil {
		return "", fmt.Errorf("secrets: 凭据 %s/%s 编码损坏", pluginID, key)
	}
	plain, err := unprotect(e.Alg, raw)
	if err != nil {
		return "", fmt.Errorf("secrets: 解密 %s/%s: %w", pluginID, key, err)
	}
	return string(plain), nil
}

// Delete 删除某插件的一条凭据（不存在视为成功）。
func (s *Store) Delete(pluginID, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.load()
	if err != nil {
		return err
	}
	bucket := f.Entries[pluginID]
	if bucket == nil {
		return nil
	}
	if _, ok := bucket[key]; !ok {
		return nil
	}
	delete(bucket, key)
	if len(bucket) == 0 {
		delete(f.Entries, pluginID)
	}
	return s.save(f)
}

// Names 返回某插件已登记的凭据键名（不返回明文，供状态展示）。
func (s *Store) Names(pluginID string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.load()
	if err != nil {
		return nil
	}
	bucket := f.Entries[pluginID]
	out := make([]string, 0, len(bucket))
	for k := range bucket {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Meta 是凭据元数据（只含键名/更新时间；绝不承载明文或密文）。
type Meta struct {
	PluginID  string
	Key       string
	UpdatedAt string
}

// List 返回密钥库中已登记条目的元数据（不读取/不解密明文）。
// pluginID 为空时列出全部分桶；结果按 pluginId/key 升序，稳定可测。
func (s *Store) List(pluginID string) ([]Meta, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.load()
	if err != nil {
		return nil, err
	}
	out := make([]Meta, 0)
	for pid, bucket := range f.Entries {
		if pluginID != "" && pid != pluginID {
			continue
		}
		for k, e := range bucket {
			out = append(out, Meta{PluginID: pid, Key: k, UpdatedAt: e.UpdatedAt})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].PluginID != out[j].PluginID {
			return out[i].PluginID < out[j].PluginID
		}
		return out[i].Key < out[j].Key
	})
	return out, nil
}

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
