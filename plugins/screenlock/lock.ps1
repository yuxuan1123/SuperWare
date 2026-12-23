# lock.ps1 —— screenlock 插件的实体锁屏窗（L1 键盘钩子 + L2 任务栏/逃逸进程加固）。
#
# 由 main.js 以 `powershell -NoProfile -ExecutionPolicy Bypass -File lock.ps1 -TextFile <路径>`
# 派生，隐藏控制台、无边框、TopMost、覆盖所有显示器（VirtualScreen）。
#
# 加固分两层：
#   L1 键盘层：C# 装 WH_KEYBOARD_LL 全局低级键盘钩子，吞掉 Win 键及 Win 组合、Alt+Tab、
#              Alt+Esc、Ctrl+Esc、Ctrl+Shift+Esc、Alt+F4、截屏键；每 5s 自愈重装。
#   L2 Shell 层：隐藏任务栏（含副屏 Shell_SecondaryTrayWnd，每 300ms 幂等重隐藏）、
#              每 300ms 杀 taskmgr / procexp / ProcessHacker / procmon 等逃逸工具、
#              每 300ms 强顶置 + 抢回前台。
#
# 边界（做不了的事，别指望）：Ctrl+Alt+Del（SAS，winlogon 安全桌面）、Win+L、电源键、
# 拔电重启、RDP/另一管理员账户。这是"防误看"的加固，不是内核级 kiosk。
#
# 恢复自愈：锁定期间会写 -StateFile（含 pid/hook 状态）；解锁或进程正常退出时还原任务栏并删除。
# 若被强杀，标记文件会残留，插件启动时（main.js）用 -RestoreOnly 无条件还原一次。
#
# 注意：本文件含中文，必须以 UTF-8 **带 BOM** 保存，否则 Windows PowerShell 5.1 会按 ANSI
# 读成乱码（同 home/blackout.ps1 的约定）。

param(
  [string]$TextFile = "",
  [string]$Password = "3",
  [string]$ReadyFile = "",
  [string]$StateFile = "",
  [string]$StopFile = "",
  [switch]$DryRun,
  [switch]$RestoreOnly,
  [int]$PreviewSeconds = 0
)

Add-Type -AssemblyName System.Windows.Forms
Add-Type -AssemblyName System.Drawing

# ── 加固内核（C#）：钩子 / 任务栏 / 逃逸进程 / 顶置 ─────────────────────────
# 全部逻辑放 C# 里：低级键盘钩子的回调必须极快（超 ~300ms 会被系统静默摘钩），
# 不能把每次按键都过一遍 PowerShell 脚本块。
$guardSrc = @'
using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.Runtime.InteropServices;
using System.Text;

public static class LockGuard
{
    const int WH_KEYBOARD_LL = 13;
    const int WM_KEYDOWN = 0x0100, WM_KEYUP = 0x0101, WM_SYSKEYDOWN = 0x0104, WM_SYSKEYUP = 0x0105;
    const int VK_TAB = 0x09, VK_ESCAPE = 0x1B, VK_CONTROL = 0x11, VK_MENU = 0x12;
    const int VK_F4 = 0x73, VK_LWIN = 0x5B, VK_RWIN = 0x5C, VK_SNAPSHOT = 0x2C;
    const int SW_HIDE = 0, SW_SHOW = 5;
    static readonly IntPtr HWND_TOPMOST = new IntPtr(-1);
    const uint SWP_NOSIZE = 0x0001, SWP_NOMOVE = 0x0002, SWP_NOACTIVATE = 0x0010;

    [StructLayout(LayoutKind.Sequential)]
    struct KBDLLHOOKSTRUCT { public uint vkCode, scanCode, flags, time; public IntPtr dwExtraInfo; }

    delegate IntPtr HookProc(int nCode, IntPtr wParam, IntPtr lParam);
    delegate bool EnumProc(IntPtr hWnd, IntPtr lParam);

