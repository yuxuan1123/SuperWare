// BuiltinEntry：宿主内置入口页（U-2 拍板，2026-12-03）。
// app 未声明 manifest.ui 时（如 conversion），侧边栏点击不得白屏——
// 渲染本页：插件元信息 + 可调用命令列表（palette.list 过滤本插件，
// §12.5 同一命令注册表）+ 参数表单 + plugin.call 执行与结果回显。
// 样式全部走组件类/令牌，无散写数值。
import React, { useEffect, useState } from 'react'
import { Button, EmptyState, Field, FieldInput } from '../components'

interface EntryCommand {
  pluginId: string
  name: string
  desc?: string
  method: string
  params?: Array<{ name?: string; type?: string; needs?: string[] }>
}

export interface BuiltinEntryProps {
  pluginId: string
  pluginName?: string
}

export function BuiltinEntry({ pluginId, pluginName }: BuiltinEntryProps): React.JSX.Element {
  const [commands, setCommands] = useState<EntryCommand[]>([])
  const [sel, setSel] = useState<EntryCommand | null>(null)
  const [values, setValues] = useState<Record<string, string>>({})
  const [result, setResult] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)

  useEffect(() => {
    setCommands([])
    setSel(null)
    setResult(null)
    void window.octHost
      .palette.list()
      .then((v) => {
        const all = (Array.isArray(v) ? v : []) as EntryCommand[]
        setCommands(all.filter((c) => c.pluginId === pluginId))
      })
      .catch(() => setCommands([]))
  }, [pluginId])

  const run = async (): Promise<void> => {
    if (!sel) return
    const params: Record<string, unknown> = {}
    for (const p of sel.params ?? []) {
      if (p.name) params[p.name] = values[p.name] ?? ''
    }
    setBusy(true)
    setResult(null)
    try {
      const res = await window.octHost.rpc('plugin.call', {
        pluginId,
        method: sel.method,
        params,
      })
      setResult(JSON.stringify(res, null, 2))
    } catch (e) {
      setResult(`执行失败：${String((e as { message?: string })?.message ?? e)}`)
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="panel">
      <p className="welcome-text">
        宿主内置入口页：{pluginName ?? pluginId} 未声明 ui（kind=app 仍可点开，
        U-2 拍板口径），功能经此面调用。
      </p>
      {commands.length === 0 && <EmptyState message="该插件无可调用命令" />}
      <div className="col">
        {commands.map((c) => (
          <div key={`${c.name}-${c.method}`} className="card">
            <div className="row">
              <button
                type="button"
                className="btn btn-ghost"
                onClick={() => {
                  setSel(sel?.name === c.name ? null : c)
                  setValues({})
                  setResult(null)
                }}
              >
                {c.name}
              </button>
              {c.desc && <span className="welcome-text">{c.desc}</span>}
            </div>
            {sel?.name === c.name && (
              <div className="col">
                {(c.params ?? []).map((p) => (
                  <Field key={p.name} label={p.name} hint={p.needs?.length ? `needs: ${p.needs.join(', ')}` : p.type}>
                    <FieldInput
                      value={values[p.name ?? ''] ?? ''}
                      onChange={(e) => setValues({ ...values, [p.name ?? '']: e.target.value })}
                    />
                  </Field>
                ))}
                <div className="row">
                  <Button variant="primary" loading={busy} onClick={() => void run()}>
                    执行
                  </Button>
                </div>
                {result !== null && <pre className="code">{result}</pre>}
              </div>
            )}
          </div>
        ))}
      </div>
    </div>
  )
}
