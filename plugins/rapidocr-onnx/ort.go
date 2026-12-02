// ort.go：onnxruntime C API 的 purego 绑定（§16 rapidocr-onnx）。
//
// 绑定面：ORT v1.28.2（C API version 28，DLL 实测 "Current ORT Version
// is: 1.28.2"，GetApi 支持 [1,28]）。OrtApi 成员序位按 onnxruntime
// 1.28.0 nuget 头文件 onnxruntime_c_api.h（与 1.28.2 同 ABI，patch 级
// 差异）逐一核对，序号表见本文件 ortApiIndex 常量块。
//
// §16 明示的 use-after-free 面（M4 D 段修复口径）：
//  1. DLL 加载一次（Dlopen）后进程内永不卸载——卸载后函数指针仍被
//     Go 侧持有会成悬垂调用；
//  2. OrtValue/OrtTensorTypeAndShapeInfo/OrtMemoryInfo 等所有 ORT 对象
//     都是「谁创建谁释放」，Run 之后立即 Release，跨调用只复用
//     env/session 两个长命对象；
//  3. 所有 Go 侧数据缓冲区（输入张量、维度数组、名字缓冲）在 Run 返回
//     前保持存活，释放顺序为 Run → 读输出 → Release 输出值。
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"github.com/ebitengine/purego"
)

// ortApiIndex 是 OrtApi v28 的成员序位（0 起）。
// 提取自 onnxruntime 1.28.0 头文件 struct OrtApi（ORT_API_VERSION 28）。
const (
	ortIdxGetErrorMessage          = 2
	ortIdxCreateEnv                = 3
	ortIdxCreateSessionFromArray   = 8
	ortIdxRun                      = 9
	ortIdxCreateSessionOptions     = 10
	ortIdxSetSessionExecutionMode  = 13
	ortIdxDisableMemPattern        = 17
	ortIdxDisableCpuMemArena       = 19
	ortIdxSetSessionLogVerbosity   = 21
	ortIdxSetSessionGraphOptLevel  = 23
	ortIdxSetIntraOpNumThreads     = 24
	ortIdxSetInterOpNumThreads     = 25
	ortIdxSessionGetInputCount     = 30
	ortIdxSessionGetInputName      = 36
	ortIdxSessionGetOutputName     = 37
	ortIdxCreateTensorWithData     = 49
	ortIdxGetTensorMutableData     = 51
	ortIdxGetTensorShapeElemCount  = 64
	ortIdxGetTensorTypeAndShape    = 65
	ortIdxGetDimensionsCount       = 61
	ortIdxGetDimensions            = 62
	ortIdxCreateCpuMemoryInfo      = 69
	ortIdxGetAllocatorDefault      = 78
	ortIdxReleaseEnv               = 92
	ortIdxReleaseStatus            = 93
	ortIdxReleaseMemoryInfo        = 94
	ortIdxReleaseSession           = 95
	ortIdxReleaseValue             = 96
	ortIdxReleaseTypeInfo          = 98
	ortIdxReleaseTensorShapeInfo   = 99
	ortIdxReleaseSessionOptions    = 100
	ortIdxReleaseAllocator         = 132
)

// ORT 枚举（onnxruntime_c_api.h）。
const (
	ortErrorCodeOK               int32 = 0
	ortTensorElementFloat        int32 = 1 // ONNX_TENSOR_ELEMENT_DATA_TYPE_FLOAT
	ortMemTypeDefault            int32 = 0 // OrtMemTypeDefault
	ortDeviceAllocator           int32 = 0 // OrtAllocatorType::OrtDeviceAllocator
	ortExecutionModeSequential   int32 = 0 // ORT_SEQUENTIAL
	ortGraphOptLevelEnableAll    int32 = 99
	ortLoggingLevelError         int32 = 3 // ORT_LOGGING_LEVEL_ERROR
	ortAPIVersion                     = 28
)

