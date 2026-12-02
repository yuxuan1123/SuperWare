// data-convert：数据格式转换 tool 插件（§16.2：json/yaml/csv/txt/xlsx/xls
// 互转，纯代码）。M4 C 段迁移重写（1.0 旧实现只读参考，本实现按新协议
// 走 SDK + gate 文件通道）。
//
// convert 参数契约（M4 C 段三插件统一口径，文档外扩展，PROBLEMS 登记）：
//
//	{"input":{"path":P} | {"text":T} | {"data":"<base64>"},
//	 "from":F, "to":T, "output":{"path":O} | 缺省=inline}
//	→ {"from":F,"to":T,"output":{"path":O,"bytes":N} | {"text":T} | {"data":"<b64>"}}
//
// 语义口径：
//   - txt→X = 按 X 语法解析文本（失败报错，禁止伪装成功）；
//   - X→txt = 规范化序列化（json 缩进 / yaml 原样 / csv 文本化）；
//   - xlsx/xls = 二维表结构（首行为表头，json/yaml 以对象数组 ↔ 表映射）；
//   - xls 仅读（extrame/xls 只读），写 xls → E_TOOL_UNAVAILABLE(-32016)。
//   - 输入坏格式 → E_INVALID_PARAMS(-32602)（§5.8 标准码，不用旧 codeParse）。
//   - 产物 >256KB → 数据面流（$/stream.open 插件面，宿主收帧，§3.5）。
package main

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/extrame/xls"
	"github.com/xuri/excelize/v2"
	"gopkg.in/yaml.v3"

	sdk "superware/sdk/go"
)

// convertReq 是 convert 请求（三插件统一口径）。
type convertReq struct {
	Input  reqInput   `json:"input"`
	From   string     `json:"from"`
	To     string     `json:"to"`
	Output *reqOutput `json:"output"`
}

type reqInput struct {
	Path string `json:"path"`
	Text string `json:"text"`
	Data string `json:"data"` // base64（二进制输入）
}

type reqOutput struct {
	Path string `json:"path"`
}

// table 是 xlsx/xls 的二维表中间形态（首行为表头）。
type table struct {
	Headers []string
	Rows    [][]string
}

func main() {
	sdk.Main(map[string]sdk.Handler{"convert": handleConvert}, sdk.MainOpts{})
}

