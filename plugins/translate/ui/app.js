// app.js：翻译工作台（iframe 内，经 oct-frame 桥；§11.5）。
// 桥白名单 manifest.ui.bridgeMethods=["plugin.call"]，其余方法被宿主 frame.ts 拒绝。
(function () {
  'use strict'
  const $ = (id) => document.getElementById(id)

  async function main() {
    const engineTag = $('engineTag')
    const modeTag = $('modeTag')
    const toggleBtn = $('toggleMode')
    let oct
    try {
      oct = await octFrame.connect()
    } catch (e) {
      engineTag.textContent = '桥连接失败'
      engineTag.className = 'tag tag-warn'
      $('foot').textContent = 'oct-frame connect 失败：' + String((e && e.message) || e)
      return
    }
    const call = (method, params) => oct.rpc('plugin.call', { pluginId: 'translate', method, params })

    // 引擎偏好（translate.engine.get → {engine, provider}）。
    call('translate.engine.get', {})
      .then((r) => {
        engineTag.textContent = '引擎：' + ((r && r.provider) || (r && r.engine) || '未知')
        engineTag.className = 'tag tag-on'
      })
      .catch((e) => {
        engineTag.textContent = '引擎读取失败'
        engineTag.className = 'tag tag-warn'
      })

    // 语言/方向列表（translate.directions → {directions:[{from,to,label}]}）。
    function fillLang(sel, langs) {
      sel.innerHTML = ''
      ;(langs || []).forEach((l) => {
        const o = document.createElement('option')
        o.value = l
        o.textContent = l
        sel.appendChild(o)
      })
    }
    call('translate.langs', {})
      .then((r) => {
        fillLang($('from'), (r && r.langs) || [])
        fillLang($('to'), (r && r.langs) || [])
      })
      .catch(() => {
        fillLang($('from'), ['auto', 'zh', 'en'])
        fillLang($('to'), ['zh', 'en'])
      })
    call('translate.directions', {})
      .then((r) => {
        const ds = (r && r.directions) || []
        if (ds.length) {
          $('from').innerHTML = ''
          $('to').innerHTML = ''
          const seen = {}
          ds.forEach((d) => {
            if (!seen[d.from]) {
              seen[d.from] = 1
              const o = document.createElement('option')
              o.value = d.from
              o.textContent = d.from
              $('from').appendChild(o)
            }
            const o = document.createElement('option')
            o.value = d.to
            o.textContent = d.to
            $('to').appendChild(o)
          })
        }
      })
      .catch(() => {})

    // 翻译（translate.translate → {ok, provider, modelId, hop, result}）。
    $('go').addEventListener('click', async () => {
      const text = $('src').value.trim()
      if (!text) return
      $('go').disabled = true
      $('go').classList.add('is-loading')
      try {
        const r = await call('translate.translate', {
          text,
          from: $('from').value || '',
          to: $('to').value || '',
        })
        $('outCard').style.display = ''
        const res = (r && r.result) || {}
        $('out').textContent = res.translated || res.text || JSON.stringify(r, null, 2)
        $('meta').textContent = r
          ? '（' + [r.provider, r.modelId, r.hop ? 'hop=' + r.hop : ''].filter(Boolean).join(' · ') + '）'
          : ''
      } catch (e) {
        $('outCard').style.display = ''
        $('out').textContent = '翻译失败：' + String((e && e.message) || e)
        $('meta').textContent = ''
      } finally {
        $('go').disabled = false
        $('go').classList.remove('is-loading')
      }
    })

    // 工作模式 toggle（app.toggle；one_shot 会触发采集→OCR→翻译，结果进 result_win）。
    const syncMode = () =>
      call('translate.app.status', {}).then((s) => {
        const running = !!(s && s.running)
        modeTag.textContent = running ? (s.mode || 'running') : 'idle'
        modeTag.className = running ? 'tag tag-on' : 'tag tag-off'
        toggleBtn.textContent = running ? '停止工作模式' : '启动屏幕翻译（one_shot）'
      })
    toggleBtn.addEventListener('click', () =>
      call('translate.app.toggle', {}).then(syncMode).catch((e) => {
        $('foot').textContent = '工作模式切换失败：' + String((e && e.message) || e)
      }),
    )
    syncMode().catch(() => {})
  }

  main()
})()
