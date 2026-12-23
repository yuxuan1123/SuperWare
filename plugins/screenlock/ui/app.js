// app.js：锁屏留言页（iframe 内，经 oct-frame 桥；§11.5）。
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
      oct.rpc('plugin.call', { pluginId: 'screenlock', method, params })

    const setState = (text, on) => {
      $('stateTag').textContent = text
      $('stateTag').className = on ? 'tag tag-on' : 'tag tag-off'
    }

    call('get', {})
      .then((r) => {
        if (r && typeof r.text === 'string') $('text').value = r.text
      })
      .catch((e) => {
        $('msg').textContent = '读取语句失败：' + String((e && e.message) || e)
      })

    $('save').addEventListener('click', async () => {
      try {
        await call('set', { text: $('text').value })
        setState('已保存', true)
        $('msg').textContent = '锁屏语句已保存'
      } catch (e) {
        $('msg').textContent = '保存失败：' + String((e && e.message) || e)
      }
    })

    $('lock').addEventListener('click', async () => {
      $('lock').disabled = true
      try {
        const r = await call('lock', { text: $('text').value })
        if (r && r.ok) {
          setState('锁屏中', true)
          $('msg').textContent = r.hook === false
            ? '已锁屏（键盘钩子降级：仅顶置 + 隐藏任务栏）'
            : '已全屏锁屏'
        } else {
          setState('失败', false)
          $('msg').textContent = '锁屏失败：' + ((r && r.error) || '未知原因')
        }
      } catch (e) {
        setState('失败', false)
        $('msg').textContent = '锁屏失败：' + String((e && e.message) || e)
      } finally {
        $('lock').disabled = false
      }
    })

    $('unlock').addEventListener('click', async () => {
      try {
        const r = await call('unlock', {})
        if (r && r.ok) {
          setState('空闲', false)
          $('msg').textContent = '锁屏窗已关闭'
        } else {
          $('msg').textContent = (r && r.error) || '当前没有锁屏窗'
        }
      } catch (e) {
        $('msg').textContent = '关闭失败：' + String((e && e.message) || e)
      }
    })
  }

  main()
})()
