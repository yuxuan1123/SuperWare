// Package errs 实现 §5.8 错误码接线：数字码走 error.code（程序判断），
// 诊断码走 error.data.diag（日志检索/UI 文案）。码表以生成物
// kernel/pkg/protocol/generated.go（真源 schema/errors.json）为唯一来源。
package errs

import (
	"encoding/json"
	"fmt"

	"superware/kernel/pkg/protocol"
)

// Error 是内核内部错误值：构造 JSON-RPC 失败帧（§5.1）。
type Error struct {
	Code    int
	Diag    string
	Message string
	Detail  map[string]any // 附加 data 字段（pluginCode/hop 等，§5.8）
}

// New 构造错误。diag 必须存在于 errors.json 诊断码全集（内部一致性守卫：
// 未知 diag 说明生成物与手写代码脱节，直接 panic 暴露 bug）；
// code != 0 时还校验 code↔diag 映射与单源一致（§5.8 数字码区间归内核）。
func New(code int, diag, message string) *Error {
	if _, ok := protocol.MessageByDiag[diag]; !ok {
		panic(fmt.Sprintf("errs: 诊断码 %q 不在 errors.json 单源（§5.8）", diag))
	}
	if code != 0 {
		if c, ok := protocol.CodeByDiag[diag]; !ok || c != code {
			panic(fmt.Sprintf("errs: 诊断码 %q 与数字码 %d 映射不符（§5.8）", diag, code))
		}
	}
	return &Error{Code: code, Diag: diag, Message: message}
}

// NewDiag 构造无数字码诊断码错误（§5.8：仅用于事件/停因/日志，error.code 缺席）。
// 例如 DiagEBusyUndeclared、DiagEDependencyError。
func NewDiag(diag, message string) *Error {
	if _, ok := protocol.CodeByDiag[diag]; ok {
		panic(fmt.Sprintf("errs: %q 有数字码，不应走 NewDiag", diag))
	}
	return New(0, diag, message)
}

// FromCode 由数字码构造（M4 F 段，§13.2 宿主错误透传）：反查单源表保码
// 保 diag；查不到（宿主自定义码）→ 包装 E_IO（-32010，不伪造诊断码）。
func FromCode(code int, message string) *Error {
	for diag, c := range protocol.CodeByDiag {
		if c == code {
			return New(code, diag, message)
		}
	}
	return IO(message)
}

// WithDetail 附加 data 字段。
func (e *Error) WithDetail(k string, v any) *Error {
	if e.Detail == nil {
		e.Detail = map[string]any{}
	}
	e.Detail[k] = v
	return e
}

// Error 实现 error 接口。
func (e *Error) Error() string {
	if e.Code != 0 {
		return fmt.Sprintf("[%d %s] %s", e.Code, e.Diag, e.Message)
	}
	return fmt.Sprintf("[%s] %s", e.Diag, e.Message)
}

// JSONRPC 生成失败帧（§5.1）；id 原样回显（字节级，§5.1）。
// 面向用户的错误 MUST 带 diag（§5.8）。
func (e *Error) JSONRPC(id json.RawMessage) protocol.ErrorFrame {
	merged := map[string]any{"diag": e.Diag}
	for k, v := range e.Detail {
		merged[k] = v
	}
	b, _ := json.Marshal(merged)
	var data protocol.ErrorData
	_ = json.Unmarshal(b, &data)
	return protocol.ErrorFrame{
		JSONRPC: protocol.JSONRPCVersion,
		ID:      id,
		Error: protocol.RPCError{
			Code:    e.Code,
			Message: e.Message,
			Data:    &data,
		},
	}
}

// ---- 常用构造器（§5.8 处置列）----

// MethodNotFound：方法不存在（§5.6 路由层未实现的方法统一此错，M0 占位路由）。
func MethodNotFound(method string) *Error {
	return New(protocol.CodeEMethodNotFound, protocol.DiagEMethodNotFound,
		fmt.Sprintf("method %q 不存在或本里程碑未实现", method))
}

// InvalidParams：参数不符 schema（§5.6 MUST 路由层校验）。
func InvalidParams(msg string) *Error {
	return New(protocol.CodeEInvalidParams, protocol.DiagEInvalidParams, msg)
}

// PluginMissing：插件不存在（§5.8）。
func PluginMissing(id string) *Error {
	return New(protocol.CodeEPluginMissing, protocol.DiagEPluginMissing, "插件不存在: "+id)
}

