// app.js：首页面板（iframe 内，经 oct-frame 桥；§11.5）。
(function () {
  'use strict'
  const $ = (id) => document.getElementById(id)

  async function main() {
    let oct
    try {
      oct = await octFrame.connect()
    } catch (e) {
      $('opsMsg').textContent = 'oct-frame connect 失败：' + String((e && e.message) || e)
      return
    }
    const call = (method, params) =>
      oct.rpc('plugin.call', { pluginId: 'home', method, params })
      .then((r) => (r && r.result !== undefined ? r.result : r))

    const setTag = (text, on) => {
      $('stateTag').textContent = text
      $('stateTag').className = on ? 'tag tag-on' : 'tag tag-off'
    }

    function renderClockin(c) {
      if (!c) return
      $('clockinTitle').textContent = (c.title || '—') + (c.configured ? '' : '（未配置）')
      $('clockinPlan').textContent = c.plan_label || ''
      const parts = []
      parts.push('上午：' + (c.am_done ? (c.am_time || '已打卡') : '未打卡'))
      parts.push('下午：' + (c.pm_done ? (c.pm_time || '已打卡') : '未打卡'))
      if (c.synced_at) parts.push('同步于 ' + c.synced_at)
      $('clockinTimes').textContent = parts.join(' · ')
      $('clockinErr').textContent = c.error ? '错误：' + c.error : ''
    }

    function renderTasks(list) {
      const ul = $('tasks')
      ul.textContent = ''
      ;(list || []).forEach((t) => {
        const li = document.createElement('li')
        li.style.cssText = 'display:flex;gap:8px;align-items:center;padding:4px 0'
        const cb = document.createElement('input')
        cb.type = 'checkbox'
        cb.checked = !!t.done
        cb.addEventListener('change', () =>
          call('task.toggle', { id: t.id, done: cb.checked }).then(loadState).catch(showErr))
        const span = document.createElement('span')
        span.textContent = t.text
        if (t.done) span.style.textDecoration = 'line-through'
        const del = document.createElement('button')
        del.type = 'button'
        del.className = 'btn btn-ghost'
        del.textContent = '删除'
        del.addEventListener('click', () =>
          call('task.remove', { id: t.id }).then(loadState).catch(showErr))
        li.appendChild(cb)
        li.appendChild(span)
        li.appendChild(del)
        ul.appendChild(li)
      })
    }

    function showErr(e) {
      $('opsMsg').textContent = '操作失败：' + String((e && e.message) || e)
    }

    async function loadState() {
      try {
        const st = await call('state', {})
        renderClockin(st.clockin)
        renderTasks(st.tasks)
        const n = st.net || {}
        $('netState').textContent =
          '网络：' + (n.state || 'unknown') + (n.ip ? ' / ' + n.ip : '') + (n.error ? '（' + n.error + '）' : '')
        setTag('就绪', true)
      } catch (e) {
        showErr(e)
      }
    }

    $('taskAdd').addEventListener('click', async () => {
      const text = $('taskText').value.trim()
      if (!text) return
      try {
        await call('task.add', { text })
        $('taskText').value = ''
        await loadState()
      } catch (e) {
        showErr(e)
      }
    })

    $('clockinRefresh').addEventListener('click', async () => {
      $('clockinErr').textContent = ''
      setTag('查询中', true)
      try {
        const c = await call('clockin.refresh', {})
        renderClockin(c)
        setTag('完成', true)
      } catch (e) {
        $('clockinErr').textContent = '错误：' + String((e && e.message) || e)
        setTag('失败', false)
      }
    })

    $('workmode').addEventListener('click', async () => {
      try {
        const r = await call('workmode', {})
        $('opsMsg').textContent = r.ok ? '工作模式脚本已执行' : '工作模式失败：' + (r.error || '')
      } catch (e) {
        showErr(e)
      }
    })

    const toggleNet = async (on) => {
      try {
        const r = await call('net.toggle', { on })
        $('opsMsg').textContent = r.ok ? '网络脚本已执行' : '网络切换失败：' + (r.error || '')
        await loadState()
      } catch (e) {
        showErr(e)
      }
    }
    $('netOn').addEventListener('click', () => toggleNet(true))
    $('netOff').addEventListener('click', () => toggleNet(false))

    $('blackout').addEventListener('click', async () => {
      try {
        const r = await call('blackout', {})
        $('opsMsg').textContent = r.ok ? '黑屏窗已拉起' : '黑屏失败：' + (r.error || '')
      } catch (e) {
        showErr(e)
      }
    })

    await loadState()
    setInterval(() => {
      call('clockin.state', {}).then(renderClockin).catch(() => {})
    }, 5000)
  }

  main()
})()
