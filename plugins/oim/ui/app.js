// app.js：OCT 输入法面板（iframe 内，经 oct-frame 桥；§11.5）。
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
      oct.rpc('plugin.call', { pluginId: 'oim', method, params })
        .then((r) => (r && r.result !== undefined ? r.result : r))

    function setTag(text, on) {
      $('stateTag').textContent = text
      $('stateTag').className = on ? 'tag tag-on' : 'tag tag-off'
    }

    async function loadState() {
      try {
        const st = await call('state', {})
        setTag(st.connected ? '已连接' : '未连接', !!st.connected)
        $('summary').textContent =
          'broker：' + (st.brokerAddr || '—') +
          ' · 上行事件：' + (st.events || 0) +
          (st.lastError ? ' · 最近错误：' + st.lastError : '')
        $('err').textContent = ''
      } catch (e) {
        $('err').textContent = '状态读取失败：' + String((e && e.message) || e)
      }
    }

    $('query').addEventListener('click', async () => {
      const input = $('input').value.trim()
      if (!input) return
      try {
        const r = await call('candidates', { input })
        const ul = $('cands')
        ul.textContent = ''
        const list = (r && r.candidates) || []
        if (!list.length) {
          const li = document.createElement('li')
          li.className = 'field-hint'
          li.textContent = '无候选'
          ul.appendChild(li)
          return
        }
        list.forEach((c, i) => {
          const li = document.createElement('li')
          li.style.cssText = 'padding:4px 0'
          li.textContent = (i + 1) + '. ' + (typeof c === 'string' ? c : (c.word || ''))
          ul.appendChild(li)
        })
      } catch (e) {
        $('err').textContent = '候选查询失败：' + String((e && e.message) || e)
      }
    })

    $('refresh').addEventListener('click', loadState)
    await loadState()
  }

  main()
})()
