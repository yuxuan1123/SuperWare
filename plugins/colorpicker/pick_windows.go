//go:build windows

// pick_windows.go：全局取色（WH_MOUSE_LL 低级鼠标钩子 + GetPixel 采样）。
//
// 线程模型：钩子装在独立 OS 线程（LockOSThread）并跑消息循环；
// 右键抬起时在钩子回调里直接采样（GetPixel 很快），事件经有缓冲 channel
// 交给转发 goroutine 调 SDK（不阻塞钩子线程）。
// 退出：Esc 全局热键（RegisterHotKey，取色期间生效）或双击右键。
package main

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

const (
	whMouseLL     = 14
	wmRButtonDown = 0x0204
	wmRButtonUp   = 0x0205
	wmHotKey      = 0x0312
	wmApp         = 0x8000
	wmAppExit     = wmApp + 9
	modNoRepeat   = 0x4000
	vkEscape      = 0x1B
	pmNoRemove    = 0x0000
	hotkeyID      = 0x4343
	// DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 = (HANDLE)-4
	dpiPerMonitorAwareV2 = ^uintptr(3)
)

type point struct {
	X int32
	Y int32
}

type msllHookStruct struct {
	Pt        point
	MouseData uint32
	Flags     uint32
	Time      uint32
	ExtraInfo uintptr
}

type winMsg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      point
}

var (
	user32                       = syscall.NewLazyDLL("user32.dll")
	gdi32                        = syscall.NewLazyDLL("gdi32.dll")
	kernel32                     = syscall.NewLazyDLL("kernel32.dll")
	procSetWindowsHookExW        = user32.NewProc("SetWindowsHookExW")
	procCallNextHookEx           = user32.NewProc("CallNextHookEx")
	procUnhookWindowsHookEx      = user32.NewProc("UnhookWindowsHookEx")
	procGetMessageW              = user32.NewProc("GetMessageW")
	procPeekMessageW             = user32.NewProc("PeekMessageW")
	procTranslateMessage         = user32.NewProc("TranslateMessage")
	procDispatchMessageW         = user32.NewProc("DispatchMessageW")
	procPostThreadMessageW       = user32.NewProc("PostThreadMessageW")
	procRegisterHotKey           = user32.NewProc("RegisterHotKey")
	procUnregisterHotKey         = user32.NewProc("UnregisterHotKey")
	procSetThreadDpiAwarenessCtx = user32.NewProc("SetThreadDpiAwarenessContext")
	procGetModuleHandleW         = kernel32.NewProc("GetModuleHandleW")
	procGetCurrentThreadID       = kernel32.NewProc("GetCurrentThreadId")
	procCreateDCW                = gdi32.NewProc("CreateDCW")
	procDeleteDC                 = gdi32.NewProc("DeleteDC")
	procGetPixel                 = gdi32.NewProc("GetPixel")
)

type hookSession struct {
	events  chan hookEvent
	onEvent func(hookEvent)
	ready   chan struct{}
	done    chan struct{}
	tid     atomic.Uint32
	hook    uintptr
	startErr error

	// 双击判定（只在钩子线程读写）
	lastTime uint32
	lastX    int32
	lastY    int32
}

var (
	hookMu       sync.Mutex
	curHook      *hookSession
	activeHook   atomic.Pointer[hookSession]
	hookProcOnce = syscall.NewCallback(mouseHookProc)
)

// mouseHookProc 是 WH_MOUSE_LL 回调（在钩子线程被系统调用）。
func mouseHookProc(nCode, wParam, lParam uintptr) uintptr {
	if int32(nCode) >= 0 && lParam != 0 {
		if wParam == wmRButtonDown {
			return 0 // 吞掉右键按下，避免目标程序弹菜单
		}
		if wParam == wmRButtonUp {
			s := activeHook.Load()
			if s != nil {
				info := (*msllHookStruct)(ptrFromUintptr(lParam))
				s.onRightUp(info)
			}
			return 0
		}
	}
	r, _, _ := procCallNextHookEx.Call(0, nCode, wParam, lParam)
	return r
}

// onRightUp 处理右键抬起：双击判定 / 采样并投递事件。
func (s *hookSession) onRightUp(info *msllHookStruct) {
	dt := info.Time - s.lastTime
	moved := abs32(info.Pt.X-s.lastX) > 5 || abs32(info.Pt.Y-s.lastY) > 5
	if !moved && dt < 350 {
		// 双击右键：退出取色
		s.lastTime = 0
		s.push(hookEvent{Type: "end", Msg: "double"})
		if tid := s.tid.Load(); tid != 0 {
			procPostThreadMessageW.Call(uintptr(tid), wmAppExit, 0, 0)
		}
		return
	}
	s.lastTime, s.lastX, s.lastY = info.Time, info.Pt.X, info.Pt.Y
	hex := sampleColor(info.Pt.X, info.Pt.Y)
	s.push(hookEvent{Type: "rightclick", Hex: hex})
}