// ortAPI 是绑定后的函数集合（类型一律 uintptr 承载指针）。
type ortAPI struct {
	createEnv               func(logLevel int32, logID *byte, out *uintptr) int32
	createSessionFromArray  func(env uintptr, modelData uintptr, modelLen uintptr, opts uintptr, out *uintptr) int32
	run                     func(session, runOpts uintptr, inNames **byte, inVals *uintptr, inLen uintptr, outNames **byte, outLen uintptr, outs *uintptr) int32
	createSessionOptions    func(out *uintptr) int32
	setSessionExecutionMode func(opts uintptr, mode int32) int32
	disableMemPattern      func(opts uintptr) int32
	disableCpuMemArena     func(opts uintptr) int32
	setSessionLogVerbosity func(opts uintptr, level int32) int32
	setSessionGraphOptLevel func(opts uintptr, level int32) int32
	setIntraOpNumThreads    func(opts uintptr, n int32) int32
	setInterOpNumThreads    func(opts uintptr, n int32) int32
	sessionGetInputCount    func(session uintptr, out *uintptr) int32
	sessionGetInputName     func(session uintptr, index uintptr, alloc uintptr, out **byte) int32
	sessionGetOutputName    func(session uintptr, index uintptr, alloc uintptr, out **byte) int32
	createTensorWithData    func(info uintptr, data uintptr, dataLen uintptr, shape *int64, shapeLen uintptr, elemType int32, out *uintptr) int32
	getTensorMutableData    func(value uintptr, out *unsafe.Pointer) int32
	getTensorShapeElemCount func(info uintptr, out *uintptr) int32
	getTensorTypeAndShape   func(value uintptr, out *uintptr) int32
	getDimensionsCount      func(info uintptr, out *uintptr) int32
	getDimensions           func(info uintptr, dims *int64, dimsLen uintptr) int32
	createCpuMemoryInfo     func(allocType, memType int32, out *uintptr) int32
	getAllocatorDefault     func(out *uintptr) int32
	releaseEnv              func(env uintptr)
	releaseStatus           func(status uintptr)
	releaseMemoryInfo       func(info uintptr)
	releaseSession          func(session uintptr)
	releaseValue            func(value uintptr)
	releaseTypeInfo         func(info uintptr)
	releaseTensorShapeInfo  func(info uintptr)
	releaseSessionOptions   func(opts uintptr)
	releaseAllocator        func(alloc uintptr)
	getErrorMessage         func(status uintptr) *byte
}

// ortEngine 是一个已加载 ORT 库实例（进程级单例，绝不卸载）。
type ortEngine struct {
	api    ortAPI
	env    uintptr
	dllSum string
}

var (
	ortOnce sync.Once
	ortInst *ortEngine
	ortErr  error
)

// loadORT 定位 + 校验 + 加载 onnxruntime.dll（进程级一次）。
// 定位链：env OCT_ONNXRUNTIME_PATH → 插件目录 onnxruntime.dll。
// 校验：manifest nativeLibs[0].sha256（代码常量同值，单一来源见
// manifest.json）不一致即拒绝加载（§7.4 nativeLibs sha256 必填）。
func loadORT(homeDir string) (*ortEngine, error) {
	ortOnce.Do(func() {
		ortInst, ortErr = loadORTOnce(homeDir)
	})
	return ortInst, ortErr
}

