// sub_win.js：实时翻译工作台子窗（§12.3 方式 2 独立窗）。
// 与 result_win 同通道：octWin.rpc → 宿主 win:rpc → 内核白名单。
(function () {
  'use strict'
  const $ = (id) => document.getElementById(id)
  const call = (method, params) =>
    window.octWin.rpc('plugin.call', { pluginId: 'translate', method, params })

  async function poll() {
    try {
      const s = await call('translate.app.status', {})
      $('status').textContent = JSON.stringify(s, null, 2)
      const running = !!(s && s.running)
      $('stateTag').textContent = running ? (s.mode || 'running') : 'idle'
      $('stateTag').className = running ? 'tag tag-on' : 'tag tag-off'
    } catch (e) {
      $('stateTag').textContent = '状态读取失败'
      $('stateTag').className = 'tag tag-warn'
    }
  }

  $('toggle').addEventListener('click', () => call('translate.app.toggle', {}).then(poll))
  $('close').addEventListener('click', () => void window.octWin.close())
  poll()
  setInterval(poll, 2000)
})()
