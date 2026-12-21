// Package registry 实现 §6.8 registry.json（唯一写入方 = octd；原子写 + Mutate 事务）。
package registry

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// CurrentSchemaVersion 是当前支持的 registry schemaVersion（§6.8）。
const CurrentSchemaVersion = 2

// AuditRec 是状态变更审计条目（§6.8：时间 + 原因，保留最近 20 条）。
type AuditRec struct {
	Ts     time.Time `json:"ts"`
	Evt    string    `json:"evt"`
	Detail string    `json:"detail"`
}

// VersionRec 是历史版本记录（M5 段 A 裁决 4：保留最近 2 版供回滚；
// 数据区不回滚，只回滚插件文件）。
type VersionRec struct {
	Version      string    `json:"version"`
	Path         string    `json:"path"`
	ManifestHash string    `json:"manifestHash"`
	PackageHash  string    `json:"packageHash,omitempty"`
	ArchivedAt   time.Time `json:"archivedAt"`
}

// PluginRec 是插件登记记录（§6.8 结构）。
type PluginRec struct {
	Version      string     `json:"version"`
	Path         string     `json:"path"`
	ManifestHash string     `json:"manifestHash"`
	JSONHash     string     `json:"jsonHash,omitempty"`
	LockHash     string     `json:"lockHash,omitempty"`
	CacheDir     string     `json:"cacheDir,omitempty"`
	DepsState    string     `json:"depsState"`
	State        string     `json:"state"`
	InstalledAt  time.Time  `json:"installedAt"`
	Audit        []AuditRec `json:"audit"`
	// PackageHash 是安装来源 .octx 的整包 sha256（裁决 3；目录安装为空）。
	PackageHash string `json:"packageHash,omitempty"`
	// Versions 是历史版本（新→旧，最多 2 条；裁决 4）。
	Versions []VersionRec `json:"versions,omitempty"`
}

// ResourceRec 是外部资源记录（§6.8 resources 段：tool/model）。
type ResourceRec struct {
	Kind         string `json:"kind"`
	Locate       string `json:"locate,omitempty"`
	ResolvedPath string `json:"resolvedPath,omitempty"`
	Verified     bool   `json:"verified"`
	Backend      string `json:"backend,omitempty"`
	Quant        string `json:"quant,omitempty"`
	Path         string `json:"path,omitempty"`
	Sha256       string `json:"sha256,omitempty"`
	State        string `json:"state,omitempty"`
}

// Data 是 registry.json 全量结构（§6.8）。
// ModelPins 是 §9.5 用户 pin 的持久化（文档外扩展：§6.8 未列该段，向后兼容
// 可选字段，schemaVersion 不升——PROBLEMS 已登记）。
type Data struct {
	SchemaVersion int                    `json:"schemaVersion"`
	Plugins       map[string]PluginRec   `json:"plugins"`
	Resources     map[string]ResourceRec `json:"resources"`
	ModelPins     map[string]string      `json:"modelPins,omitempty"`
}

// Registry 是 registry.json 的独占访问入口（§6.8：唯一写入方 = octd）。
type Registry struct {
	path string
	mu   sync.Mutex
	data Data
}

// Open 打开（或初始化）registry.json。
// schemaVersion 高于当前 → 拒载（§6.8：未知高版本拒载，MUST NOT 静默忽略）。
func Open(path string) (*Registry, error) {
	r := &Registry{
		path: path,
		data: Data{Plugins: map[string]PluginRec{}, Resources: map[string]ResourceRec{}},
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			r.data.SchemaVersion = CurrentSchemaVersion
			return r, nil // 首次启动：空表
		}
		return nil, fmt.Errorf("registry: 读取 %s: %w", path, err)
	}
	if err := json.Unmarshal(raw, &r.data); err != nil {
		return nil, fmt.Errorf("registry: 解析 %s: %w", path, err)
	}
	if err := migrate(&r.data); err != nil {
		return nil, err
	}
	if r.data.Plugins == nil {
		r.data.Plugins = map[string]PluginRec{}
	}
	if r.data.Resources == nil {
		r.data.Resources = map[string]ResourceRec{}
	}
	return r, nil
}

// migrate 迁移链 migrate(v)→v+1 真实现（§6.8）。
// 当前无历史版本；未知高版本拒载。
func migrate(d *Data) error {
	if d.SchemaVersion == 0 {
		d.SchemaVersion = CurrentSchemaVersion
	}
	if d.SchemaVersion > CurrentSchemaVersion {
		return fmt.Errorf("registry: schemaVersion %d 高于当前 %d，拒载（§6.8 MUST NOT 静默忽略）",
			d.SchemaVersion, CurrentSchemaVersion)
	}
	// 迁移链：未来版本在此追加 v→v+1 步骤。
	return nil
}

// Mutate 事务（§6.8）：加锁 → fn(&data) → 原子写。fn 返回错误则不改盘。
func (r *Registry) Mutate(fn func(*Data) error) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := fn(&r.data); err != nil {
		return err
	}
	return r.writeLocked()
}

// writeLocked 原子写（tmp+rename，§6.8）。
func (r *Registry) writeLocked() error {
	dir := filepath.Dir(r.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("registry: 建目录: %w", err)
	}
	tmp, err := os.CreateTemp(dir, "registry-*.tmp")
	if err != nil {
		return fmt.Errorf("registry: 建临时文件: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // rename 成功后 Remove 无副作用
	enc := json.NewEncoder(tmp)
	enc.SetIndent("", "  ")
	if err := enc.Encode(&r.data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("registry: 序列化: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, r.path); err != nil {
		return fmt.Errorf("registry: rename: %w", err)
	}
	return nil
}

// Snapshot 返回只读副本（读路径不加锁时数据竞争由调用方约定；这里加锁拷贝）。
func (r *Registry) Snapshot() Data {
	r.mu.Lock()
	defer r.mu.Unlock()
	d := Data{
		SchemaVersion: r.data.SchemaVersion,
		Plugins:       make(map[string]PluginRec, len(r.data.Plugins)),
		Resources:     make(map[string]ResourceRec, len(r.data.Resources)),
		ModelPins:     make(map[string]string, len(r.data.ModelPins)),
	}
	for k, v := range r.data.ModelPins {
		d.ModelPins[k] = v
	}
	for k, v := range r.data.Plugins {
		rec := v
		rec.Audit = append([]AuditRec(nil), v.Audit...)
		d.Plugins[k] = rec
	}
	for k, v := range r.data.Resources {
		d.Resources[k] = v
	}
	return d
}

// AppendAudit 追加审计并裁剪到最近 20 条（§6.8）。
func AppendAudit(rec *PluginRec, evt, detail string) {
	rec.Audit = append(rec.Audit, AuditRec{Ts: time.Now(), Evt: evt, Detail: detail})
	if len(rec.Audit) > 20 {
		rec.Audit = rec.Audit[len(rec.Audit)-20:]
	}
}