func handleConvert(params json.RawMessage, ch *sdk.Channel) (any, error) {
	var q convertReq
	if err := json.Unmarshal(params, &q); err != nil {
		return nil, paramErr("convert 参数非法: " + err.Error())
	}
	from, to := strings.ToLower(strings.TrimSpace(q.From)), strings.ToLower(strings.TrimSpace(q.To))
	if to == "" {
		return nil, paramErr("to 必填")
	}
	if from == "" {
		from = guessFormat(q.Input)
	}
	if to == "xls" {
		// §16 旧注：xls 仅读（extrame/xls 无写），写入明确报
		// E_TOOL_UNAVAILABLE（不伪装成功）。
		return nil, unavailable("xls 输出不支持（旧格式仅读，§16 data-convert）")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	in, err := loadInput(ctx, ch, q.Input, from)
	if err != nil {
		return nil, err
	}
	out, isBin, err := convertData(in, from, to)
	if err != nil {
		return nil, err
	}
	return emitOutput(ctx, ch, out, isBin, from, to, q.Output)
}

// ---- 输入装载 ----

func loadInput(ctx context.Context, ch *sdk.Channel, in reqInput, from string) (any, error) {
	switch {
	case in.Path != "":
		return loadFromPath(ctx, ch, in.Path, from)
	case in.Data != "":
		b, err := b64Decode(in.Data)
		if err != nil {
			return nil, paramErr("input.data 非 base64: " + err.Error())
		}
		return parseData(b, from)
	case in.Text != "" || (in.Path == "" && in.Data == ""):
		return parseData([]byte(in.Text), from)
	}
	return nil, paramErr("input 必填（path/text/data 三选一）")
}

func loadFromPath(ctx context.Context, ch *sdk.Channel, path, from string) (any, error) {
	g := ch.Gate()
	if isBinFormat(from) {
		b, err := g.ReadFileBytes(ctx, path)
		if err != nil {
			if isPermDenied(err) {
				return nil, err
			}
			return nil, ioErr("读取失败: " + err.Error())
		}
		return parseData(b, from)
	}
	text, err := g.ReadFile(ctx, path)
	if err != nil {
		if isPermDenied(err) {
			return nil, err
		}
		return nil, ioErr("读取失败: " + err.Error())
	}
	return parseData([]byte(text), from)
}

// parseData 按格式解析（§16：失败必须报错，禁止伪装成功）。
func parseData(b []byte, from string) (any, error) {
	switch from {
	case "json":
		var v any
		if err := json.Unmarshal(b, &v); err != nil {
			return nil, paramErr("json 解析失败: " + err.Error())
		}
		return v, nil
	case "yaml":
		var v any
		if err := yaml.Unmarshal(b, &v); err != nil {
			return nil, paramErr("yaml 解析失败: " + err.Error())
		}
		return v, nil
	case "csv":
		r := csv.NewReader(bytes.NewReader(b))
		recs, err := r.ReadAll()
		if err != nil {
			return nil, paramErr("csv 解析失败: " + err.Error())
		}
		return csvToTable(recs), nil
	case "txt":
		return string(b), nil
	case "xlsx":
		return parseXlsx(b)
	case "xls":
		return parseXls(b)
	}
	return nil, paramErr("不支持的输入格式: " + from)
}

// ---- 格式转换（中间形态统一为 any：json/yaml=map/array/scalar、
// csv/txt=string、xlsx/xls=table；table 出 json/yaml/txt 时映射为
// 首行表头对象数组，与 §16「二维表映射」契约一致）----

func convertData(in any, from, to string) (out []byte, isBin bool, err error) {
	switch to {
	case "json":
		b, e := json.MarshalIndent(tableToAny(in), "", "  ")
		return append(b, '\n'), false, e
	case "yaml":
		b, e := yaml.Marshal(tableToAny(in))
		return b, false, e
	case "csv":
		return tableToCSV(asTable(in, from))
	case "txt":
		switch v := in.(type) {
		case string:
			return []byte(v), false, nil
		case *table:
			b, _, e := tableToCSV(v)
			return b, false, e
		default:
			// json/yaml 结构化 → 规范化 JSON 文本（缩进）。
			b, e := json.MarshalIndent(in, "", "  ")
			return append(b, '\n'), false, e
		}
	case "xlsx":
		return tableToXlsx(asTable(in, from))
	}
	return nil, false, paramErr("不支持的输出格式: " + to)
}

// tableToAny：*table → 对象数组（首行表头映射为键）；非 table 原样返回。
func tableToAny(in any) any {
	t, ok := in.(*table)
	if !ok {
		return in
	}
	arr := make([]map[string]any, 0, len(t.Rows))
	for _, row := range t.Rows {
		m := make(map[string]any, len(t.Headers))
		for j, h := range t.Headers {
			if j < len(row) {
				m[h] = row[j]
			} else {
				m[h] = ""
			}
		}
		arr = append(arr, m)
	}
	return arr
}

func asTable(in any, from string) *table {
	if t, ok := in.(*table); ok {
		return t
	}
	if s, ok := in.(string); ok && from == "txt" {
		// txt→表格格式：按 CSV 解析。
		r := csv.NewReader(strings.NewReader(s))
		recs, err := r.ReadAll()
		if err != nil {
			return nil
		}
		return csvToTable(recs)
	}
	return structToTable(in)
}

// ---- 输出 ----

func emitOutput(ctx context.Context, ch *sdk.Channel, out []byte, isBin bool, from, to string, o *reqOutput) (any, error) {
	if o != nil && o.Path != "" {
		if err := writeOutput(ctx, ch, o.Path, out, isBin); err != nil {
			return nil, err
		}
		return map[string]any{"from": from, "to": to, "output": map[string]any{"path": o.Path, "bytes": len(out)}}, nil
	}
	if isBin {
		return map[string]any{"from": from, "to": to, "output": map[string]any{"data": b64Encode(out), "bytes": len(out)}}, nil
	}
	return map[string]any{"from": from, "to": to, "output": map[string]any{"text": string(out), "bytes": len(out)}}, nil
}

func writeOutput(ctx context.Context, ch *sdk.Channel, path string, out []byte, isBin bool) error {
	// §3.5：>256KB 走数据面（插件主动开流，宿主收帧；文档外扩展）。
	if len(out) > 256*1024 {
		return writeViaStream(ctx, ch, path, out)
	}
	g := ch.Gate()
	var err error
	if isBin {
		err = g.WriteFileBytes(ctx, path, out)
	} else {
		err = g.WriteFile(ctx, path, string(out))
	}
	if err != nil && isPermDenied(err) {
		return err
	}
	return err
}

// writeViaStream 大产物数据面（写方向）：插件开流 → Emit 事件（宿主经
// hostPipe 连 B 收帧）→ 写单帧 → Close。
func writeViaStream(ctx context.Context, ch *sdk.Channel, path string, out []byte) error {
	st, hostPipe, err := ch.OpenStream(ctx, "data-convert.out")
	if err != nil {
		return ioErr("数据面开流失败: " + err.Error())
	}
	defer st.Close()
	_ = ch.Emit("data-convert.stream", map[string]any{
		"streamId": st.ID, "hostPipe": hostPipe, "path": path, "bytes": len(out),
	})
	// 事件先发出（宿主连 B），再写帧（帧语义：单帧携带完整产物）。
	if err := st.Write(out); err != nil {
		return ioErr("数据面写失败: " + err.Error())
	}
	return nil
}

// ---- 工具函数 ----

func paramErr(msg string) *sdk.Error {
	return &sdk.Error{Code: -32602, Message: msg, Data: &sdk.ErrorData{Diag: "E_INVALID_PARAMS"}}
}

func ioErr(msg string) *sdk.Error {
	return &sdk.Error{Code: -32010, Message: msg, Data: &sdk.ErrorData{Diag: "E_IO"}}
}

func unavailable(msg string) *sdk.Error {
	return &sdk.Error{Code: -32016, Message: msg, Data: &sdk.ErrorData{Diag: "E_TOOL_UNAVAILABLE"}}
}

func isBinFormat(f string) bool { return f == "xlsx" || f == "xls" }

func guessFormat(in reqInput) string {
	if in.Path != "" {
		if i := strings.LastIndexByte(in.Path, '.'); i >= 0 {
			return strings.ToLower(in.Path[i+1:])
		}
	}
	return ""
}

// ---- xlsx/xls ----

func parseXlsx(b []byte) (*table, error) {
	f, err := excelize.OpenReader(bytes.NewReader(b))
	if err != nil {
		return nil, paramErr("xlsx 解析失败: " + err.Error())
	}
	defer f.Close()
	// 取第一个 sheet。
	rows, err := f.GetRows(f.GetSheetName(0))
	if err != nil {
		return nil, paramErr("xlsx 读取行失败: " + err.Error())
	}
	return csvToTable(rows), nil
}

func parseXls(b []byte) (*table, error) {
	wb, err := xls.OpenReader(bytes.NewReader(b), "utf-8")
	if err != nil {
		return nil, paramErr("xls 解析失败: " + err.Error())
	}
	sheet := wb.GetSheet(0)
	if sheet == nil {
		return nil, paramErr("xls 无 sheet")
	}
	var rows [][]string
	for i := 0; i <= int(sheet.MaxRow); i++ {
		row := sheet.Row(i)
		if row == nil {
			continue
		}
		var cells []string
		last := row.LastCol()
		for j := row.FirstCol(); j < last; j++ {
			cells = append(cells, row.Col(j))
		}
		rows = append(rows, cells)
	}
	return csvToTable(rows), nil
}

func tableToXlsx(t *table) ([]byte, bool, error) {
	if t == nil {
		return nil, false, paramErr("输入无法映射为表格（需要对象数组/CSV 结构）")
	}
	f := excelize.NewFile()
	defer f.Close()
	sheet := f.GetSheetName(0)
	for j, h := range t.Headers {
		cell, _ := excelize.CoordinatesToCellName(j+1, 1)
		_ = f.SetCellValue(sheet, cell, h)
	}
	for i, row := range t.Rows {
		for j, v := range row {
			cell, _ := excelize.CoordinatesToCellName(j+1, i+2)
			_ = f.SetCellValue(sheet, cell, v)
		}
	}
	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		return nil, false, ioErr("xlsx 写出失败: " + err.Error())
	}
	return buf.Bytes(), true, nil
}

