# blackout.ps1 —— home 插件「隐私黑屏」的实体窗口。
#
# 由 home.exe 以 `powershell -NoProfile -ExecutionPolicy Bypass -File blackout.ps1` 拉起，
# 隐藏控制台、无边框、TopMost、覆盖所有显示器（VirtualScreen），因此是真正的整屏纯黑，
# 而不是插件 iframe 里的一块遮罩（iframe 只能盖住面板区域，且盖不住侧栏/标题栏）。
#
# 交互（刻意做成「陷阱」式退出）：
#   1) 起来就是纯黑，什么都不显示；
#   2) 点击屏幕任意处 → 中间出现「请输入密码」输入框；
#   3) 输入框里**空着**直接按 Enter → 退出；
#      输入任何内容再按 Enter → 只提示「密码错误」并清空（密码永远不对，这是设计）。
#   关闭保护：Alt+F4 / 系统菜单关闭都被 FormClosing 拦下。
#   逃生口（不写进界面，给维护者用）：左上角 80x80 区域内连点 5 次直接退出。
#
# 注意：本文件含中文，必须以 UTF-8 **带 BOM** 保存，否则 Windows PowerShell 5.1 会按 ANSI 读成乱码。

Add-Type -AssemblyName System.Windows.Forms
Add-Type -AssemblyName System.Drawing

# 声明 DPI 感知：不声明时 125%/150% 缩放下虚拟屏坐标会被二次缩放，黑屏可能盖不满。
try {
  Add-Type -Name Dpi -Namespace Win32 -MemberDefinition '[DllImport("user32.dll")] public static extern bool SetProcessDPIAware();'
  [void][Win32.Dpi]::SetProcessDPIAware()
} catch { }

[System.Windows.Forms.Application]::EnableVisualStyles()

# 单实例：PowerShell 启动有 1~2 秒延迟，用户等不及连点两次不会叠出两个黑屏窗。
$script:mutex = New-Object System.Threading.Mutex($false, 'OctPlugins_Blackout')
try { $got = $script:mutex.WaitOne(0) } catch { $got = $false }
if (-not $got) {
  # 已经有一个黑屏窗在（手动开的，或上一次自动触发的还没关），本次直接让位。
  # 记一行日志：否则事后翻 blackout.log 只看到「定时触发 ok」，分不清窗到底有没有真出来。
  try {
    $line = (Get-Date -Format 'yyyy-MM-dd HH:mm:ss') + ' 已有黑屏窗在，忽略本次启动'
    $log = Join-Path $PSScriptRoot 'blackout.log'
    if ((Test-Path $log) -and ((Get-Item $log).Length -gt 65536)) { Remove-Item $log -Force }
    [System.IO.File]::AppendAllText($log, $line + "`r`n", (New-Object System.Text.UTF8Encoding($false)))
  } catch { }
  exit 0
}

$script:allowClose = $false   # 只有 Exit-Blackout 能把它置 true
$script:revealed = $false     # 是否已点击并露出输入框
$script:cornerHit = 0         # 左上角逃生口的连点计数

$black = [System.Drawing.Color]::Black
$fTitle = New-Object System.Drawing.Font('Microsoft YaHei UI', 15)
$fBody = New-Object System.Drawing.Font('Microsoft YaHei UI', 10)
$fBox = New-Object System.Drawing.Font('Consolas', 16)

# ── 窗体 ────────────────────────────────
$form = New-Object System.Windows.Forms.Form
$form.Text = ' '
$form.FormBorderStyle = 'None'
$form.StartPosition = 'Manual'
$form.Bounds = [System.Windows.Forms.SystemInformation]::VirtualScreen
$form.BackColor = $black
$form.ForeColor = [System.Drawing.Color]::FromArgb(220, 220, 220)
$form.TopMost = $true
$form.ShowInTaskbar = $false
$form.KeyPreview = $true
$form.ControlBox = $false
$form.MinimizeBox = $false
$form.MaximizeBox = $false
$form.Cursor = [System.Windows.Forms.Cursors]::Default

# 极暗的引导字：纯黑太久容易让人以为死机，12 秒后才浮出来（对比度 15/255，几乎看不见）
$hint = New-Object System.Windows.Forms.Label
$hint.AutoSize = $false
$hint.Size = New-Object System.Drawing.Size(420, 28)
$hint.TextAlign = 'MiddleCenter'
$hint.Font = $fBody
$hint.BackColor = $black
$hint.ForeColor = [System.Drawing.Color]::FromArgb(38, 38, 38)
$hint.Text = '点击屏幕任意处'
$hint.Visible = $false

# 居中的密码区（整块 Panel 一起显隐，省得逐个控制）
$panel = New-Object System.Windows.Forms.Panel
$panel.Size = New-Object System.Drawing.Size(340, 118)
$panel.BackColor = $black
$panel.Visible = $false

$title = New-Object System.Windows.Forms.Label
$title.AutoSize = $false
$title.Size = New-Object System.Drawing.Size(340, 30)
$title.Location = New-Object System.Drawing.Point(0, 0)
$title.TextAlign = 'MiddleCenter'
$title.Font = $fTitle
$title.ForeColor = [System.Drawing.Color]::FromArgb(140, 140, 140)
$title.Text = '请输入密码'

