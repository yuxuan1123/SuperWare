// Palette（§12.5 命令面板）：Ctrl+K 唤起（Esc 关闭）、搜索过滤、
// PaletteItem 列表、params 表单（§12.5 params[].needs 注入——本段上下文
// 提供者（选中文件）未落地，needs 非空时标注「无上下文」占位）。
// 执行：经宿主桥 rpc plugin.call（lazy 插件由内核 P1 按需拉起）。
import React, { useEffect, useState } from 'react'
import { PaletteItem, Field, FieldInput, Button } from '../components'

interface PaletteCommand {
  pluginId: string
  name: string
  desc?: string
  method: string
  params?: Array<{ name?: string; type?: string; needs?: string[] }>
}

export function Palette({ onClose }: { onClose: () => void }): React.JSX.Element {
  const [commands, setCommands] = useState<PaletteCommand[]>([])
  const [query, setQuery] = useState('')
  const [selected, setSelected] = useState<PaletteCommand | null>(null)
  const [values, setValues] = useState<Record<string, string>>({})
  const [done, setDone] = useState<string | null>(null)

  useEffect(() => {
    void window.octHost.palette.list().then((v) => {
      setCommands((Array.isArray(v) ? v : []) as PaletteCommand[])
    })
  }, [])

  useEffect(() => {
    const onKey = (e: KeyboardEvent): void => {
      if (e.key === 'Escape') onClose()
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [onClose])

  const q = query.trim().toLowerCase()
  const visible = q
    ? commands.filter((c) => c.name.toLowerCase().includes(q) || (c.desc ?? '').toLowerCase().includes(q))
    : commands

  const run = async (): Promise<void> => {
    if (!selected) return
    const params: Record<string, unknown> = {}
    for (const p of selected.params ?? []) {
      if (!p.name) continue
      params[p.name] = values[p.name] ?? ''
    }
    try {
      await window.octHost.rpc('plugin.call', {
        pluginId: selected.pluginId,
        method: selected.method,
        params,
      })
      setDone(`已执行 ${selected.name}`)
      setTimeout(onClose, 1200)
    } catch (e) {
      setDone(`执行失败：${String((e as { message?: string })?.message ?? e)}`)
    }
  }

  return (
    <>
      <div className="palette-mask" onClick={onClose} />
      <div className="palette-pop" role="dialog" aria-modal="true">
        <div className="palette-search">
          <FieldInput
            placeholder="搜索命令…"
            value={query}
            autoFocus
            onChange={(e) => {
              setQuery(e.target.value)
              setSelected(null)
            }}
          />
        </div>
        <div className="palette-list">
          {visible.map((c) => (
            <PaletteItem
              key={`${c.pluginId}/${c.name}`}
              command={c.name}
              pluginId={c.pluginId}
              shortcut={c.desc}
              onSelect={() => {
                setSelected(c)
                setValues({})
                setDone(null)
              }}
            />
          ))}
          {visible.length === 0 && <p className="welcome-text">无匹配命令</p>}
        </div>
        {selected && (
          <div className="palette-params">
            {(selected.params ?? []).map((p) => (
              <Field key={p.name} label={p.name} hint={p.needs?.length ? `needs: ${p.needs.join(', ')}（本段无选中文件上下文）` : p.type}>
                <FieldInput
                  value={values[p.name ?? ''] ?? ''}
                  onChange={(e) => setValues({ ...values, [p.name ?? '']: e.target.value })}
                />
              </Field>
            ))}
            <div className="palette-actions">
              <Button variant="ghost" onClick={onClose}>
                取消
              </Button>
              <Button variant="primary" onClick={() => void run()}>
                执行
              </Button>
            </div>
            {done && <p className="welcome-text">{done}</p>}
          </div>
        )}
      </div>
    </>
  )
}