    [DllImport("user32.dll", SetLastError = true)]
    static extern IntPtr SetWindowsHookEx(int idHook, HookProc lpfn, IntPtr hMod, uint dwThreadId);
    [DllImport("user32.dll", SetLastError = true)]
    static extern bool UnhookWindowsHookEx(IntPtr hhk);
    [DllImport("user32.dll")]
    static extern IntPtr CallNextHookEx(IntPtr hhk, int nCode, IntPtr wParam, IntPtr lParam);
    [DllImport("kernel32.dll", CharSet = CharSet.Auto, SetLastError = true)]
    static extern IntPtr GetModuleHandle(string lpModuleName);
    [DllImport("user32.dll")]
    static extern short GetAsyncKeyState(int vKey);
    [DllImport("user32.dll")]
    static extern bool ShowWindow(IntPtr hWnd, int nCmdShow);
    [DllImport("user32.dll", CharSet = CharSet.Auto)]
    static extern IntPtr FindWindow(string lpClassName, string lpWindowName);
    [DllImport("user32.dll")]
    static extern bool EnumWindows(EnumProc cb, IntPtr lParam);
    [DllImport("user32.dll", CharSet = CharSet.Auto)]
    static extern int GetClassName(IntPtr hWnd, StringBuilder sb, int max);
    [DllImport("user32.dll")]
    static extern bool IsWindowVisible(IntPtr hWnd);
    [DllImport("user32.dll")]
    static extern IntPtr GetForegroundWindow();
    [DllImport("user32.dll")]
    static extern bool SetForegroundWindow(IntPtr hWnd);
    [DllImport("user32.dll")]
    static extern bool SetWindowPos(IntPtr hWnd, IntPtr after, int x, int y, int cx, int cy, uint flags);

    static IntPtr _hook = IntPtr.Zero;
    static HookProc _proc;
    static bool _winHeld;
    static readonly List<int> _swallowedDown = new List<int>();

    public static int Installs;
    public static int LastError;
    public static int Swallowed;

    public static bool Install()
    {
        if (_hook != IntPtr.Zero) return true;
        _proc = new HookProc(Callback);
        IntPtr hmod = GetModuleHandle(null);
        _hook = SetWindowsHookEx(WH_KEYBOARD_LL, _proc, hmod, 0);
        if (_hook == IntPtr.Zero) { LastError = Marshal.GetLastWin32Error(); return false; }
        Installs++;
        return true;
    }

    public static void Uninstall()
    {
        if (_hook != IntPtr.Zero) { try { UnhookWindowsHookEx(_hook); } catch { } _hook = IntPtr.Zero; }
        _swallowedDown.Clear();
        _winHeld = false;
    }

    public static bool IsHooked() { return _hook != IntPtr.Zero; }

    static bool Down(int v) { return (GetAsyncKeyState(v) & 0x8000) != 0; }

