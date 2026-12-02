package main

// svg.go：svg→png 纯 Go 回落光栅化（§16 旧注：oksvg + rasterx，覆盖常见
// 形状/路径/渐变，不支持滤镜与动画）。resvg / rsvg-convert 均缺失时启用。

import (
	"bytes"
	"image"
	"image/color"

	"github.com/srwiley/oksvg"
	"github.com/srwiley/rasterx"
)

// rasterizeSvg 光栅化 SVG（默认 512×512 视口；宽高比取文档声明，缺省 1:1）。
func rasterizeSvg(b []byte) (image.Image, error) {
	icon, err := oksvg.ReadIconStream(bytes.NewReader(b))
	if err != nil {
		return nil, paramErr("svg 解析失败: " + err.Error())
	}
	w, h := 512.0, 512.0
	if icon.ViewBox.W > 0 {
		// 按 viewBox 宽高比缩放至 512 上限。
		if icon.ViewBox.W >= icon.ViewBox.H {
			h = 512.0 * icon.ViewBox.H / icon.ViewBox.W
		} else {
			w = 512.0 * icon.ViewBox.W / icon.ViewBox.H
		}
	}
	img := image.NewRGBA(image.Rect(0, 0, int(w), int(h)))
	icon.SetTarget(0, 0, w, h)
	scanner := rasterx.NewScannerGV(int(w), int(h), img, img.Bounds())
	dasher := rasterx.NewDasher(int(w), int(h), scanner)
	icon.Draw(dasher, 1.0)
	return img, nil
}

var _ = color.RGBA{}
