// ocr.go：PP-OCRv6 tiny 的 det/rec 预处理与后处理（纯 Go 重写）。
//
// 预处理参数逐项照 PP-OCRv6_tiny_{det,rec}_onnx/inference.yml（M4 D 段
// 盘点，Python 管线先验证后移植）：
//
// det：DecodeImage(BGR) → DetResizeForTest（min side 736 等比缩放，
//   ONNX 广播约束 H/W pad 到 16 倍数，黑边 0）→ NormalizeImage
//   (mean [0.485,0.456,0.406], std [0.229,0.224,0.225], scale 1/255)
//   → ToCHW。输出 [1,1,H/4,W/4] 概率图（已 sigmoid，0~1）。
//   PostProcess DBPostProcess：thresh 0.2（bitmap）、box_thresh 0.4
//   （框均值分）、unclip_ratio 1.4、max_candidates 3000。
//
// rec：DecodeImage(BGR) → RecResizeImg image_shape [3,48,320]（h=48，
//   w=min(320,max(16,round(w*48/h))) 向上取整到 8 的倍数）→
//   NormalizeImage mean=std=0.5（inference.yml 未列 NormalizeImage，
//   但模型实测必须 0.5 归一化才有输出——官方 yml 疏漏，M4 D 段实证，
//   PROBLEMS 登记）。输出 [1,T,6906] 已 softmax，CTC argmax 解码。
//
// 后处理简化（文档外扩展，PROBLEMS 登记）：
//   - unclip 以轴对齐近似替代 Clipper 多边形膨胀：bbox 每边外扩
//     d = area*unclip_ratio/perimeter，满足文本行场景；
//   - det box 取连通域轴对齐 bbox（省去 minAreaRect 旋转），crop 加
//     3px margin；旋转文本不在本机判据覆盖内；
//   - 读取顺序 = 按 y 中心聚类成行（行距 < 1.5 倍框高），行内按 x。
package main

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// ocrText 是单框识别结果。
type ocrBox struct {
	y0, x0, y1, x1 int // 轴对齐 bbox（det 分辨率坐标）
	score          float64
	text           string
}

// ocrEngine 是进程级推理引擎缓存：ORT 库 + det/rec 会话 + 字典 + 锁。
type ocrEngine struct {
	mu      sync.Mutex
	eng     *ortEngine
	det     *ortSession
	rec     *ortSession
	detPath string
	recPath string
	dict    []string // 6904 字符；CTC 索引 1..len(dict) → dict[i-1]，len(dict)+1 → " "
}

var (
	ocrOnce sync.Once
	ocrInst *ocrEngine
	ocrErr  error
	ocrMu   sync.Mutex // 推理互斥（ORT Run 串行化，避免跨请求并发进 C 库）
)

// ensureOCREngine 惰性初始化（DLL 加载 + 字典 + 会话）。detPath/recPath
// 变化（模型 handover）时重建会话——会话跨请求复用，绝不共享已释放指针。
func ensureOCREngine(homeDir, detPath, recPath string) (*ocrEngine, error) {
	ocrOnce.Do(func() {
		eng, err := loadORT(homeDir)
		if err != nil {
			ocrErr = err
			return
		}
		dict, err := loadDict(filepath.Join(homeDir, "dict.txt"))
		if err != nil {
			ocrErr = err
			return
		}
		ocrInst = &ocrEngine{eng: eng, dict: dict}
	})
	if ocrErr != nil {
		return nil, ocrErr
	}
	if detPath == "" || recPath == "" {
		return nil, fmt.Errorf("det/rec 模型路径未解析")
	}
	ocrInst.mu.Lock()
	defer ocrInst.mu.Unlock()
	if ocrInst.det == nil || ocrInst.detPath != detPath {
		s, err := newORTSession(ocrInst.eng, detPath)
		if err != nil {
			return nil, fmt.Errorf("det 会话创建失败: %w", err)
		}
		if ocrInst.det != nil {
			ocrInst.det.close()
		}
		ocrInst.det, ocrInst.detPath = s, detPath
	}
	if ocrInst.rec == nil || ocrInst.recPath != recPath {
		s, err := newORTSession(ocrInst.eng, recPath)
		if err != nil {
			return nil, fmt.Errorf("rec 会话创建失败: %w", err)
		}
		if ocrInst.rec != nil {
			ocrInst.rec.close()
		}
		ocrInst.rec, ocrInst.recPath = s, recPath
	}
	return ocrInst, nil
}