// PluginState：状态不允许（§5.8）。
func PluginState(id, state string) *Error {
	return New(protocol.CodeEPluginState, protocol.DiagEPluginState,
		fmt.Sprintf("插件 %s 当前状态 %s 不允许该操作", id, state))
}

// PluginDown：插件未运行，按需拉起（§5.8）。
func PluginDown(id string) *Error {
	return New(protocol.CodeEPluginDown, protocol.DiagEPluginDown, "插件未运行: "+id)
}

// Timeout：调用超时，返回错误不杀进程（§5.8）。
func Timeout(msg string) *Error {
	return New(protocol.CodeETimeout, protocol.DiagETimeout, msg)
}

// IO：IO 错误（§5.8；内核持久化失败等）。
func IO(msg string) *Error {
	return New(protocol.CodeEIo, protocol.DiagEIo, msg)
}

// HotkeyConflict：热键冲突，不注册、设置页标红（§12.5/§5.8，M4 G 段）。
func HotkeyConflict(msg string) *Error {
	return New(protocol.CodeEHotkeyConflict, protocol.DiagEHotkeyConflict, msg)
}

// DepsHashMismatch：哈希不一致（§5.8；deps 重建路径校验失败）。
func DepsHashMismatch(msg string) *Error {
	return New(protocol.CodeEDepsHashMismatch, protocol.DiagEDepsHashMismatch, msg)
}

// InstallHashMismatch：安装内容哈希校验失败（§5.8；plugin.import
// contentSha256 与 manifest.json 实算不一致，M4 G 段裁决新增 -32022）。
func InstallHashMismatch(msg string) *Error {
	return New(protocol.CodeEInstallHashMismatch, protocol.DiagEInstallHashMismatch, msg)
}

// HandshakeTimeout：5s 无合法握手，终止并按策略重试（§5.3/§5.8）。
func HandshakeTimeout(id string) *Error {
	return New(protocol.CodeEHandshakeTimeout, protocol.DiagEHandshakeTimeout,
		fmt.Sprintf("插件 %s 5s 内未发出合法握手", id))
}

// HandshakeRejected：token/版本不符，终止记安全事件（§5.3/§5.8）。
func HandshakeRejected(id, reason string) *Error {
	return New(protocol.CodeEHandshakeRejected, protocol.DiagEHandshakeRejected,
		fmt.Sprintf("插件 %s 握手被拒：%s", id, reason))
}

// StdoutContaminated：stdout 混入非 JSON，立即终止（§5.2-8）。
func StdoutContaminated(id, snippet string) *Error {
	return New(protocol.CodeEStdoutContaminated, protocol.DiagEStdoutContaminated,
		fmt.Sprintf("插件 %s stdout 混入非 JSON：%.200s", id, snippet)).
		WithDetail("pluginId", id).WithDetail("line", snippet)
}

// BusyTimeout：超 maxBusyMs 且探活无响应，强制终止（§6.5-2）。
func BusyTimeout(id string) *Error {
	return New(protocol.CodeEBusyTimeout, protocol.DiagEBusyTimeout,
		"超 busyUntil 且强 ping 无响应: "+id)
}

// Crashed：异常退出，退避重启（§5.8/§6.4）。
func Crashed(id string) *Error {
	return New(protocol.CodeEPluginCrashed, protocol.DiagEPluginCrashed, "插件异常退出: "+id)
}

// DepsMissing：依赖未装，触发安装（§5.8；M0 安装流程属 M1）。
func DepsMissing(msg string) *Error {
	return New(protocol.CodeEDepsMissing, protocol.DiagEDepsMissing, msg)
}

// PluginError 包装插件回传错误（§5.8 L591：插件错误一律 -32003/-32004
// 家族，自定义子码走 data.pluginCode；diag 缺失/未知时兜底 E_PLUGIN_STATE，
// 外来输入不得触发 errs.New 单源守卫 panic）。
func PluginError(code int, message string) *Error {
	return New(protocol.CodeEPluginState, protocol.DiagEPluginState,
		"插件错误: "+message).WithDetail("pluginCode", code)
}

// ModelNotReady：模型未加载，先走 gate.model_ensure（§5.8/§9.5）。
func ModelNotReady(id string) *Error {
	return New(protocol.CodeEModelNotReady, protocol.DiagEModelNotReady, "模型未就绪: "+id)
}

// ToolUnavailable：工具三种定位均失败（§5.8/§9.4）。
func ToolUnavailable(id string) *Error {
	return New(protocol.CodeEToolUnavailable, protocol.DiagEToolUnavailable, "工具不可用: "+id)
}
