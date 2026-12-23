// app.js：哈希校验页（iframe 内，经 oct-frame 桥；§11.5）。
(function () {
  'use strict'
  const $ = (id) => document.getElementById(id)
  let taskId = ''
  let timer = null

  async function main() {
    let oct
    try {
      oct = await octFrame.connect()
    } catch (e) {
      $('msg').textContent = 'oct-frame connect 失败：' + String((e && e.message) || e)
      return
    }
    const call = (method, params) =>
      oct.rpc('plugin.call', { pluginId: 'hashcheck', method, params })

    const setState = (text, on) => {
      $('stateTag').textContent = text
      $('stateTag').className = on ? 'tag tag-on' : 'tag tag-off'
    }

    const showResults = (r) => {
      const rows = (r && r.results) || []
      $('out').textContent = rows.length
        ? rows
            .map((x) =>
              x.error
                ? 'ERROR  ' + x.path + '  ' + x.error
                : x.hash + '  ' + x.path +
                  (x.match === undefined ? '' : x.match ? '  ✓' : '  ✗')
            )
            .join('\n')
        : JSON.stringify(r, null, 2)
    }

    const poll = () => {
      if (!taskId) return
      call('hashcheck.status', { taskId })
        .then((s) => {
          $('msg').textContent = '进度 ' + (s.done || 0) + '/' + (s.total || 0) + '（' + s.state + '）'
          showResults(s)
          if (s.state === 'running') {
            timer = setTimeout(poll, 300)
          } else {
            setState(s.state === 'done' ? '完成' : s.state, s.state === 'done')
          }
        })
        .catch((e) => {
          $('msg').textContent = '状态查询失败：' + String((e && e.message) || e)
        })
    }

    $('start').addEventListener('click', async () => {
      const paths = $('paths').value
        .split(/\r?\n/)
        .map((s) => s.trim())
        .filter(Boolean)
      if (!paths.length) return
      const expected = {}
      const exps = $('expect').value
        .split(/\r?\n/)
        .map((s) => s.trim())
        .filter(Boolean)
      paths.forEach((p, i) => {
        if (exps[i]) expected[p] = exps[i]
      })
      if (timer) clearTimeout(timer)
      setState('运行中', true)
      try {
        const r = await call('hashcheck.start', {
          paths,
          algorithm: $('algo').value,
          expected,
        })
        taskId = (r && r.taskId) || ''
        $('msg').textContent = '任务 ' + taskId + ' 已创建（' + (r && r.total) + ' 个文件）'
        poll()
      } catch (e) {
        setState('失败', false)
        $('msg').textContent = '启动失败：' + String((e && e.message) || e)
      }
    })

    $('cancel').addEventListener('click', async () => {
      if (!taskId) return
      try {
        const r = await call('hashcheck.cancel', { taskId })
        $('msg').textContent = r && r.cancelled ? '已请求取消' : '任务不在运行中'
      } catch (e) {
        $('msg').textContent = '取消失败：' + String((e && e.message) || e)
      }
    })

    $('export').addEventListener('click', async () => {
      if (!taskId) return
      try {
        const r = await call('hashcheck.export', { taskId, format: 'csv' })
        $('out').textContent = (r && r.content) || JSON.stringify(r, null, 2)
        $('msg').textContent = '已导出 CSV（' + ((r && r.bytes) || 0) + ' 字节）'
      } catch (e) {
        $('msg').textContent = '导出失败：' + String((e && e.message) || e)
      }
    })

    $('selftest').addEventListener('click', async () => {
      try {
        const r = await call('hashcheck.selftest', {})
        $('out').textContent = JSON.stringify(r, null, 2)
        setState(r && r.ok ? '自检通过' : '自检失败', !!(r && r.ok))
      } catch (e) {
        $('msg').textContent = '自检失败：' + String((e && e.message) || e)
      }
    })
  }

  main()
})()
