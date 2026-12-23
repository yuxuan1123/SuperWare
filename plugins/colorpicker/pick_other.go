//go:build !windows

package main

import "errors"

// 非 Windows：全局取色仅 Windows 实现（WH_MOUSE_LL/GetPixel）。
// 历史与状态接口仍可用；pick.start 回明确错误（-32004）。

func startHook(_ func(hookEvent)) error {
	return errors.New("全局取色仅支持 Windows（当前平台无 Win32 鼠标钩子/屏幕采样）")
}

func stopHook() bool { return false }
