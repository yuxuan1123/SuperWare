// sync：剪贴板跨设备同步（§16.1 app/Go，M5 段 F 迁移）。
//
// 边界（判据 3）：同步引擎属于宿主主进程正式模块（ui/src/main/clipboard-sync.ts，
// 轮询 + clipboard.changed 宿主源事件广播 + hostWriteText 抑制），本插件
// 只做**声明与设置面**：
//   - 权限 []：不调任何 gate（无 file_read/file_write/network/execute_command/
//     spawn_process 调用），不建 socket、不起子进程、不落盘用户数据；
//   - 只返回声明快照、校验候选设置、声明事件契约。
//
// 不提供任何插件侧逃逸通道（引擎接线仍由宿主模块承担，插件重启/崩溃不影响
// 宿主轮询）。
package main

import (
	"encoding/json"
	"strings"

	sdk "superware/sdk/go"
)

const (
	engineName        = "host:clipboard-sync"
	engineOwner       = "host-main"
	engineModule      = "ui/src/main/clipboard-sync.ts"
	intervalKey       = "clipboardSyncMs"
	defaultInterval   = 3000
	minInterval       = 500
	maxInterval       = 60000
	defaultMaxText    = 1048576
	maxMaxText        = 8388608
	eventType         = "clipboard.changed"
	defaultDeviceName = ""
)

func paramErr(msg string) *sdk.Error {
	return &sdk.Error{Code: -32602, Message: msg, Data: &sdk.ErrorData{Diag: "E_INVALID_PARAMS"}}
}

// settings 是候选设置的规范化形态（声明面，不落盘）。
type settings struct {
	Enabled       bool   `json:"enabled"`
	IntervalMs    int    `json:"intervalMs"`
	DeviceName    string `json:"deviceName"`
	MaxTextBytes  int    `json:"maxTextBytes"`
	IncludeImages bool   `json:"includeImages"`
}

func defaultSettings() settings {
	return settings{
		Enabled:      true,
		IntervalMs:   defaultInterval,
		DeviceName:   defaultDeviceName,
		MaxTextBytes: defaultMaxText,
	}
}

func handleState(_ json.RawMessage, _ *sdk.Channel) (any, error) {
	return map[string]any{
		"engine":         engineName,
		"engineOwner":    engineOwner,
		"engineModule":   engineModule,
		"intervalKey":    intervalKey,
		"intervalMs":     defaultInterval,
		"minIntervalMs":  minInterval,
		"maxIntervalMs":  maxInterval,
		"maxTextBytes":   defaultMaxText,
		"event":          eventType,
		"permissions":    []string{},
		"escapeChannels": []string{},
		"settings":       defaultSettings(),
	}, nil
}

func handleEvents(_ json.RawMessage, _ *sdk.Channel) (any, error) {
	return map[string]any{
		"ok": true,
		"events": []map[string]any{
			{
				"type":   eventType,
				"source": "host",
				"fields": []string{"text", "ts"},
				"desc":   "宿主主进程 clipboard-sync 检测到外部剪贴板文本变化后广播（hostWriteText 写入抑制一次）",
			},
		},
	}, nil
}

func handleValidate(raw json.RawMessage, _ *sdk.Channel) (any, error) {
	var in map[string]any
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, paramErr("validate 参数须为对象")
	}
	for k := range in {
		switch k {
		case "enabled", "intervalMs", "deviceName", "maxTextBytes", "includeImages":
		default:
			return nil, paramErr("未知设置字段: " + k)
		}
	}
	out := defaultSettings()
	if v, ok := in["enabled"]; ok {
		b, isBool := v.(bool)
		if !isBool {
			return nil, paramErr("enabled 须为布尔")
		}
		out.Enabled = b
	}
	if v, ok := in["intervalMs"]; ok {
		n, isNum := v.(float64)
		if !isNum || n != float64(int(n)) {
			return nil, paramErr("intervalMs 须为整数")
		}
		iv := int(n)
		if iv < minInterval || iv > maxInterval {
			return nil, paramErr("intervalMs 须在 500-60000（宿主 clipboardSyncMs 下限 500）")
		}
		out.IntervalMs = iv
	}
	if v, ok := in["deviceName"]; ok {
		s, isStr := v.(string)
		if !isStr {
			return nil, paramErr("deviceName 须为字符串")
		}
		s = strings.TrimSpace(s)
		if len([]rune(s)) > 64 {
			return nil, paramErr("deviceName 最长 64 字符")
		}
		out.DeviceName = s
	}
	if v, ok := in["maxTextBytes"]; ok {
		n, isNum := v.(float64)
		if !isNum || n != float64(int(n)) {
			return nil, paramErr("maxTextBytes 须为整数")
		}
		nb := int(n)
		if nb < 1 || nb > maxMaxText {
			return nil, paramErr("maxTextBytes 须在 1-8388608")
		}
		out.MaxTextBytes = nb
	}
	if v, ok := in["includeImages"]; ok {
		b, isBool := v.(bool)
		if !isBool {
			return nil, paramErr("includeImages 须为布尔")
		}
		out.IncludeImages = b
	}
	return map[string]any{"ok": true, "normalized": out}, nil
}

func main() {
	sdk.Main(map[string]sdk.Handler{
		"state":    handleState,
		"validate": handleValidate,
		"events":   handleEvents,
	}, sdk.MainOpts{})
}