    static IntPtr Callback(int nCode, IntPtr wParam, IntPtr lParam)
    {
        if (nCode < 0) return CallNextHookEx(_hook, nCode, wParam, lParam);
        int msg = (int)wParam;
        KBDLLHOOKSTRUCT info = (KBDLLHOOKSTRUCT)Marshal.PtrToStructure(lParam, typeof(KBDLLHOOKSTRUCT));
        int vk = (int)info.vkCode;
        bool down = msg == WM_KEYDOWN || msg == WM_SYSKEYDOWN;
        bool up = msg == WM_KEYUP || msg == WM_SYSKEYUP;

        // Win 键：按下/抬起都吞，并记住"Win 处于按下态"，按住 Win 的组合不会漏
        if (vk == VK_LWIN || vk == VK_RWIN)
        {
            _winHeld = down;
            Swallowed++;
            return (IntPtr)1;
        }

        bool win = _winHeld || Down(VK_LWIN) || Down(VK_RWIN);
        bool alt = Down(VK_MENU);
        bool ctrl = Down(VK_CONTROL);

        bool block =
            win ||                                 // Win+D/E/R/I/X/S/Tab/Ctrl+D …
            (vk == VK_TAB && alt) ||               // Alt+Tab
            (vk == VK_ESCAPE && (alt || ctrl)) ||  // Alt+Esc / Ctrl+Esc / Ctrl+Shift+Esc
            (vk == VK_F4 && alt) ||                // Alt+F4（FormClosing 之外的第二道）
            (vk == VK_SNAPSHOT);                   // 截屏键

        if (block)
        {
            if (down) _swallowedDown.Add(vk);
            else if (up) _swallowedDown.Remove(vk);
            Swallowed++;
            return (IntPtr)1;
        }
        // 按下被吞过 → 对应的抬起也吞，避免"半次按键"漏给系统
        if (up && _swallowedDown.Contains(vk)) { _swallowedDown.Remove(vk); return (IntPtr)1; }
        return CallNextHookEx(_hook, nCode, wParam, lParam);
    }

    public static void HideTaskbar() { ToggleTaskbar(false); }
    public static void ShowTaskbar() { ToggleTaskbar(true); }

    static void ToggleTaskbar(bool show)
    {
        int cmd = show ? SW_SHOW : SW_HIDE;
        IntPtr main = FindWindow("Shell_TrayWnd", null);
        if (main != IntPtr.Zero && IsWindowVisible(main) == show) { /* 状态已对，跳过 */ }
        else if (main != IntPtr.Zero) ShowWindow(main, cmd);
        EnumWindows(delegate(IntPtr h, IntPtr l)
        {
            StringBuilder sb = new StringBuilder(256);
            GetClassName(h, sb, 256);
            if (sb.ToString() == "Shell_SecondaryTrayWnd") ShowWindow(h, cmd);
            return true;
        }, IntPtr.Zero);
    }

    public static int KillEscapeTools()
    {
        string[] names = { "taskmgr", "procexp", "procexp64", "ProcessHacker", "SystemInformer", "procmon", "procmon64" };
        int killed = 0;
        foreach (string n in names)
        {
            try
            {
                foreach (Process p in Process.GetProcessesByName(n))
                {
                    try { p.Kill(); killed++; } catch { }
                }
            }
            catch { }
        }
        return killed;
    }

    public static bool IsForeground(IntPtr h) { return GetForegroundWindow() == h; }
    public static bool ForceForeground(IntPtr h) { return SetForegroundWindow(h); }
    public static void EnsureTopmost(IntPtr h) { SetWindowPos(h, HWND_TOPMOST, 0, 0, 0, 0, SWP_NOMOVE | SWP_NOSIZE | SWP_NOACTIVATE); }
    public static void ForceShow(IntPtr h) { ShowWindow(h, SW_SHOW); }
}
'@

try {
  Add-Type -TypeDefinition $guardSrc -Language CSharp -ReferencedAssemblies System.dll
} catch {
  [Console]::Error.WriteLine("[lock] LockGuard 编译失败: $($_.Exception.Message)")
}

function Write-Log([string]$msg) {
  try { [Console]::Error.WriteLine("[lock] " + $msg) } catch { }
  try { [Console]::Out.Flush() } catch { }
}

# ── RestoreOnly：插件启动时清理上一次被强杀留下的痕迹（任务栏可能还藏着） ─────
if ($RestoreOnly) {
  try { [LockGuard]::ShowTaskbar() } catch { Write-Log "restore: ShowTaskbar failed" }
  if ($StateFile) { Remove-Item -LiteralPath $StateFile -Force -ErrorAction SilentlyContinue }
  Write-Output 'restore-ok'
  exit 0
}

[System.Windows.Forms.Application]::EnableVisualStyles()

