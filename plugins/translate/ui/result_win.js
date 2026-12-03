// result_win.js：屏幕翻译结果子窗（§12.3 方式 2 独立窗）。
// 子窗无 iframe 会话：经 octWin.rpc（win.js preload）走宿主 win:rpc 通道，
// pluginId 由宿主注入；轮询 translate.app.last_result 回读。
(function () {
  'use strict'
  const $ = (id) => document.getElementById(id)
  const call = (method, params) =>
    window.octWin.rpc('plugin.call', { pluginId: 'translate', method, params })

  let lastShown = ''

  async function poll() {
    try {
      const r = await call('translate.app.last_result', {})
      if (!r) return
      const src = r.text || ''
      const dst = r.translated || (r.error ? '失败：' + String(r.error) : '')
      if (src || dst) {
        const key = src + '|' + dst
        if (key !== lastShown) {
          lastShown = key
          $('srcText').textContent = src || '（无识别文本）'
          $('dstText').textContent = dst || '（无译文）'
          $('meta').textContent = r.ok
            ? 'provider：' + ((r.provider || '?') + ' · mode：' + (r.mode || '?'))
            : '阶段：' + (r.stage || '?') + '（tried: ' + JSON.stringify(r.tried || []) + '）'
          $('stateTag').textContent = r.ok ? '有结果' : '失败'
          $('stateTag').className = r.ok ? 'tag tag-on' : 'tag tag-warn'
        }
      }
    } catch (e) {
      $('stateTag').textContent = '读取失败'
      $('stateTag').className = 'tag tag-warn'
    }
  }

  $('copy').addEventListener('click', () => {
    const t = $('dstText').textContent
    if (t) void window.octWin.copyText(t)
  })
  $('close').addEventListener('click', () => void window.octWin.close())
  poll()
  setInterval(poll, 1500)
})()
