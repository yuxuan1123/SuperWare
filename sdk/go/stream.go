package sdk

// stream.go：数据面流封装（§3.5 ADR-5；E 段最小面 = 接收 announce +
// Write/Read/Close，零序列化成本）。帧格式与内核 datach 一致：
// 4B LE uint32 长度前缀 + 原始字节（文档外扩展，PROBLEMS 登记）。

import (
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
)

// Stream 是插件侧数据面流（announce 到达后由 SDK 自动建连并回调 OnStream）。
type Stream struct {
	ID            string
	Kind          string
	PipeName      string
	MaxFrameBytes int64

	conn    net.Conn
	writeMu sync.Mutex
	closed  atomic.Bool
}

// Write 写一帧（本地超限预检：> MaxFrameBytes 直接报错，不给内核关流机会）。
func (st *Stream) Write(payload []byte) error {
	if st.closed.Load() {
		return fmt.Errorf("oct-sdk: 流 %s 已关闭", st.ID)
	}
	if int64(len(payload)) > st.MaxFrameBytes {
		return fmt.Errorf("oct-sdk: 帧 %d 超 maxFrameBytes %d（§3.5）",
			len(payload), st.MaxFrameBytes)
	}
	buf := make([]byte, 4+len(payload))
	binary.LittleEndian.PutUint32(buf, uint32(len(payload)))
	copy(buf[4:], payload)
	st.writeMu.Lock()
	defer st.writeMu.Unlock()
	_, err := st.conn.Write(buf)
	return err
}

// Read 读一帧（插件侧读宿主写来的帧）。
func (st *Stream) Read() ([]byte, error) {
	var head [4]byte
	if _, err := io.ReadFull(st.conn, head[:]); err != nil {
		return nil, err
	}
	n := int64(binary.LittleEndian.Uint32(head[:]))
	if n > st.MaxFrameBytes {
		return nil, fmt.Errorf("oct-sdk: 帧 %d 超 maxFrameBytes %d（§3.5）", n, st.MaxFrameBytes)
	}
	payload := make([]byte, n)
	if _, err := io.ReadFull(st.conn, payload); err != nil {
		return nil, err
	}
	return payload, nil
}

// Close 关闭本地连接（内核侧 pump 收到 EOF 后关整条流，§3.5 拓扑）。
func (st *Stream) Close() error {
	if st.closed.Swap(true) {
		return nil
	}
	return st.conn.Close()
}