func loadORTOnce(homeDir string) (*ortEngine, error) {
	dllPath := os.Getenv("OCT_ONNXRUNTIME_PATH")
	if dllPath == "" {
		dllPath = filepath.Join(homeDir, "onnxruntime.dll")
	}
	sum, err := sha256File(dllPath)
	if err != nil {
		return nil, unavailable("onnxruntime.dll 定位失败（env OCT_ONNXRUNTIME_PATH 未设且插件目录无 onnxruntime.dll）: " + err.Error())
	}
	if sum != ortDLLSHA256 {
		return nil, unavailable(fmt.Sprintf("onnxruntime.dll sha256 校验失败：期望 %s，实际 %s（放错 DLL 拒绝加载，§7.4）", ortDLLSHA256, sum))
	}
	// syscall.NewLazyDLL 延迟加载且进程级缓存，无卸载路径——契合
	// 「加载后永不卸载」的 use-after-free 面 ① 约束。
	dll := syscall.NewLazyDLL(dllPath)
	getAPIBaseProc := dll.NewProc("OrtGetApiBase")
	if err := getAPIBaseProc.Find(); err != nil {
		return nil, unavailable("onnxruntime.dll 缺 OrtGetApiBase 导出（system32 那份不得回退，§16 note）")
	}
	getAPIBasePtr := getAPIBaseProc.Addr()
	var getAPIBase func() unsafe.Pointer
	purego.RegisterFunc(&getAPIBase, getAPIBasePtr)
	apiBase := getAPIBase()
	if apiBase == nil {
		return nil, unavailable("OrtGetApiBase 返回空指针")
	}
	// OrtApiBase = { GetApi, GetVersionString }（GetApi 在前，头文件序）。
	// 表指针位于 DLL 静态内存、进程级存活（DLL 加载后不卸载），用
	// unsafe.Add 做 vet 友好偏移（§16 note：结构按头文件逐字对齐）。
	base := unsafe.Add(apiBase, 0)
	getAPIPtr := *(*uintptr)(unsafe.Add(base, 0))
	getVersionString := *(*uintptr)(unsafe.Add(base, unsafe.Sizeof(uintptr(0))))
	verStr := ""
	if getVersionString != 0 {
		var fn func() *byte
		purego.RegisterFunc(&fn, getVersionString)
		if p := fn(); p != nil {
			verStr = cstr(p)
		}
	}
	if !strings.Contains(verStr, "1.28") {
		return nil, unavailable(fmt.Sprintf("onnxruntime 版本不匹配：绑定按 v1.28 结构体偏移，实际 %q", verStr))
	}
	var getAPI func(version uint32) unsafe.Pointer
	purego.RegisterFunc(&getAPI, getAPIPtr)
	api := getAPI(ortAPIVersion)
	if api == nil {
		return nil, unavailable("OrtGetApi(28) 返回空指针（DLL 与绑定版本不匹配）")
	}
	e := &ortEngine{dllSum: sum}
	apiBase2 := unsafe.Add(api, 0)
	slot := func(idx int) uintptr {
		return *(*uintptr)(unsafe.Add(apiBase2, uintptr(idx)*unsafe.Sizeof(uintptr(0))))
	}
	purego.RegisterFunc(&e.api.createEnv, slot(ortIdxCreateEnv))
	purego.RegisterFunc(&e.api.createSessionFromArray, slot(ortIdxCreateSessionFromArray))
	purego.RegisterFunc(&e.api.run, slot(ortIdxRun))
	purego.RegisterFunc(&e.api.createSessionOptions, slot(ortIdxCreateSessionOptions))
	purego.RegisterFunc(&e.api.setSessionExecutionMode, slot(ortIdxSetSessionExecutionMode))
	purego.RegisterFunc(&e.api.disableMemPattern, slot(ortIdxDisableMemPattern))
	purego.RegisterFunc(&e.api.disableCpuMemArena, slot(ortIdxDisableCpuMemArena))
	purego.RegisterFunc(&e.api.setSessionLogVerbosity, slot(ortIdxSetSessionLogVerbosity))
	purego.RegisterFunc(&e.api.setSessionGraphOptLevel, slot(ortIdxSetSessionGraphOptLevel))
	purego.RegisterFunc(&e.api.setIntraOpNumThreads, slot(ortIdxSetIntraOpNumThreads))
	purego.RegisterFunc(&e.api.setInterOpNumThreads, slot(ortIdxSetInterOpNumThreads))
	purego.RegisterFunc(&e.api.sessionGetInputCount, slot(ortIdxSessionGetInputCount))
	purego.RegisterFunc(&e.api.sessionGetInputName, slot(ortIdxSessionGetInputName))
	purego.RegisterFunc(&e.api.sessionGetOutputName, slot(ortIdxSessionGetOutputName))
	purego.RegisterFunc(&e.api.createTensorWithData, slot(ortIdxCreateTensorWithData))
	purego.RegisterFunc(&e.api.getTensorMutableData, slot(ortIdxGetTensorMutableData))
	purego.RegisterFunc(&e.api.getTensorShapeElemCount, slot(ortIdxGetTensorShapeElemCount))
	purego.RegisterFunc(&e.api.getTensorTypeAndShape, slot(ortIdxGetTensorTypeAndShape))
	purego.RegisterFunc(&e.api.getDimensionsCount, slot(ortIdxGetDimensionsCount))
	purego.RegisterFunc(&e.api.getDimensions, slot(ortIdxGetDimensions))
	purego.RegisterFunc(&e.api.createCpuMemoryInfo, slot(ortIdxCreateCpuMemoryInfo))
	purego.RegisterFunc(&e.api.getAllocatorDefault, slot(ortIdxGetAllocatorDefault))
	purego.RegisterFunc(&e.api.releaseEnv, slot(ortIdxReleaseEnv))
	purego.RegisterFunc(&e.api.releaseStatus, slot(ortIdxReleaseStatus))
	purego.RegisterFunc(&e.api.releaseMemoryInfo, slot(ortIdxReleaseMemoryInfo))
	purego.RegisterFunc(&e.api.releaseSession, slot(ortIdxReleaseSession))
	purego.RegisterFunc(&e.api.releaseValue, slot(ortIdxReleaseValue))
	purego.RegisterFunc(&e.api.releaseTypeInfo, slot(ortIdxReleaseTypeInfo))
	purego.RegisterFunc(&e.api.releaseTensorShapeInfo, slot(ortIdxReleaseTensorShapeInfo))
	purego.RegisterFunc(&e.api.releaseSessionOptions, slot(ortIdxReleaseSessionOptions))
	purego.RegisterFunc(&e.api.releaseAllocator, slot(ortIdxReleaseAllocator))
	purego.RegisterFunc(&e.api.getErrorMessage, slot(ortIdxGetErrorMessage))

	// 实测 1.28.2：logid=NULL 会崩（访问违例），必须传非空字符串。
	if st := e.api.createEnv(ortLoggingLevelError, bytePtr("rapidocr"), &e.env); st != ortErrorCodeOK {
		return nil, ortStatusErr(e, st, "CreateEnv")
	}
	return e, nil
}