// ptrFromUintptr 把回调的 lParam（uintptr）还原为指针。
// 经 *unsafe.Pointer 中转是标准写法：直接 unsafe.Pointer(uintptr) 会被 go vet
// 的 unsafeptr 检查拒绝。
func ptrFromUintptr(u uintptr) unsafe.Pointer {
	return *(*unsafe.Pointer)(unsafe.Pointer(&u))
}

func abs32(v int32) int32 {
	if v < 0 {
		return -v
	}
	return v
}

func (s *hookSession) push(ev hookEvent) {
	select {
	case s.events <- ev:
	default:
		// 事件队列满（极小概率）：丢弃，不阻塞钩子线程
	}
}

// sampleColor 采样屏幕 (x,y) 像素（物理/虚拟坐标口径与 GetCursorPos 一致）。
// 用 CreateDCW("DISPLAY") 而非 GetDC(NULL)：多屏且副屏在左/上方时虚拟坐标为负，
// DISPLAY DC 覆盖整个虚拟屏。
func sampleColor(x, y int32) string {
	name, _ := syscall.UTF16PtrFromString("DISPLAY")
	hdc, _, _ := procCreateDCW.Call(uintptr(unsafe.Pointer(name)), 0, 0, 0)
	if hdc == 0 {
		return "#000000"
	}
	defer procDeleteDC.Call(hdc)
	r, _, _ := procGetPixel.Call(hdc, uintptr(x), uintptr(y))
	if int32(r) == -1 { // CLR_INVALID
		return "#000000"
	}
	rr := byte(r & 0xFF)
	gg := byte((r >> 8) & 0xFF)
	bb := byte((r >> 16) & 0xFF)
	return fmt.Sprintf("#%02x%02x%02x", rr, gg, bb)
}

// run 是钩子线程主体：装钩子 → 注册 Esc → 消息循环 → 清理。
func (s *hookSession) run() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	// 线程级 DPI 感知（失败则按虚拟化坐标工作，GetCursorPos 与 DC 仍自洽）
	procSetThreadDpiAwarenessCtx.Call(dpiPerMonitorAwareV2)

	// 强制创建线程消息队列，保证 PostThreadMessageW 可投递
	var msg winMsg
	procPeekMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, pmNoRemove)
	s.tid.Store(getCurrentThreadID())

	hmod, _, _ := procGetModuleHandleW.Call(0)
	hook, _, e1 := procSetWindowsHookExW.Call(whMouseLL, hookProcOnce, hmod, 0)
	if hook == 0 {
		s.startErr = fmt.Errorf("SetWindowsHookExW 失败: %v", e1)
		close(s.ready)
		close(s.done)
		return
	}
	s.hook = hook
	activeHook.Store(s)

	if r, _, e2 := procRegisterHotKey.Call(0, hotkeyID, modNoRepeat, vkEscape); r == 0 {
		fmt.Fprintf(os.Stderr, "[colorpicker] RegisterHotKey(Esc) 失败: %v\n", e2)
	}
	close(s.ready)

	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		if msg.Message == wmAppExit {
			break
		}
		if msg.Message == wmHotKey {
			s.push(hookEvent{Type: "end", Msg: "esc"})
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}

	procUnregisterHotKey.Call(0, hotkeyID)
	procUnhookWindowsHookEx.Call(s.hook)
	activeHook.Store(nil)
	close(s.done)
}

// getCurrentThreadID 经 kernel32 取当前线程 id（Windows 线程 id 即 GetCurrentThreadId）。
func getCurrentThreadID() uint32 {
	r, _, _ := procGetCurrentThreadID.Call()
	return uint32(r)
}

// startHook 启动钩子线程并等待就绪（3s 超时）。
func startHook(onEvent func(hookEvent)) error {
	hookMu.Lock()
	if curHook != nil {
		select {
		case <-curHook.done:
			curHook = nil
		default:
			hookMu.Unlock()
			return nil // 已在运行（幂等）
		}
	}
	s := &hookSession{
		events:  make(chan hookEvent, 16),
		onEvent: onEvent,
		ready:   make(chan struct{}),
		done:    make(chan struct{}),
	}
	curHook = s
	hookMu.Unlock()

	// 事件转发 goroutine（不阻塞钩子线程）
	go func() {
		for ev := range s.events {
			s.onEvent(ev)
		}
	}()
	go func() {
		s.run()
		close(s.events)
	}()

	select {
	case <-s.ready:
	case <-time.After(3 * time.Second):
		return errors.New("钩子线程启动超时")
	}
	if s.startErr != nil {
		return s.startErr
	}
	return nil
}

// stopHook 请求钩子线程退出并等待（≤2s）。返回之前是否处于取色中。
func stopHook() bool {
	hookMu.Lock()
	s := curHook
	curHook = nil
	hookMu.Unlock()
	if s == nil {
		return false
	}
	select {
	case <-s.done:
		return false
	default:
	}
	if tid := s.tid.Load(); tid != 0 {
		procPostThreadMessageW.Call(uintptr(tid), wmAppExit, 0, 0)
	}
	select {
	case <-s.done:
	case <-time.After(2 * time.Second):
	}
	return true
}