// loadDict 读 dict.txt（每行一个字符，UTF-8）。
func loadDict(path string) ([]string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读 rec 字典失败: %w", err)
	}
	lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
	var dict []string
	for _, l := range lines {
		if l != "" {
			dict = append(dict, l)
		}
	}
	if len(dict) < 6000 {
		return nil, fmt.Errorf("rec 字典条目异常（%d < 6000，dict.txt 不完整）", len(dict))
	}
	return dict, nil
}

// ---- 图像解码：png/jpg/gif/bmp → BGR uint8（HWC） ----

func decodeImageBGR(raw []byte, format string) ([][][]uint8, error) {
	var img image.Image
	var err error
	switch strings.ToLower(format) {
	case "png":
		img, err = png.Decode(bytes.NewReader(raw))
	case "jpg", "jpeg":
		img, err = jpeg.Decode(bytes.NewReader(raw))
	case "gif":
		img, err = gif.Decode(bytes.NewReader(raw)) // 第一帧
	case "bmp":
		img, err = decodeBMP(raw)
	default:
		return nil, fmt.Errorf("不支持的图片格式: %s", format)
	}
	if err != nil {
		return nil, err
	}
	b := img.Bounds()
	h, w := b.Dy(), b.Dx()
	out := make([][][]uint8, h)
	for y := 0; y < h; y++ {
		out[y] = make([][]uint8, w)
		for x := 0; x < w; x++ {
			r, g, bl, _ := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			out[y][x] = []uint8{uint8(bl >> 8), uint8(g >> 8), uint8(r >> 8)}
		}
	}
	return out, nil
}

// ---- det 预处理 ----

// detPreprocess：min side 736 等比缩放 → pad 16 倍数（黑边）→
// NormalizeImage → CHW。返回 (tensor, 原图在 pad 前的尺寸, 缩放比)。
func detPreprocess(bgr [][][]uint8) ([]float32, []int64, int, int, float64) {
	h, w := len(bgr), len(bgr[0])
	scale := 736.0 / float64(minInt(h, w))
	if scale > 1 {
		scale = 1
	}
	nh, nw := int(math.Round(float64(h)*scale)), int(math.Round(float64(w)*scale))
	resized := resizeBGR(bgr, nw, nh)
	ph := (16 - nh%16) % 16
	pw := (16 - nw%16) % 16
	totalH, totalW := nh+ph, nw+pw
	tensor := make([]float32, 3*totalH*totalW)
	mean := [3]float32{0.485, 0.456, 0.406}
	std := [3]float32{0.229, 0.224, 0.225}
	for c := 0; c < 3; c++ {
		off := c * totalH * totalW
		for y := 0; y < totalH; y++ {
			for x := 0; x < totalW; x++ {
				var v float32
				if y < nh && x < nw {
					v = float32(resized[y][x][c])
				}
				tensor[off+y*totalW+x] = (v/255.0 - mean[c]) / std[c]
			}
		}
	}
	return tensor, []int64{1, 3, int64(totalH), int64(totalW)}, nh, nw, scale
}

// resizeBGR 双线性缩放（BGR HWC）。
func resizeBGR(src [][][]uint8, dstW, dstH int) [][][]uint8 {
	sh, sw := len(src), len(src[0])
	out := make([][][]uint8, dstH)
	for y := 0; y < dstH; y++ {
		out[y] = make([][]uint8, dstW)
		sy := (float64(y) + 0.5) * float64(sh) / float64(dstH) - 0.5
		sy0 := int(math.Floor(sy))
		sy1 := minInt(sy0+1, sh-1)
		wy := sy - float64(sy0)
		sy0 = maxInt(sy0, 0)
		for x := 0; x < dstW; x++ {
			sx := (float64(x) + 0.5) * float64(sw) / float64(dstW) - 0.5
			sx0 := int(math.Floor(sx))
			sx1 := minInt(sx0+1, sw-1)
			wx := sx - float64(sx0)
			sx0 = maxInt(sx0, 0)
			out[y][x] = make([]uint8, 3)
			for c := 0; c < 3; c++ {
				v := float64(src[sy0][sx0][c])*(1-wx)*(1-wy) +
					float64(src[sy0][sx1][c])*wx*(1-wy) +
					float64(src[sy1][sx0][c])*(1-wx)*wy +
					float64(src[sy1][sx1][c])*wx*wy
				out[y][x][c] = uint8(clampF(v, 0, 255))
			}
		}
	}
	return out
}

