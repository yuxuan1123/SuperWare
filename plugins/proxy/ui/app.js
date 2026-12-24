// app.js：代理控制台面板（iframe 内，经 oct-frame 桥；§11.5）。
(function () {
  'use strict'
  const $ = (id) => document.getElementById(id)
  let online = false

  async function main() {
    let oct
    try {
      oct = await octFrame.connect()
    } catch (e) {
      $('err').textContent = 'oct-frame connect 失败：' + String((e && e.message) || e)
      return
    }
    const call = (method, params) =>
      oct.rpc('plugin.call', { pluginId: 'proxy', method, params })
        .then((r) => (r && r.result !== undefined ? r.result : r))

    function setTag(text, on) {
      $('stateTag').textContent = text
      $('stateTag').className = on ? 'tag tag-on' : 'tag tag-off'
    }

    async function loadState() {
      try {
        const st = await call('state', {})
        const cfg = st.config || {}
        $('summary').textContent =
          '控制器：' + (cfg.controller || '—') +
          ' · 系统代理端口：' + (cfg.port || 0) +
          ' · mihomo：' + (st.mihomo && st.mihomo.present ? '已就绪' : '未下载')
      } catch (e) {
        $('err').textContent = '状态读取失败：' + String((e && e.message) || e)
      }
    }

    function profile() {
      return online ? 'online' : 'default'
    }

    $('applyMode').addEventListener('click', async () => {
      try {
        await call('mode', { mode: $('mode').value, profile: profile() })
        $('err').textContent = ''
      } catch (e) {
        $('err').textContent = '切换模式失败：' + String((e && e.message) || e)
      }
    })

    $('loadGroups').addEventListener('click', async () => {
      try {
        const r = await call('groups', { profile: profile() })
        const ul = $('groups')
        ul.textContent = ''
        const list = (r && r.groups) || []
        if (!list.length) {
          const li = document.createElement('li')
          li.className = 'field-hint'
          li.textContent = '无策略组（检查控制器与 online profile）'
          ul.appendChild(li)
          return
        }
        list.forEach((g) => {
          const li = document.createElement('li')
          li.style.cssText = 'padding:4px 0'
          li.textContent = g.name + '（' + g.type + '）当前：' + (g.now || '—')
          ul.appendChild(li)
        })
      } catch (e) {
        $('err').textContent = '读取策略组失败：' + String((e && e.message) || e)
      }
    })

    $('sysOn').addEventListener('click', async () => {
      try {
        const r = await call('sysproxy.on', {})
        $('sysMsg').textContent = '系统代理已开启：' + (r && r.server)
      } catch (e) {
        $('sysMsg').textContent = '开启失败：' + String((e && e.message) || e)
      }
    })

    $('sysOff').addEventListener('click', async () => {
      try {
        await call('sysproxy.off', {})
        $('sysMsg').textContent = '系统代理已关闭'
      } catch (e) {
        $('sysMsg').textContent = '关闭失败：' + String((e && e.message) || e)
      }
    })

    $('sysStatus').addEventListener('click', async () => {
      try {
        const r = await call('sysproxy.status', {})
        $('sysMsg').textContent =
          '系统代理：' + (r && r.enabled ? '开启' : '关闭') +
          (r && r.server ? '（' + r.server + '）' : '')
      } catch (e) {
        $('sysMsg').textContent = '查询失败：' + String((e && e.message) || e)
      }
    })

    // 面板打开即探测一次 online profile（策略组可用性），失败不报错只回落离线态。
    try {
      await call('groups', { profile: 'online' })
      online = true
      setTag('联网', true)
    } catch (e) {
      online = false
      setTag('离线', false)
    }
    await loadState()
  }

  main()
})()
