package errs

import (
	"testing"

	"superware/kernel/pkg/protocol"
)

// TestPluginError：§5.8 L591——插件错误兜底包装为 E_PLUGIN_STATE 家族，
// 自定义子码进 data.pluginCode，不触发单源守卫 panic。
func TestPluginError(t *testing.T) {
	e := PluginError(-12345, "业务炸了")
	if e.Code != protocol.CodeEPluginState || e.Diag != protocol.DiagEPluginState {
		t.Fatalf("家族不符: %+v", e)
	}
	if got, ok := e.Detail["pluginCode"]; !ok || got != -12345 {
		t.Fatalf("pluginCode 未透传: %+v", e.Detail)
	}
}

// TestNewUnknownDiagPanics：内部一致性守卫对外来 diag 保持拒绝（§5.8 单源）。
func TestNewUnknownDiagPanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("未知 diag 应 panic（内部守卫）")
		}
	}()
	New(0, "E_NOT_EXIST", "x")
}