// ---- DB 后处理 ----

// detPostprocess：bitmap 连通域 → 轴对齐 bbox → unclip 近似 → score 过滤。
func detPostprocess(pred []float32, pH, pW int) []ocrBox {
	const thresh = 0.2
	const boxThresh = 0.4
	const unclipRatio = 1.4
	const minArea = 10
	const maxCandidates = 3000

	bitmap := make([]bool, pH*pW)
	for i, v := range pred {
		bitmap[i] = v > thresh
	}
	visited := make([]bool, pH*pW)
	var boxes []ocrBox
	for i := 0; i < pH*pW; i++ {
		if !bitmap[i] || visited[i] {
			continue
		}
		// BFS 连通域。
		stack := []int{i}
		visited[i] = true
		y0, y1, x0, x1 := pH, -1, pW, -1
		var cells []int
		for len(stack) > 0 {
			cur := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			cells = append(cells, cur)
			cy, cx := cur/pW, cur%pW
			y0, y1 = minInt(y0, cy), maxInt(y1, cy)
			x0, x1 = minInt(x0, cx), maxInt(x1, cx)
			for dy := -1; dy <= 1; dy++ {
				for dx := -1; dx <= 1; dx++ {
					ny, nx := cy+dy, cx+dx
					if ny < 0 || ny >= pH || nx < 0 || nx >= pW {
						continue
					}
					ni := ny*pW + nx
					if bitmap[ni] && !visited[ni] {
						visited[ni] = true
						stack = append(stack, ni)
					}
				}
			}
		}
		w, h := x1-x0+1, y1-y0+1
		if w*h < minArea {
			continue
		}
		var sum float64
		for _, c := range cells {
			sum += float64(pred[c])
		}
		score := sum / float64(len(cells))
		if score < boxThresh {
			continue
		}
		// unclip 近似：每边外扩 d = area*ratio/perimeter（轴对齐）。
		perim := float64(2*w + 2*h)
		d := float64(w*h) * unclipRatio / perim
		if d < 1 {
			d = 1
		}
		di := int(math.Round(d))
		y0c, x0c := maxInt(y0-di, 0), maxInt(x0-di, 0)
		y1c, x1c := minInt(y1+di, pH-1), minInt(x1+di, pW-1)
		boxes = append(boxes, ocrBox{y0: y0c, x0: x0c, y1: y1c, x1: x1c, score: score})
	}
	// 读取顺序：y 中心行聚类，行内 x 排序（§16 文本行场景口径）。
	sort.Slice(boxes, func(i, j int) bool {
		ci := float64(boxes[i].y0+boxes[i].y1) / 2
		cj := float64(boxes[j].y0+boxes[j].y1) / 2
		hi := float64(boxes[i].y1 - boxes[i].y0 + 1)
		if math.Abs(ci-cj) > 1.5*hi {
			return ci < cj
		}
		return boxes[i].x0 < boxes[j].x0
	})
	if len(boxes) > maxCandidates {
		boxes = boxes[:maxCandidates]
	}
	return boxes
}

// ---- rec ----

// recPreprocess：crop → h=48 等比缩放（宽 clamp [16,320] 后 8 对齐）→
// 0.5 归一化 → CHW。返回 (tensor, shape)。
func recPreprocess(bgr [][][]uint8) ([]float32, []int64) {
	ch, cw := len(bgr), len(bgr[0])
	tw := int(math.Round(float64(cw) * 48.0 / float64(ch)))
	tw = minInt(320, maxInt(16, tw))
	tw = (tw + 7) / 8 * 8
	resized := resizeBGR(bgr, tw, 48)
	tensor := make([]float32, 3*48*tw)
	for c := 0; c < 3; c++ {
		off := c * 48 * tw
		for y := 0; y < 48; y++ {
			for x := 0; x < tw; x++ {
				tensor[off+y*tw+x] = float32(resized[y][x][c])/255.0 - 0.5
				tensor[off+y*tw+x] /= 0.5
			}
		}
	}
	return tensor, []int64{1, 3, 48, int64(tw)}
}

