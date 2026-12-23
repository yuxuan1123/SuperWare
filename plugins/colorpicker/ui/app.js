// app.js：取色器面板（iframe 内，经 oct-frame 桥；§11.5）。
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
      oct.rpc('plugin.call', { pluginId: 'colorpicker', method, params })
      .then((r) => (r && r.result !== undefined ? r.result : r))

    const setTag = (text, on) => {
      $('stateTag').textContent = text
      $('stateTag').className = on ? 'tag tag-on' : 'tag tag-off'
    }

    function render(st) {
      if (!st) return
      const hex = st.lastColor || '#000000'
      $('curHex').textContent = hex
      $('swatch').style.background = /^#[0-9a-f]{6}$/i.test(hex) ? hex : 'var(--paper-2)'
      setTag(st.picking ? '取色中' : '空闲', !!st.picking)
      const box = $('history')
      box.textContent = ''
      ;(st.colors || []).forEach((c) => {
        const chip = document.createElement('button')
        chip.type = 'button'
        chip.className = 'btn btn-ghost'
        chip.textContent = c.hex
        chip.style.borderLeft = '14px solid ' + c.hex
        chip.addEventListener('click', () => {
          try { navigator.clipboard.writeText(c.hex) } catch (e) {}
          $('msg').textContent = '已复制 ' + c.hex
        })
        box.appendChild(chip)
      })
    }

    async function refresh() {
      try {
        render(await call('state', {}))
      } catch (e) {
        $('msg').textContent = '读取状态失败：' + String((e && e.message) || e)
      }
    }

    $('start').addEventListener('click', async () => {
      try {
        const r = await call('pick.start', {})
        $('msg').textContent = r.ok ? '已进入取色模式：右键取色，双击右键 / Esc 退出' : '启动失败'
        await refresh()
      } catch (e) {
        $('msg').textContent = '启动失败：' + String((e && e.message) || e)
      }
    })
    $('stop').addEventListener('click', async () => {
      try {
        await call('pick.stop', {})
        $('msg').textContent = '已退出取色模式'
        await refresh()
      } catch (e) {
        $('msg').textContent = '停止失败：' + String((e && e.message) || e)
      }
    })
    $('clear').addEventListener('click', async () => {
      try {
        await call('history.clear', {})
        await refresh()
      } catch (e) {
        $('msg').textContent = '清空失败：' + String((e && e.message) || e)
      }
    })

    await refresh()
    setInterval(refresh, 1500)
  }

  main()
})()
