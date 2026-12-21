// server_hostpanels.go：E′ 面板七方法 route（PLAN-M4 §7；§5.6 表 +
// §12.4/§12.5）。route() 的 G 段 case 转发至此（§12.1 每文件 <500 行：
// G 段 server.go 685 行拆分回落，uicheck 零豁免）。
package ipc

import (
	"encoding/json"

	"superware/kernel/internal/errs"
	"superware/kernel/pkg/protocol"
)

// routeHostPanels 处理 plugin.*/registry.list/command.list/hotkeys.*/ui.*
// 12 方法（入参已过 schema 校验）。
func (s *Server) routeHostPanels(env *protocol.Envelope) (*protocol.Response, *errs.Error) {
	switch env.Method {
	case "plugin.details":
		var pd struct {
			PluginID string `json:"pluginId"`
		}
		_ = json.Unmarshal(env.Params, &pd)
		out, e := s.mgr.PluginDetails(pd.PluginID)
		if e != nil {
			return nil, e
		}
		return respondOK(env.ID, out), nil
	case "plugin.contracts":
		var pc struct {
			PluginID string `json:"pluginId"`
		}
		_ = json.Unmarshal(env.Params, &pc)
		out, e := s.mgr.PluginContracts(pc.PluginID)
		if e != nil {
			return nil, e
		}
		return respondOK(env.ID, out), nil
	case "plugin.getSettings":
		var pgs struct {
			PluginID string `json:"pluginId"`
		}
		_ = json.Unmarshal(env.Params, &pgs)
		out, e := s.mgr.GetPluginSettings(pgs.PluginID)
		if e != nil {
			return nil, e
		}
		return respondOK(env.ID, out), nil
	case "plugin.setSettings":
		var pss struct {
			PluginID string         `json:"pluginId"`
			Settings map[string]any `json:"settings"`
		}
		_ = json.Unmarshal(env.Params, &pss)
		if e := s.mgr.SetPluginSettings(pss.PluginID, pss.Settings); e != nil {
			return nil, e
		}
		return respondOK(env.ID, map[string]any{"ok": true}), nil
	case "plugin.import":
		var pi struct {
			Path          string `json:"path"`
			ContentSha256 string `json:"contentSha256"`
			PackageSha256 string `json:"packageSha256"`
		}
		_ = json.Unmarshal(env.Params, &pi)
		out, e := s.mgr.ImportPlugin(pi.Path, pi.ContentSha256, pi.PackageSha256)
		if e != nil {
			return nil, e
		}
		return respondOK(env.ID, out), nil
	case "plugin.rollback":
		var pb struct {
			PluginID string `json:"pluginId"`
		}
		_ = json.Unmarshal(env.Params, &pb)
		out, e := s.mgr.RollbackPlugin(pb.PluginID)
		if e != nil {
			return nil, e
		}
		return respondOK(env.ID, out), nil
	case "plugin.remove":
		var pr struct {
			PluginID   string `json:"pluginId"`
			DeleteData bool   `json:"deleteData"`
		}
		_ = json.Unmarshal(env.Params, &pr)
		out, e := s.mgr.RemovePlugin(pr.PluginID, pr.DeleteData)
		if e != nil {
			return nil, e
		}
		return respondOK(env.ID, out), nil
	case "registry.list":
		return respondOK(env.ID, s.mgr.RegistryList()), nil
	case "command.list":
		return respondOK(env.ID, s.mgr.CommandList()), nil
	case "hotkeys.get":
		out, e := s.mgr.HotkeysGet()
		if e != nil {
			return nil, e
		}
		return respondOK(env.ID, map[string]any{"overrides": out}), nil
	case "hotkeys.set":
		var hs struct {
			PluginID string `json:"pluginId"`
			HotkeyID string `json:"hotkeyId"`
			Combo    string `json:"combo"`
		}
		_ = json.Unmarshal(env.Params, &hs)
		out, e := s.mgr.HotkeysSet(hs.PluginID, hs.HotkeyID, hs.Combo)
		if e != nil {
			return nil, e
		}
		return respondOK(env.ID, out), nil
	case "ui.getSettings":
		out, e := s.mgr.UIGetSettings()
		if e != nil {
			return nil, e
		}
		return respondOK(env.ID, out), nil
	case "ui.setSettings":
		var us struct {
			SidebarOrder  []string `json:"sidebarOrder"`
			DefaultPlugin string   `json:"defaultPlugin"`
		}
		_ = json.Unmarshal(env.Params, &us)
		if e := s.mgr.UISetSettings(us.SidebarOrder, us.DefaultPlugin); e != nil {
			return nil, e
		}
		return respondOK(env.ID, map[string]any{"ok": true}), nil
	default:
		return nil, errs.MethodNotFound(env.Method)
	}
}
