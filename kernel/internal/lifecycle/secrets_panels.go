// secrets_panels.go：M6 A2（E1）宿主专属凭据管理（§13.3）。
//
// 仅暴露给宿主面（schema direction=host-to-kernel；server_secrets.go 路由）：
//   - HostSecretsList：只列键名/是否已设置/更新时间（不解密、不含明文）；
//   - HostSecretsSet：写入密钥库（DPAPI/平台降级由 secrets 包决定），不回显值；
//   - HostSecretsRemove：删除（幂等）。
//
// 审计/日志只落 pluginId + key，任何路径不得记录 value。
package lifecycle

import (
	"regexp"
	"strings"

	"superware/kernel/internal/errs"
	"superware/kernel/internal/secrets"
	"superware/kernel/pkg/protocol"
)

// secretKeyRe 与 schema/rpc.schema.json 的 key pattern 同口径（纵深防御）。
var secretKeyRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)

func (m *Manager) hostSecretsStore() (*secrets.Store, *errs.Error) {
	st := m.secretsStore()
	if st == nil {
		return nil, errs.New(protocol.CodeEPluginState, protocol.DiagEPluginState, "密钥库未装配（§13.3）")
	}
	return st, nil
}

// HostSecretsList 返回凭据元数据（pluginID 可空 = 全部）。绝不含明文/密文。
func (m *Manager) HostSecretsList(pluginID string) ([]map[string]any, *errs.Error) {
	if pluginID != "" && !pluginIDRe.MatchString(pluginID) {
		return nil, errs.InvalidParams("host.secrets.list: pluginId 非法")
	}
	st := m.secretsStore()
	if st == nil {
		return nil, errs.New(protocol.CodeEPluginState, protocol.DiagEPluginState, "密钥库未装配（§13.3）")
	}
	metas, err := st.List(pluginID)
	if err != nil {
		return nil, errs.IO("host.secrets.list: " + err.Error())
	}
	out := make([]map[string]any, 0, len(metas))
	for _, it := range metas {
		row := map[string]any{"pluginId": it.PluginID, "key": it.Key, "set": true}
		if it.UpdatedAt != "" {
			row["updatedAt"] = it.UpdatedAt
		}
		out = append(out, row)
	}
	return out, nil
}

// HostSecretsSet 写入一条宿主管理的插件凭据；响应不回显 value。
func (m *Manager) HostSecretsSet(pluginID, key, value string) (map[string]any, *errs.Error) {
	if !pluginIDRe.MatchString(pluginID) {
		return nil, errs.InvalidParams("host.secrets.set: pluginId 非法")
	}
	if !secretKeyRe.MatchString(key) {
		return nil, errs.InvalidParams("host.secrets.set: key 非法（允许 A-Za-z0-9_.-，1..128）")
	}
	if strings.TrimSpace(value) == "" {
		return nil, errs.InvalidParams("host.secrets.set: 凭据值不能为空（删除请用 host.secrets.remove）")
	}
	st, e := m.hostSecretsStore()
	if e != nil {
		return nil, e
	}
	if err := st.Set(pluginID, key, value); err != nil {
		return nil, errs.IO("host.secrets.set: " + err.Error())
	}
	// 审计只落键名（§13.3）。
	m.log.Infof("host.secrets.set 审计：%s/%s", pluginID, key)
	return map[string]any{"pluginId": pluginID, "key": key, "set": true}, nil
}

// HostSecretsRemove 删除一条凭据（不存在视为成功；幂等）。
func (m *Manager) HostSecretsRemove(pluginID, key string) (map[string]any, *errs.Error) {
	if !pluginIDRe.MatchString(pluginID) {
		return nil, errs.InvalidParams("host.secrets.remove: pluginId 非法")
	}
	if !secretKeyRe.MatchString(key) {
		return nil, errs.InvalidParams("host.secrets.remove: key 非法")
	}
	st, e := m.hostSecretsStore()
	if e != nil {
		return nil, e
	}
	if err := st.Delete(pluginID, key); err != nil {
		return nil, errs.IO("host.secrets.remove: " + err.Error())
	}
	m.log.Infof("host.secrets.remove 审计：%s/%s", pluginID, key)
	return map[string]any{"pluginId": pluginID, "key": key, "set": false}, nil
}
