// params.go：RPC 请求参数 JSON Schema 校验（§5.6 MUST，M1 P7）。
//
// 真源：protocol.MethodParamsJSON（tools/protogen 从 rpc.schema.json
// 提取的 methods[].params 内联快照，$ref 已展开、自包含）。
// 两个入口方向统一走本校验：
//   - 宿主→内核（ipc.route 统一入口，替换 M0 手工必填校验）
//   - 插件→内核（transport.Session.routePluginRequest）
//
// 文档外扩展（自设计）：未注册方法跳过（由路由层 -32601）；
// params 为 null/缺省时按空对象 `{}` 校验（JSON-RPC 惯例）。
package validate

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/qri-io/jsonschema"

	"superware/kernel/internal/errs"
	"superware/kernel/pkg/protocol"
)

var (
	paramsOnce  sync.Once
	paramsTable map[string]*jsonschema.Schema
	paramsErr   error
)

// loadParamsTable 编译 method_params.json 中每个方法的 params 子 schema。
func loadParamsTable() (map[string]*jsonschema.Schema, error) {
	paramsOnce.Do(func() {
		var doc map[string]json.RawMessage
		if err := json.Unmarshal(protocol.MethodParamsJSON, &doc); err != nil {
			paramsErr = fmt.Errorf("validate: 解析 method_params.json: %w", err)
			return
		}
		paramsTable = make(map[string]*jsonschema.Schema, len(doc))
		for name, raw := range doc {
			rs := &jsonschema.Schema{}
			if err := rs.UnmarshalJSON(raw); err != nil {
				paramsErr = fmt.Errorf("validate: 编译 %s 的 params schema: %w", name, err)
				return
			}
			paramsTable[name] = rs
		}
	})
	if paramsErr != nil {
		return nil, paramsErr
	}
	return paramsTable, nil
}

// validateMu 串行化 qri-io/jsonschema 校验（其内部 ValidateBytes 有懒
// 初始化的共享 Register map，并发校验存在数据竞争；§5.6 校验为快路径，
// 串行化对单机内核吞吐影响可忽略——文档外扩展）。
var validateMu sync.Mutex

// ValidateParams 按方法名校验请求参数（§5.6 MUST）。
// 返回 nil = 通过；否则 -32602 E_INVALID_PARAMS。
func ValidateParams(method string, params json.RawMessage) *errs.Error {
	table, err := loadParamsTable()
	if err != nil {
		// 生成物损坏属内核装配错误：按参数错误暴露（不 panic）。
		return errs.InvalidParams(err.Error())
	}
	rs, ok := table[method]
	if !ok {
		return nil // 未注册方法：路由层统一 -32601，不重复报参数错
	}
	if len(params) == 0 || bytes.Equal(bytes.TrimSpace(params), []byte("null")) {
		params = json.RawMessage(`{}`) // JSON-RPC 缺省 params 视为空对象
	}
	validateMu.Lock()
	keyErrs, err := rs.ValidateBytes(context.Background(), params)
	validateMu.Unlock()
	if err != nil {
		return errs.InvalidParams(fmt.Sprintf("%s 参数校验失败: %v", method, err))
	}
	if len(keyErrs) == 0 {
		return nil
	}
	msgs := make([]string, 0, len(keyErrs))
	for _, ke := range keyErrs {
		loc := ke.PropertyPath
		if loc == "" {
			loc = "/"
		}
		msgs = append(msgs, fmt.Sprintf("%s: %s", loc, ke.Message))
	}
	if len(msgs) > 3 {
		msgs = msgs[:3] // 错误面收敛：最多回显 3 条
	}
	return errs.InvalidParams(fmt.Sprintf("%s 参数不符 schema：%s", method, strings.Join(msgs, "；")))
}
