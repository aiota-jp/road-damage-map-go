// Package testimage は、テストと動作検証で使う小さな写真を作る。
package testimage

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
)

// Tokyo は東京駅付近（35.6812, 139.7671）を、度・分・秒の分数で表したもの。
var Tokyo = GPS{"N", [6]uint32{35, 1, 40, 1, 5232, 100}, "E", [6]uint32{139, 1, 46, 1, 156, 100}}

type GPS struct {
	NS  string
	Lat [6]uint32
	EW  string
	Lng [6]uint32
}

func plain(w, h int, c color.Color) image.Image {
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(m, m.Rect, image.NewUniform(c), image.Point{}, draw.Src)
	return m
}

func PNG(c color.Color) []byte {
	var b bytes.Buffer
	_ = png.Encode(&b, plain(40, 30, c))
	return b.Bytes()
}

// JPEG は、撮影情報（EXIF）を付けたJPEGを作る。
func JPEG(w, h, orientation int, gps *GPS) []byte {
	var b bytes.Buffer
	_ = jpeg.Encode(&b, plain(w, h, color.Gray{128}), nil)
	body := append([]byte("Exif\x00\x00"), tiff(uint16(orientation), gps)...)
	head := binary.BigEndian.AppendUint16([]byte{0xFF, 0xD8, 0xFF, 0xE1}, uint16(len(body)+2))
	return append(append(head, body...), b.Bytes()[2:]...)
}

func tiff(orientation uint16, gps *GPS) []byte {
	le := binary.LittleEndian
	row := func(out []byte, tag, kind uint16, count, value uint32) []byte {
		out = le.AppendUint16(le.AppendUint16(out, tag), kind)
		return le.AppendUint32(le.AppendUint32(out, count), value)
	}
	out := append([]byte("II*\x00"), 8, 0, 0, 0, 2, 0)
	out = row(out, 0x0112, 3, 1, uint32(orientation))
	out = row(out, 0x8825, 4, 1, 38) // 8+2+12*2+4 = 38 から位置情報が始まる
	out = le.AppendUint32(out, 0)
	if gps == nil {
		return le.AppendUint16(out, 0)
	}
	out = le.AppendUint16(out, 4)
	out = row(out, 1, 2, 2, uint32(gps.NS[0]))
	out = row(out, 2, 5, 3, 92) // 38+2+12*4+4 = 92
	out = row(out, 3, 2, 2, uint32(gps.EW[0]))
	out = row(out, 4, 5, 3, 116)
	out = le.AppendUint32(out, 0)
	for _, v := range append(gps.Lat[:], gps.Lng[:]...) {
		out = le.AppendUint32(out, v)
	}
	return out
}
