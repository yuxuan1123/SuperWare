// app.js：浏览器面板页（iframe 内，经 oct-frame 桥；§11.5）。
(function () {
  'use strict'
  const $ = (id) => document.getElementById(id)
  let lastTaskId = ''

  async function main() {
    let oct
    try {
      oct = await octFrame.connect()
    } catch (e) {
      $('msg').textContent = 'oct-frame connect 失败：' + String((e && e.message) || e)
      return
    }
    const call = (method, params) =>
      oct.rpc('plugin.call', { pluginId: 'browser', method, params })

    const setState = (text, on) => {
      $('stateTag').textContent = text
      $('stateTag').className = on ? 'tag tag-on' : 'tag tag-off'
    }

    $('openPanel').addEventListener('click', async () => {
      try {
        await call('shell', {})
        setState('已请求面板', true)
      } catch (e) {
        $('msg').textContent = '打开面板失败：' + String((e && e.message) || e)
      }
    })

    $('browse').addEventListener('click', async () => {
      const url = $('url').value.trim()
      if (!url) return
      try {
        const r = await call('browse', { url, activate: !$('bg').checked })
        lastTaskId = (r && r.taskId) || ''
        setState('已打开标签', true)
        $('msg').textContent = '已请求打开：' + url + (lastTaskId ? '（' + lastTaskId + '）' : '')
      } catch (e) {
        setState('失败', false)
        $('msg').textContent = '打开失败：' + String((e && e.message) || e)
      }
    })

    $('closeLast').addEventListener('click', async () => {
      if (!lastTaskId) {
        $('msg').textContent = '还没有由本页打开的标签'
        return
      }
      try {
        await call('closeTab', { taskId: lastTaskId })
        $('msg').textContent = '已请求关闭：' + lastTaskId
        lastTaskId = ''
      } catch (e) {
        $('msg').textContent = '关闭失败：' + String((e && e.message) || e)
      }
    })
  }

  main()
})()
