package main

// task.go：hashcheck 后台任务执行 / 哈希计算 / 导出 / 已知向量自检。

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"hash"
	"io"
	"os"
	"strings"
	"time"

	sdk "superware/sdk/go"
)

func normAlgo(raw string) (string, error) {
	a := strings.ToLower(strings.TrimSpace(raw))
	if a == "" {
		return "sha256", nil
	}
	switch a {
	case "sha256", "md5", "sha1":
		return a, nil
	}
	return "", paramErr("不支持的算法: " + raw + "（仅 sha256 / md5 / sha1）")
}

func newHasher(algo string) hash.Hash {
	switch algo {
	case "md5":
		return md5.New()
	case "sha1":
		return sha1.New()
	default:
		return sha256.New()
	}
}

func finish(t *task, state, errMsg string) {
	t.mu.Lock()
	t.state = state
	t.errMsg = errMsg
	t.current = ""
	t.mu.Unlock()
}

// runTask 逐文件计算哈希；声明 busy 防合规巡检误判（§6.5），结束释放。
func runTask(ctx context.Context, ch *sdk.Channel, t *task, paths []string) {
	release, err := ch.Busy(ctx, 10*time.Minute)
	if err == nil && release != nil {
		defer release()
	}
	for _, p := range paths {
		if ctx.Err() != nil {
			finish(t, "cancelled", "")
			return
		}
		t.mu.Lock()
		t.current = p
		t.mu.Unlock()
		res := hashOne(ctx, ch, t.algorithm, p)
		if exp, ok := t.expected[p]; ok && strings.TrimSpace(exp) != "" {
			res.Expected = strings.ToLower(strings.TrimSpace(exp))
			if res.Error == "" {
				m := strings.EqualFold(res.Hash, res.Expected)
				res.Match = &m
			}
		}
		t.mu.Lock()
		t.results = append(t.results, res)
		t.mu.Unlock()
		t.done.Add(1)
		if ctx.Err() != nil {
			finish(t, "cancelled", "")
			return
		}
	}
	finish(t, "done", "")
}

// hashOne 计算单文件哈希：先经 gate.file_exists（file_read 位，审计/授权），
// 再流式读文件（不受控制面单帧上限约束）。
func hashOne(ctx context.Context, ch *sdk.Channel, algo, p string) hashResult {
	res := hashResult{Path: p, Algorithm: algo}
	ok, err := ch.Gate().FileExists(ctx, p)
	if err != nil {
		res.Error = "file_exists: " + err.Error()
		return res
	}
	if !ok {
		res.Error = "文件不存在"
		return res
	}
	f, err := os.Open(p)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	defer f.Close()
	h := newHasher(algo)
	n, err := io.Copy(h, f)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	res.Size = n
	res.Hash = hex.EncodeToString(h.Sum(nil))
	return res
}

// ── export ───────────────────────────────────────────────────────

type exportReq struct {
	TaskID  string `json:"taskId"`
	Format  string `json:"format"`
	OutPath string `json:"outPath"`
}

func handleExport(params json.RawMessage, ch *sdk.Channel) (any, error) {
	var q exportReq
	if err := json.Unmarshal(params, &q); err != nil {
		return nil, paramErr("export 参数非法: " + err.Error())
	}
	t, err := lookup(q.TaskID)
	if err != nil {
		return nil, err
	}
	format := strings.ToLower(strings.TrimSpace(q.Format))
	if format == "" {
		format = "text"
	}
	content, err := formatExport(format, t.resultsCopy())
	if err != nil {
		return nil, err
	}
	out := map[string]any{"taskId": t.id, "format": format, "bytes": len(content)}
	if q.OutPath != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := ch.Gate().WriteFileBytes(ctx, q.OutPath, []byte(content)); err != nil {
			return nil, err
		}
		out["path"] = q.OutPath
		return out, nil
	}
	out["content"] = content
	return out, nil
}

func formatExport(format string, results []hashResult) (string, error) {
	switch format {
	case "text":
		var b strings.Builder
		for _, r := range results {
			if r.Error != "" {
				b.WriteString("ERROR  " + r.Path + "  " + r.Error + "\n")
				continue
			}
			b.WriteString(r.Hash + "  " + r.Path)
			if r.Expected != "" {
				match := "false"
				if r.Match != nil && *r.Match {
					match = "true"
				}
				b.WriteString("  expected=" + r.Expected + " match=" + match)
			}
			b.WriteString("\n")
		}
		return b.String(), nil
	case "csv":
		var buf bytes.Buffer
		w := csv.NewWriter(&buf)
		_ = w.Write([]string{"path", "algorithm", "size", "hash", "expected", "match", "error"})
		for _, r := range results {
			match := ""
			if r.Match != nil {
				if *r.Match {
					match = "true"
				} else {
					match = "false"
				}
			}
			_ = w.Write([]string{
				r.Path, r.Algorithm, itoa64(r.Size), r.Hash, r.Expected, match, r.Error,
			})
		}
		w.Flush()
		if err := w.Error(); err != nil {
			return "", &sdk.Error{Code: -32010, Message: "csv 导出失败: " + err.Error(),
				Data: &sdk.ErrorData{Diag: "E_IO"}}
		}
		return buf.String(), nil
	case "json":
		b, err := json.MarshalIndent(results, "", "  ")
		if err != nil {
			return "", &sdk.Error{Code: -32010, Message: "json 导出失败: " + err.Error(),
				Data: &sdk.ErrorData{Diag: "E_IO"}}
		}
		return string(b) + "\n", nil
	}
	return "", paramErr("不支持的导出格式: " + format + "（text / csv / json）")
}

func itoa64(n int64) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [24]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

// ── selftest（已知向量） ─────────────────────────────────────────

type vectorResult struct {
	Name      string `json:"name"`
	Algorithm string `json:"algorithm"`
	Input     string `json:"input"`
	Expect    string `json:"expect"`
	Got       string `json:"got"`
	Match     bool   `json:"match"`
}

// 已知向量：NIST/FIPS 公开向量（空串、abc、1,000,000 个 'a'）。
var knownVectors = []struct {
	name  string
	algo  string
	input string
	want  string
}{
	{"sha256-empty", "sha256", "",
		"e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"},
	{"sha256-abc", "sha256", "abc",
		"ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"},
	{"sha256-million-a", "sha256", strings.Repeat("a", 1000000),
		"cdc76e5c9914fb9281a1c7e284d73e67f1809a48a497200e046d39ccc7112cd0"},
	{"md5-empty", "md5", "", "d41d8cd98f00b204e9800998ecf8427e"},
	{"md5-abc", "md5", "abc", "900150983cd24fb0d6963f7d28e17f72"},
	{"sha1-abc", "sha1", "abc", "a9993e364706816aba3e25717850c26c9cd0d89d"},
}

func handleSelftest(params json.RawMessage, ch *sdk.Channel) (any, error) {
	_ = params
	_ = ch
	out := make([]vectorResult, 0, len(knownVectors))
	failed := 0
	for _, v := range knownVectors {
		h := newHasher(v.algo)
		_, _ = h.Write([]byte(v.input))
		got := hex.EncodeToString(h.Sum(nil))
		ok := strings.EqualFold(got, v.want)
		if !ok {
			failed++
		}
		label := v.input
		if len(label) > 16 {
			label = "<" + itoa64(int64(len(label))) + " bytes>"
		}
		out = append(out, vectorResult{
			Name: v.name, Algorithm: v.algo, Input: label,
			Expect: v.want, Got: got, Match: ok,
		})
	}
	return map[string]any{"ok": failed == 0, "failed": failed, "vectors": out}, nil
}
