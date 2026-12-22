// cmd_migrate.go：octctl migrate —— 1.0 manifest/目录 → 2.0 结构（只做结构
// 迁移，不做用户数据搬迁；§18 M5 行「octctl（init/validate/dev/pack/graph/migrate）」）。
//
// 用法：
//
//	octctl migrate <1.0-plugin-dir> [-o <输出目录>] [--kind app|tool|overlay]
//	                [--force] [--json]
//
// 迁移内容（结构层）：
//   - 补 schemaVersion=2 / minHostVersion=2.0.0；type 归一化小写（Go→go）；
//   - kind 缺失时按 ui 推断（有 ui → app，否则 tool）；--kind 可覆盖；
//   - 移除 1.0 专有字段（dependencies → 2.0 codeDeps；无 codeDeps 的 python 插件
//     由 requirements.txt 合成）；
//   - 权限位过滤为 §13.2 八位（1.0 的 state 无对应，数据区由 OCT_PLUGIN_DATA 提供）；
//   - profiles 补 entry（缺省取顶层 entry，§7.2 schema 要求）；
//   - 嵌套声明按 2.0 schema 过滤 1.0 专有字段（如 nativeLibs.default、
//     providesModels.sizeBytes/license）；providesModels 绝对路径转相对路径（告警人工核对）。
//
// 迁移后目录会跑 `validate --release`；存在 error 级发现则 exit 1（产物保留供检查）。
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"superware/kernel/internal/validate"
)

func runMigrate(args []string) int {
	mfs := flag.NewFlagSet("octctl migrate", flag.ContinueOnError)
	mfs.SetOutput(os.Stderr)
	outFlag := mfs.String("o", "", "输出目录（缺省 ./<id>-2.0）")
	outLong := mfs.String("out", "", "输出目录（同 -o）")
	kindFlag := mfs.String("kind", "", "覆盖 kind 推断（app | tool | overlay）")
	force := mfs.Bool("force", false, "覆盖已存在的非空输出目录")
	asJSON := mfs.Bool("json", false, "机器可读输出")
	mfs.Usage = func() {
		w := mfs.Output()
		fmt.Fprintln(w, "用法: octctl migrate <1.0-plugin-dir> [-o <输出目录>] [--kind app|tool|overlay] [--force] [--json]")
		fmt.Fprintln(w)
		mfs.PrintDefaults()
	}
	valueFlags := map[string]bool{"-o": true, "--out": true, "--kind": true, "-kind": true}
	args = reorderKnown(args, valueFlags)
	if code, ok := parseFlagSet(mfs, args); !ok {
		return code
	}
	if mfs.NArg() != 1 {
		mfs.Usage()
		return 2
	}
	if *kindFlag != "" && *kindFlag != "app" && *kindFlag != "tool" && *kindFlag != "overlay" {
		fmt.Fprintf(os.Stderr, "octctl migrate: --kind 仅支持 app | tool | overlay（got %q）\n", *kindFlag)
		return 2
	}
	srcAbs, err := filepath.Abs(mfs.Arg(0))
	if err != nil {
		fmt.Fprintf(os.Stderr, "octctl migrate: 解析源目录失败: %v\n", err)
		return 1
	}
	if st, err := os.Stat(srcAbs); err != nil || !st.IsDir() {
		fmt.Fprintf(os.Stderr, "octctl migrate: 不是目录: %s\n", mfs.Arg(0))
		return 1
	}
	raw, err := os.ReadFile(filepath.Join(srcAbs, "manifest.json"))
	if err != nil {
		fmt.Fprintf(os.Stderr, "octctl migrate: 读取 manifest.json 失败: %v\n", err)
		return 1
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var old map[string]any
	if err := dec.Decode(&old); err != nil {
		fmt.Fprintf(os.Stderr, "octctl migrate: manifest.json 解析失败: %v\n", err)
		return 1
	}
	id, _ := old["id"].(string)
	if id == "" {
		fmt.Fprintln(os.Stderr, "octctl migrate: 1.0 manifest 缺少 id")
		return 1
	}
	newMf, notes := migrateManifest(old, srcAbs, *kindFlag)
	outDir := *outFlag
	if outDir == "" {
		outDir = *outLong
	}
	if outDir == "" {
		outDir = id + "-2.0"
	}
	outAbs, err := filepath.Abs(outDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "octctl migrate: 解析输出目录失败: %v\n", err)
		return 1
	}
	if outAbs == srcAbs {
		fmt.Fprintln(os.Stderr, "octctl migrate: 输出目录不得与源目录相同（避免覆盖 1.0 源）")
		return 1
	}
	if entries, err := os.ReadDir(outAbs); err == nil && len(entries) > 0 {
		if !*force {
			fmt.Fprintf(os.Stderr, "octctl migrate: 输出目录已存在且非空: %s（--force 覆盖）\n", outAbs)
			return 1
		}
		if err := removeAllRetry(outAbs, 2*time.Second); err != nil {
			fmt.Fprintf(os.Stderr, "octctl migrate: 清理旧输出目录失败: %v\n", err)
			return 1
		}
	}
	if err := copyDirTree(srcAbs, outAbs,
		map[string]bool{".git": true, "__pycache__": true, ".pytest_cache": true},
		map[string]bool{".pyc": true, ".pyo": true}); err != nil {
		fmt.Fprintf(os.Stderr, "octctl migrate: 拷贝目录失败: %v\n", err)
		return 1
	}
	mfRaw, err := json.MarshalIndent(newMf, "", "  ")
	if err != nil {
		fmt.Fprintf(os.Stderr, "octctl migrate: 序列化 2.0 manifest 失败: %v\n", err)
		return 1
	}
	mfRaw = append(mfRaw, '\n')
	if err := os.WriteFile(filepath.Join(outAbs, "manifest.json"), mfRaw, 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "octctl migrate: 写 2.0 manifest 失败: %v\n", err)
		return 1
	}
	res := validate.ValidateDir(outAbs, validate.ModeRelease)
	if *asJSON {
		b, _ := json.MarshalIndent(map[string]any{
			"source": srcAbs, "output": outAbs, "id": id, "notes": notes,
			"issues": nonNilIssues(res.Issues), "ok": !res.HasError(),
		}, "", "  ")
		fmt.Println(string(b))
	} else {
		for _, n := range notes {
			fmt.Printf("  注: %s\n", n)
		}
		if len(res.Issues) == 0 {
			fmt.Printf("PASS %s（%s → 2.0，validate --release 0 error 0 warning）\n", outAbs, id)
		} else {
			for _, i := range res.Issues {
				if i.Level == "error" {
					fmt.Printf("  ERROR %s: %s\n", i.Path, i.Msg)
				} else {
					fmt.Printf("  WARN  %s: %s\n", i.Path, i.Msg)
				}
			}
			if !res.HasError() {
				fmt.Printf("PASS %s（%s → 2.0）\n", outAbs, id)
			} else {
				fmt.Printf("FAIL %s（%s → 2.0 仍有 error 级发现）\n", outAbs, id)
			}
		}
	}
	if res.HasError() {
		return 1
	}
	return 0
}

