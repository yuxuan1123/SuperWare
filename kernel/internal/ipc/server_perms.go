// server_perms.go：§5.6 / §13.2 权限面板四方法 IPC 路由（M5 段 F 落地）。
// schema/rpc.schema.json 早已声明 perms.*，此前路由缺失回 -32601；
// 段 F 按声明接线（params 已由 validate.ValidateParams 校验）。
package ipc

import (
	"encoding/json"

	"superware/kernel/internal/errs"
	"superware/kernel/pkg/protocol"
)

// routePerms 处理 perms.list / perms.authorize / perms.revoke / perms.audit。
func (s *Server) routePerms(env *protocol.Envelope) (*protocol.Response, *errs.Error) {
	switch env.Method {
	case "perms.list":
		return respondOK(env.ID, s.mgr.PermsList()), nil
	case "perms.audit":
		var pa struct {
			PluginID string `json:"pluginId"`
		}
		_ = json.Unmarshal(env.Params, &pa)
		out, e := s.mgr.PermsAudit(pa.PluginID)
		if e != nil {
			return nil, e
		}
		return respondOK(env.ID, out), nil
	case "perms.authorize":
		var p struct {
			PluginID   string `json:"pluginId"`
			Permission string `json:"permission"`
		}
		_ = json.Unmarshal(env.Params, &p)
		out, e := s.mgr.PermsAuthorize(p.PluginID, p.Permission)
		if e != nil {
			return nil, e
		}
		return respondOK(env.ID, out), nil
	case "perms.revoke":
		var p struct {
			PluginID   string `json:"pluginId"`
			Permission string `json:"permission"`
		}
		_ = json.Unmarshal(env.Params, &p)
		out, e := s.mgr.PermsRevoke(p.PluginID, p.Permission)
		if e != nil {
			return nil, e
		}
		return respondOK(env.ID, out), nil
	default:
		return nil, errs.MethodNotFound(env.Method)
	}
}
