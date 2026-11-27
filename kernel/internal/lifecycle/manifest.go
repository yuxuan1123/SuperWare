package lifecycle

// Manifest 是 lifecycle 需要的 manifest 视图（§7.2 字段子集）。
// 全量结构校验由 validate 包完成（§7.4 同一实现）；本结构只承载调度字段。

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// Manifest 是调度所需 manifest 字段（§7.2）。
type Manifest struct {
	SchemaVersion int      `json:"schemaVersion"`
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Version       string   `json:"version"`
	Kind          string   `json:"kind"`
	Type          string   `json:"type"`
	Entry         string   `json:"entry"`
	LoadMode      string   `json:"load_mode"`   // always | prewarm | lazy | disabled（§7.3）
	Permissions   []string `json:"permissions"` // §13.2 八位白名单（声明，授权分离）
	Net           bool     `json:"net"`         // §7.3 net 三层语义①默认出网开关

	Functions []struct {
		Name   string `json:"name"`
		Method string `json:"method"`
	} `json:"functions"`

	Profiles map[string]struct {
		Entry string `json:"entry"`
	} `json:"profiles"`

	CodeDeps json.RawMessage `json:"codeDeps"` // §8.2：jsonHash 只覆盖本子树

	Heartbeat struct {
		IntervalMs int64 `json:"interval_ms"`
		TimeoutMs  int64 `json:"timeout_ms"`
	} `json:"heartbeat"`

	Resilience struct {
		AutoRestart         *bool `json:"auto_restart"`
		MaxRestarts         int   `json:"max_restarts"`
		MaxRestartsWindowMs int64 `json:"max_restarts_window_ms"`
		BackoffBaseMs       int64 `json:"backoff_base_ms"`
		BackoffMaxMs        int64 `json:"backoff_max_ms"`
		CrashExitCodes      []int `json:"crash_exit_codes"`
	} `json:"resilience"`

	Recycle struct {
		IdleRecycle        bool  `json:"idle_recycle"`
		MaxIdleMs          int64 `json:"max_idle_ms"`
		GracefulShutdownMs int64 `json:"graceful_shutdown_ms"`
		BackgroundTasks    bool  `json:"background_tasks"`
	} `json:"recycle"`

	Startup struct {
		KeepAlive bool `json:"keep_alive"`
	} `json:"startup"`

	Limits struct {
		RequestTimeoutMs int64 `json:"request_timeout_ms"`
		StdoutLineBytes  int64 `json:"stdout_line_bytes"`
		MemBytes         int64 `json:"mem_bytes"` // >0 叠加 Job 内存上限（§6.6/§7.3）
	} `json:"limits"`

	Defaults struct {
		StartPolicy struct {
			Trigger string `json:"trigger"`
		} `json:"startPolicy"`
		StopPolicy struct {
			Mode        string `json:"mode"`
			IdleMinutes int    `json:"idleMinutes"`
		} `json:"stopPolicy"`
	} `json:"defaults"`
}

// AutoRestart 返回 auto_restart（§6.4 默认 true）。
func (m *Manifest) AutoRestart() bool {
	if m.Resilience.AutoRestart != nil {
		return *m.Resilience.AutoRestart
	}
	return true
}

// IdleRecycle 返回 idle_recycle（§6.3 默认 true）。
func (m *Manifest) IdleRecycle() bool {
	if m.Recycle.IdleRecycle {
		return true
	}
	return false
}

// GraceMs 返回优雅关闭宽限（§6.7 默认 2000ms）。
func (m *Manifest) GraceMs() int64 {
	if m.Recycle.GracefulShutdownMs > 0 {
		return m.Recycle.GracefulShutdownMs
	}
	return 2000
}

// RequestTimeoutMs 返回调用超时（§7.2 默认 30000）。
func (m *Manifest) RequestTimeoutMs() int64 {
	if m.Limits.RequestTimeoutMs > 0 {
		return m.Limits.RequestTimeoutMs
	}
	return 30000
}

// HasCodeDeps 是否声明代码依赖（§8.1）。
func (m *Manifest) HasCodeDeps() bool {
	return len(m.CodeDeps) > 0 && string(m.CodeDeps) != "null"
}

// LoadManifest 读取并解析插件 manifest.json（宽松解析；schema 校验由 validate 完成）。
func LoadManifest(dir string) (*Manifest, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return nil, err
	}
	var mf Manifest
	if err := json.Unmarshal(raw, &mf); err != nil {
		return nil, err
	}
	return &mf, nil
}
