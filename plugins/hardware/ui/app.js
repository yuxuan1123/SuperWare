// app.js：硬件信息页（iframe 内，经 oct-frame 桥；§11.5）。
(function () {
  'use strict'
  const $ = (id) => document.getElementById(id)

  const fmtBytes = (n) => {
    n = Number(n) || 0
    const u = ['B', 'KB', 'MB', 'GB', 'TB']
    let i = 0
    while (n >= 1024 && i < u.length - 1) {
      n /= 1024
      i++
    }
    return n.toFixed(i === 0 ? 0 : 1) + ' ' + u[i]
  }

  async function main() {
    let oct
    try {
      oct = await octFrame.connect()
    } catch (e) {
      $('msg').textContent = 'oct-frame connect 失败：' + String((e && e.message) || e)
      return
    }
    const call = (method, params) =>
      oct.rpc('plugin.call', { pluginId: 'hardware', method, params })

    const setState = (text, on) => {
      $('stateTag').textContent = text
      $('stateTag').className = on ? 'tag tag-on' : 'tag tag-off'
    }

    const render = (s) => {
      const o = s.os || {}
      $('osOut').textContent =
        (o.name || '') + ' ' + (o.version || '') + (o.build ? ' (' + o.build + ')' : '') +
        '\n主机名: ' + (o.hostname || '') + '  架构: ' + (o.arch || '') +
        '\n开机时长: ' + Math.floor((o.uptimeSec || 0) / 3600) + ' 小时 ' +
        Math.floor(((o.uptimeSec || 0) % 3600) / 60) + ' 分钟'
      const c = s.cpu || {}
      $('cpuOut').textContent =
        'CPU: ' + (c.model || '未知') + '\n物理核: ' + (c.cores || 0) +
        '  逻辑核: ' + (c.logical || 0) + '  占用率: ' + (c.usagePercent || 0) + '%'
      const m = s.memory || {}
      $('memOut').textContent =
        '内存: ' + fmtBytes(m.usedBytes) + ' / ' + fmtBytes(m.totalBytes) +
        ' (' + (m.usedPercent || 0) + '%)'
      const ds = s.disks || []
      $('diskOut').textContent = ds.length
        ? ds.map((d) =>
            d.mount + '  ' + fmtBytes(d.totalBytes - d.freeBytes) + ' / ' +
            fmtBytes(d.totalBytes) + ' (' + (d.usedPercent || 0) + '%)').join('\n')
        : '（无磁盘信息）'
      const gs = s.gpu || []
      $('gpuOut').textContent = gs.length
        ? gs.map((g) => g.name + (g.memoryBytes ? '  ' + fmtBytes(g.memoryBytes) : '')).join('\n')
        : '（无 GPU 信息）'
      const ev = s.events || []
      $('evOut').textContent = ev.length
        ? ev.map((e) => '[' + (e.time || '') + '] ' + (e.level || '') + ' ' +
            (e.source || '') + '\n  ' + (e.message || '')).join('\n')
        : '（无系统报错日志）'
      const w = s.warnings || []
      $('msg').textContent = w.length ? '注意: ' + w.join('；') : '采集完成（' + (s.collectedAt || '') + '）'
    }

    const load = async () => {
      $('refresh').disabled = true
      setState('采集中', true)
      try {
        const s = await call('snapshot', {})
        render(s || {})
        setState('完成', true)
      } catch (e) {
        $('msg').textContent = '采集失败：' + String((e && e.message) || e)
        setState('失败', false)
      } finally {
        $('refresh').disabled = false
      }
    }

    $('refresh').addEventListener('click', load)
    load()
  }

  main()
})()