// ctcDecode：CTC argmax 解码（0=blank；1..len(dict)=dict[i-1]；
// len(dict)+1=空格。PP-OCRv6 rec 输出维 = len(dict)+2，M4 D 段实证）。
func (e *ocrEngine) ctcDecode(probs []float32, t int) string {
	outCh := len(e.dict) + 2
	spaceIdx := len(e.dict) + 1
	var sb strings.Builder
	prev := -1
	for i := 0; i < t; i++ {
		row := probs[i*outCh : (i+1)*outCh]
		best, bestV := 0, row[0]
		for j := 1; j < outCh; j++ {
			if row[j] > bestV {
				best, bestV = j, row[j]
			}
		}
		if best == prev {
			continue
		}
		if best == 0 {
			prev = best
			continue
		}
		if best == spaceIdx {
			sb.WriteString(" ")
		} else if best <= len(e.dict) {
			sb.WriteString(e.dict[best-1])
		}
		prev = best
	}
	return sb.String()
}

// ---- 入口：全管线 ----

// runOCR 跑一次完整 OCR（调用方持 ocrMu）。
func runOCR(e *ocrEngine, bgr [][][]uint8) (string, error) {
	// det
	xd, shapeD, nh, nw, _ := detPreprocess(bgr)
	predRaw, dimsD, err := e.det.run(xd, shapeD)
	if err != nil {
		return "", fmt.Errorf("det 推理: %w", err)
	}
	// det 输出分辨率 = 输入分辨率（PP-OCRv6 tiny det 无下采样，Python
	// 管线实测 (1,1,128,640) 对 128×640 输入）；以实际输出维度为准。
	pH, pW := 1, 1
	if len(dimsD) >= 4 && dimsD[2] > 0 && dimsD[3] > 0 {
		pH, pW = int(dimsD[2]), int(dimsD[3])
	} else if len(predRaw) >= nh*nw {
		pH, pW = nh, nw
	}
	boxes := detPostprocess(predRaw, pH, pW)
	if len(boxes) == 0 {
		return "", nil // 无文本
	}
	outCh := len(e.dict) + 2
	// 框坐标是 det 分辨率（pad 前）坐标，crop 直接在 pad 前图像上做。
	var texts []string
	var prevYc float64 = -1e9
	for _, b := range boxes {
		y0, x0 := b.y0, b.x0
		y1, x1 := b.y1, b.x1
		m := 3
		y0c, x0c := maxInt(y0-m, 0), maxInt(x0-m, 0)
		y1c, x1c := minInt(y1+m, nh-1), minInt(x1+m, nw-1)
		crop := cropBGR(bgr, x0c, y0c, x1c, y1c)
		xr, shapeR := recPreprocess(crop)
		recRaw, _, err := e.rec.run(xr, shapeR)
		if err != nil {
			return "", fmt.Errorf("rec 推理: %w", err)
		}
		t := len(recRaw) / outCh
		text := e.ctcDecode(recRaw, t)
		yc := float64(y0c+y1c) / 2
		h := float64(y1c - y0c + 1)
		if prevYc > -1e8 && math.Abs(yc-prevYc) <= 1.5*h {
			texts[len(texts)-1] += text
		} else {
			texts = append(texts, text)
		}
		prevYc = yc
	}
	return strings.Join(texts, "\n"), nil
}

func cropBGR(bgr [][][]uint8, x0, y0, x1, y1 int) [][][]uint8 {
	if x1 < x0 || y1 < y0 {
		return [][][]uint8{{{0, 0, 0}}}
	}
	h, w := y1-y0+1, x1-x0+1
	out := make([][][]uint8, h)
	for y := 0; y < h; y++ {
		out[y] = make([][]uint8, w)
		for x := 0; x < w; x++ {
			out[y][x] = bgr[y0+y][x0+x]
		}
	}
	return out
}

// ---- 小工具 ----

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func clampF(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// decodeB64Input 解 base64（缺省 utf-8 文本直读）。
func decodeB64Input(s string) ([]byte, error) {
	if s == "" {
		return nil, fmt.Errorf("输入为空")
	}
	if b, err := base64.StdEncoding.DecodeString(s); err == nil {
		return b, nil
	}
	return []byte(s), nil
}
