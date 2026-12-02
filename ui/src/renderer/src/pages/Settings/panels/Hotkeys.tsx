// L 热键（§12.4）：查看/编辑插件热键、冲突检测（§12.5 E_HOTKEY_CONFLICT
// 冲突项标红，F 段接线 store.hotkeyConflicts）。
// M4 G 段：数据源 = plugin.contracts（hotkeys 声明）；编辑 = octHost.hotkeys.set
// （主进程 hotkeys.set RPC + 重载 globalShortcut + 冲突广播）；重置 = combo 置空
// （内核删除覆盖，回到 manifest 声明）。
import React, { useEffect, useState } from 'react'
import { SettingsSection, SettingsRow, Field, FieldInput, FieldSelect, Button, EmptyState, Tag } from '../../../components'
import { useKernelStore } from '../../../store/kernel'

interface PluginSummary {
  id?: string
  name?: string
}

interface HotkeyDecl {
  id?: string
  combo?: string
  method?: string
  window?: { page?: string }
  desc?: string
}

export function Hotkeys(): React.JSX.Element {
  const plugins = useKernelStore((s) => s.plugins) as PluginSummary[]
  const conflicts = useKernelStore((s) => s.hotkeyConflicts)
  const setConflicts = useKernelStore((s) => s.setHotkeyConflicts)
  const [sel, setSel] = useState('')
  const [keys, setKeys] = useState<HotkeyDecl[] | null>(null)
  const [edits, setEdits] = useState<Record<string, string>>({})
  const [notice, setNotice] = useState('')

  useEffect(() => {
    setKeys(null)
    setEdits({})
    setNotice('')
    if (!sel) return
    void window.octHost
      .rpc('plugin.contracts', { pluginId: sel })
      .then((res) => {
        const co = res as { hotkeys?: HotkeyDecl[] } | null
        setKeys(Array.isArray(co?.hotkeys) ? co.hotkeys : [])
      })
      .catch(() => setKeys([]))
  }, [sel])

  const conflictOf = (hk: HotkeyDecl): string | null => {
    const c = conflicts.find((x) => x.pluginId === sel && (x.hotkeyId === (hk.id ?? '') || x.combo === hk.combo))
    return c ? c.reason : null
  }

  const save = async (hk: HotkeyDecl): Promise<void> => {
    const combo = edits[hk.id ?? ''] ?? hk.combo ?? ''
    setNotice('')
    try {
      const r = (await window.octHost.hotkeys.set(sel, hk.id ?? '', combo)) as {
        ok?: boolean
        conflict?: { reason?: string } | null
        conflicts?: unknown[]
      }
      if (r?.ok) {
        setNotice(`已保存：${hk.id ?? ''} → ${combo === '' ? '恢复默认' : combo}`)
      } else {
        setNotice(`保存被拒：${r?.conflict?.reason ?? '冲突/注册失败'}（E_HOTKEY_CONFLICT）`)
      }
      setConflicts((r?.conflicts ?? []) as never[])
    } catch {
      setNotice('保存失败（RPC 错误）')
    }
  }

  return (
    <SettingsSection title="热键">
      <SettingsRow name="选择插件">
        <Field>
          <FieldSelect value={sel} onChange={(e) => setSel(e.target.value)}>
            <option value="">— 选择插件 —</option>
            {plugins.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name ?? p.id}
              </option>
            ))}
          </FieldSelect>
        </Field>
      </SettingsRow>
      {notice && (
        <SettingsRow name="编辑结果">
          <span className="welcome-text">{notice}</span>
        </SettingsRow>
      )}
      {sel && keys && keys.length === 0 && (
        <EmptyState message="该插件未声明热键（manifest.hotkeys）" />
      )}
      {sel &&
        keys &&
        keys.length > 0 &&
        keys.map((k) => {
          const conflict = conflictOf(k)
          return (
            <SettingsRow
              key={`${k.combo}-${k.method ?? ''}`}
              name={k.combo ?? '—'}
              desc={`绑定：${k.method ?? k.window?.page ?? '未声明'}${conflict ? '（冲突）' : ''}`}
            >
              <Field>
                <FieldInput
                  value={edits[k.id ?? ''] ?? k.combo ?? ''}
                  placeholder={k.combo ?? '组合键'}
                  onChange={(e) => setEdits({ ...edits, [k.id ?? '']: e.target.value })}
                />
                <Button variant="mini" onClick={() => void save(k)}>
                  保存
                </Button>
                <Button
                  variant="mini"
                  onClick={() => void window.octHost.hotkeys.set(sel, k.id ?? '', '').then(() => setNotice('已恢复默认'))}
                >
                  恢复默认
                </Button>
              </Field>
              {conflict ? (
                <Tag variant="warn">冲突：{conflict}</Tag>
              ) : (
                <Tag variant="done">无冲突</Tag>
              )}
            </SettingsRow>
          )
        })}
    </SettingsSection>
  )
}
