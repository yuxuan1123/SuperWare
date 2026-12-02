package main

// prefs.go：网关偏好持久化（OCT_PLUGIN_DATA/gateway-preferences.json，
// 原子写 tmp+rename；§6 插件数据区）。status 回读同源。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
)

// prefsDoc 是偏好文件落盘形态。
type prefsDoc struct {
	Preferences map[string]preference `json:"preferences"`
	LastInvoke  *lastInvokeRec        `json:"lastInvoke,omitempty"`
}

// lastInvokeRec 记录最近一次成功的 invoke 路由结果（status 回读）。
type lastInvokeRec struct {
	Capability string `json:"capability"`
	Provider   string `json:"provider"`
	ModelID    string `json:"modelId,omitempty"`
	At         string `json:"at"`
}

// prefsStore 偏好存取（内存缓存 + 原子落盘）。
type prefsStore struct {
	mu   sync.Mutex
	path string
	doc  prefsDoc
}

// newPrefsStore 建 store（文件不存在 = 空偏好，不报错）。
func newPrefsStore(dataDir string) *prefsStore {
	s := &prefsStore{path: filepath.Join(dataDir, "gateway-preferences.json")}
	b, err := os.ReadFile(s.path)
	if err == nil {
		var doc prefsDoc
		if json.Unmarshal(b, &doc) == nil {
			s.doc = doc
		}
	}
	if s.doc.Preferences == nil {
		s.doc.Preferences = map[string]preference{}
	}
	return s
}

// get 读单能力偏好。
func (s *prefsStore) get(capability string) preference {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.doc.Preferences[capability]
}

// all 读全部偏好（副本）。
func (s *prefsStore) all() map[string]preference {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]preference, len(s.doc.Preferences))
	for k, v := range s.doc.Preferences {
		out[k] = v
	}
	return out
}

// put 合并写单能力偏好并落盘（原子：tmp+rename）。
func (s *prefsStore) put(capability string, p preference) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.doc.Preferences[capability] = p
	return s.saveLocked()
}

// recordInvoke 记录最近一次成功 invoke（status 回读）。
func (s *prefsStore) recordInvoke(rec lastInvokeRec) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.doc.LastInvoke = &rec
	return s.saveLocked()
}

// lastInvoke 回读最近 invoke 记录。
func (s *prefsStore) lastInvoke() *lastInvokeRec {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.doc.LastInvoke == nil {
		return nil
	}
	cp := *s.doc.LastInvoke
	return &cp
}

// saveLocked 原子写（§6.8 同口径 tmp+rename）。调用方已持 s.mu。
func (s *prefsStore) saveLocked() error {
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s.doc, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "gateway-preferences-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return os.Rename(tmpName, s.path)
}