$box = New-Object System.Windows.Forms.TextBox
$box.Size = New-Object System.Drawing.Size(260, 30)
$box.Location = New-Object System.Drawing.Point(40, 42)
$box.UseSystemPasswordChar = $true
$box.BorderStyle = 'FixedSingle'
$box.BackColor = [System.Drawing.Color]::FromArgb(10, 10, 10)
$box.ForeColor = [System.Drawing.Color]::FromArgb(221, 221, 221)
$box.Font = $fBox
$box.TextAlign = 'Center'
$box.ShortcutsEnabled = $true

$tip = New-Object System.Windows.Forms.Label
$tip.AutoSize = $false
$tip.Size = New-Object System.Drawing.Size(340, 24)
$tip.Location = New-Object System.Drawing.Point(0, 86)
$tip.TextAlign = 'MiddleCenter'
$tip.Font = $fBody
$tip.ForeColor = [System.Drawing.Color]::FromArgb(74, 74, 74)
$tip.Text = '按 Enter 确认'

$panel.Controls.AddRange(@($title, $box, $tip))
$form.Controls.AddRange(@($hint, $panel))

# ── 布局 ────────────────────────────────
function Set-Center {
  $w = $form.ClientSize.Width
  $h = $form.ClientSize.Height
  if ($w -le 0 -or $h -le 0) { return }
  $panel.Location = New-Object System.Drawing.Point([int](($w - $panel.Width) / 2), [int](($h - $panel.Height) / 2))
  $hint.Location = New-Object System.Drawing.Point([int](($w - $hint.Width) / 2), [int]($h - 96))
}

# ── 定时器 ──────────────────────────────
$hintTimer = New-Object System.Windows.Forms.Timer
$hintTimer.Interval = 12000
$hintTimer.Add_Tick({
  $hintTimer.Stop()
  if (-not $script:revealed) { $hint.Visible = $true }
})

# 抢焦点：宿主 Electron 窗刚失去焦点时偶尔会把前台抢回去，前 2 秒补几次 Activate
$focusTimer = New-Object System.Windows.Forms.Timer
$focusTimer.Interval = 250
$script:focusTick = 0
$focusTimer.Add_Tick({
  $script:focusTick++
  if ($script:revealed -or $script:focusTick -ge 8) { $focusTimer.Stop(); return }
  try { $form.Activate() } catch { }
})

# 「密码错误」提示 1.2 秒后恢复
$denyTimer = New-Object System.Windows.Forms.Timer
$denyTimer.Interval = 1200
$denyTimer.Add_Tick({
  $denyTimer.Stop()
  $tip.Text = '按 Enter 确认'
  $tip.ForeColor = [System.Drawing.Color]::FromArgb(74, 74, 74)
})

# ── 行为 ────────────────────────────────
function Show-Prompt {
  if ($script:revealed) { $box.Focus(); return }
  $script:revealed = $true
  $hintTimer.Stop()
  $hint.Visible = $false
  $panel.Visible = $true
  $form.Activate()
  $box.Focus()
}

function Exit-Blackout {
  $script:allowClose = $true
  $hintTimer.Stop(); $focusTimer.Stop(); $denyTimer.Stop()
  $form.Close()
}

function Invoke-Deny {
  $box.Clear()
  $tip.Text = '密码错误'
  $tip.ForeColor = [System.Drawing.Color]::FromArgb(178, 58, 48)
  $denyTimer.Stop(); $denyTimer.Start()
  $box.Focus()
}

function Invoke-Submit {
  if (-not $script:revealed) { Show-Prompt; return }
  if ($box.Text.Length -eq 0) { Exit-Blackout } else { Invoke-Deny }
}

$form.Add_Shown({
  Set-Center
  $form.Activate()
  $focusTimer.Start()
  $hintTimer.Start()
})

$form.Add_Resize({ Set-Center })

# 12 秒后浮出的引导字是独立控件，鼠标事件不会冒泡到窗体，单独挂一次
$hint.Add_MouseDown({ Show-Prompt })

$form.Add_MouseDown({
  param($s, $e)
  if ($e.Button -ne [System.Windows.Forms.MouseButtons]::Left) { return }
  # 逃生口：左上角 80x80 连点 5 次
  if ($e.X -le 80 -and $e.Y -le 80) {
    $script:cornerHit++
    if ($script:cornerHit -ge 5) { Exit-Blackout; return }
  }
  Show-Prompt
})

$form.Add_KeyDown({
  param($s, $e)
  if ($e.KeyCode -eq [System.Windows.Forms.Keys]::Enter) { $e.SuppressKeyPress = $true; Invoke-Submit }
  elseif ($e.KeyCode -eq [System.Windows.Forms.Keys]::Escape) { $e.SuppressKeyPress = $true }
})

$box.Add_KeyDown({
  param($s, $e)
  if ($e.KeyCode -eq [System.Windows.Forms.Keys]::Enter) { $e.SuppressKeyPress = $true; Invoke-Submit }
})

$form.Add_FormClosing({
  param($s, $e)
  if (-not $script:allowClose) { $e.Cancel = $true }
})

[void]$form.ShowDialog()
