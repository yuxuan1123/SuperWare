// A 依赖源（§12.4）：镜像 index、缓存目录、UV_CACHE_DIR。
// 读写经 octHost.settings（主进程 settings.ts；内核 settings RPC 落地前为
// 内存过渡面，PROBLEMS.md 登记）。
import React, { useEffect, useState } from 'react'
import { SettingsSection, SettingsRow, Field, FieldInput, Button } from '../../../components'

export function Deps(): React.JSX.Element {
  const [index, setIndex] = useState('')
  const [cacheDir, setCacheDir] = useState('')
  const [uvCache, setUvCache] = useState('')
  const [saved, setSaved] = useState(false)
  useEffect(() => {
    void window.octHost.settings.get('mirrorIndex').then((v) => setIndex(String(v ?? '')))
    void window.octHost.settings.get('mirrorCacheDir').then((v) => setCacheDir(String(v ?? '')))
    void window.octHost.settings.get('uvCacheDir').then((v) => setUvCache(String(v ?? '')))
  }, [])
  const save = (): void => {
    void window.octHost.settings.set('mirrorIndex', index)
    void window.octHost.settings.set('mirrorCacheDir', cacheDir)
    void window.octHost.settings.set('uvCacheDir', uvCache)
    setSaved(true)
  }
  return (
    <SettingsSection title="依赖源">
      <SettingsRow name="镜像 index" desc="npm/pypi 依赖下载的镜像源">
        <Field>
          <FieldInput value={index} onChange={(e) => setIndex(e.target.value)} />
        </Field>
      </SettingsRow>
      <SettingsRow name="缓存目录" desc="依赖缓存位置（空 = 默认）">
        <Field>
          <FieldInput value={cacheDir} onChange={(e) => setCacheDir(e.target.value)} />
        </Field>
      </SettingsRow>
      <SettingsRow name="UV_CACHE_DIR" desc="uv 缓存目录（Python 插件）">
        <Field>
          <FieldInput value={uvCache} onChange={(e) => setUvCache(e.target.value)} />
        </Field>
      </SettingsRow>
      <SettingsRow name="保存">
        <Button variant="primary" onClick={save}>
          保存
        </Button>
        {saved && <span className="welcome-text">已保存（内存过渡面）</span>}
      </SettingsRow>
    </SettingsSection>
  )
}
