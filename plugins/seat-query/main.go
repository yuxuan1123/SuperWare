// seat-query：座位查询 app 插件（§16.1，M5 段 E 迁移）。
//
// 数据源：lark-cli sheets +workbook-export 导出 xlsx → python _xlsx_to_json.py
// → 完整 JSON payload（保留飞书原始样式：fill 色 / fontColor / bold / 合并范围 /
// 行高列宽 / 多行文值），落 OCT_PLUGIN_DATA/floor-data.json。
//
// 权限面（与 manifest 一一对应，TestPluginPermsHonest 校验）：
//   - execute_command → gate.execute_command（lark-cli 导出 / python 转换）
//
// 凭据（§13.3）：表格令牌不进源码/配置/插件内存——gate.execute_command 的
// args 里写 {{secret:SPREADSHEET_TOKEN}} 占位符，内核从 state/secrets.json
// 该插件分桶取明文代填；缺凭据时内核回 -32004（含「密钥库缺少凭据」），
// 插件原样上报明确错误，不崩不伪造。
//
// 落盘：OCT_PLUGIN_DATA/{seat-query.json 配置, cache.json 元数据,
// seat-latest.xlsx 最近导出, floor-data.json 解析结果}。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	sdk "superware/sdk/go"
)

func paramErr(msg string) *sdk.Error {
	return &sdk.Error{Code: -32602, Message: msg, Data: &sdk.ErrorData{Diag: "E_INVALID_PARAMS"}}
}

func pluginErr(msg string) *sdk.Error {
	return &sdk.Error{Code: -32004, Message: msg, Data: &sdk.ErrorData{Diag: "E_PLUGIN_STATE"}}
}

func dataDir(ch *sdk.Channel) string {
	d := ch.DataDir()
	if d == "" || d == "." {
		d = "data"
	}
	_ = os.MkdirAll(d, 0o755)
	return d
}

func payloadPath(ch *sdk.Channel) string { return filepath.Join(dataDir(ch), "floor-data.json") }
func xlsxPath(ch *sdk.Channel) string    { return filepath.Join(dataDir(ch), "seat-latest.xlsx") }
func metaPath(ch *sdk.Channel) string    { return filepath.Join(dataDir(ch), "cache.json") }

// ── 缓存元数据 ──────────────────────────────────────────────────

type cacheMeta struct {
	UpdatedAt   int64 `json:"updatedAt"`
	NextRefresh int64 `json:"nextRefresh"`
	Revision    int64 `json:"revision"`
}

type store struct {
	mu         sync.Mutex
	refreshMu  sync.Mutex
	meta       cacheMeta
	lastErr    string
	refreshing bool
}

var (
	stOnce sync.Once
	st     *store
)

func getStore() *store {
	stOnce.Do(func() { st = &store{} })
	return st
}

func (s *store) loadMeta(ch *sdk.Channel) {
	b, err := os.ReadFile(metaPath(ch))
	if err != nil {
		return
	}
	var m cacheMeta
	if json.Unmarshal(b, &m) != nil {
		return
	}
	s.mu.Lock()
	s.meta = m
	s.mu.Unlock()
}

func (s *store) saveMetaLocked(ch *sdk.Channel) {
	b, err := json.MarshalIndent(s.meta, "", "  ")
	if err != nil {
		return
	}
	p := metaPath(ch)
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return
	}
	_ = os.Rename(tmp, p)
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// ── gate.execute_command 调用（经 SDK 通用内核请求；§13.3 占位符由内核代填）──

func execGate(ctx context.Context, ch *sdk.Channel, command string, args []string, cwd string, timeoutMs int64) (map[string]any, error) {
	params := map[string]any{
		"command":    command,
		"args":       args,
		"timeout_ms": timeoutMs,
	}
	if cwd != "" {
		params["cwd"] = cwd
	}
	res, err := ch.CallKernel(ctx, "gate.execute_command", params)
	if err != nil {
		return nil, err
	}
	m, _ := res.(map[string]any)
	if m == nil {
		return nil, errors.New("gate.execute_command 响应格式异常")
	}
	return m, nil
}

func intField(m map[string]any, key string) int {
	switch v := m[key].(type) {
	case float64:
		return int(v)
	case int:
		return v
	}
	return 0
}

func strField(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return s
}

// isSecretMissing 判断内核错误是否为「密钥库缺凭据/未装配」（换候选无意义）。
func isSecretMissing(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "密钥库缺少凭据") || strings.Contains(msg, "密钥库未装配")
}

// ── 刷新核心：导出 xlsx → 转 JSON ──────────────────────────────

