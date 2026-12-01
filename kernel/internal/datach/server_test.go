package datach

// server_test.go：E 段判据 1——帧长 prefix 边界 / 超限 ErrTooLarge / 回环一致。
// 回环用例走真管道（winio NamedPipe 本机 / UDS），覆盖 serve 双端转发。

import (
	"bytes"
	"errors"
	"testing"
	"time"
)

func TestFrameRoundTrip(t *testing.T) {
	cases := [][]byte{
		{},
		{0x01},
		bytes.Repeat([]byte{0xAB}, 256*1024),
		bytes.Repeat([]byte("大帧回环"), 128*1024/len("大帧回环")), // >256KB 中文
	}
	for i, payload := range cases {
		var buf bytes.Buffer
		if err := writeFrame(&buf, payload); err != nil {
			t.Fatal(err)
		}
		got, err := decodeFrame(&buf, 0)
		if err != nil {
			t.Fatalf("case %d: %v", i, err)
		}
		if !bytes.Equal(got, payload) {
			t.Fatalf("case %d: 字节不一致", i)
		}
	}
}

func TestFrameTooLarge(t *testing.T) {
	var buf bytes.Buffer
	if err := writeFrame(&buf, make([]byte, 4096)); err != nil {
		t.Fatal(err)
	}
	if _, err := decodeFrame(&buf, 2048); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("超限应 ErrTooLarge: %v", err)
	}
	// 恰好等于 limit 放行。
	buf.Reset()
	if err := writeFrame(&buf, make([]byte, 2048)); err != nil {
		t.Fatal(err)
	}
	if _, err := decodeFrame(&buf, 2048); err != nil {
		t.Fatalf("等于 limit 应放行: %v", err)
	}
}

func TestOpenClose(t *testing.T) {
	s := New()
	info, err := s.Open("oct.test", "blob", 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(info.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(info.ID); !errors.Is(err, ErrUnknownStream) {
		t.Fatalf("二次关闭应 ErrUnknownStream: %v", err)
	}
	if err := s.WriteHost(info.ID, []byte("x")); !errors.Is(err, ErrUnknownStream) {
		t.Fatalf("已关流写入应 ErrUnknownStream: %v", err)
	}
}

func TestLoopbackLarge(t *testing.T) {
	s := New()
	info, err := s.Open("oct.test", "blob", 2<<20)
	if err != nil {
		t.Fatal(err)
	}
	// 插件端连 A。
	pc, err := dialPipe(info.PipePlugin)
	if err != nil {
		t.Fatalf("插件连 A: %v", err)
	}
	// 宿主端连 B。
	hc, err := dialPipe(info.PipeHost)
	if err != nil {
		t.Fatalf("宿主连 B: %v", err)
	}
	payload := bytes.Repeat([]byte{0x5A}, 1024*1024)
	if err := writeFrame(pc, payload); err != nil {
		t.Fatalf("插件写: %v", err)
	}
	got, err := decodeFrame(hc, 2<<20)
	if err != nil {
		t.Fatalf("宿主读: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatal("回环字节不一致")
	}
	// 反向（宿主写、插件读）。
	back := bytes.Repeat([]byte{0x3C}, 300*1024)
	if err := writeFrame(hc, back); err != nil {
		t.Fatalf("宿主写: %v", err)
	}
	got2, err := decodeFrame(pc, 2<<20)
	if err != nil || !bytes.Equal(got2, back) {
		t.Fatalf("反向回环失败: %v", err)
	}
	_ = pc.Close()
	_ = hc.Close()
	time.Sleep(50 * time.Millisecond) // 等 pump 收 EOF 关流
}

func TestWriteHostTooLarge(t *testing.T) {
	s := New()
	info, err := s.Open("oct.test", "blob", 100)
	if err != nil {
		t.Fatal(err)
	}
	// 无插件连接时 WriteHost 走 ErrUnknownStream 分支；先连插件端。
	pc, err := dialPipe(info.PipePlugin)
	if err != nil {
		t.Fatal(err)
	}
	_ = pc
	time.Sleep(50 * time.Millisecond)
	if err := s.WriteHost(info.ID, make([]byte, 101)); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("控制面写超限应 ErrTooLarge: %v", err)
	}
}

func TestPumpOverlimitCloses(t *testing.T) {
	s := New()
	info, err := s.Open("oct.test", "blob", 1024)
	if err != nil {
		t.Fatal(err)
	}
	pc, err := dialPipe(info.PipePlugin)
	if err != nil {
		t.Fatal(err)
	}
	hc, err := dialPipe(info.PipeHost)
	if err != nil {
		t.Fatal(err)
	}
	// 插件发超限帧 → 内核转发侧检出即关流；发送方 Write 可能成功也可能
	// 写一半报错（连接被断），两种均属预期。宿主读端必 EOF。
	_ = writeFrame(pc, make([]byte, 2048))
	if _, err := decodeFrame(hc, 1024); err == nil {
		t.Fatal("超限转发后宿主侧应 EOF（流已关）")
	}
	// 流已关：Close 返回 ErrUnknownStream（serve 未删 map——Close 语义）。
	// 注：pump 关流走 close()（不动注册表），显式 Close 仍可删表。
	if err := s.Close(info.ID); err != nil {
		t.Fatalf("显式 Close 应成功: %v", err)
	}
}
