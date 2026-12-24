// app.js：剪贴板同步面板（iframe 内，经 oct-frame 桥；§11.5）。
(function () {
  'use strict'
  const $ = (id) => document.getElementById(id)

  async function main() {
    let oct
    try {
      oct = await octFrame.connect()
    } catch (e) {
      $('err').textContent = 'oct-frame connect 失败：' + String((e && e.message) || e)
      return
    }
    const call = (method, params) =>
      oct.rpc('plugin.call', { pluginId: 'sync', method, params })
        .then((r) => (r && r.result !== undefined ? r.result : r))

    async function loadState() {
      try {
        const st = await call('state', {})
        $('summary').textContent =
          '引擎：' + (st.engine || '—') +
          '（宿主主进程 ' + (st.engineModule || '—') + '）· 事件：' + (st.event || '—') +
          ' · 权限：' + ((st.permissions && st.permissions.length) || 0) + ' 位'
        if (st.settings) {
          $('interval').value = st.settings.intervalMs || 3000
          $('device').value = st.settings.deviceName || ''
        }
      } catch (e) {
        $('err').textContent = '状态读取失败：' + String((e && e.message) || e)
      }
    }

    $('check').addEventListener('click', async () => {
      try {
        const r = await call('validate', {
          intervalMs: Number($('interval').value) || 0,
          deviceName: $('device').value,
        })
        const n = (r && r.normalized) || {}
        $('msg').textContent =
          '校验通过：间隔 ' + n.intervalMs + 'ms · 设备 ' + (n.deviceName || '（未命名）') +
          ' · 单条上限 ' + n.maxTextBytes + ' 字节'
        $('err').textContent = ''
      } catch (e) {
        $('err').textContent = '校验失败：' + String((e && e.message) || e)
      }
    })

    await loadState()
  }

  main()
})()
