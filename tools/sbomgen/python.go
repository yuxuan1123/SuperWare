package main

// python.go：Python 依赖清单。
//   - doc-convert：plugins/doc-convert/start.lock（uv pip compile 锁定版本）
//   - 其余 Python 插件：静态扫描 plugins/<id>/*.py 的第三方 import（映射到 PyPI 分发名），
//     模型 provider 的依赖标注 scope=real-mode-dependency（stub 模式不加载，仅真实模式依赖）。

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// importToDist 第三方 import 模块名 → PyPI 分发名（仅列仓内实际使用的第三方库）。
var importToDist = map[string]string{
	"ctranslate2":   "ctranslate2",
	"sentencepiece": "sentencepiece",
	"numpy":         "numpy",
	"soundfile":     "soundfile",
	"sherpa_onnx":   "sherpa-onnx",
	"onnxruntime":   "onnxruntime",
	"openpyxl":      "openpyxl",
	"pdf2docx":      "pdf2docx",
	"fitz":          "pymupdf",
	"pymupdf":       "pymupdf",
}

var modelProviders = map[string]bool{
	"hy-mt-server":   true,
	"opus-mt-server": true,
	"sherpa-onnx":    true,
	"moss-tts-onnx":  true,
}

var lockLineRe = regexp.MustCompile(`^([A-Za-z0-9_.\-]+)==([^\s#]+)`)
var pyImportRe = regexp.MustCompile(`(?m)^\s*(?:from|import)\s+([A-Za-z_][A-Za-z0-9_]*)`)

func pythonComponents(root string) ([]component, []string, error) {
	pluginsDir := filepath.Join(root, "plugins")
	entries, err := os.ReadDir(pluginsDir)
	if err != nil {
		return nil, nil, err
	}
	byKey := map[string]int{}
	var out []component
	add := func(c component) {
		key := strings.ToLower(c.Name) + "|" + c.Version + "|" + c.Scope
		if idx, ok := byKey[key]; ok {
			for _, u := range c.UsedBy {
				appendUsedBy(&out[idx], u)
			}
			return
		}
		byKey[key] = len(out)
		out = append(out, c)
	}

	var ids []string
	for _, e := range entries {
		if e.IsDir() {
			ids = append(ids, e.Name())
		}
	}
	sort.Strings(ids)

	// 1) doc-convert 锁文件
	lockNames := map[string]bool{}
	lockPath := filepath.Join(pluginsDir, "doc-convert", "start.lock")
	if raw, err := os.ReadFile(lockPath); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			line = strings.TrimSpace(line)
			m := lockLineRe.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			name, ver := m[1], m[2]
			lockNames[strings.ToLower(name)] = true
			add(component{
				Name:      name,
				Version:   ver,
				Ecosystem: "pypi",
				Source:    "PyPI (plugins/doc-convert/start.lock)",
				License:   "unknown",
				Scope:     "plugin-dependency",
				UsedBy:    []string{"doc-convert"},
				Note:      "版本由 uv pip compile 的 start.lock 锁定；许可未在仓内声明，标 unknown",
			})
		}
	}

	// 2) 其余 Python 插件：静态扫描第三方 import
	for _, id := range ids {
		dir := filepath.Join(pluginsDir, id)
		files, _ := filepath.Glob(filepath.Join(dir, "*.py"))
		sort.Strings(files)
		seenImport := map[string]bool{}
		for _, f := range files {
			raw, err := os.ReadFile(f)
			if err != nil {
				continue
			}
			for _, m := range pyImportRe.FindAllStringSubmatch(string(raw), -1) {
				mod := m[1]
				dist, ok := importToDist[mod]
				if !ok || seenImport[dist] {
					continue
				}
				seenImport[dist] = true
				// 非 provider 的插件 import 已由 doc-convert 锁文件覆盖时跳过；
				// 模型 provider 仍需单独标出 real-mode-dependency（如 numpy/onnxruntime）。
				if lockNames[strings.ToLower(dist)] && !modelProviders[id] {
					continue
				}
				scope := "plugin-dependency"
				note := "静态扫描 plugins/" + id + "/*.py 的第三方 import；版本/许可未在仓内声明，标 unknown"
				if modelProviders[id] {
					scope = "real-mode-dependency"
					note = "真实模式依赖（OCT_ENSURER_STUB=0 时加载）；stub 模式仅标准库，不加载本依赖；版本/许可未在仓内声明，标 unknown"
				}
				usedBy := []string{id}
				add(component{
					Name:      dist,
					Version:   "unknown",
					Ecosystem: "pypi",
					Source:    "PyPI (" + id + ")",
					License:   "unknown",
					Scope:     scope,
					UsedBy:    usedBy,
					Note:      note,
				})
			}
		}
	}

	notes := []string{
		"Python：doc-convert 依赖版本取自 plugins/doc-convert/start.lock；模型 provider 第三方依赖为真实模式依赖（stub 模式仅标准库），版本与许可未在仓内声明，按规则标 unknown。",
		"hy-mt-server：仅 import json/os/sys（标准库），无第三方 Python 依赖；真实推理尚未实现（见 docs/PROBLEMS.md）。",
		"真实模式依赖获取路径：短期方案为用户自备 venv + OCTRUN_PYTHON 指向解释器（见 docs/USER-GUIDE.md）；接入 runtime 依赖 provider 登记为 M6 deferral。",
	}
	return out, notes, nil
}
