// perf_test.go：§2.5 perf 预算的 CI 形态检查。
// cold-start 不用单样本断言（单样本太贴预算会抖动挂），
// 改为 10 次采样取 P50（M1 收尾裁定）。
package harness

import (
	"bufio"
	"bytes"
	"os/exec"
	"sort"
	"testing"
	"time"
)

// TestColdStartP50 octd 冷启动（至 auth 行）10 次采样 P50 < 100ms（§2.5）。
// 测量口径与 startOctd 的 auth 行等待一致（§5.4）。
// G 段加固：采样前 2 次预热（不计入统计）——消除 Windows Defender 首扫/
// 进程创建缓存抖动；全量跑负载下 P50 两次击穿（114.7/125.3ms），单跑绿后
// 判定 flaky（PROBLEMS 登记）。
func TestColdStartP50(t *testing.T) {
	const samples = 10
	const budget = 100 * time.Millisecond

	root := t.TempDir()
	// 预热 2 次：首扫/JIT/Defender 抖动不进统计。
	for i := 0; i < 2; i++ {
		_ = measureColdStart(t, root)
	}
	times := make([]time.Duration, 0, samples)
	for i := 0; i < samples; i++ {
		times = append(times, measureColdStart(t, root))
	}
	sort.Slice(times, func(a, b int) bool { return times[a] < times[b] })
	p50 := times[len(times)/2]
	p90 := times[int(float64(len(times))*0.9)-1]
	t.Logf("cold-start 采样×%d: %v", samples, times)
	t.Logf("cold-start P50 = %v / P90 = %v（预算 %v）", p50, p90, budget)
	if p50 > budget {
		t.Fatalf("cold-start P50 %v 超预算 %v（§2.5；样本 %v）", p50, budget, times)
	}
}

// measureColdStart 起一次 octd（空 root），计时到 auth 行，随后杀进程。
func measureColdStart(t *testing.T, root string) time.Duration {
	t.Helper()
	cmd := exec.Command(octdExe, "--root", root)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("octd stdout 管道: %v", err)
	}
	start := time.Now()
	if err := cmd.Start(); err != nil {
		t.Fatalf("启动 octd: %v", err)
	}
	defer func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
			_, _ = cmd.Process.Wait()
		}
	}()
	lineCh := make(chan bool, 1)
	go func() {
		br := bufio.NewReader(stdout)
		for {
			line, err := br.ReadBytes('\n')
			if err != nil {
				lineCh <- false
				return
			}
			if bytes.Contains(line, []byte(`"auth"`)) {
				lineCh <- true
				return
			}
		}
	}()
	select {
	case ok := <-lineCh:
		if !ok {
			t.Fatalf("octd 在输出 auth 行前退出\nstderr:\n%s", stderr.String())
		}
		return time.Since(start)
	case <-time.After(20 * time.Second):
		t.Fatalf("20s 内未读到 auth 行\nstderr:\n%s", stderr.String())
	}
	return 0
}
