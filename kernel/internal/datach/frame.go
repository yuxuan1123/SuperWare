package datach

// frame.go：数据面帧编解码（§3.5「只传原始字节（长度前缀），零序列化成本」）。
// 帧格式（文档外扩展）：4 字节小端 uint32 长度前缀 + payload。

import (
	"encoding/binary"
	"fmt"
	"io"
)

// frameLenBytes 长度前缀字节数（4B LE uint32 → 单帧上限 4GB-1，受
// maxFrameBytes 业务上限约束）。
const frameLenBytes = 4

// encodeFrame 组装一帧。
func encodeFrame(payload []byte) []byte {
	buf := make([]byte, frameLenBytes+len(payload))
	binary.LittleEndian.PutUint32(buf, uint32(len(payload)))
	copy(buf[frameLenBytes:], payload)
	return buf
}

// decodeFrame 从 r 读一帧。limit > 0 时，帧长超 limit 返回 ErrTooLarge
//（§3.5：数据面上限 = maxFrameBytes，超限丢弃）。
func decodeFrame(r io.Reader, limit int64) ([]byte, error) {
	var head [frameLenBytes]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return nil, err
	}
	n := int64(binary.LittleEndian.Uint32(head[:]))
	if limit > 0 && n > limit {
		return nil, fmt.Errorf("%w（%d > %d）", ErrTooLarge, n, limit)
	}
	payload := make([]byte, n)
	if _, err := io.ReadFull(r, payload); err != nil {
		return nil, err
	}
	return payload, nil
}

// writeFrame 写一帧。
func writeFrame(w io.Writer, payload []byte) error {
	_, err := w.Write(encodeFrame(payload))
	return err
}
