// overlay.js：取色放大镜 overlay 页。
// 标准桥协议（§12.3 方式 3）：overlay preload 注入 window.octOverlay.bridge，
// 经 oct-frame connect({injected}) 走与普通插件页完全相同的 rpc 白名单/审计链路。
(function () {
  'use strict'
  const $ = (id) => document.getElementById(id)

  async function main() {
    if (!window.octOverlay || !window.octOverlay.bridge) {
      $('hint').textContent = '未在 overlay 宿主中运行（缺少注入桥）'
      return
    }
    let oct
    try {
      oct = await octFrame.connect({ injected: window.octOverlay.bridge })
    } catch (e) {
      $('hint').textContent = '桥连接失败：' + String((e && e.message) || e)
      return
    }
    const call = (method, params) =>
      oct.rpc('plugin.call', { pluginId: 'colorpicker_overlay', method, params })
      .then((r) => (r && r.result !== undefined ? r.result : r))

    function render(st) {
      if (!st || !st.hex) return
      const mag = $('mag')
      mag.style.display = 'block'
      $('sw').style.background = st.hex
      $('hex').textContent = st.hex
      $('rgb').textContent = (st.rgb || []).join(',')
      const x = Math.min(Math.max((st.x || 0) + 24, 8), window.innerWidth - 200)
      const y = Math.min(Math.max((st.y || 0) + 24, 8), window.innerHeight - 130)
      mag.style.left = x + 'px'
      mag.style.top = y + 'px'
    }

    async function poll() {
      try {
        render(await call('state', {}))
      } catch (e) {
        /* 单次轮询失败不打断 */
      }
    }

    await poll()
    setInterval(poll, 120)
  }

  main()
})()