# 单实例：PowerShell 冷启动有 1~2 秒延迟，用户连点两次锁屏不会叠出两个窗。
$script:mutex = New-Object System.Threading.Mutex($false, 'OctPlugins_ScreenLock')
try { $got = $script:mutex.WaitOne(0) } catch { $got = $false }
if (-not $got) { exit 0 }

if (-not $Password) { $Password = "3" }

# 声明 DPI 感知：不声明时 125%/150% 缩放下虚拟屏坐标会被二次缩放，窗可能盖不满。
try {
  Add-Type -Name Dpi -Namespace Win32 -MemberDefinition '[DllImport("user32.dll")] public static extern bool SetProcessDPIAware();'
  [void][Win32.Dpi]::SetProcessDPIAware()
} catch { }

# ── 语句 ────────────────────────────────
$script:text = "屏幕已锁定`r`n`r`n请在下方输入密码解锁"
if ($TextFile -and (Test-Path -LiteralPath $TextFile)) {
  try {
    $raw = [System.IO.File]::ReadAllText($TextFile, [System.Text.Encoding]::UTF8)
    if ($raw -and $raw.Trim().Length -gt 0) { $script:text = $raw.TrimEnd() }
  } catch { }
}

$script:allowClose = $false
$script:cornerHit = 0
$script:killedTools = 0

$black = [System.Drawing.Color]::Black
$paper = [System.Drawing.Color]::FromArgb(232, 227, 216)
$dim = [System.Drawing.Color]::FromArgb(138, 138, 138)
$faint = [System.Drawing.Color]::FromArgb(84, 84, 84)
$danger = [System.Drawing.Color]::FromArgb(178, 58, 48)

# 字号随语句长度自适应（Pixel 单位，跨 DPI 更可预期）。
$len = $script:text.Length
$fs = 46
if ($len -gt 24) { $fs = 38 }
if ($len -gt 60) { $fs = 30 }
if ($len -gt 120) { $fs = 24 }
if ($len -gt 240) { $fs = 19 }
if ($len -gt 420) { $fs = 15 }
if ($len -gt 700) { $fs = 12 }

$fMsg = New-Object System.Drawing.Font('Microsoft YaHei UI', $fs, [System.Drawing.FontStyle]::Regular, [System.Drawing.GraphicsUnit]::Pixel)
$fSmall = New-Object System.Drawing.Font('Microsoft YaHei UI', 13, [System.Drawing.FontStyle]::Regular, [System.Drawing.GraphicsUnit]::Pixel)
$fTiny = New-Object System.Drawing.Font('Microsoft YaHei UI', 11, [System.Drawing.FontStyle]::Regular, [System.Drawing.GraphicsUnit]::Pixel)
$fBox = New-Object System.Drawing.Font('Consolas', 18, [System.Drawing.FontStyle]::Regular, [System.Drawing.GraphicsUnit]::Pixel)

# ── 窗体 ────────────────────────────────
$virtual = [System.Windows.Forms.SystemInformation]::VirtualScreen
$primary = [System.Windows.Forms.Screen]::PrimaryScreen.Bounds

$form = New-Object System.Windows.Forms.Form
$form.Text = ' '
$form.FormBorderStyle = 'None'
$form.StartPosition = 'Manual'
$form.Bounds = $virtual
$form.BackColor = $black
$form.ForeColor = $paper
$form.TopMost = $true
$form.ShowInTaskbar = $false
$form.KeyPreview = $true
$form.ControlBox = $false
$form.MinimizeBox = $false
$form.MaximizeBox = $false
$form.Cursor = [System.Windows.Forms.Cursors]::Default

# 自定义语句：居中大字号，Label(AutoSize=false) 自动折行（中文逐字折行）。
$msg = New-Object System.Windows.Forms.Label
$msg.AutoSize = $false
$msg.BackColor = $black
$msg.ForeColor = $paper
$msg.Font = $fMsg
$msg.TextAlign = 'MiddleCenter'
$msg.Text = $script:text

