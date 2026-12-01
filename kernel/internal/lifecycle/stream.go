// stream.go：M3 E 段数据面接线（§3.5 ADR-5）——$/stream.open/write/close/
// cancel 的内核侧编排。管道本体在 datach 包（双实例中转，§3.5 拓扑为
// 文档外扩展，PROBLEMS.md 登记）。
//
// 校验链（open）：插件存在 → running → manifest 声明 dataChannel（未声明
// → E_FRAME_TOO_LARGE 引导，PLAN-M3 §5 定案）→ datach.Open 建流 →
// 内核→插件 $/stream.announce（插件 SDK 连 A 端后应答，5s 超时）。
package lifecycle

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"superware/kernel/internal/datach"
	"superware/kernel/internal/errs"
	"superware/kernel/pkg/protocol"
)

// OpenStream 宿主开流（$/stream.open，§5.6）。
func (m *Manager) OpenStream(pluginID, kind string) (*datach.StreamInfo, *errs.Error) {
	p := m.get(pluginID)
	if p == nil {
		return nil, errs.PluginMissing(pluginID)
	}
	if p.Manifest.DataChannel.MaxFrameBytes <= 0 {
		return nil, errs.New(protocol.CodeEFrameTooLarge, protocol.DiagEFrameTooLarge,
			"插件未声明 dataChannel.maxFrameBytes（§3.5：大帧须经数据面，声明后才可开流）")
	}
	if p.State() != StateRunning {
		return nil, errs.PluginState(pluginID, p.State().String())
	}
	info, err := m.datach.Open(pluginID, kind, p.Manifest.DataChannel.MaxFrameBytes)
	if err != nil {
		return nil, errs.IO("数据面建流失败: " + err.Error())
	}
	// 内核→插件 announce：插件 SDK 收到后连 A 端管道并应答（连接失败即关流）。
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	announceParams, _ := json.Marshal(map[string]any{
		"streamId":      info.ID,
		"pipeName":      info.PipePlugin,
		"kind":          kind,
		"maxFrameBytes": info.MaxFrameBytes,
	})
	if _, e := p.Call(ctx, protocol.MethodStreamAnnounce, announceParams); e != nil {
		_ = m.datach.Close(info.ID)
		return nil, errs.PluginState(pluginID, "数据面 announce 失败: "+e.Error())
	}
	return info, nil
}

// WriteStream 宿主控制面写（$/stream.write）：payload 转发插件端 A。
// 超限 → E_FRAME_TOO_LARGE；流不存在/插件未连 → E_INVALID_PARAMS。
func (m *Manager) WriteStream(streamID string, payload []byte) *errs.Error {
	err := m.datach.WriteHost(streamID, payload)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, datach.ErrTooLarge):
		return errs.New(protocol.CodeEFrameTooLarge, protocol.DiagEFrameTooLarge,
			"数据面帧超 maxFrameBytes（§3.5）")
	default:
		return errs.InvalidParams("数据面流不可用: " + streamID)
	}
}

// CloseStream 关流（$/stream.close；$/stream.cancel 同实现——E 段立即断双端，
// 关闭阶梯语义留 M4 大帧真实用途细化）。
func (m *Manager) CloseStream(streamID string) *errs.Error {
	if err := m.datach.Close(streamID); err != nil {
		if errors.Is(err, datach.ErrUnknownStream) {
			return errs.InvalidParams("数据面流不存在: " + streamID)
		}
		return errs.IO("数据面关流失败: " + err.Error())
	}
	return nil
}
