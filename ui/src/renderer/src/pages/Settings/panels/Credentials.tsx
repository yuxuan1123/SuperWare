// M 凭据（M6 A2 / E1）：宿主专属 RPC host.secrets.list/set/remove。
// 只展示键名/是否已设置；值以密码框输入、提交后清空、响应不回显；
// 插件面/iframe/overlay 无法调用这些方法（bridge.ts 面隔离）。
import React, { useCallback, useEffect, useState } from 'react'
import { SettingsSection, SettingsRow, Field, FieldInput, Tag, Button } from '../../../components'

interface CredRow {
  pluginId: string
  key: string
  set: boolean
  updatedAt?: string
}

export function Credentials(): React.JSX.Element {
  const [rows, setRows] = useState<CredRow[]>([])
  const [pluginId, setPluginId] = useState('')
  const [key, setKey] = useState('')
  const [value, setValue] = useState('')
  const [notice, setNotice] = useState('')
  const [busy, setBusy] = useState(false)

  const load = useCallback(async (): Promise<void> => {
    try {
      const res = (await window.octHost.rpc('host.secrets.list', {})) as unknown
      const list = Array.isArray(res) ? res : ((res as { result?: unknown })?.result ?? [])
      setRows(Array.isArray(list) ? (list as CredRow[]) : [])
    } catch (err) {
      setNotice(`读取失败：${(err as { message?: string })?.message ?? String(err)}`)
    }
  }, [])

  useEffect(() => {
    void load()
  }, [load])

  const save = async (): Promise<void> => {
    const pid = pluginId.trim()
    const k = key.trim()
    if (!pid || !k || value.length === 0) {
      setNotice('请填写插件 ID、键名与凭据值（值不会回显）')
      return
    }
    setBusy(true)
    setNotice('')
    try {
      await window.octHost.rpc('host.secrets.set', { pluginId: pid, key: k, value })
      // 明文不留在页面状态/提示中。
      setValue('')
      setNotice(`已保存：${pid}/${k}（值不回显）`)
      await load()
    } catch (err) {
      setNotice(`保存失败：${(err as { message?: string })?.message ?? String(err)}`)
    } finally {
      setBusy(false)
    }
  }

  const remove = async (row: CredRow): Promise<void> => {
    setBusy(true)
    setNotice('')
    try {
      await window.octHost.rpc('host.secrets.remove', { pluginId: row.pluginId, key: row.key })
      setNotice(`已删除：${row.pluginId}/${row.key}`)
      await load()
    } catch (err) {
      setNotice(`删除失败：${(err as { message?: string })?.message ?? String(err)}`)
    } finally {
      setBusy(false)
    }
  }

  return (
    <SettingsSection title="凭据">
      <SettingsRow
        name="凭据列表"
        desc="只显示键名与是否已设置；明文仅存储于内核密钥库，界面/响应/审计不回显"
      >
        <table className="health-table">
          <thead>
            <tr>
              <th>插件</th>
              <th>键名</th>
              <th>是否已设置</th>
              <th>操作</th>
            </tr>
          </thead>
          <tbody>
            {rows.length === 0 ? (
              <tr>
                <td colSpan={4}>（尚未设置任何凭据）</td>
              </tr>
            ) : (
              rows.map((r) => (
                <tr key={`${r.pluginId}/${r.key}`}>
                  <td>{r.pluginId}</td>
                  <td>{r.key}</td>
                  <td>
                    <Tag variant={r.set ? 'on' : 'off'}>{r.set ? '已设置' : '未设置'}</Tag>
                  </td>
                  <td>
                    <Button variant="mini" disabled={busy} onClick={() => void remove(r)}>
                      删除
                    </Button>
                  </td>
                </tr>
              ))
            )}
          </tbody>
        </table>
      </SettingsRow>
      <SettingsRow name="设置凭据" desc="写入后输入框清空；任何响应/日志/审计都不包含明文">
        <Field>
          <FieldInput
            placeholder="插件 ID（如 home）"
            value={pluginId}
            onChange={(e) => setPluginId(e.target.value)}
          />
        </Field>
        <Field>
          <FieldInput
            placeholder="键名（如 CHECKIN_TOKEN）"
            value={key}
            onChange={(e) => setKey(e.target.value)}
          />
        </Field>
        <Field>
          <FieldInput
            type="password"
            autoComplete="off"
            placeholder="凭据值（不回显）"
            value={value}
            onChange={(e) => setValue(e.target.value)}
          />
        </Field>
        <Button variant="primary" disabled={busy} onClick={() => void save()}>
          设置
        </Button>
        <Button variant="mini" disabled={busy} onClick={() => void load()}>
          刷新
        </Button>
      </SettingsRow>
      {notice && (
        <SettingsRow name="操作结果">
          <span className="welcome-text">{notice}</span>
        </SettingsRow>
      )}
    </SettingsSection>
  )
}
