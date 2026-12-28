package detector

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"

	"douro-map/internal/images"
)

func TestJudge(t *testing.T) {
	for _, c := range []struct {
		scores []float64
		want   string
	}{
		{nil, "not_found"}, {[]float64{0.3, 0.49}, "uncertain"}, {[]float64{0.3, 0.5}, "detected"},
	} {
		var detections []Detection
		for _, s := range c.scores {
			detections = append(detections, Detection{Score: s})
		}
		if got := Judge(detections); got != c.want {
			t.Errorf("Judge(%v) = %s、期待は %s", c.scores, got, c.want)
		}
	}
}

func TestChooseRemovesOverlap(t *testing.T) {
	boxes := []float32{0, 0, 100, 100, 5, 5, 105, 105, 200, 200, 300, 300}
	scores := []float32{
		0, 0, 0, 0, 0.9, // 穴
		0, 0.4, 0, 0, 0.8, // ほぼ同じ場所の穴（捨てる）と、種類の違う縦ひび（残す）
		0, 0, 0.29, 0, 0, // 確信度が足りない
	}
	got := choose(boxes, scores, 640, 320)
	if len(got) != 2 || got[0].Code != "D40" || got[1].Code != "D00" {
		t.Fatalf("残った枠が違います: %+v", got)
	}
	if got[0].Box != [4]float64{0, 0, 200, 100} {
		t.Errorf("元の写真の大きさに戻っていません: %v", got[0].Box)
	}
}

// TestSameAsPyTorch は、学習側（PyTorch）で検出した結果と、Goの結果を見比べる。
func TestSameAsPyTorch(t *testing.T) {
	library, model := os.Getenv("ORT_LIB"), os.Getenv("MODEL_PATH")
	if library == "" || model == "" {
		t.Skip("ORT_LIB と MODEL_PATH がないため省略します")
	}
	d, err := New(library, model)
	if err != nil {
		t.Fatal(err)
	}
	var expected map[string][]Detection
	content, err := os.ReadFile("testdata/pytorch.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(content, &expected); err != nil {
		t.Fatal(err)
	}
	for name, want := range expected {
		path := filepath.Join(os.Getenv("SAMPLES_DIR"), name)
		if name == "wide.jpg" { // 縦横の長さが違う写真
			path = "testdata/wide.jpg"
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		picture, err := images.Read(data)
		if err != nil {
			t.Fatal(err)
		}
		got, err := d.Detect(picture)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != len(want) {
			t.Errorf("%s: %d件、PyTorchは%d件", name, len(got), len(want))
			continue
		}
		for i := range got {
			// JPEGの読み方がわずかに違うので、小さな差は認める
			if got[i].Code != want[i].Code || math.Abs(got[i].Score-want[i].Score) > 0.03 {
				t.Errorf("%s: %+v、PyTorchは %+v", name, got[i], want[i])
			}
			for j := range 4 {
				if math.Abs(got[i].Box[j]-want[i].Box[j]) > 2 {
					t.Errorf("%s: 枠の位置 %v、PyTorchは %v", name, got[i].Box, want[i].Box)
					break
				}
			}
			t.Logf("%s: %s Go %.3f / PyTorch %.3f", name, got[i].Code, got[i].Score, want[i].Score)
		}
	}
}
