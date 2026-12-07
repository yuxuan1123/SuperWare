package resources

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"superware/kernel/internal/errs"
)

// MockEnsurer 是 ModelEnsurer 的内存实现（D 段：开发/测试用假加载；
// 生产 backend 真对接 = M4 B 段 ProcessEnsurer）。就绪 = 记 loaded 标记；
// LoadDelay 模拟加载耗时（handover 窗口测试注入）；LoadErr 模拟加载失败
// （failed 路径）。
type MockEnsurer struct {
	mu        sync.Mutex
	loaded    map[string]bool
	LoadDelay time.Duration
	LoadErr   func(id string) error
}

// NewMockEnsurer 创建空 mock。
func NewMockEnsurer() *MockEnsurer {
	return &MockEnsurer{loaded: map[string]bool{}}
}

// Ensure 实现 ModelEnsurer：LoadDelay 后记 loaded；LoadErr 非 nil 且返回
// 错误时保持未加载。ctx 取消 → 立即失败（不记 loaded）。
func (m *MockEnsurer) Ensure(ctx context.Context, id string) error {
	if m.LoadDelay > 0 {
		select {
		case <-time.After(m.LoadDelay):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if m.LoadErr != nil {
		if err := m.LoadErr(id); err != nil {
			return err
		}
	}
	m.mu.Lock()
	m.loaded[id] = true
	m.mu.Unlock()
	return nil
}

// Unload 摘除标记（M4 B 段：实现 ModelEnsurer.Unload；§9.3 卸载通知）。
func (m *MockEnsurer) Unload(id string) {
	m.mu.Lock()
	delete(m.loaded, id)
	m.mu.Unlock()
}

// Close 空操作（内存实现无进程可回收）。
func (m *MockEnsurer) Close() {}

// BackendCall 内存实现无推理面（M4 收口 D 方案）：一律 E_TOOL_UNAVAILABLE
// ——进程型 backend 隧道仅 ProcessEnsurer 具备，mock 不得伪造译文。
func (m *MockEnsurer) BackendCall(_ context.Context, backend, method string,
	_ json.RawMessage, _ time.Duration) (json.RawMessage, *errs.Error) {
	return nil, errs.ToolUnavailable(fmt.Sprintf("infer: backend %s 非进程型（mock ensurer 无推理面）", backend))
}

// Loaded 查询是否已加载（测试断言）。
func (m *MockEnsurer) Loaded(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.loaded[id]
}
