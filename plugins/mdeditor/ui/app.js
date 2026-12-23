// app.js：MD 编辑器页（iframe 内，经 oct-frame 桥；§11.5）。
// Monaco 定制构建（ui/lib/monaco/，≤6MB）+ markdown-it 预览。
(function () {
  'use strict'
  const $ = (id) => document.getElementById(id)
  const CHUNK = 512 * 1024
  const MAX_LOAD = 16 * 1024 * 1024

  async function main() {
    let oct
    try {
      oct = await octFrame.connect()
    } catch (e) {
      $('msg').textContent = 'oct-frame connect 失败：' + String((e && e.message) || e)
      return
    }
    const call = (method, params) =>
      oct.rpc('plugin.call', { pluginId: 'mdeditor', method, params })

    const setState = (text, on) => {
      $('stateTag').textContent = text
      $('stateTag').className = on ? 'tag tag-on' : 'tag tag-off'
    }

    let curPath = ''
    let dirty = false
    const md = window.markdownit({ html: false, linkify: true, breaks: false })
    const editor = window.monaco.editor.create($('editor'), {
      value: '',
      language: 'markdown',
      theme: 'vs-dark',
      automaticLayout: true,
      minimap: { enabled: false },
      fontSize: 14,
      wordWrap: 'on',
      scrollBeyondLastLine: false,
    })
    editor.onDidChangeModelContent(() => {
      if (!dirty) {
        dirty = true
        setState('未保存', true)
      }
    })

    const renderList = (files, truncated) => {
      const box = $('fileList')
      if (!files.length) {
        box.innerHTML = '<span class="field-hint">该目录下没有 .md / .markdown 文件。</span>'
        return
      }
      box.innerHTML = ''
      for (const f of files) {
        const el = document.createElement('div')
        el.className = 'md-item' + (f.path === curPath ? ' active' : '')
        el.dataset.rel = f.path
        const t = document.createElement('div')
        t.className = 't'
        t.textContent = f.title
        const m = document.createElement('div')
        m.className = 'm'
        m.textContent = f.path + ' · ' + (f.words || 0) + '字'
        el.appendChild(t)
        el.appendChild(m)
        el.addEventListener('click', () => loadFile(f.path))
        box.appendChild(el)
      }
      if (truncated) {
        const hint = document.createElement('span')
        hint.className = 'field-hint'
        hint.textContent = '（文件较多，仅显示前 5000 条）'
        box.appendChild(hint)
      }
    }

    const loadList = async () => {
      try {
        const r = await call('list', {})
        $('root').value = (r && r.root) || ''
        renderList((r && r.files) || [], !!(r && r.truncated))
        $('msg').textContent = ((r && r.files && r.files.length) || 0) + ' 篇'
      } catch (e) {
        $('msg').textContent = '读取列表失败：' + String((e && e.message) || e)
      }
    }

    const readAll = async (rel) => {
      let offset = 0
      let size = 0
      let text = ''
      for (;;) {
        const r = await call('read', { path: rel, offset, limit: CHUNK })
        size = r.size || 0
        text += (r && r.content) || ''
        if (!r || r.done) break
        offset = r.nextOffset
        if (offset > MAX_LOAD) {
          throw new Error('文件超过 ' + (MAX_LOAD / 1024 / 1024) + 'MB，暂不支持在面板内打开')
        }
      }
      return { text, size }
    }

    const loadFile = async (rel) => {
      try {
        setState('读取中', true)
        const { text, size } = await readAll(rel)
        curPath = rel
        dirty = false
        editor.setValue(text)
        $('save').disabled = false
        $('togglePreview').disabled = false
        $('fileMeta').textContent = rel + ' · ' + size + ' 字节'
        $('preview').innerHTML = md.render(text)
        document.querySelectorAll('.md-item').forEach((el) => {
          el.classList.toggle('active', el.dataset.rel === rel)
        })
        setState('已打开', true)
      } catch (e) {
        $('msg').textContent = '打开失败：' + String((e && e.message) || e)
        setState('失败', false)
      }
    }

    const saveFile = async () => {
      if (!curPath) return
      const content = editor.getValue()
      try {
        setState('保存中', true)
        if (content.length <= CHUNK) {
          await call('write', { path: curPath, content })
        } else {
          let off = 0
          while (off < content.length) {
            const part = content.slice(off, off + CHUNK)
            const last = off + CHUNK >= content.length
            await call('write', { path: curPath, content: part, offset: off, final: last })
            off += part.length
          }
        }
        dirty = false
        $('preview').innerHTML = md.render(content)
        $('msg').textContent = '已保存（' + new Date().toLocaleTimeString() + '）'
        setState('已保存', true)
      } catch (e) {
        $('msg').textContent = '保存失败：' + String((e && e.message) || e)
        setState('失败', false)
      }
    }

    editor.addCommand(window.monaco.KeyMod.CtrlCmd | window.monaco.KeyCode.KeyS, saveFile)

    $('openRoot').addEventListener('click', async () => {
      const dir = $('root').value.trim()
      if (!dir) return
      try {
        await call('setroot', { dir })
        curPath = ''
        $('fileMeta').textContent = '未打开文件'
        await loadList()
      } catch (e) {
        $('msg').textContent = '打开目录失败：' + String((e && e.message) || e)
      }
    })
    $('save').addEventListener('click', saveFile)
    $('togglePreview').addEventListener('click', () => {
      const p = $('preview')
      p.classList.toggle('md-hidden')
      $('editor').classList.toggle('md-hidden')
      $('togglePreview').textContent = p.classList.contains('md-hidden') ? '预览' : '编辑'
    })

    try {
      const st = await call('state', {})
      if (st && st.root) {
        $('root').value = st.root
        await loadList()
      }
    } catch (e) {
      $('msg').textContent = String((e && e.message) || e)
    }
  }

  main()
})()