# 密码区：整块 Panel 一起定位，免得逐个算坐标。
$panel = New-Object System.Windows.Forms.Panel
$panel.Size = New-Object System.Drawing.Size(440, 150)
$panel.BackColor = $black

$title = New-Object System.Windows.Forms.Label
$title.AutoSize = $false
$title.Size = New-Object System.Drawing.Size(440, 28)
$title.Location = New-Object System.Drawing.Point(0, 0)
$title.TextAlign = 'MiddleCenter'
$title.Font = $fSmall
$title.ForeColor = $dim
$title.Text = '输入密码解锁'

$box = New-Object System.Windows.Forms.TextBox
$box.Size = New-Object System.Drawing.Size(280, 38)
$box.Location = New-Object System.Drawing.Point(80, 42)
$box.UseSystemPasswordChar = $true
$box.BorderStyle = 'FixedSingle'
$box.BackColor = [System.Drawing.Color]::FromArgb(12, 12, 12)
$box.ForeColor = [System.Drawing.Color]::FromArgb(221, 221, 221)
$box.Font = $fBox
$box.TextAlign = 'Center'
$box.ShortcutsEnabled = $true

$tip = New-Object System.Windows.Forms.Label
$tip.AutoSize = $false
$tip.Size = New-Object System.Drawing.Size(440, 26)
$tip.Location = New-Object System.Drawing.Point(0, 96)
$tip.TextAlign = 'MiddleCenter'
$tip.Font = $fTiny
$tip.ForeColor = $faint
$tip.Text = '按 Enter 确认（Win / Alt+Tab / Alt+F4 已禁用）'

$panel.Controls.AddRange(@($title, $box, $tip))
$form.Controls.Add($msg)
$form.Controls.Add($panel)

# ── 布局：在「主显示器」上竖直排版，而不是整块虚拟桌面的几何中心 ──
function Set-Layout {
  $cw = $form.ClientSize.Width
  $ch = $form.ClientSize.Height
  if ($cw -le 0 -or $ch -le 0) { return }
  $ox = $primary.X - $virtual.X
  $oy = $primary.Y - $virtual.Y
  $pw = $primary.Width
  $ph = $primary.Height

  $msgW = [int]($pw * 0.78)
  $msgH = [int]($ph * 0.36)
  $msg.Location = New-Object System.Drawing.Point([int]($ox + ($pw - $msgW) / 2), [int]($oy + $ph * 0.20))
  $msg.Size = New-Object System.Drawing.Size($msgW, $msgH)

  $panel.Location = New-Object System.Drawing.Point([int]($ox + ($pw - $panel.Width) / 2), [int]($oy + $ph * 0.20 + $msgH + 36))
}

# ── 定时器 ──────────────────────────────
# 抢焦点：宿主 Electron 窗刚失焦后偶尔会把前台抢回去，锁定期间持续补 Activate。
$focusTimer = New-Object System.Windows.Forms.Timer
$focusTimer.Interval = 200
$focusTimer.Add_Tick({
  try {
    if (-not [LockGuard]::IsForeground($form.Handle)) {
      [void][LockGuard]::ForceForeground($form.Handle)
      $form.Activate()
      if (-not $box.Focused) { $box.Focus() }
    }
  } catch { }
})

# L2 守卫心跳：任务栏持续隐藏、窗口持续顶置、逃逸工具持续清掉
$guardTimer = New-Object System.Windows.Forms.Timer
$guardTimer.Interval = 300
$script:guardTick = 0
$guardTimer.Add_Tick({
  try { [LockGuard]::HideTaskbar() } catch { }
  try { [LockGuard]::EnsureTopmost($form.Handle) } catch { }
  # 进程枚举比前两项贵，降到每 2 拍（约 600ms）一次
  $script:guardTick++
  if ($script:guardTick % 2 -ne 0) { return }
  try {
    $k = [LockGuard]::KillEscapeTools()
    if ($k -gt 0) { $script:killedTools += $k; Write-Log "killed escape tool x$k" }
  } catch { }
})

