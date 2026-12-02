package main

// bmp.go：自写 BMP 编解码（§16 旧注「自写 BMP」；24bit BGR / 32bit BGRA
// 无压缩，行 4 字节对齐）。标准库无 BMP 支持，纯代码实现。

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
)

// decodeBMP 解码 24/32bit 无压缩 BMP。
func decodeBMP(b []byte) (image.Image, error) {
	r := bytes.NewReader(b)
	var hdr [14]byte
	if _, err := r.Read(hdr[:]); err != nil {
		return nil, fmt.Errorf("文件头不足")
	}
	if string(hdr[0:2]) != "BM" {
		return nil, fmt.Errorf("非 BMP 魔数")
	}
	off := binary.LittleEndian.Uint32(hdr[10:14])
	var dib [40]byte
	if _, err := r.Read(dib[:]); err != nil {
		return nil, fmt.Errorf("DIB 头不足")
	}
	width := int(int32(binary.LittleEndian.Uint32(dib[4:8])))
	height := int(int32(binary.LittleEndian.Uint32(dib[8:12])))
	bpp := binary.LittleEndian.Uint16(dib[14:16])
	comp := binary.LittleEndian.Uint32(dib[16:20])
	if comp != 0 {
		return nil, fmt.Errorf("仅支持无压缩 BMP（compression=%d）", comp)
	}
	if bpp != 24 && bpp != 32 {
		return nil, fmt.Errorf("仅支持 24/32bit BMP（bpp=%d）", bpp)
	}
	// 跳到像素数据。
	if _, err := r.Seek(int64(off), 0); err != nil {
		return nil, err
	}
	stride := ((width*int(bpp)/8) + 3) &^ 3
	bottomUp := height > 0
	absH := height
	if absH < 0 {
		absH = -absH
	}
	pixels := make([]byte, stride*absH)
	if _, err := r.Read(pixels); err != nil {
		return nil, fmt.Errorf("像素数据不足")
	}
	img := image.NewRGBA(image.Rect(0, 0, width, absH))
	bytesPP := int(bpp) / 8
	for y := 0; y < absH; y++ {
		srcY := y
		if bottomUp {
			srcY = absH - 1 - y
		}
		row := pixels[srcY*stride : srcY*stride+width*bytesPP]
		for x := 0; x < width; x++ {
			px := row[x*bytesPP:]
			switch bpp {
			case 24:
				img.SetRGBA(x, y, color.RGBA{B: px[0], G: px[1], R: px[2], A: 0xFF})
			case 32:
				img.SetRGBA(x, y, color.RGBA{B: px[0], G: px[1], R: px[2], A: px[3]})
			}
		}
	}
	return img, nil
}

// encodeBMP 编码 24bit 无压缩 BMP（bottom-up，行 4 字节对齐）。
func encodeBMP(img image.Image) ([]byte, error) {
	b := img.Bounds()
	width, height := b.Dx(), b.Dy()
	stride := (width*3 + 3) &^ 3
	pixelSize := stride * height
	fileSize := 14 + 40 + pixelSize

	var buf bytes.Buffer
	buf.WriteString("BM")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(fileSize))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0)) // 保留
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0)) // 保留
	_ = binary.Write(&buf, binary.LittleEndian, uint32(54))
	// DIB（BITMAPINFOHEADER 40B）。
	_ = binary.Write(&buf, binary.LittleEndian, uint32(40))
	_ = binary.Write(&buf, binary.LittleEndian, int32(width))
	_ = binary.Write(&buf, binary.LittleEndian, int32(height))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(24))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(0))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(pixelSize))
	_ = binary.Write(&buf, binary.LittleEndian, int32(2835)) // 72dpi
	_ = binary.Write(&buf, binary.LittleEndian, int32(2835))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(0))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(0))

	row := make([]byte, stride)
	for y := height - 1; y >= 0; y-- { // bottom-up
		for x := 0; x < width; x++ {
			r0, g0, b0, _ := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			row[x*3] = byte(b0 >> 8)
			row[x*3+1] = byte(g0 >> 8)
			row[x*3+2] = byte(r0 >> 8)
		}
		buf.Write(row)
	}
	return buf.Bytes(), nil
}
