package validate

// P7 参数校验单测（§5.6 MUST）：
//   - 合法参数通过（plugin.start/plugin.call/event.emit/sdk.busy 等）
//   - 缺必填 → E_INVALID_PARAMS（-32602）
//   - 未知字段 → E_INVALID_PARAMS（additionalProperties:false）
//   - 未注册方法跳过（路由层 -32601 职责）
//   - params 为 null/缺省按空对象校验

import (
	"encoding/json"
	"testing"

	"superware/kernel/pkg/protocol"
)

func j(v string) json.RawMessage { return json.RawMessage(v) }

func TestValidateParamsOK(t *testing.T) {
	for _, tc := range []struct {
		name, method, params string
	}{
		{"kernel.ping 空对象", "kernel.ping", `{}`},
		{"kernel.ping null", "kernel.ping", `null`},
		{"plugin.start 完整", "plugin.start", `{"pluginId":"oct.hello-go"}`},
		{"plugin.start 带 profile", "plugin.start", `{"pluginId":"oct.hello-go","profile":"fast"}`},
		{"plugin.call 完整", "plugin.call", `{"pluginId":"oct.hello-go","method":"echo","params":{"text":"x"}}`},
		{"plugin.call 带 timeoutMs", "plugin.call", `{"pluginId":"oct.hello-go","method":"echo","params":{"text":"x"},"timeoutMs":5000}`},
		{"sdk.busy 完整", "sdk.busy", `{"maxBusyMs":1500}`},
		{"sdk.busy 0", "sdk.busy", `{"maxBusyMs":0}`},
		{"event.emit 完整", "event.emit", `{"type":"oct.x.y","data":{"k":1}}`},
		{"plugin.list detail", "plugin.list", `{"detail":true}`},
	} {
		if e := ValidateParams(tc.method, j(tc.params)); e != nil {
			t.Errorf("%s（%s）应通过，实际: %+v", tc.name, tc.params, e)
		}
	}
}

func TestValidateParamsInvalid(t *testing.T) {
	for _, tc := range []struct {
		name, method, params string
	}{
		{"plugin.start 缺 pluginId", "plugin.start", `{}`},
		{"plugin.start pluginId 非字符串", "plugin.start", `{"pluginId":42}`},
		{"plugin.start 未知字段", "plugin.start", `{"pluginId":"oct.x","bogus":1}`},
		{"plugin.call 缺 method", "plugin.call", `{"pluginId":"oct.x","params":{}}`},
		{"plugin.call 缺 params", "plugin.call", `{"pluginId":"oct.x","method":"echo"}`},
		{"plugin.call 未知字段", "plugin.call", `{"pluginId":"oct.x","method":"echo","params":{},"bogus":1}`},
		{"sdk.busy 缺 maxBusyMs", "sdk.busy", `{}`},
		{"sdk.busy 负值", "sdk.busy", `{"maxBusyMs":-1}`},
		{"event.emit 缺 type", "event.emit", `{"data":{}}`},
	} {
		e := ValidateParams(tc.method, j(tc.params))
		if e == nil {
			t.Errorf("%s（%s）应被拒，实际通过", tc.name, tc.params)
			continue
		}
		if e.Code != protocol.CodeEInvalidParams || e.Diag != protocol.DiagEInvalidParams {
			t.Errorf("%s：错误码应为 -32602 E_INVALID_PARAMS，实际 %d %s",
				tc.name, e.Code, e.Diag)
		}
	}
}

func TestValidateParamsUnregistered(t *testing.T) {
	// 未注册方法：参数校验跳过（路由层 -32601 职责）。
	if e := ValidateParams("kernel.unknown", j(`{"x":1}`)); e != nil {
		t.Fatalf("未注册方法应跳过参数校验，实际: %+v", e)
	}
}

func TestValidateParamsMalformedJSON(t *testing.T) {
	// params 非法 JSON（信封层已拦截，此处防御）：schema 校验报错 → -32602。
	if e := ValidateParams("plugin.start", j(`{`)); e == nil || e.Code != protocol.CodeEInvalidParams {
		t.Fatalf("非法 JSON 应 -32602，实际: %+v", e)
	}
}