# L1 自愈：系统可能在回调超时/异常后摘钩，5 秒校验一次，掉了就重装
$hookTimer = New-Object System.Windows.Forms.Timer
$hookTimer.Interval = 5000
$hookTimer.Add_Tick({
  try {
    if (-not [LockGuard]::IsHooked()) {
      $ok = [LockGuard]::Install()
      Write-Log "hook reinstall -> $ok (lastError=$([LockGuard]::LastError))"
    }
  } catch { }
})

$denyTimer = New-Object System.Windows.Forms.Timer
$denyTimer.Interval = 1200
$denyTimer.Add_Tick({
  $denyTimer.Stop()
  $tip.Text = '按 Enter 确认（Win / Alt+Tab / Alt+F4 已禁用）'
  $tip.ForeColor = $faint
})

# 预览定时器（-PreviewSeconds N）：只给人眼确认排版/覆盖率，N 秒后自动关闭，不用于日常锁屏。
$previewTimer = New-Object System.Windows.Forms.Timer
$previewTimer.Interval = 1000
$script:previewLeft = $PreviewSeconds
$previewTimer.Add_Tick({
  $script:previewLeft--
  if ($script:previewLeft -le 0) { $previewTimer.Stop(); Exit-ScreenLock }
  else { $tip.Text = "自检预览：$($script:previewLeft) 秒后自动关闭" }
})

# 外部解锁：2.0 起锁屏窗经 gate.spawn 由内核代生（插件拿不到进程句柄），
# unlock 写停止文件，这里轮询到即正常退出（Restore-System 还原任务栏）。
$stopTimer = New-Object System.Windows.Forms.Timer
$stopTimer.Interval = 200
$stopTimer.Add_Tick({
  if ($StopFile -and (Test-Path -LiteralPath $StopFile)) {
    $stopTimer.Stop()
    Exit-ScreenLock
  }
})

# ── 行为 ────────────────────────────────
function Restore-System {
  try { [LockGuard]::Uninstall() } catch { }
  try { [LockGuard]::ShowTaskbar() } catch { }
  if ($StateFile) { Remove-Item -LiteralPath $StateFile -Force -ErrorAction SilentlyContinue }
}

function Exit-ScreenLock {
  $script:allowClose = $true
  $focusTimer.Stop(); $denyTimer.Stop(); $guardTimer.Stop(); $hookTimer.Stop(); $previewTimer.Stop(); $stopTimer.Stop()
  Restore-System
  $form.Close()
}

function Invoke-Deny {
  $box.Clear()
  $tip.Text = '密码错误'
  $tip.ForeColor = $danger
  $denyTimer.Stop(); $denyTimer.Start()
  $box.Focus()
}

function Invoke-Submit {
  if ($box.Text -ceq $Password) { Exit-ScreenLock } else { Invoke-Deny }
}

