package images_test

import (
	"image"
	"image/color"
	"testing"

	"douro-map/internal/images"
	"douro-map/internal/testimage"
)

func TestPhoneRotationIsApplied(t *testing.T) {
	for orientation, want := range map[int]image.Point{1: {40, 30}, 3: {40, 30}, 6: {30, 40}, 8: {30, 40}} {
		picture, err := images.Read(testimage.JPEG(40, 30, orientation, nil))
		if err != nil || picture.Rect.Size() != want {
			t.Errorf("向き%d: %v %v、期待は %v", orientation, picture.Rect.Size(), err, want)
		}
	}
}

func TestBrokenPictureIsRejected(t *testing.T) {
	for name, data := range map[string][]byte{
		"空": nil, "文字": []byte("text"), "途中まで": testimage.PNG(color.Black)[:50],
		"途中までのJPEG": testimage.JPEG(400, 300, 1, nil)[:900],
	} {
		if _, err := images.Read(data); err == nil {
			t.Errorf("%s: 断るべき写真を読み込みました", name)
		}
	}
}

func TestTransparentPictureIsReadable(t *testing.T) {
	picture, err := images.Read(testimage.PNG(color.NRGBA{200, 100, 50, 0}))
	if err != nil {
		t.Fatal(err)
	}
	if got := picture.RGBAAt(0, 0).A; got != 255 {
		t.Errorf("透明のまま残っています: %d", got)
	}
}

func TestReadPosition(t *testing.T) {
	change := func(f func(*testimage.GPS)) *testimage.GPS {
		g := testimage.Tokyo
		f(&g)
		return &g
	}
	for name, c := range map[string]struct {
		gps  *testimage.GPS
		want *images.Position
	}{
		"東京":         {&testimage.Tokyo, &images.Position{Latitude: 35.6812, Longitude: 139.7671}},
		"南緯・西経":      {change(func(g *testimage.GPS) { g.NS, g.EW = "S", "W" }), &images.Position{Latitude: -35.6812, Longitude: -139.7671}},
		"測位なし (0,0)": {change(func(g *testimage.GPS) { g.Lat, g.Lng = [6]uint32{0, 1, 0, 1, 0, 1}, [6]uint32{0, 1, 0, 1, 0, 1} }), nil},
		"範囲外":        {change(func(g *testimage.GPS) { g.Lat[0] = 95 }), nil},
		"0で割る":       {change(func(g *testimage.GPS) { g.Lat[1] = 0 }), nil},
		"記録なし":       {nil, nil},
	} {
		got := images.ReadPosition(testimage.JPEG(40, 30, 1, c.gps))
		if (got == nil) != (c.want == nil) || (got != nil && *got != *c.want) {
			t.Errorf("%s: %v、期待は %v", name, got, c.want)
		}
	}
}

// FuzzEXIF は、壊れた撮影情報を大量に与えて、止まらないことを確かめる。
func FuzzEXIF(f *testing.F) {
	f.Add(testimage.JPEG(8, 8, 6, &testimage.Tokyo))
	f.Fuzz(func(_ *testing.T, data []byte) {
		images.ReadPosition(data)
		images.Orientation(data)
	})
}
