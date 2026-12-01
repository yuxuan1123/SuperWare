package datach

// util.go：accept 超时桥 + 流 ID 生成。

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net"
	"time"
)

type acceptResult struct {
	c   net.Conn
	err error
}

// acceptOne 等一个连接；10s 未连返回错误（listener 无 deadline，goroutine 桥）。
func acceptOne(ln net.Listener) (net.Conn, error) {
	ch := make(chan acceptResult, 1)
	go func() {
		c, err := ln.Accept()
		ch <- acceptResult{c, err}
	}()
	select {
	case r := <-ch:
		return r.c, r.err
	case <-time.After(10 * time.Second):
		return nil, errors.New("datach: 对端 10s 未连接")
	}
}

// fmtID 生成流 ID：8B 随机 hex（管道名不可猜测——NamedPipe 无 token 鉴权，
// 本地恶意进程可抢占连接；随机 ID 降低被抢占面，§2.4 信任边界内兜底）。
func fmtID(_ int64) string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return hex.EncodeToString([]byte{0xde, 0xad, 0xbe, 0xef, 0, 0, 0, 0})
	}
	return hex.EncodeToString(b)
}