$form.Add_Shown({
  Set-Layout

  # 显式 SW_SHOW：父进程以 SW_HIDE 拉起时，首个窗口默认不可见，必须自己掀开。
  try { [LockGuard]::ForceShow($form.Handle) } catch { }
  try { [void][LockGuard]::ForceForeground($form.Handle) } catch { }
  $form.Activate()
  $box.Focus()

  # L2：先把任务栏吞掉（含副屏）；之后由 guardTimer 每 300ms 幂等重隐藏（explorer 重启也兜得住）
  try { [LockGuard]::HideTaskbar() } catch { Write-Log "HideTaskbar failed" }

  # L1：装全局键盘钩子；失败则降级（仅顶置+任务栏），但必须留痕并告知调用方
  $hookOk = $false
  try { $hookOk = [LockGuard]::Install() } catch { Write-Log "hook install threw: $($_.Exception.Message)" }
  Write-Log "hook install -> $hookOk (lastError=$([LockGuard]::LastError))"

  # 状态文件：被强杀时残留，下次插件启动用 -RestoreOnly 还原任务栏
  if ($StateFile) {
    try {
      [System.IO.File]::WriteAllText($StateFile, "{""pid"":$PID,""hook"":$($hookOk.ToString().ToLower()),""at"":""$(Get-Date -Format s)""}")
    } catch { Write-Log "state file write failed" }
  }

  # 就绪标记：main.js 只有看到它才回 ok（内容带 hook 状态，UI 据此提示降级）
  if ($ReadyFile) {
    try { [System.IO.File]::WriteAllText($ReadyFile, "$PID|hook=$hookOk") } catch { }
  }

  $focusTimer.Start(); $guardTimer.Start(); $hookTimer.Start()
  if ($StopFile) { $stopTimer.Start() }
  if ($PreviewSeconds -gt 0) {
    $tip.Text = "自检预览：$PreviewSeconds 秒后自动关闭"
    $previewTimer.Start()
  }
})

$form.Add_Resize({ Set-Layout })

$form.Add_MouseDown({
  param($s, $e)
  if ($e.Button -ne [System.Windows.Forms.MouseButtons]::Left) { return }
  # 逃生口：左上角 80x80 连点 5 次（与 home 黑屏同一约定，界面上不提示）
  if ($e.X -le 80 -and $e.Y -le 80) {
    $script:cornerHit++
    if ($script:cornerHit -ge 5) { Exit-ScreenLock; return }
  }
  $box.Focus()
})

$form.Add_KeyDown({
  param($s, $e)
  if ($e.Control -and $e.Alt -and $e.Shift -and $e.KeyCode -eq [System.Windows.Forms.Keys]::Q) {
    $e.SuppressKeyPress = $true
    Exit-ScreenLock
    return
  }
  if ($e.KeyCode -eq [System.Windows.Forms.Keys]::Enter) { $e.SuppressKeyPress = $true; Invoke-Submit }
  elseif ($e.KeyCode -eq [System.Windows.Forms.Keys]::Escape) { $e.SuppressKeyPress = $true }
})

$box.Add_KeyDown({
  param($s, $e)
  if ($e.Control -and $e.Alt -and $e.Shift -and $e.KeyCode -eq [System.Windows.Forms.Keys]::Q) {
    $e.SuppressKeyPress = $true
    Exit-ScreenLock
    return
  }
  if ($e.KeyCode -eq [System.Windows.Forms.Keys]::Enter) { $e.SuppressKeyPress = $true; Invoke-Submit }
  elseif ($e.KeyCode -eq [System.Windows.Forms.Keys]::Escape) { $e.SuppressKeyPress = $true }
})

$form.Add_FormClosing({
  param($s, $e)
  if (-not $script:allowClose) { $e.Cancel = $true }
})

# -DryRun：只把控件建起来验证脚本可用（CI/自检用），不装钩子、不隐藏任务栏、不盖屏。
if ($DryRun) {
  $form.Dispose()
  # guard= 方便自检判断 C# 是否真的编译成功（Add-Type 失败会被 catch 吞掉）
  $guardOk = [bool]([System.Management.Automation.PSTypeName]'LockGuard').Type
  Write-Output "dry-run-ok guard=$guardOk"
  exit 0
}

# 用 Application.Run(form) 而不是 ShowDialog：Run 内部走 Form.Show()（显式 SW_SHOW），
# 不会继承父进程 STARTUPINFO 的 SW_HIDE；ShowDialog 走 SW_SHOWDEFAULT，会被继承的
# SW_HIDE 静默吃掉（进程活着、窗永远不出现，正是「点了没反应」的成因）。
try {
  [System.Windows.Forms.Application]::Run($form)
} finally {
  # 任何退出路径（解锁/异常/钩子被杀后的收尾）都必须还原系统状态
  Restore-System
}