// cstr 把 C 字符串转 Go 字符串（不释放）。
func cstr(p *byte) string {
	if p == nil {
		return ""
	}
	var b []byte
	for q := p; *q != 0; q = (*byte)(unsafe.Pointer(uintptr(unsafe.Pointer(q)) + 1)) {
		b = append(b, *q)
	}
	return string(b)
}

// ortStatusErr 读 status 消息并释放（ReleaseStatus 属于谁创建谁释放）。
func ortStatusErr(e *ortEngine, status int32, op string) error {
	var msg string
	if status != ortErrorCodeOK && e != nil && status != 0 {
		p := e.api.getErrorMessage(uintptr(status))
		msg = cstr(p)
		e.api.releaseStatus(uintptr(status))
	}
	if msg == "" {
		return fmt.Errorf("ORT %s 失败（status=%d）", op, status)
	}
	return fmt.Errorf("ORT %s 失败: %s", op, msg)
}

// sha256File 计算文件 sha256（hex 小写）。
func sha256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// ortSession 是一个已加载的推理会话（det/rec 各自一个，进程级缓存）。
type ortSession struct {
	eng      *ortEngine
	session  uintptr
	inputLen uintptr
	outputs  uintptr // 输出张量数（本插件均单输出 =1）
}

// newORTSession 从 onnx 文件字节建会话。
// 选项口径：SEQUENTIAL 执行 + 禁 mem pattern（长命会话跨 Run 复用，
// 禁用后无跨 Run 悬垂 arena 复用——use-after-free 面 ②）+ 禁 CPU arena
// + 全图优化 + intra-op 2 线程（tiny 模型 CPU 推理够用）。
func newORTSession(e *ortEngine, modelPath string) (*ortSession, error) {
	raw, err := os.ReadFile(modelPath)
	if err != nil {
		return nil, err
	}
	var opts uintptr
	if st := e.api.createSessionOptions(&opts); st != ortErrorCodeOK {
		return nil, ortStatusErr(e, st, "CreateSessionOptions")
	}
	defer e.api.releaseSessionOptions(opts)
	e.api.setSessionExecutionMode(opts, ortExecutionModeSequential)
	e.api.disableMemPattern(opts)
	e.api.disableCpuMemArena(opts)
	e.api.setSessionGraphOptLevel(opts, ortGraphOptLevelEnableAll)
	e.api.setIntraOpNumThreads(opts, 2)
	e.api.setInterOpNumThreads(opts, 1)
	var sess uintptr
	st := e.api.createSessionFromArray(e.env, uintptr(unsafe.Pointer(&raw[0])), uintptr(len(raw)), opts, &sess)
	if st != ortErrorCodeOK {
		return nil, ortStatusErr(e, st, "CreateSessionFromArray("+filepath.Base(modelPath)+")")
	}
	s := &ortSession{eng: e, session: sess}
	if st := e.api.sessionGetInputCount(sess, &s.inputLen); st != ortErrorCodeOK {
		e.api.releaseSession(sess)
		return nil, ortStatusErr(e, st, "SessionGetInputCount")
	}
	// 输出数固定 1（PP-OCRv6 det/rec 均单输出 fetch_name_0）。
	s.outputs = 1
	return s, nil
}

