// app.js：座位查询面板（iframe 内，经 oct-frame 桥；§11.5）。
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
      oct.rpc('plugin.call', { pluginId: 'seat-query', method, params })
      .then((r) => (r && r.result !== undefined ? r.result : r))

    function fmtTime(unix) {
      if (!unix) return '—'
      const d = new Date(unix * 1000)
      return d.toLocaleString()
    }

    function showErr(e) {
      $('err').textContent = '错误：' + String((e && e.message) || e)
    }

    function renderState(st) {
      const info = (st && st.info) || {}
      $('status').textContent =
        '上次刷新：' + fmtTime(st.updatedAt) +
        ' · 下次刷新：' + fmtTime(st.nextRefresh) +
        ' · 间隔：' + (st.refreshMinutes || 60) + ' 分钟' +
        (st.refreshing ? ' · 刷新中…' : '')
      const floors = info.floors || {}
      const parts = Object.keys(floors).sort().map((k) => {
        const f = floors[k] || {}
        return k + '（' + (f.cells || 0) + ' 格 / ' + (f.merges || 0) + ' 合并）'
      })
      $('floors').textContent = parts.length ? parts.join(' · ') : '尚无缓存数据'
      $('err').textContent = info.lastError ? '最近错误：' + info.lastError : ''
    }

    function renderMatches(res) {
      const ul = $('matches')
      ul.textContent = ''
      const list = (res && res.matches) || []
      if (!list.length) {
        const li = document.createElement('li')
        li.className = 'field-hint'
        li.textContent = '无匹配项'
        ul.appendChild(li)
        return
      }
      list.slice(0, 100).forEach((m) => {
        const li = document.createElement('li')
        li.style.cssText = 'padding:4px 0'
        li.textContent = '[' + (m.floor || '?') + '] ' + (m.a1 || '') + ' ' + (m.value || '')
        ul.appendChild(li)
      })
    }

    async function loadState() {
      try {
        renderState(await call('state', {}))
      } catch (e) {
        showErr(e)
      }
    }

    async function doSearch() {
      const kw = $('keyword').value.trim()
      if (!kw) return
      try {
        renderMatches(await call('query', { keyword: kw }))
      } catch (e) {
        showErr(e)
      }
    }

    $('refresh').addEventListener('click', async () => {
      $('err').textContent = ''
      $('status').textContent = '正在从飞书导出并解析…'
      try {
        renderState(await call('refresh', {}))
      } catch (e) {
        showErr(e)
        loadState()
      }
    })
    $('search').addEventListener('click', doSearch)
    $('keyword').addEventListener('keydown', (ev) => {
      if (ev.key === 'Enter') doSearch()
    })

    loadState()
    setInterval(loadState, 5000)
  }

  main()
})()