func (s *store) refresh(ctx context.Context, ch *sdk.Channel) error {
	s.refreshMu.Lock()
	defer s.refreshMu.Unlock()

	s.mu.Lock()
	if s.refreshing {
		s.mu.Unlock()
		return errors.New("刷新已在进行中")
	}
	s.refreshing = true
	s.mu.Unlock()

	err := s.refreshInternal(ctx, ch)

	s.mu.Lock()
	s.refreshing = false
	if err != nil {
		s.lastErr = err.Error()
		s.mu.Unlock()
		return err
	}
	s.lastErr = ""
	now := time.Now()
	interval := time.Duration(loadConfig(ch).RefreshIntervalMinutes) * time.Minute
	s.meta.UpdatedAt = now.Unix()
	s.meta.NextRefresh = now.Add(interval).Unix()
	s.meta.Revision++
	s.saveMetaLocked(ch)
	s.mu.Unlock()
	return nil
}

func (s *store) refreshInternal(ctx context.Context, ch *sdk.Channel) error {
	cfg := loadConfig(ch)

	// 1) 导出整个 workbook 到 xlsx。
	//    lark-cli 只允许写「当前工作目录 / 账户临时目录 / home/files」，
	//    所以导出到系统临时目录并把 cwd 一并设为该临时目录（gate cwd 参数）。
	tmpDir, err := os.MkdirTemp("", "seat-query-")
	if err != nil {
		return fmt.Errorf("创建临时目录失败: %w", err)
	}
	defer os.RemoveAll(tmpDir)
	tmpXlsx := filepath.Join(tmpDir, "seat-latest.xlsx")

	exportArgs := []string{
		"sheets", "+workbook-export",
		"--spreadsheet-token", "{{secret:" + tokenSecretKey + "}}",
		"--file-extension", "xlsx",
		"--output-path", tmpXlsx,
	}
	var exportErr error
	exported := false
	for _, bin := range larkCandidates(ch, cfg) {
		res, err := execGate(ctx, ch, bin, exportArgs, tmpDir, 60000)
		if err != nil {
			if isSecretMissing(err) {
				return err
			}
			exportErr = fmt.Errorf("lark-cli 导出失败（%s）: %v", bin, err)
			continue
		}
		if code := intField(res, "exitCode"); code != 0 {
			msg := clip(strField(res, "stderr"), 300)
			if msg == "" {
				msg = "(无 stderr 输出)"
			}
			exportErr = fmt.Errorf("lark-cli 导出失败（%s）: 退出码 %d: %s", bin, code, msg)
			continue
		}
		if !fileExists(tmpXlsx) {
			exportErr = fmt.Errorf("lark-cli 导出后未生成文件（%s）: %s", bin, tmpXlsx)
			continue
		}
		exported = true
		break
	}
	if !exported {
		if exportErr == nil {
			exportErr = errors.New("未找到可用的 lark-cli")
		}
		return exportErr
	}

	// 留一份 xlsx 到数据目录，便于排查（state.info.xlsx）。
	if b, rerr := os.ReadFile(tmpXlsx); rerr == nil {
		p := xlsxPath(ch)
		tmp := p + ".tmp"
		if os.WriteFile(tmp, b, 0o644) == nil {
			_ = os.Rename(tmp, p)
		}
	}

	// 2) 调 _xlsx_to_json.py 转 payload（逐个 python 候选：打包环境可能没
	//    把 python 放 PATH，或某解释器缺 openpyxl）。
	script := filepath.Join(pluginHome(ch), "_xlsx_to_json.py")
	if !isFile(script) {
		return fmt.Errorf("转换脚本缺失: %s", script)
	}
	outPath := payloadPath(ch)
	var convErr error
	converted := false
	for _, bin := range pythonCandidates(ch, cfg) {
		res, err := execGate(ctx, ch, bin, []string{script, tmpXlsx, outPath}, "", 120000)
		if err != nil {
			convErr = fmt.Errorf("xlsx→json 失败（%s）: %v", bin, err)
			continue
		}
		if code := intField(res, "exitCode"); code != 0 {
			msg := clip(strField(res, "stderr"), 300)
			if msg == "" {
				msg = "(无 stderr 输出)"
			}
			convErr = fmt.Errorf("xlsx→json 失败（%s）: 退出码 %d: %s", bin, code, msg)
			continue
		}
		if !fileExists(outPath) {
			convErr = fmt.Errorf("xlsx→json 未产出 payload（%s）: %s", bin, outPath)
			continue
		}
		converted = true
		break
	}
	if !converted {
		if convErr == nil {
			convErr = errors.New("未找到可用的 python")
		}
		return convErr
	}
	return nil
}

