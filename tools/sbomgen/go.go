package main

// go.go：Go 依赖清单（go list -m -json all）+ 模块许可文件识别。

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type goModule struct {
	Path    string
	Version string
	Main    bool
	Dir     string
	Replace *goModule
}

func goComponents(root, mainVersion string) ([]component, []string, error) {
	cmd := exec.Command("go", "list", "-m", "-json", "all")
	cmd.Dir = root
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, nil, fmt.Errorf("go list -m -json all: %v: %s", err, strings.TrimSpace(stderr.String()))
	}

	dec := json.NewDecoder(bytes.NewReader(stdout.Bytes()))
	var out []component
	for {
		var m goModule
		if err := dec.Decode(&m); err != nil {
			if err == io.EOF {
				break
			}
			return nil, nil, fmt.Errorf("解析 go list 输出: %w", err)
		}
		if m.Path == "" {
			continue
		}
		c := component{
			Name:      m.Path,
			Version:   m.Version,
			Ecosystem: "go",
			Source:    "go module: " + m.Path,
			License:   "unknown",
		}
		if m.Main {
			if c.Version == "" {
				c.Version = mainVersion
			}
			c.Scope = "main"
		} else {
			c.Scope = "required"
		}
		if m.Replace != nil {
			rep := m.Replace.Path
			if m.Replace.Version != "" {
				rep += "@" + m.Replace.Version
			}
			c.ReplacedBy = rep
			c.Source = "go module: " + m.Path + " (replace => " + rep + ")"
			if c.Version == "" {
				c.Version = m.Replace.Version
			}
			if m.Replace.Dir != "" {
				c.License = detectLicenseDir(m.Replace.Dir)
			}
		} else if m.Dir != "" {
			c.License = detectLicenseDir(m.Dir)
		}
		if c.Version == "" {
			c.Version = "unknown"
		}
		out = append(out, c)
	}
	notes := []string{
		"Go：依赖清单来自 `go list -m -json all`；许可由各模块目录 LICENSE/COPYING 文件识别，未识别或无许可文件标 unknown。",
	}
	return out, notes, nil
}

// detectLicenseDir 读取模块目录下的许可文件并识别常见 SPDX 标识；识别不出返回 unknown。
func detectLicenseDir(dir string) string {
	names := []string{
		"LICENSE", "LICENSE.txt", "LICENSE.md", "LICENSE-MIT", "LICENSE-APACHE",
		"COPYING", "COPYING.txt", "COPYING.md", "LICENCE", "LICENCE.txt",
	}
	for _, n := range names {
		b, err := os.ReadFile(filepath.Join(dir, n))
		if err != nil {
			continue
		}
		if len(b) > 512*1024 {
			b = b[:512*1024]
		}
		if id := detectLicenseText(string(b)); id != "" {
			return id
		}
	}
	return "unknown"
}

// detectLicenseText 仅对清晰可判的常见许可文本返回 SPDX id，其余返回空（调用方标 unknown）。
func detectLicenseText(text string) string {
	t := strings.ToLower(text)
	has := func(s string) bool { return strings.Contains(t, s) }
	switch {
	case has("apache license") && has("version 2.0"):
		return "Apache-2.0"
	case has("gnu affero general public license") && has("version 3"):
		return "AGPL-3.0"
	case has("gnu lesser general public license") && has("version 3"):
		return "LGPL-3.0"
	case has("gnu lesser general public license") && has("version 2.1"):
		return "LGPL-2.1"
	case has("gnu general public license") && has("version 3"):
		return "GPL-3.0"
	case has("gnu general public license") && has("version 2"):
		return "GPL-2.0"
	case has("mozilla public license") && has("2.0"):
		return "MPL-2.0"
	case has("redistribution and use in source and binary forms"):
		if has("neither the name") {
			return "BSD-3-Clause"
		}
		return "BSD-2-Clause"
	case has("permission is hereby granted, free of charge"):
		return "MIT"
	case has("permission to use, copy, modify, and/or distribute this software"):
		return "ISC"
	case has("this is free and unencumbered software released into the public domain"):
		return "Unlicense"
	}
	return ""
}