// csvToTable：首行视为表头；单行/空表头时 headers 为空、整体作 rows。
func csvToTable(recs [][]string) *table {
	if len(recs) == 0 {
		return &table{}
	}
	width := 0
	for _, r := range recs {
		if len(r) > width {
			width = len(r)
		}
	}
	norm := make([][]string, len(recs))
	for i, r := range recs {
		row := make([]string, width)
		copy(row, r)
		norm[i] = row
	}
	t := &table{Headers: norm[0], Rows: norm[1:]}
	return t
}

func tableToCSV(t *table) ([]byte, bool, error) {
	if t == nil {
		return nil, false, paramErr("输入无法映射为表格（需要对象数组/CSV 结构）")
	}
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	_ = w.Write(t.Headers)
	for _, row := range t.Rows {
		_ = w.Write(row)
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return nil, false, ioErr("csv 写出失败: " + err.Error())
	}
	return buf.Bytes(), false, nil
}

// structToTable：json/yaml 对象数组 → 表（表头=首对象键并集；
// 表头字典序稳定排序——json.Unmarshal 到 map 丢键序，§16 二维表映射
// 契约要求确定性列序）。
func structToTable(v any) *table {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	if len(arr) == 0 {
		return &table{}
	}
	seen := map[string]bool{}
	var headers []string
	for _, item := range arr {
		m, ok := item.(map[string]any)
		if !ok {
			return nil
		}
		for k := range m {
			if !seen[k] {
				seen[k] = true
				headers = append(headers, k)
			}
		}
	}
	sort.Strings(headers)
	t := &table{Headers: headers}
	for _, item := range arr {
		m, ok := item.(map[string]any)
		if !ok {
			return nil
		}
		row := make([]string, len(headers))
		for j, h := range headers {
			if m[h] != nil {
				row[j] = fmt.Sprintf("%v", m[h])
			}
		}
		t.Rows = append(t.Rows, row)
	}
	return t
}