// start 启动后台自动刷新（load_mode=always）：首次无 payload 立即刷新；
// 之后每 30s 检查 nextRefresh 是否到期。配置改动下轮生效。
func (s *store) start(ch *sdk.Channel) {
	s.loadMeta(ch)
	s.mu.Lock()
	if s.meta.NextRefresh == 0 {
		s.meta.NextRefresh = time.Now().Add(time.Duration(loadConfig(ch).RefreshIntervalMinutes) * time.Minute).Unix()
	}
	s.mu.Unlock()

	go func() {
		if !fileExists(payloadPath(ch)) {
			ctx, cancel := context.WithTimeout(context.Background(), 170*time.Second)
			_ = s.refresh(ctx, ch)
			cancel()
		}
		tk := time.NewTicker(30 * time.Second)
		defer tk.Stop()
		for range tk.C {
			s.mu.Lock()
			due := time.Now().Unix() >= s.meta.NextRefresh
			s.mu.Unlock()
			if !due {
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), 170*time.Second)
			_ = s.refresh(ctx, ch)
			cancel()
		}
	}()
}

// ── 视图与接口 ──────────────────────────────────────────────────

func stateView(ch *sdk.Channel) map[string]any {
	s := getStore()
	s.mu.Lock()
	meta, lastErr, refreshing := s.meta, s.lastErr, s.refreshing
	s.mu.Unlock()

	info := map[string]any{
		"cache":     fileExists(payloadPath(ch)),
		"xlsx":      fileExists(xlsxPath(ch)),
		"dataDir":   dataDir(ch),
		"payload":   payloadPath(ch),
		"secretKey": tokenSecretKey,
	}
	if lastErr != "" {
		info["lastError"] = lastErr
	}
	if b, err := os.ReadFile(payloadPath(ch)); err == nil {
		var m map[string]any
		if json.Unmarshal(b, &m) == nil {
			floors := map[string]any{}
			for fname, data := range m {
				if d, ok := data.(map[string]any); ok {
					cells, _ := d["cells"].([]any)
					merges, _ := d["merges"].([]any)
					floors[fname] = map[string]any{
						"cells":    len(cells),
						"merges":   len(merges),
						"rowCount": d["rowCount"],
						"colCount": d["colCount"],
					}
				}
			}
			info["floors"] = floors
		}
	}
	return map[string]any{
		"updatedAt":      meta.UpdatedAt,
		"nextRefresh":    meta.NextRefresh,
		"revision":       meta.Revision,
		"refreshing":     refreshing,
		"refreshMinutes": loadConfig(ch).RefreshIntervalMinutes,
		"info":           info,
	}
}

func handleState(_ json.RawMessage, ch *sdk.Channel) (any, error) {
	return stateView(ch), nil
}

func handleData(_ json.RawMessage, ch *sdk.Channel) (any, error) {
	b, err := os.ReadFile(payloadPath(ch))
	if err != nil {
		return nil, pluginErr("payload 尚未生成，请先刷新（seat-query.refresh）")
	}
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return nil, pluginErr("payload 损坏: " + err.Error())
	}
	return v, nil
}

func handleRefresh(_ json.RawMessage, ch *sdk.Channel) (any, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 170*time.Second)
	defer cancel()
	if err := getStore().refresh(ctx, ch); err != nil {
		return nil, pluginErr("刷新失败: " + err.Error())
	}
	return stateView(ch), nil
}

func handleQuery(raw json.RawMessage, ch *sdk.Channel) (any, error) {
	var q struct {
		Keyword string `json:"keyword"`
	}
	if len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &q); err != nil {
			return nil, paramErr("query 参数非法")
		}
	}
	keyword := strings.ToLower(strings.TrimSpace(q.Keyword))
	if keyword == "" {
		return map[string]any{"matches": []any{}, "total": 0}, nil
	}
	b, err := os.ReadFile(payloadPath(ch))
	if err != nil {
		return nil, pluginErr("payload 尚未生成，请先刷新（seat-query.refresh）")
	}
	var payload map[string]any
	if err := json.Unmarshal(b, &payload); err != nil {
		return nil, pluginErr("payload 损坏: " + err.Error())
	}
	out := []any{}
	for fname, data := range payload {
		fd, ok := data.(map[string]any)
		if !ok {
			continue
		}
		cells, _ := fd["cells"].([]any)
		for _, cRaw := range cells {
			c, ok := cRaw.(map[string]any)
			if !ok {
				continue
			}
			val := strings.ToLower(fmt.Sprintf("%v", c["value"]))
			if strings.Contains(val, keyword) {
				cp := map[string]any{}
				for k, v := range c {
					cp[k] = v
				}
				cp["floor"] = fname
				out = append(out, cp)
			}
		}
	}
	return map[string]any{"matches": out, "total": len(out)}, nil
}

func main() {
	sdk.Main(map[string]sdk.Handler{
		"state":   handleState,
		"data":    handleData,
		"refresh": handleRefresh,
		"query":   handleQuery,
	}, sdk.MainOpts{
		OnReady: func(ch *sdk.Channel) {
			getStore().start(ch)
		},
	})
}
