package resources

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// MockEnsurer 是 ModelEnsurer 的内存实现（D 段：开发/测试用假加载；
// 生产 backend 真对接留 M4，§9.5「宿主登记、宿主加载」的权重加载本体
// 不在本段）。就绪 = 记 loaded 标记；LoadDelay 模拟加载耗时（handover
// 窗口测试注入）；LoadErr 模拟加载失败（failed 路径）。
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
			return fmt.Errorf("resources: 模型 %s 加载被取消: %w", id, ctx.Err())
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

// Loaded 查询是否已加载（测试断言）。
func (m *MockEnsurer) Loaded(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.loaded[id]
}

// Unload 摘除标记（与 resources.Release 的卸载语义对齐；测试辅助）。
func (m *MockEnsurer) Unload(id string) {
	m.mu.Lock()
	delete(m.loaded, id)
	m.mu.Unlock()
}
