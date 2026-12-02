package harness

// sdkcheck 静态检查（M1 H 段判据 / CI 检查清单 §16）：
// examples/hello-* 三个示例插件已全量改用官方 SDK，
// 禁止再出现协议帧字面量（jsonrpc / 握手帧 / sdk.busy 方法名），
// 包括注释与字符串。此测试在 CI 与本地 `go test ./test/harness` 均生效。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// forbiddenLiterals 协议帧字面量（§5.2 帧格式 / §6.5 sdk.busy）。
// 注意：hello×3 注释里也不得出现这些词（grep 整个文件）。
var forbiddenLiterals = []string{
	"jsonrpc",
	"$/handshake",
	"sdk.busy",
}

// TestHelloPluginsZeroProtocolLiterals hello×3 零协议帧字面量。
func TestHelloPluginsZeroProtocolLiterals(t *testing.T) {
	roots := []string{
		filepath.Join(repoRoot, "examples", "hello-go"),
		filepath.Join(repoRoot, "examples", "hello-py"),
		filepath.Join(repoRoot, "examples", "hello-node"),
	}
	var hits []string
	for _, root := range roots {
		err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			if info.IsDir() {
				return nil
			}
			// 跳过编译产物与二进制。
			if strings.HasSuffix(path, ".exe") || strings.HasSuffix(path, ".lock") {
				return nil
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			for _, lit := range forbiddenLiterals {
				if strings.Contains(string(b), lit) {
					hits = append(hits, path+" 含 "+lit)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("遍历 %s: %v", root, err)
		}
	}
	if len(hits) > 0 {
		t.Fatalf("hello×3 仍含协议帧字面量（应全量走官方 SDK）:\n  %s",
			strings.Join(hits, "\n  "))
	}
}

// TestHelloPluginsUseOfficialSDK 三端示例必须引用官方 SDK。
func TestHelloPluginsUseOfficialSDK(t *testing.T) {
	cases := []struct {
		path    string
		needles []string
	}{
		{
			filepath.Join(repoRoot, "examples", "hello-go", "main.go"),
			[]string{`"superware/sdk/go"`},
		},
		{
			filepath.Join(repoRoot, "examples", "hello-py", "main.py"),
			[]string{"oct_sdk"},
		},
		{
			filepath.Join(repoRoot, "examples", "hello-node", "main.js"),
			[]string{`require("./oct-sdk")`},
		},
	}
	for _, c := range cases {
		b, err := os.ReadFile(c.path)
		if err != nil {
			t.Fatalf("读 %s: %v", c.path, err)
		}
		s := string(b)
		for _, needle := range c.needles {
			if !strings.Contains(s, needle) {
				t.Errorf("%s 应引用官方 SDK（缺 %q）", c.path, needle)
			}
		}
	}
	// Go 侧必须经 SDK 主循环入口（Main 或 Run 任一）。
	goSrc, err := os.ReadFile(filepath.Join(repoRoot, "examples", "hello-go", "main.go"))
	if err != nil {
		t.Fatalf("读 hello-go/main.go: %v", err)
	}
	gs := string(goSrc)
	if !strings.Contains(gs, "sdk.Main(") && !strings.Contains(gs, "sdk.Run(") {
		t.Errorf("hello-go/main.go 应经 sdk.Main 或 sdk.Run 启动")
	}
}

// TestSdkApiAlign 三端 API 对齐（§11.4：同名能力 run/register/call/emit/busy/gate/paths
// 各自存在且语义一致；差异仅限语言习惯层）。
func TestSdkApiAlign(t *testing.T) {
	align := []struct {
		file string
		api  []string
	}{
		{
			filepath.Join(repoRoot, "sdk", "go", "sdk.go"),
			[]string{
				"func Main(", "func Run(",
				"func (ch *Channel) Call(", "func (ch *Channel) Emit(",
				"func (ch *Channel) Busy(", "func (ch *Channel) Gate()",
				"func (ch *Channel) HomeDir()", "func (ch *Channel) DataDir()",
				"func (ch *Channel) CacheDir()",
				"func (g *GateClient) ReadFile(", "func (g *GateClient) WriteFile(",
				"func (g *GateClient) FileExists(", "func (g *GateClient) Exec(",
				"func (g *GateClient) NetRequest(", "func (g *GateClient) ModelEnsure(",
				"func (g *GateClient) Spawn(",
				"func (g *GateClient) ModelAcquire(", "func (g *GateClient) ModelRelease(",
			},
		},
		{
			// M4 F 段：采集 + model 视图封装（独立文件）。
			filepath.Join(repoRoot, "sdk", "go", "capture.go"),
			[]string{
				"func (g *GateClient) CaptureScreen(", "func (g *GateClient) ModelList(",
				"type Capture struct", "type ModelEntry struct",
			},
		},
		{
			filepath.Join(repoRoot, "sdk", "python", "oct_sdk", "__init__.py"),
			[]string{
				"def run(", "def register(",
				"def call(", "def emit(", "def busy(",
				"def home_dir(", "def data_dir(", "def cache_dir(",
				"def read_file(", "def write_file(", "def file_exists(",
				"def exec(", "def model_ensure(", "def net_request(", "def spawn(",
				// M4 F 段：采集 + model 三方法（PLAN-M4 §6 判据②）。
				"def capture_screen(", "def model_acquire(", "def model_release(",
				"def model_list(",
				"class _BusyContext", "class Channel", "class GateClient",
			},
		},
		{
			filepath.Join(repoRoot, "sdk", "node", "oct-sdk", "index.js"),
			[]string{
				"function run(", "function register(", "async function busy(",
				"call(target", "emit(event", "busy(maxMs",
				"homeDir()", "dataDir()", "cacheDir()",
				"readFile(", "writeFile(", "fileExists(",
				"exec(argv", "netRequest(", "modelEnsure(", "spawn(",
				// M4 F 段：采集 + model 三方法（PLAN-M4 §6 判据②）。
				"captureScreen(", "modelAcquire(", "modelRelease(", "modelList(",
				"class Channel", "class GateClient",
			},
		},
	}
	for _, c := range align {
		b, err := os.ReadFile(c.file)
		if err != nil {
			t.Fatalf("读 %s: %v", c.file, err)
		}
		s := string(b)
		for _, api := range c.api {
			if !strings.Contains(s, api) {
				t.Errorf("%s 缺对齐能力 %q", c.file, api)
			}
		}
	}
}
