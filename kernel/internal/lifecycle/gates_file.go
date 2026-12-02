package lifecycle

// gates_file.go：gate.file_* 三方法实现（file_read / file_write 位；
// file_exists 同样 Check file_read，§13.2）。M4 D 段自 gates.go 拆出
// （§12.1 每文件 <500 行）。

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"

	"superware/kernel/internal/errs"
	"superware/kernel/internal/perms"
	"superware/kernel/pkg/protocol"
)

// ---- gate.file_*（file_read / file_write 位；file_exists 同样 Check file_read）----

func (p *Plugin) gateFileRead(id json.RawMessage, params json.RawMessage) {
	if err := p.mgr.gate.Check(p.ID, perms.PermFileRead); err != nil {
		p.respondGate(id, nil, err)
		return
	}
	var q struct {
		Path     string `json:"path"`
		Offset   int64  `json:"offset"`
		Limit    int64  `json:"limit"`
		Encoding string `json:"encoding"` // "" | "base64"（M4 C 段：二进制小文件无损过控制面）
	}
	_ = json.Unmarshal(params, &q)
	if q.Path == "" {
		p.respondGate(id, nil, errs.InvalidParams("gate.file_read: path 必填"))
		return
	}
	f, err := os.Open(q.Path)
	if err != nil {
		p.respondGate(id, nil, errs.New(protocol.CodeEIo, protocol.DiagEIo, "gate.file_read: "+err.Error()))
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		p.respondGate(id, nil, errs.New(protocol.CodeEIo, protocol.DiagEIo, "gate.file_read: "+err.Error()))
		return
	}
	// §13.2：分页读取 offset/limit（大文件走数据面——数据面随 M2+，此处
	// limit 缺省全读，单次上限 8MB 控制面口径；base64 模式输出膨胀 4/3，
	// 原文上限按 6MB 折算）。
	if q.Offset > 0 {
		if _, err := f.Seek(q.Offset, io.SeekStart); err != nil {
			p.respondGate(id, nil, errs.New(protocol.CodeEIo, protocol.DiagEIo, "gate.file_read: "+err.Error()))
			return
		}
	}
	n := st.Size() - q.Offset
	if q.Limit > 0 && q.Limit < n {
		n = q.Limit
	}
	maxN := int64(protocol.DefaultMaxLineBytes)
	if q.Encoding == "base64" {
		maxN = int64(protocol.DefaultMaxLineBytes) * 3 / 4
	}
	if n > maxN {
		p.respondGate(id, nil, errs.New(protocol.CodeEFrameTooLarge, protocol.DiagEFrameTooLarge,
			fmt.Sprintf("gate.file_read: 请求 %d 字节超控制面上限，请分页或走数据面（§13.2/§5.2-7）", n)))
		return
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(f, buf); err != nil {
		p.respondGate(id, nil, errs.New(protocol.CodeEIo, protocol.DiagEIo, "gate.file_read: "+err.Error()))
		return
	}
	if q.Encoding == "base64" {
		p.respondGate(id, map[string]any{
			"content":  base64.StdEncoding.EncodeToString(buf),
			"encoding": "base64",
			"size":     n,
		}, nil)
		return
	}
	p.respondGate(id, map[string]any{"content": string(buf), "size": n}, nil)
}

func (p *Plugin) gateFileWrite(id json.RawMessage, params json.RawMessage) {
	if err := p.mgr.gate.Check(p.ID, perms.PermFileWrite); err != nil {
		p.respondGate(id, nil, err)
		return
	}
	var q struct {
		Path     string `json:"path"`
		Content  string `json:"content"`
		Encoding string `json:"encoding"` // "" | "base64"（M4 C 段：二进制无损写）
		Offset   int64  `json:"offset"`   // M4 D 段：0/缺省=截断重写；>0 必须等于当前文件大小（追加续写分页）
	}
	_ = json.Unmarshal(params, &q)
	if q.Path == "" {
		p.respondGate(id, nil, errs.InvalidParams("gate.file_write: path 必填"))
		return
	}
	data := []byte(q.Content)
	if q.Encoding == "base64" {
		dec, err := base64.StdEncoding.DecodeString(q.Content)
		if err != nil {
			p.respondGate(id, nil, errs.InvalidParams("gate.file_write: content 非 base64: "+err.Error()))
			return
		}
		data = dec
	}
	flags := os.O_WRONLY | os.O_CREATE
	if q.Offset > 0 {
		// 追加续写：offset 必须等于当前大小（只支持顺序分页，禁止中间插入歧义）。
		st, err := os.Stat(q.Path)
		if err != nil {
			p.respondGate(id, nil, errs.New(protocol.CodeEIo, protocol.DiagEIo, "gate.file_write: "+err.Error()))
			return
		}
		if q.Offset != st.Size() {
			p.respondGate(id, nil, errs.InvalidParams(
				fmt.Sprintf("gate.file_write: offset %d 与当前文件大小 %d 不一致（仅支持顺序追加分页）", q.Offset, st.Size())))
			return
		}
		flags |= os.O_APPEND
	} else {
		flags |= os.O_TRUNC
	}
	f, err := os.OpenFile(q.Path, flags, 0o644)
	if err != nil {
		p.respondGate(id, nil, errs.New(protocol.CodeEIo, protocol.DiagEIo, "gate.file_write: "+err.Error()))
		return
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		p.respondGate(id, nil, errs.New(protocol.CodeEIo, protocol.DiagEIo, "gate.file_write: "+err.Error()))
		return
	}
	if err := f.Close(); err != nil {
		p.respondGate(id, nil, errs.New(protocol.CodeEIo, protocol.DiagEIo, "gate.file_write: "+err.Error()))
		return
	}
	p.respondGate(id, map[string]any{"bytes": len(data)}, nil)
}

func (p *Plugin) gateFileExists(id json.RawMessage, params json.RawMessage) {
	// §13.2：gate.file_exists 同样 Check 权限（file_read）。
	if err := p.mgr.gate.Check(p.ID, perms.PermFileRead); err != nil {
		p.respondGate(id, nil, err)
		return
	}
	var q struct {
		Path string `json:"path"`
	}
	_ = json.Unmarshal(params, &q)
	_, err := os.Stat(q.Path)
	p.respondGate(id, map[string]any{"exists": err == nil}, nil)
}
