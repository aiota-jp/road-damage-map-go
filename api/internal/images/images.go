// Package images は、写真の確認、向きの補正、縮小を行う。拡張子ではなく中身で判断する。
package images

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	_ "image/png"
)

const (
	MaxBytes  = 10 * 1024 * 1024
	maxPixels = 40_000_000
)

// InvalidError は、利用者に見せる理由を持つ「写真が正しくない」エラー。
type InvalidError string

func (e InvalidError) Error() string { return string(e) }

// Check は、中身がJPEGかPNGであることを確かめる。画素はまだ読み込まない。
func Check(data []byte) error {
	if len(data) == 0 {
		return InvalidError("画像が空です。")
	}
	if len(data) > MaxBytes {
		return InvalidError("画像は10MB以下にしてください。")
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width <= 0 || config.Height <= 0 {
		return InvalidError("JPEGまたはPNGの画像を選んでください。")
	}
	if config.Width > maxPixels/config.Height {
		return InvalidError("画像の画素数が大きすぎます。")
	}
	return nil
}

// Read は写真を読み、スマートフォンの向き情報を反映してRGBにそろえる。
func Read(data []byte) (*image.RGBA, error) {
	if err := Check(data); err != nil {
		return nil, err
	}
	source, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, InvalidError("画像が壊れているため、読み込めません。")
	}
	return rotate(toRGB(source), Orientation(data)), nil
}

// toRGB は透明の情報を捨て、左上を(0, 0)にそろえる。
func toRGB(source image.Image) *image.RGBA {
	b := source.Bounds()
	result := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	if o, ok := source.(interface{ Opaque() bool }); ok && o.Opaque() {
		draw.Draw(result, result.Bounds(), source, b.Min, draw.Src)
		return result
	}
	for y := range b.Dy() {
		for x := range b.Dx() {
			c := color.NRGBAModel.Convert(source.At(b.Min.X+x, b.Min.Y+y)).(color.NRGBA)
			result.SetRGBA(x, y, color.RGBA{c.R, c.G, c.B, 255})
		}
	}
	return result
}

// rotate は、EXIFの向き（1〜8）に合わせて写真を回転・反転する。
func rotate(source *image.RGBA, orientation int) *image.RGBA {
	if orientation < 2 || orientation > 8 {
		return source
	}
	w, h := source.Rect.Dx(), source.Rect.Dy()
	size := image.Rect(0, 0, w, h)
	if orientation >= 5 {
		size = image.Rect(0, 0, h, w)
	}
	result := image.NewRGBA(size)
	for y := range h {
		for x := range w {
			var tx, ty int
			switch orientation {
			case 2:
				tx, ty = w-1-x, y
			case 3:
				tx, ty = w-1-x, h-1-y
			case 4:
				tx, ty = x, h-1-y
			case 5:
				tx, ty = y, x
			case 6:
				tx, ty = h-1-y, x
			case 7:
				tx, ty = h-1-y, w-1-x
			case 8:
				tx, ty = y, w-1-x
			}
			copy(result.Pix[result.PixOffset(tx, ty):][:4], source.Pix[source.PixOffset(x, y):][:4])
		}
	}
	return result
}

// ToJPEG は、撮影情報を含まないJPEGにする。maxSideが0なら縮小しない。
func ToJPEG(source *image.RGBA, maxSide, quality int) ([]byte, error) {
	if maxSide > 0 {
		source = shrink(source, maxSide)
	}
	var buffer bytes.Buffer
	if err := jpeg.Encode(&buffer, source, &jpeg.Options{Quality: quality}); err != nil {
		return nil, errors.Join(errors.New("JPEGに変換できません"), err)
	}
	return buffer.Bytes(), nil
}

// shrink は、縦横の比を保って縮小する。まとめる範囲の画素を平均し、細い線が消えにくいようにする。
func shrink(source *image.RGBA, maxSide int) *image.RGBA {
	w, h := source.Rect.Dx(), source.Rect.Dy()
	long := max(w, h)
	if long <= maxSide {
		return source
	}
	nw, nh := max(1, w*maxSide/long), max(1, h*maxSide/long)
	result := image.NewRGBA(image.Rect(0, 0, nw, nh))
	for y := range nh {
		y0, y1 := y*h/nh, (y+1)*h/nh
		for x := range nw {
			x0, x1 := x*w/nw, (x+1)*w/nw
			var r, g, b int
			for sy := y0; sy < y1; sy++ {
				row := source.Pix[source.PixOffset(x0, sy):source.PixOffset(x1, sy)]
				for i := 0; i < len(row); i += 4 {
					r, g, b = r+int(row[i]), g+int(row[i+1]), b+int(row[i+2])
				}
			}
			n := (y1 - y0) * (x1 - x0)
			result.SetRGBA(x, y, color.RGBA{uint8(r / n), uint8(g / n), uint8(b / n), 255})
		}
	}
	return result
}
