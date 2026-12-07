package resources

import (
	"context"
	"encoding/json"
	"time"

	"superware/kernel/internal/errs"
)

// ModelEnsurer 模型就绪接口（M4 B 段：由函数型演化接口型——文档外扩展：
// §9.2 伪代码有 unload 动作但 M3 接口未建模，PROBLEMS 登记）。
//
//   - Ensure：模型加载就绪（acquire 侧，§9.2 伪代码 ensureModel）；
//   - Unload：卸载通知（release 归零且策略到点，§9.3 真值表卸载列）；
//   - Close：内核退出兜底（backend 进程 shutdown + 回收，§6.7）；
//   - BackendCall：进程型 backend 的 infer 调用面（M4 收口 D 方案，
//     文档外扩展——原就绪协议只有 acquire/release 控制面，无推理调用面；
//     仅 ProcessEnsurer 具备，内存 mock 一律 E_TOOL_UNAVAILABLE）。
type ModelEnsurer interface {
	Ensure(ctx context.Context, id string) error
	Unload(id string)
	Close()
	BackendCall(ctx context.Context, backend, method string, params json.RawMessage, timeout time.Duration) (json.RawMessage, *errs.Error)
}

// ModelRef 是 Ensure/Unload 定位后端所需的模型元信息（装配方经
// ModelResolver 注入；进程型 ensurer 由此取 backend id / 已解析权重路径）。
type ModelRef struct {
	Backend string // backend 进程 id（如 hy-mt-server；空 = 无进程后端）
	Path    string // 已解析的绝对路径（§9.7 归属语义展开后）
	Quant   string // 量化档位（§9.5）
}

// ModelResolver 模型 id → 元信息（lifecycle 装配：models.Store.Lookup +
// ResolveModelPath 展开）。错误携带内核错误码（env 白名单拒绝等，§5.8）。
type ModelResolver func(id string) (ModelRef, *errs.Error)

// resolveModel 是 Ensure/Unload 公共前置：resolver 缺位或未知 id →
// E_MODEL_NOT_READY（§5.8「先 gate.model_ensure」语义，errs 层统一）。
// Backend 为空 = 无进程后端（外置 backend 级联未实现等），视为直通成功
// ——D 段 mock 无条件就绪语义保留（PROBLEMS 登记）。
func resolveModel(resolver ModelResolver, id string) (ModelRef, *errs.Error) {
	if resolver == nil {
		return ModelRef{}, errs.ModelNotReady(id)
	}
	return resolver(id)
}
