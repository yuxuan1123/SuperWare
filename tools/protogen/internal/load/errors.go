// Package load 负责读取并校验 schema/ 单源文件。
package load

import (
	"encoding/json"
	"fmt"
	"os"
)

// ErrorCode 是 §5.8 错误码表中的一项（有数字码）。
type ErrorCode struct {
	Code    int    `json:"code"`
	Diag    string `json:"diag"`
	Message string `json:"message"`
	Handle  string `json:"handle"`
	Ref     string `json:"ref"`
}

// DiagOnly 是 §5.8「诊断码全集」中的无数字码项（仅用于事件/停因/日志）。
type DiagOnly struct {
	Diag    string `json:"diag"`
	Purpose string `json:"purpose"`
	Level   string `json:"level"`
	Ref     string `json:"ref"`
}

// NumRange 是数字码保留区间声明（§5.8 规则机器化）。
type NumRange struct {
	Class string `json:"class"`
	Min   int    `json:"min"`
	Max   int    `json:"max"`
	Note  string `json:"note"`
}

// Errors 是 errors.json 的内存结构。
type Errors struct {
	SchemaVersion int         `json:"schemaVersion"`
	Ranges        []NumRange  `json:"ranges"`
	Rules         []string    `json:"rules"`
	Codes         []ErrorCode `json:"codes"`
	DiagOnly      []DiagOnly  `json:"diagOnly"`
}

// ErrorsFile 读取并校验 errors.json。
func ErrorsFile(path string) (*Errors, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读 %s: %w", path, err)
	}
	var e Errors
	if err := json.Unmarshal(b, &e); err != nil {
		return nil, fmt.Errorf("解析 %s: %w", path, err)
	}
	if err := e.validate(); err != nil {
		return nil, fmt.Errorf("校验 %s: %w", path, err)
	}
	return &e, nil
}

func (e *Errors) validate() error {
	seenCode := map[int]string{}
	for _, c := range e.Codes {
		if prev, dup := seenCode[c.Code]; dup {
			return fmt.Errorf("数字码 %d 重复（%s 与 %s）", c.Code, prev, c.Diag)
		}
		seenCode[c.Code] = c.Diag
		if c.Diag == "" {
			return fmt.Errorf("数字码 %d 缺 diag", c.Code)
		}
	}
	seenDiag := map[string]bool{}
	for _, c := range e.Codes {
		if seenDiag[c.Diag] {
			return fmt.Errorf("诊断码 %s 重复", c.Diag)
		}
		seenDiag[c.Diag] = true
	}
	for _, d := range e.DiagOnly {
		if seenDiag[d.Diag] {
			return fmt.Errorf("诊断码 %s 与数字码表重复（无数字码项必须唯一）", d.Diag)
		}
		seenDiag[d.Diag] = true
	}
	return nil
}

// HasDiag 判断诊断码是否收录（§5.6.1：methods[].errors 引用必须存在）。
func (e *Errors) HasDiag(diag string) bool {
	for _, c := range e.Codes {
		if c.Diag == diag {
			return true
		}
	}
	for _, d := range e.DiagOnly {
		if d.Diag == diag {
			return true
		}
	}
	return false
}
