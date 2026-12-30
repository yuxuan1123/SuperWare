// sel.js：翻译选区 overlay 页。
// 标准桥协议（§12.3 方式 3）：overlay preload 注入 window.octOverlay.bridge。
// M6 A1：宿主按插件归属转发内核事件（oct.on 订阅自身插件事件）；选区阶段
// 经 window.octOverlay.setInteractive(true) 关闭鼠标穿透以接收真实拖拽，
// select/result/reset/取消/关窗立即恢复固定穿透（宿主侧亦有关闭兜底）。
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
      oct.rpc('plugin.call', { pluginId: 'translate_overlay', method, params })
      .then((r) => (r && r.result !== undefined ? r.result : r))

    // 鼠标模式：仅在选区阶段交互（false=固定穿透）。
    let interactive = null
    function setInteractive(on) {
      const want = !!on
      if (interactive === want) return
      interactive = want
      if (window.octOverlay && typeof window.octOverlay.setInteractive === 'function') {
        window.octOverlay.setInteractive(want).catch(() => {})
      }
    }
    oct.on('translate.select.begin', () => setInteractive(true))
    oct.on('translate.select', () => setInteractive(false))
    oct.on('translate.select.reset', () => setInteractive(false))

    let dragging = false
    let start = null
    const layer = $('layer')
    const sel = $('sel')

    function draw(rect) {
      sel.style.display = 'block'
      sel.style.left = rect.x + 'px'
      sel.style.top = rect.y + 'px'
      sel.style.width = rect.w + 'px'
      sel.style.height = rect.h + 'px'
    }

    function render(st) {
      if (!st) return
      if (st.phase === 'idle') {
        setInteractive(false)
        sel.style.display = 'none'
        $('panel').style.display = 'none'
        $('hint').textContent = '翻译选区（空闲）'
        return
      }
      if (st.phase === 'selecting') {
        setInteractive(true)
        $('hint').textContent = '拖拽框选要翻译的区域'
        $('panel').style.display = 'none'
        return
      }
      // result 阶段：选区已结束，恢复固定穿透。
      setInteractive(false)
      if (st.rect) draw(st.rect)
      $('panel').style.display = 'block'
      $('hint').textContent = '已框选区域（等待采集/翻译结果）'
      $('out').textContent = st.error
        ? '错误：' + st.error
        : st.translation || st.text || '（等待翻译结果…）'
    }

    layer.addEventListener('mousedown', (e) => {
      dragging = true
      start = { x: e.clientX, y: e.clientY }
    })
    layer.addEventListener('mousemove', (e) => {
      if (!dragging || !start) return
      const rect = {
        x: Math.min(start.x, e.clientX),
        y: Math.min(start.y, e.clientY),
        w: Math.abs(e.clientX - start.x),
        h: Math.abs(e.clientY - start.y),
      }
      draw(rect)
    })
    layer.addEventListener('mouseup', async (e) => {
      if (!dragging || !start) return
      dragging = false
      const rect = {
        x: Math.min(start.x, e.clientX),
        y: Math.min(start.y, e.clientY),
        w: Math.abs(e.clientX - start.x),
        h: Math.abs(e.clientY - start.y),
      }
      start = null
      if (rect.w < 4 || rect.h < 4) return
      setInteractive(false)
      try {
        render(await call('select', { rect }))
      } catch (err) {
        $('out').textContent = '选区失败：' + String((err && err.message) || err)
      }
    })

    await call('begin', {}).catch(() => {})
    async function poll() {
      try {
        render(await call('state', {}))
      } catch (e) {
        /* 单次轮询失败不打断 */
      }
    }
    await poll()
    setInterval(poll, 200)
  }

  main()
})()