func nonNilIssues(issues []validate.Issue) []validate.Issue {
	if issues == nil {
		return []validate.Issue{}
	}
	return issues
}

// migrateManifest 把 1.0 manifest 映射为 2.0 manifest，并返回迁移注记。
func migrateManifest(old map[string]any, srcDir, kindOverride string) (map[string]any, []string) {
	var notes []string
	nm := map[string]any{}
	var droppedTop []string
	for k, v := range old {
		if migTopAllowed[k] {
			nm[k] = v
		} else if k != "dependencies" {
			droppedTop = append(droppedTop, k)
		}
	}
	if len(droppedTop) > 0 {
		sort.Strings(droppedTop)
		notes = append(notes, "丢弃 1.0/未知顶层字段: "+strings.Join(droppedTop, ", "))
	}
	// 1) 版本字段。
	if _, ok := old["schemaVersion"]; !ok {
		notes = append(notes, "补 schemaVersion=2")
	}
	nm["schemaVersion"] = 2
	if s, _ := old["minHostVersion"].(string); s == "" {
		nm["minHostVersion"] = "2.0.0"
		notes = append(notes, "补 minHostVersion=2.0.0")
	}
	// 2) type 归一化（1.0 为 Go/node/python 混合大小写；§7.1 归一化小写）。
	if t, ok := nm["type"].(string); ok {
		lt := strings.ToLower(strings.TrimSpace(t))
		if lt == "golang" {
			lt = "go"
		}
		if lt != t {
			notes = append(notes, fmt.Sprintf("type 归一化：%q → %q", t, lt))
		}
		nm["type"] = lt
	}
	// 3) kind：缺失时按 ui 推断，--kind 覆盖。
	if kindOverride != "" {
		if k, _ := nm["kind"].(string); k != kindOverride {
			notes = append(notes, fmt.Sprintf("kind 覆盖为 %q（--kind）", kindOverride))
		}
		nm["kind"] = kindOverride
	} else if k, _ := nm["kind"].(string); k == "" {
		inferred := "tool"
		if _, hasUI := nm["ui"]; hasUI {
			inferred = "app"
		}
		nm["kind"] = inferred
		notes = append(notes, fmt.Sprintf("kind 缺失，按 %s 推断为 %q（可用 --kind 覆盖）", map[bool]string{true: "存在 ui", false: "无 ui"}[inferred == "app"], inferred))
	}
	// 4) 1.0 dependencies → 移除（2.0 用 codeDeps，§8.2）；python 且无 codeDeps 时合成。
	if dep, ok := old["dependencies"]; ok {
		if _, has := nm["codeDeps"]; !has && isNonEmptyArray(dep) {
			if t, _ := nm["type"].(string); t == "python" {
				if cd, err := synthCodeDeps(srcDir); err == nil {
					nm["codeDeps"] = cd
					notes = append(notes, "由 requirements.txt 合成 codeDeps（请人工核对版本约束）")
				}
			}
		}
		notes = append(notes, "移除 1.0 专有字段 dependencies（2.0 改用 codeDeps，§8.2）")
	}
	// 5) 权限位：过滤为 §13.2 八位。
	if v, ok := nm["permissions"]; ok {
		arr, _ := v.([]any)
		out := make([]any, 0, len(arr))
		seen := map[string]bool{}
		for _, it := range arr {
			p, _ := it.(string)
			if !migPermAllowed[p] {
				if p == "state" {
					notes = append(notes, "移除权限位 state（2.0 无此位；插件数据区由 OCT_PLUGIN_DATA 提供，§5.5）")
				} else {
					notes = append(notes, fmt.Sprintf("移除未知权限位 %q（§13.2 八位白名单）", p))
				}
				continue
			}
			if seen[p] {
				continue
			}
			seen[p] = true
			out = append(out, p)
		}
		nm["permissions"] = out
	}
	// 6) profiles：过滤字段并补 entry（§7.2 schema 要求 entry）。
	if v, ok := nm["profiles"]; ok {
		if pm, ok := v.(map[string]any); ok {
			topEntry, _ := nm["entry"].(string)
			out := make(map[string]any, len(pm))
			names := sortedKeys(pm)
			for _, name := range names {
				pv, ok := pm[name].(map[string]any)
				if !ok {
					continue
				}
				np := filterMap(pv, migProfileAllowed, fmt.Sprintf("profiles.%s", name), &notes)
				if e, _ := np["entry"].(string); e == "" {
					np["entry"] = topEntry
					notes = append(notes, fmt.Sprintf("profiles.%s 缺 entry，取顶层 entry %q（§7.2）", name, topEntry))
				}
				out[name] = np
			}
			nm["profiles"] = out
		}
	}
	// 7) nativeLibs：过滤 1.0 专有字段（如 default）。
	if arr, ok := nm["nativeLibs"].([]any); ok {
		out := make([]any, 0, len(arr))
		for i, it := range arr {
			if m, ok := it.(map[string]any); ok {
				out = append(out, filterMap(m, migNativeAllowed, fmt.Sprintf("nativeLibs[%d]", i), &notes))
			}
		}
		nm["nativeLibs"] = out
	}
	// 8) providesModels：过滤字段 + 绝对路径转相对（发布期拒绝绝对路径，§7.4/§9.7）。
	if arr, ok := nm["providesModels"].([]any); ok {
		out := make([]any, 0, len(arr))
		for i, it := range arr {
			m, ok := it.(map[string]any)
			if !ok {
				continue
			}
			pm := filterMap(m, migModelAllowed, fmt.Sprintf("providesModels[%d]", i), &notes)
			if p, _ := pm["path"].(string); isAbsLikePath(p) {
				rel := relativizePath(p)
				if rel != "" {
					pm["path"] = rel
					notes = append(notes, fmt.Sprintf("providesModels[%d].path 绝对路径已转为相对 models-root：%s → %s（请人工核对 modelsRoot）", i, p, rel))
				}
			}
			out = append(out, pm)
		}
		nm["providesModels"] = out
	}
	// 9) 其余嵌套声明按 2.0 schema 过滤字段（仅处理存在的键，避免写出 null）。
	for _, spec := range []struct {
		key     string
		allowed map[string]bool
	}{
		{"externalDependencies", migExtAllowed},
		{"conversions", migConvAllowed},
		{"functions", migFuncAllowed},
	} {
		if v, ok := nm[spec.key]; ok {
			nm[spec.key] = filterArrayOfMaps(v, spec.key, spec.allowed, &notes)
		}
	}
	if arr, ok := nm["commands"].([]any); ok {
		out := make([]any, 0, len(arr))
		for i, it := range arr {
			m, ok := it.(map[string]any)
			if !ok {
				continue
			}
			c := filterMap(m, migCmdAllowed, fmt.Sprintf("commands[%d]", i), &notes)
			if ps, ok := c["params"].([]any); ok {
				np := make([]any, 0, len(ps))
				for j, pit := range ps {
					if pm, ok := pit.(map[string]any); ok {
						np = append(np, filterMap(pm, migParamAllowed, fmt.Sprintf("commands[%d].params[%d]", i, j), &notes))
					}
				}
				c["params"] = np
			}
			out = append(out, c)
		}
		nm["commands"] = out
	}
	if arr, ok := nm["hotkeys"].([]any); ok {
		out := make([]any, 0, len(arr))
		for i, it := range arr {
			m, ok := it.(map[string]any)
			if !ok {
				continue
			}
			h := filterMap(m, migHotkeyAllowed, fmt.Sprintf("hotkeys[%d]", i), &notes)
			if w, ok := h["window"].(map[string]any); ok {
				h["window"] = filterMap(w, migWindowAllowed, fmt.Sprintf("hotkeys[%d].window", i), &notes)
			}
			out = append(out, h)
		}
		nm["hotkeys"] = out
	}
	if ui, ok := nm["ui"].(map[string]any); ok {
		nu := filterMap(ui, migUIAllowed, "ui", &notes)
		if sb, ok := nu["sandbox"].(map[string]any); ok {
			nu["sandbox"] = filterMap(sb, migSandboxAllow, "ui.sandbox", &notes)
		}
		nm["ui"] = nu
	}
	return nm, dedupeNotes(notes)
}
