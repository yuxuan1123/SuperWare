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

	// ---- M3 字段（§7.2 样例 L844–857；结构校验由 validate 包把关，此处宽松解析）----

	// RequiresCapabilities 能力依赖（§7.3/§9.5：只写能力维度，不写 model id）。
	RequiresCapabilities []string `json:"requiresCapabilities"`

	// Concurrency 能力维度并发上限（§9.6，缺省该能力为 1）。
	Concurrency map[string]int `json:"concurrency"`

	// DataChannel 数据面声明（§3.5/§7.2：maxFrameBytes 上限，超限 E_FRAME_TOO_LARGE）。
	DataChannel struct {
		MaxFrameBytes int64 `json:"maxFrameBytes"`
	} `json:"dataChannel"`

	// Conversions 转化域边声明（§10.1/§10.2：图服务聚合数据源）。
	Conversions []Conversion `json:"conversions"`

	// ProvidesModels 模型声明（§9.5：宿主登记、宿主加载）。
	ProvidesModels []ProvidedModel `json:"providesModels"`

	// Backend 推理后端身份声明（§7.2 文档外扩展，M4 收口 D 方案：
	// kind=process 的插件由进程型 ensurer 直管，内核 registry.call 可经
	// infer 隧道调用；缺省 external，外置服务不拉起）。
	Backend struct {
		Kind string `json:"kind"`
	} `json:"backend"`

	// ---- M4 G 段字段（§7.2/§12.4/§12.5：plugin.contracts 数据源）----

	// Commands 命令面板条目（§12.5：{pluginId,name,desc,method,params}）。
	Commands []Command `json:"commands"`

	// Hotkeys 全局热键静态声明（§12.5：组合键归一化/冲突检测/触发二选一）。
	Hotkeys []HotkeyDecl `json:"hotkeys"`

	// SettingsSchema 设置表单（§12.4 面板 F 驱动渲染；key→JSON Schema 定义，
	// 只写 schema 声明字段）。
	SettingsSchema map[string]json.RawMessage `json:"settingsSchema"`
}

// Command 是命令面板条目（manifest.schema.json commands[]，§12.5）。
type Command struct {
	Name   string `json:"name"`
	Desc   string `json:"desc,omitempty"`
	Method string `json:"method"`
	Params []struct {
		Name  string   `json:"name"`
		Type  string   `json:"type"`
		Needs []string `json:"needs,omitempty"`
	} `json:"params"`
}

// HotkeyDecl 是全局热键声明（manifest.schema.json hotkeys[]，§12.5）。
type HotkeyDecl struct {
	ID        string          `json:"id"`
	Name      string          `json:"name,omitempty"`
	Combo     string          `json:"combo"`
	Scope     string          `json:"scope,omitempty"`
	Method    string          `json:"method,omitempty"`
	Action    string          `json:"action,omitempty"`
	Params    json.RawMessage `json:"params,omitempty"`
	TimeoutMs int64           `json:"timeoutMs,omitempty"`
	Desc      string          `json:"desc,omitempty"`
	Window    struct {
		Page      string `json:"page"`
		Title     string `json:"title,omitempty"`
		Width     int    `json:"width,omitempty"`
		Height    int    `json:"height,omitempty"`
		Frameless bool   `json:"frameless,omitempty"`
		Singleton *bool  `json:"singleton,omitempty"`
	} `json:"window,omitempty"`
}

// Conversion 是一条转化边（§7.2 样例 / §10.2 边模型）。
type Conversion struct {
	From               []string `json:"from"`
	To                 []string `json:"to"`
	Method             string   `json:"method"`
	RequiresCapability string   `json:"requiresCapability"`
	CostMs             int64    `json:"costMs"`
	Cacheable          bool     `json:"cacheable"`
	Note               string   `json:"note"`
}

// ProvidedModel 是一条模型声明（§7.2 样例 / §9.5 解析优先级）。
type ProvidedModel struct {
	ID            string   `json:"id"`
	Capability    string   `json:"capability"`
	Backend       string   `json:"backend"`
	Path          string   `json:"path"` // 只允许相对 models-root 或插件内相对（§9.7）
	Quant         string   `json:"quant"`
	Languages     []string `json:"languages"`
	MinVramGB     int      `json:"minVramGB"`
	ColdStartMs   int64    `json:"coldStartMs"`
	QualityTier   string   `json:"qualityTier"`
	Default       bool     `json:"default"`
	Fallbacks     []string `json:"fallbacks"`
	Companion     bool     `json:"companion"`
	DownloadURL   string   `json:"downloadUrl"`
	DownloadSHA   string   `json:"downloadSha256"`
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
