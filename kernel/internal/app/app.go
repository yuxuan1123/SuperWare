// Package app 实现 §6.1 装配与启动时序（parse flags → 日志 → perms → registry →
// runtime → resources → token/Listen → RegisterAll → auth 行 → StartAll → 信号阻塞
// → §6.7 阶梯关闭）与 §6.3 巡检调度。
package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"time"

	"superware/kernel/internal/config"
	"superware/kernel/internal/ipc"
	"superware/kernel/internal/lifecycle"
	"superware/kernel/internal/logx"
	"superware/kernel/internal/perms"
	"superware/kernel/internal/registry"
	"superware/kernel/internal/resources"
	"superware/kernel/internal/runtime"
	"superware/kernel/internal/secrets"
)

// kernelTokenBytes 是内核 token 长度（§2.4/§5.4：32 字节 hex，仅经 stdout auth 行交给宿主）。
const kernelTokenBytes = 32

// App 是 octd 应用实例（§6.1 装配根）。
type App struct {
	cfg  *config.Config
	log  *logx.Logger
	gate *perms.Gate
	reg  *registry.Registry
	rt   *runtime.Manager
	res  *resources.Manager
	ipc  *ipc.Server
	mgr  *lifecycle.Manager
}

// New 按 §6.1 ②–⑦ 顺序装配。
func New(cfg *config.Config) (*App, error) {
	a := &App{cfg: cfg}

	// ② 日志初始化：stderr 人读 + state/logs/octd.jsonl 轮转（5×10MB JSONL）。
	var err error
	a.log, err = logx.New(filepath.Join(config.StateDir(cfg.Root), "logs"))
	if err != nil {
		return nil, fmt.Errorf("app: 日志初始化: %w", err)
	}
	// ③ perms.NewGate(state/perms.json)
	a.gate, err = perms.New(filepath.Join(config.StateDir(cfg.Root), "perms.json"))
	if err != nil {
		return nil, fmt.Errorf("app: perms: %w", err)
	}
	// ④ registry.Open(state/registry.json)（原子写 + Mutate 事务）
	a.reg, err = registry.Open(filepath.Join(config.StateDir(cfg.Root), "registry.json"))
	if err != nil {
		return nil, fmt.Errorf("app: registry: %w", err)
	}
	// ⑤ runtime.New(runtimeRoot, depsIndex)（Provider 注册表 {python,node,noop}；
	// 缓存布局 §8.4，镜像源 §8.3）
	a.rt = runtime.New(filepath.Join(cfg.Root, "runtime"), cfg.DepsIndex)
	// ⑥ resources.NewManager()（§9）：tool runner 随 C 段 gate.spawn 注入
	//（§13.2 内核代生纳入 Job 树）；model ensurer 由 lifecycle 后置注入
	//（M4 B 段进程型真对接，AttachProcessEnsurer；测试面可用 mock）。
	a.res = resources.NewManager(a.log, nil, nil)
	// ⑦ token = rand 32B hex；ln = Listen("127.0.0.1:0")
	token, err := newKernelToken()
	if err != nil {
		return nil, fmt.Errorf("app: token: %w", err)
	}
	a.ipc = ipc.New(token, cfg.Root, nil, a.log)
	if err := a.ipc.Listen(); err != nil {
		return nil, err
	}
	// manager 依赖 ipc 的广播出口（注册回调）。
	a.mgr = lifecycle.NewManager(cfg.Root, a.reg, a.gate, a.rt, a.res, nil, a.log, a.ipc.Broadcast)
	a.ipc.SetManager(a.mgr)
	// M4 F 段：内核→宿主请求桥（§13.2 OS 采集由宿主执行；ipc.Server 实现）。
	a.mgr.SetHostRequester(a.ipc)
	// M5 段 E：§13.3 本地密钥库（state/secrets.json；DPAPI 加密值）。
	// 缺失/损坏不阻塞启动——用到 useSecret 的插件调用会得到明确错误。
	if st, se := secrets.Open(filepath.Join(config.StateDir(cfg.Root), "secrets.json")); se == nil {
		a.mgr.SetSecrets(st)
	} else {
		a.log.Warnf("secrets 密钥库打开失败: %v", se)
	}
	// M4 B 段：进程型 ensurer 后置注入（lifecycle 构造 resolver 依赖
	// models 视图；须在 Run 前装配）。
	a.mgr.AttachProcessEnsurer()
	return a, nil
}

// newKernelToken 生成 32 字节 hex 内核 token（§2.4）。
func newKernelToken() (string, error) {
	b := make([]byte, kernelTokenBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// Run 执行 §6.1 ⑧–⑪：RegisterAll → auth 行 → StartAll → 巡检 → 阻塞至 ctx
// 取消 → §6.7 阶梯关闭。
func (a *App) Run(ctx context.Context) error {
	// ⑧ RegisterAll：扫描 plugins/，严格解析 manifest，登记（不探测依赖）。
	if err := a.mgr.RegisterAll(); err != nil {
		return fmt.Errorf("app: RegisterAll: %w", err)
	}
	// ⑨ fmt.Println(auth 行) ← stdout 唯一输出（§5.4）。
	fmt.Println(a.ipc.AuthLine())
	// ⑩ StartAll：按 load_mode 并行启动。
	a.mgr.StartAll()
	go a.mgr.Watch(ctx) // §6.3 巡检（heartTicker 1s / recycleTicker 10s）
	go a.ipc.Serve(ctx) // §5.4 宿主连接服务
	// ⑪ 阻塞；退出时阶梯关闭 + 进程树兜底（§6.7；§6.6 Job 属 M1）。
	<-ctx.Done()
	a.log.Infof("收到退出信号，开始阶梯关闭（§6.7）")
	a.mgr.ShutdownAll()
	// 等宽限期（grace+1s，§6.7 ③）后由 manager 强杀残留；此处再等 1s 保证 Wait 回收。
	time.Sleep(3 * time.Second)
	a.log.Infof("octd 退出")
	a.log.Close()
	return nil
}
