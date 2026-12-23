// hashcheck：文件哈希/校验清单 app 插件（§16.1，M5 段 D 迁移）。
//
// 异步任务模型（§16.1）：start 立即返回 taskId，后台 goroutine 逐文件计算
// 哈希并声明 busy（sdk.busy，§6.5）；status 返回进度快照，results 返回完整
// 结果，cancel 协作取消，export 导出校验清单（text/csv/json），selftest 用
// 已知向量（空串 / "abc" / 1,000,000 个 'a'）自检算法实现。
//
// 文件通道：每个输入先经 gate.file_exists 确认存在（file_read 位，受授权
// 与审计约束），再以流式 os.Open 读取计算（不受控制面单帧 8MB 上限约束，
// 支持大文件）；export 落盘经 gate.file_write（file_write 位）。
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	sdk "superware/sdk/go"
)

func paramErr(msg string) *sdk.Error {
	return &sdk.Error{Code: -32602, Message: msg, Data: &sdk.ErrorData{Diag: "E_INVALID_PARAMS"}}
}

// ── 任务存储 ─────────────────────────────────────────────────────

type hashResult struct {
	Path      string `json:"path"`
	Algorithm string `json:"algorithm"`
	Size      int64  `json:"size"`
	Hash      string `json:"hash"`
	Expected  string `json:"expected,omitempty"`
	Match     *bool  `json:"match,omitempty"`
	Error     string `json:"error,omitempty"`
}

type task struct {
	id        string
	algorithm string
	expected  map[string]string
	total     int
	done      atomic.Int64
	mu        sync.Mutex
	current   string
	state     string // running | done | cancelled | error
	errMsg    string
	results   []hashResult
	cancel    context.CancelFunc
}

func (t *task) snapshot() map[string]any {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := map[string]any{
		"taskId":    t.id,
		"algorithm": t.algorithm,
		"state":     t.state,
		"total":     t.total,
		"done":      int(t.done.Load()),
		"current":   t.current,
	}
	if t.errMsg != "" {
		out["error"] = t.errMsg
	}
	return out
}

func (t *task) resultsCopy() []hashResult {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]hashResult, len(t.results))
	copy(out, t.results)
	return out
}

type store struct {
	mu    sync.Mutex
	seq   atomic.Int64
	tasks map[string]*task
}

func newStore() *store { return &store{tasks: map[string]*task{}} }

func (s *store) get(id string) *task {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tasks[id]
}

func (s *store) put(t *task) {
	s.mu.Lock()
	s.tasks[t.id] = t
	s.mu.Unlock()
}

var tasks = newStore()

func main() {
	sdk.Main(map[string]sdk.Handler{
		"hashcheck.start":    handleStart,
		"hashcheck.status":   handleStatus,
		"hashcheck.results":  handleResults,
		"hashcheck.cancel":   handleCancel,
		"hashcheck.export":   handleExport,
		"hashcheck.selftest": handleSelftest,
	}, sdk.MainOpts{})
}

// ── start ────────────────────────────────────────────────────────

type startReq struct {
	Paths     []string          `json:"paths"`
	Algorithm string            `json:"algorithm"`
	Expected  map[string]string `json:"expected"`
}

func handleStart(params json.RawMessage, ch *sdk.Channel) (any, error) {
	var q startReq
	if err := json.Unmarshal(params, &q); err != nil {
		return nil, paramErr("start 参数非法: " + err.Error())
	}
	if len(q.Paths) == 0 {
		return nil, paramErr("paths 必填（至少一个文件路径）")
	}
	for _, p := range q.Paths {
		if p == "" {
			return nil, paramErr("paths 不允许空路径")
		}
	}
	algo, err := normAlgo(q.Algorithm)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	t := &task{
		id:        fmt.Sprintf("hc-%d", time.Now().UnixNano()),
		algorithm: algo,
		expected:  q.Expected,
		total:     len(q.Paths),
		state:     "running",
		cancel:    cancel,
	}
	tasks.put(t)
	go runTask(ctx, ch, t, q.Paths)
	return map[string]any{"taskId": t.id, "total": t.total, "algorithm": algo}, nil
}

// ── status / results / cancel ────────────────────────────────────

type taskRef struct {
	TaskID string `json:"taskId"`
}

func handleStatus(params json.RawMessage, ch *sdk.Channel) (any, error) {
	_ = ch
	var q taskRef
	if err := json.Unmarshal(params, &q); err != nil {
		return nil, paramErr("status 参数非法: " + err.Error())
	}
	t, err := lookup(q.TaskID)
	if err != nil {
		return nil, err
	}
	snap := t.snapshot()
	snap["results"] = t.resultsCopy()
	return snap, nil
}

func handleResults(params json.RawMessage, ch *sdk.Channel) (any, error) {
	_ = ch
	var q taskRef
	if err := json.Unmarshal(params, &q); err != nil {
		return nil, paramErr("results 参数非法: " + err.Error())
	}
	t, err := lookup(q.TaskID)
	if err != nil {
		return nil, err
	}
	snap := t.snapshot()
	return map[string]any{
		"taskId":  t.id,
		"state":   snap["state"],
		"total":   t.total,
		"done":    snap["done"],
		"results": t.resultsCopy(),
	}, nil
}

func handleCancel(params json.RawMessage, ch *sdk.Channel) (any, error) {
	_ = ch
	var q taskRef
	if err := json.Unmarshal(params, &q); err != nil {
		return nil, paramErr("cancel 参数非法: " + err.Error())
	}
	t, err := lookup(q.TaskID)
	if err != nil {
		return nil, err
	}
	t.mu.Lock()
	state := t.state
	t.mu.Unlock()
	if state == "running" {
		t.cancel()
	}
	return map[string]any{"ok": true, "taskId": t.id, "state": state, "cancelled": state == "running"}, nil
}

func lookup(id string) (*task, error) {
	if id == "" {
		return nil, paramErr("taskId 必填")
	}
	t := tasks.get(id)
	if t == nil {
		return nil, paramErr("未知 taskId: " + id)
	}
	return t, nil
}

// ── export / selftest 在 task.go ─────────────────────────────────