func (s *ortSession) close() {
	if s.session != 0 {
		s.eng.api.releaseSession(s.session)
		s.session = 0
	}
}

// run 跑一次推理：输入 x float32[NCHW]，返回输出数据与输出维度。
// 调用方拿到的 []float32 是所有权移交的拷贝，内部全部 ORT 对象随
// 调用释放——跨 Run 只复用 session（use-after-free 面 ③）。
func (s *ortSession) run(x []float32, shape []int64) ([]float32, []int64, error) {
	e := s.eng
	var memInfo uintptr
	if st := e.api.createCpuMemoryInfo(ortDeviceAllocator, ortMemTypeDefault, &memInfo); st != ortErrorCodeOK {
		return nil, nil, ortStatusErr(e, st, "CreateCpuMemoryInfo")
	}
	defer e.api.releaseMemoryInfo(memInfo)

	var inVal uintptr
	st := e.api.createTensorWithData(memInfo, uintptr(unsafe.Pointer(&x[0])), uintptr(len(x)*4),
		&shape[0], uintptr(len(shape)), ortTensorElementFloat, &inVal)
	if st != ortErrorCodeOK {
		return nil, nil, ortStatusErr(e, st, "CreateTensorWithDataAsOrtValue")
	}
	defer e.api.releaseValue(inVal)

	// 输入名统一 "x"（PP-OCRv6 det/rec 导出均为 x）；输出名
	// fetch_name_0（onnx 实测）。
	inNames := []*byte{bytePtr("x")}
	outNames := []*byte{bytePtr("fetch_name_0")}
	var outVal uintptr
	st = e.api.run(s.session, 0,
		&inNames[0], &inVal, 1,
		&outNames[0], 1, &outVal)
	if st != ortErrorCodeOK {
		return nil, nil, ortStatusErr(e, st, "Run")
	}
	defer e.api.releaseValue(outVal)

	var outPtr unsafe.Pointer
	if st := e.api.getTensorMutableData(outVal, &outPtr); st != ortErrorCodeOK {
		return nil, nil, ortStatusErr(e, st, "GetTensorMutableData")
	}
	var typeShape uintptr
	if st := e.api.getTensorTypeAndShape(outVal, &typeShape); st != ortErrorCodeOK {
		return nil, nil, ortStatusErr(e, st, "GetTensorTypeAndShape")
	}
	defer e.api.releaseTensorShapeInfo(typeShape)
	var n uintptr
	if st := e.api.getTensorShapeElemCount(typeShape, &n); st != ortErrorCodeOK {
		return nil, nil, ortStatusErr(e, st, "GetTensorShapeElementCount")
	}
	var dimCount uintptr
	if st := e.api.getDimensionsCount(typeShape, &dimCount); st != ortErrorCodeOK {
		return nil, nil, ortStatusErr(e, st, "GetDimensionsCount")
	}
	dims := make([]int64, int(dimCount))
	if st := e.api.getDimensions(typeShape, &dims[0], dimCount); st != ortErrorCodeOK {
		return nil, nil, ortStatusErr(e, st, "GetDimensions")
	}
	out := make([]float32, int(n))
	copy(out, unsafe.Slice((*float32)(unsafe.Add(outPtr, 0)), int(n)))
	return out, dims, nil
}

// bytePtr 转 C 字符串指针（NUL 结尾，进程内存活足够长）。
func bytePtr(s string) *byte {
	b := append([]byte(s), 0)
	return &b[0]
}
