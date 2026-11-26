package protocol

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestClassify(t *testing.T) {
	cases := []struct {
		name string
		line string
		want Kind
		err  bool
	}{
		{"request-string-id", `{"jsonrpc":"2.0","id":"a1","method":"plugin.list","params":{}}`, KindRequest, false},
		{"request-number-id", `{"jsonrpc":"2.0","id":1,"method":"plugin.list","params":{}}`, KindRequest, false},
		{"response", `{"jsonrpc":"2.0","id":1,"result":{"pong":true}}`, KindResponse, false},
		{"error", `{"jsonrpc":"2.0","id":1,"error":{"code":-32005,"message":"denied","data":{"diag":"E_PERMISSION_DENIED"}}}`, KindError, false},
		{"notification", `{"jsonrpc":"2.0","method":"$/notify","params":{}}`, KindNotification, false},
		{"event", `{"jsonrpc":"2.0","method":"event","params":{"source":"oct.x","type":"plugin.state","data":{}}}`, KindNotification, false},
		{"missing-jsonrpc", `{"id":1,"method":"plugin.list","params":{}}`, 0, true},
		{"wrong-jsonrpc", `{"jsonrpc":"1.0","id":1,"method":"plugin.list","params":{}}`, 0, true},
		{"response-without-id", `{"jsonrpc":"2.0","result":{}}`, 0, true},
		{"id-without-anything", `{"jsonrpc":"2.0","id":1}`, 0, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env, err := DecodeEnvelope([]byte(tc.line))
			if err != nil {
				t.Fatalf("decode: %v", err)
			}
			got, err := Classify(env)
			if tc.err {
				if err == nil {
					t.Fatalf("want error, got kind=%v", got)
				}
				if !errors.Is(err, ErrBadFrame) {
					t.Fatalf("want ErrBadFrame, got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("kind = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestIDEchoRoundTrip 验证 id 字节级原样回显（§5.1：字符串或数字皆可，内核原样回显）。
func TestIDEchoRoundTrip(t *testing.T) {
	ids := []string{`1`, `"a1"`, `3.5`, `-2`, `"混合:中文id"`}
	for _, raw := range ids {
		req := Request{JSONRPC: JSONRPCVersion, ID: json.RawMessage(raw), Method: "plugin.list", Params: json.RawMessage(`{}`)}
		b, err := json.Marshal(req)
		if err != nil {
			t.Fatalf("marshal %s: %v", raw, err)
		}
		var env Envelope
		if err := json.Unmarshal(b, &env); err != nil {
			t.Fatalf("unmarshal %s: %v", raw, err)
		}
		if !bytes.Equal(env.ID, json.RawMessage(raw)) {
			t.Fatalf("id changed: got %s, want %s", env.ID, raw)
		}
	}
}

func TestWriteFrameNoPrettyPrint(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteFrame(&buf, &Request{
		JSONRPC: JSONRPCVersion, ID: json.RawMessage(`7`), Method: "plugin.list", Params: json.RawMessage(`{}`),
	}); err != nil {
		t.Fatalf("write: %v", err)
	}
	out := buf.String()
	if strings.Contains(out, "\n  ") || strings.Contains(out, "{\n") {
		t.Fatalf("pretty-print detected (§5.1 禁止): %q", out)
	}
	if !strings.HasSuffix(out, "\n") {
		t.Fatalf("frame must end with newline: %q", out)
	}
}

func TestReadLineMultiFrame(t *testing.T) {
	src := "{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"a\",\"params\":{}}\n" +
		"{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"b\",\"params\":{}}\r\n" +
		"{\"jsonrpc\":\"2.0\",\"id\":3,\"method\":\"c\",\"params\":{}}"
	r := bufio.NewReader(strings.NewReader(src))
	var got []string
	for {
		line, err := ReadLine(r, DefaultMaxLineBytes)
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		got = append(got, string(line))
	}
	if len(got) != 3 {
		t.Fatalf("frames = %d, want 3", len(got))
	}
	for _, line := range got {
		if strings.Contains(line, "\r") || strings.Contains(line, "\n") {
			t.Fatalf("line terminator not stripped: %q", line)
		}
	}
}

func TestReadLineTooLong(t *testing.T) {
	long := strings.Repeat("x", 100)
	src := long + "\n" + "{\"ok\":1}\n"
	r := bufio.NewReader(strings.NewReader(src))
	_, err := ReadLine(r, 32)
	if !errors.Is(err, ErrLineTooLong) {
		t.Fatalf("want ErrLineTooLong, got %v", err)
	}
	// 读循环不终止（§5.2-7）：下一帧仍可读。
	line, err := ReadLine(r, DefaultMaxLineBytes)
	if err != nil {
		t.Fatalf("next frame: %v", err)
	}
	if string(line) != `{"ok":1}` {
		t.Fatalf("next frame = %q", line)
	}
}

func TestReadLineToleratesBOM(t *testing.T) {
	r := bufio.NewReader(strings.NewReader("\xef\xbb\xbf{\"a\":1}\n"))
	line, err := ReadLine(r, DefaultMaxLineBytes)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if !bytes.HasPrefix(line, []byte("{")) {
		t.Fatalf("BOM not tolerated (§17 坑1): %q", line)
	}
}

func TestErrorDataDiag(t *testing.T) {
	f := ErrorFrame{
		JSONRPC: JSONRPCVersion,
		ID:      json.RawMessage(`3`),
		Error:   RPCError{Code: -32005, Message: "denied", Data: &ErrorData{Diag: "E_PERMISSION_DENIED"}},
	}
	b, err := json.Marshal(f)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !bytes.Contains(b, []byte(`"diag":"E_PERMISSION_DENIED"`)) {
		t.Fatalf("diag missing: %s", b)
	}
}
