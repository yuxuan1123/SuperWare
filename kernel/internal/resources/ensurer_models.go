package resources

// ensurer_models.go：M6 B2/167 ready 首帧 models 消费与一致性诊断（从
// ensurer_process.go 拆出以满足 §12.1 单文件 ≤500 行门禁）。

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// checkReadyModels 比对 ready.models 与 backend manifest 的 providesModels。
// 返回可读诊断（空串 = 一致/无需告警）：
//   - manifest 声明 providesModels 非空：ready.models 缺失/为空 → 告警；
//     集合不一致（顺序无关）→ 告警并列出缺失/多余；
//   - manifest 未声明 providesModels：ready.models 为空 → 一致；非空 → 告警
//     （backend 自报模型未进能力视图）。
func (e *ProcessEnsurer) checkReadyModels(backend string, ready []string) string {
	expected := e.expectedModels(backend)
	if len(expected) == 0 {
		if len(ready) > 0 {
			return fmt.Sprintf("ready.models %v 未在能力视图（manifest providesModels）中声明", ready)
		}
		return ""
	}
	if len(ready) == 0 {
		return fmt.Sprintf("ready 首帧缺少 models 字段（manifest providesModels 声明 %v）", expected)
	}
	missing, extra := diffModelSets(expected, ready)
	if len(missing) > 0 || len(extra) > 0 {
		return fmt.Sprintf("ready.models 与能力视图不一致（manifest 声明=%v ready=%v 缺失=%v 多余=%v）",
			expected, ready, missing, extra)
	}
	return ""
}

// expectedModels 读 pluginsDir/<backend>/manifest.json 的 providesModels[].id。
func (e *ProcessEnsurer) expectedModels(backend string) []string {
	raw, err := os.ReadFile(filepath.Join(e.pluginsDir, backend, "manifest.json"))
	if err != nil {
		return nil
	}
	var mf struct {
		ProvidesModels []struct {
			ID string `json:"id"`
		} `json:"providesModels"`
	}
	if err := json.Unmarshal(raw, &mf); err != nil {
		return nil
	}
	ids := make([]string, 0, len(mf.ProvidesModels))
	for _, m := range mf.ProvidesModels {
		if m.ID != "" {
			ids = append(ids, m.ID)
		}
	}
	return ids
}

// diffModelSets 返回 expected 相对 ready 的缺失项与多余项（顺序无关）。
func diffModelSets(expected, ready []string) (missing, extra []string) {
	has := func(list []string, v string) bool {
		for _, x := range list {
			if x == v {
				return true
			}
		}
		return false
	}
	for _, v := range expected {
		if !has(ready, v) {
			missing = append(missing, v)
		}
	}
	for _, v := range ready {
		if !has(expected, v) {
			extra = append(extra, v)
		}
	}
	return missing, extra
}

// BackendModels 返回 backend 最近一次 ready 首帧的 models 与一致性诊断
// （M6 B2/167 测试与诊断观测面；backend 未拉起返回空）。
func (e *ProcessEnsurer) BackendModels(backend string) (ready []string, diag string) {
	e.mu.Lock()
	p := e.procs[backend]
	e.mu.Unlock()
	if p == nil {
		return nil, ""
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.readyModels...), p.modelsDiag
}
