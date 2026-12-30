// server_secrets.go：M6 A2（E1）宿主专属凭据 RPC 路由（§13.3）。
// schema 已声明 direction=host-to-kernel；插件面 OnPluginRequest 仅认
// sdk.busy/event.emit/gate.*/registry.* 与声明 functions，天然 -32601；
// 宿主 iframe/overlay 桥在 ui/src/main/bridge.ts 显式拒绝宿主专属方法。
package ipc

import (
	"encoding/json"
	"strings"

	"superware/kernel/internal/errs"
	"superware/kernel/pkg/protocol"
)

// routePermsOrSecrets 分派 M5 F 权限面板四方法与 M6 A2（E1）宿主凭据三方法。
func (s *Server) routePermsOrSecrets(env *protocol.Envelope) (*protocol.Response, *errs.Error) {
	if strings.HasPrefix(env.Method, "host.secrets.") {
		return s.routeHostSecrets(env)
	}
	return s.routePerms(env)
}

// routeHostSecrets 处理 host.secrets.list/set/remove（入参已过 schema 校验）。
func (s *Server) routeHostSecrets(env *protocol.Envelope) (*protocol.Response, *errs.Error) {
	switch env.Method {
	case "host.secrets.list":
		var p struct {
			PluginID string `json:"pluginId"`
		}
		_ = json.Unmarshal(env.Params, &p)
		out, e := s.mgr.HostSecretsList(p.PluginID)
		if e != nil {
			return nil, e
		}
		return respondOK(env.ID, out), nil
	case "host.secrets.set":
		var p struct {
			PluginID string `json:"pluginId"`
			Key      string `json:"key"`
			Value    string `json:"value"`
		}
		_ = json.Unmarshal(env.Params, &p)
		out, e := s.mgr.HostSecretsSet(p.PluginID, p.Key, p.Value)
		if e != nil {
			return nil, e
		}
		return respondOK(env.ID, out), nil
	case "host.secrets.remove":
		var p struct {
			PluginID string `json:"pluginId"`
			Key      string `json:"key"`
		}
		_ = json.Unmarshal(env.Params, &p)
		out, e := s.mgr.HostSecretsRemove(p.PluginID, p.Key)
		if e != nil {
			return nil, e
		}
		return respondOK(env.ID, out), nil
	default:
		return nil, errs.MethodNotFound(env.Method)
	}
}
