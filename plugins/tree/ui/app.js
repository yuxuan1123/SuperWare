// app.js：目录树页（iframe 内，经 oct-frame 桥；§11.5）。
(function () {
  'use strict'
  const $ = (id) => document.getElementById(id)

  async function main() {
    let oct
    try {
      oct = await octFrame.connect()
    } catch (e) {
      $('msg').textContent = 'oct-frame connect 失败：' + String((e && e.message) || e)
      return
    }
    const call = (method, params) =>
      oct.rpc('plugin.call', { pluginId: 'tree', method, params })

    const setState = (text, on) => {
      $('stateTag').textContent = text
      $('stateTag').className = on ? 'tag tag-on' : 'tag tag-off'
    }

    $('scan').addEventListener('click', async () => {
      const root = $('root').value.trim()
      if (!root) return
      $('scan').disabled = true
      setState('扫描中', true)
      try {
        const r = await call('scan', {
          root,
          maxDepth: Number($('depth').value) || 4,
          maxEntries: Number($('entries').value) || 2000,
        })
        $('out').textContent = (r && r.text) || ''
        $('msg').textContent =
          '条目 ' + ((r && r.entries) || 0) + '（目录 ' + ((r && r.dirs) || 0) +
          ' / 文件 ' + ((r && r.files) || 0) + '）'
        setState('完成', true)
      } catch (e) {
        $('out').textContent = '扫描失败：' + String((e && e.message) || e)
        setState('失败', false)
      } finally {
        $('scan').disabled = false
      }
    })

    $('preview').addEventListener('click', async () => {
      const root = $('root').value.trim()
      const rel = $('rel').value.trim()
      if (!root || !rel) return
      try {
        const r = await call('preview', { root, path: rel })
        $('previewOut').textContent = (r && r.content) || ''
        $('previewMeta').textContent =
          (r && r.truncated ? '已截断预览（原 ' + r.bytes + ' 字节）' : (r && r.bytes) + ' 字节')
      } catch (e) {
        $('previewOut').textContent = ''
        $('previewMeta').textContent = '预览失败：' + String((e && e.message) || e)
      }
    })
  }

  main()
})()
