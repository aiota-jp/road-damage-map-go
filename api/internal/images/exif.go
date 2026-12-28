package images

import (
	"bytes"
	"encoding/binary"
	"math"
)

// EXIFは、写真に付く撮影情報。JPEGの中にTIFFという形式で入っている。
const (
	tagOrientation = 0x0112
	tagGPS         = 0x8825
)

// Position は撮影場所。
type Position struct{ Latitude, Longitude float64 }

type entry struct {
	kind  uint16
	count uint32
	data  []byte
}

type tiff struct {
	data  []byte
	order binary.ByteOrder
}

// Orientation は写真の向き（1〜8）を返す。記録がなければ1。
func Orientation(data []byte) int {
	t, first, ok := findEXIF(data)
	if !ok {
		return 1
	}
	e, ok := t.directory(first)[tagOrientation]
	if !ok || e.kind != 3 || len(e.data) < 2 {
		return 1
	}
	return int(t.order.Uint16(e.data))
}

// ReadPosition は写真に記録された撮影場所を返す。なければnil。
func ReadPosition(data []byte) *Position {
	t, first, ok := findEXIF(data)
	if !ok {
		return nil
	}
	pointer, ok := t.directory(first)[tagGPS]
	if !ok || len(pointer.data) < 4 {
		return nil
	}
	gps := t.directory(t.order.Uint32(pointer.data))
	latitude, ok1 := t.degrees(gps[1], gps[2], 'S', 90)
	longitude, ok2 := t.degrees(gps[3], gps[4], 'W', 180)
	// 測位できなかった端末が書き込む (0, 0) は、場所なしとして扱う
	if !ok1 || !ok2 || (latitude == 0 && longitude == 0) {
		return nil
	}
	return &Position{latitude, longitude}
}

// findEXIF は、JPEGの区切りを順にたどってEXIFを探す。
func findEXIF(data []byte) (tiff, uint32, bool) {
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return tiff{}, 0, false
	}
	for i := 2; i+4 <= len(data) && data[i] == 0xFF; {
		if data[i+1] == 0xFF { // 詰め物
			i++
			continue
		}
		size := int(binary.BigEndian.Uint16(data[i+2:]))
		if data[i+1] == 0xDA || size < 2 || i+2+size > len(data) {
			break
		}
		body := data[i+4 : i+2+size]
		if data[i+1] == 0xE1 && bytes.HasPrefix(body, []byte("Exif\x00\x00")) {
			return newTIFF(body[6:])
		}
		i += 2 + size
	}
	return tiff{}, 0, false
}

func newTIFF(data []byte) (tiff, uint32, bool) {
	if len(data) < 8 {
		return tiff{}, 0, false
	}
	t := tiff{data: data}
	switch string(data[:2]) {
	case "II":
		t.order = binary.LittleEndian
	case "MM":
		t.order = binary.BigEndian
	default:
		return tiff{}, 0, false
	}
	return t, t.order.Uint32(data[4:]), true
}

// at は範囲を確かめてから切り出す。壊れた写真で止まらないようにする。
func (t tiff) at(offset, size uint64) []byte {
	if offset+size > uint64(len(t.data)) {
		return nil
	}
	return t.data[offset : offset+size]
}

func (t tiff) directory(offset uint32) map[uint16]entry {
	result := map[uint16]entry{}
	head := t.at(uint64(offset), 2)
	if head == nil {
		return result
	}
	sizes := map[uint16]uint64{1: 1, 2: 1, 3: 2, 4: 4, 5: 8, 7: 1, 9: 4, 10: 8}
	for i := range uint64(t.order.Uint16(head)) {
		row := t.at(uint64(offset)+2+i*12, 12)
		if row == nil {
			break
		}
		e := entry{kind: t.order.Uint16(row[2:]), count: t.order.Uint32(row[4:])}
		size := sizes[e.kind] * uint64(e.count)
		if size <= 4 { // 4バイト以下の値は、その場に書かれている
			e.data = row[8 : 8+size]
		} else {
			e.data = t.at(uint64(t.order.Uint32(row[8:])), size)
		}
		result[t.order.Uint16(row)] = e
	}
	return result
}

// degrees は「度・分・秒」の3つの分数を、1つの数にまとめる。
func (t tiff) degrees(ref, value entry, negative byte, limit float64) (float64, bool) {
	if len(ref.data) == 0 || value.kind != 5 || value.count != 3 || len(value.data) < 24 {
		return 0, false
	}
	number := 0.0
	for i, unit := range []float64{1, 60, 3600} {
		top, bottom := t.order.Uint32(value.data[i*8:]), t.order.Uint32(value.data[i*8+4:])
		if bottom == 0 {
			return 0, false
		}
		number += float64(top) / float64(bottom) / unit
	}
	if number > limit {
		return 0, false
	}
	if ref.data[0]&^0x20 == negative { // 大文字と小文字を区別しない
		number = -number
	}
	return math.Round(number*1e6) / 1e6, true
}
