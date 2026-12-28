// Package detector は、ONNX形式のモデルで損傷を検出する。
package detector

import (
	"cmp"
	"fmt"
	"image"
	"math"
	"path/filepath"
	"slices"
	"strings"

	ort "github.com/yalue/onnxruntime_go"
)

const (
	// これ以上なら「検出」、Candidate以上Detect未満なら「判定できない（要確認）」
	DetectThreshold    = 0.5
	CandidateThreshold = 0.3

	inputSide  = 320  // モデルに渡す画像の一辺
	overlapMax = 0.55 // 同じ種類の枠がこれより重なれば、1つにまとめる
)

// codes の並びは学習側（train/app/labels.py）と同じ。0番は背景。
var codes = []string{"background", "D00", "D10", "D20", "D40"}

var names = map[string]string{
	"D00": "縦ひび", "D10": "横ひび", "D20": "亀甲状のひび", "D40": "穴（ポットホール）",
}

type Detection struct {
	Code  string     `json:"code"`
	Name  string     `json:"name"`
	Score float64    `json:"score"`
	Box   [4]float64 `json:"box"` // 左、上、右、下
}

type Detector struct {
	version string
	session *ort.DynamicAdvancedSession
}

// New はモデルを読み込む。時間がかかるので、起動時に1回だけ行う。
func New(libraryPath, modelPath string) (*Detector, error) {
	if !ort.IsInitialized() {
		ort.SetSharedLibraryPath(libraryPath)
		if err := ort.InitializeEnvironment(); err != nil {
			return nil, fmt.Errorf("ONNX Runtimeを読み込めません（%s）: %w", libraryPath, err)
		}
	}
	session, err := ort.NewDynamicAdvancedSession(
		modelPath, []string{"image"}, []string{"boxes", "scores"}, nil)
	if err != nil {
		return nil, fmt.Errorf("モデルを読み込めません（%s）: %w", modelPath, err)
	}
	version := strings.TrimSuffix(filepath.Base(modelPath), filepath.Ext(modelPath))
	return &Detector{version, session}, nil
}

func (d *Detector) Version() string { return d.version }

// Detect は、画像を縮小してモデルに渡し、残った枠を元の写真の大きさに戻す。
func (d *Detector) Detect(picture *image.RGBA) ([]Detection, error) {
	input, err := ort.NewTensor(ort.NewShape(1, 3, inputSide, inputSide), toTensor(picture))
	if err != nil {
		return nil, err
	}
	defer input.Destroy()
	outputs := []ort.Value{nil, nil}
	if err := d.session.Run([]ort.Value{input}, outputs); err != nil {
		return nil, err
	}
	defer outputs[0].Destroy()
	defer outputs[1].Destroy()
	boxes, ok1 := outputs[0].(*ort.Tensor[float32])
	scores, ok2 := outputs[1].(*ort.Tensor[float32])
	if !ok1 || !ok2 || len(boxes.GetData())/4 != len(scores.GetData())/len(codes) {
		return nil, fmt.Errorf("モデルの出力の形が合いません")
	}
	return choose(boxes.GetData(), scores.GetData(), picture.Rect.Dx(), picture.Rect.Dy()), nil
}

// toTensor は320×320に縮小し、画素の値を-1〜1にそろえて、赤・緑・青の順に並べる。
// 学習側（PyTorch）と同じ計算をしないと、検出結果が変わってしまう。
func toTensor(picture *image.RGBA) []float32 {
	xs, ys := sampling(picture.Rect.Dx()), sampling(picture.Rect.Dy())
	result := make([]float32, 3*inputSide*inputSide)
	for y, sy := range ys {
		top, bottom := picture.Pix[sy.low*picture.Stride:], picture.Pix[sy.high*picture.Stride:]
		for x, sx := range xs {
			for c := range 3 {
				l, r := sx.low*4+c, sx.high*4+c
				upper := float32(top[l])*(1-sx.rate) + float32(top[r])*sx.rate
				lower := float32(bottom[l])*(1-sx.rate) + float32(bottom[r])*sx.rate
				value := upper*(1-sy.rate) + lower*sy.rate
				result[(c*inputSide+y)*inputSide+x] = value/127.5 - 1
			}
		}
	}
	return result
}

type sample struct {
	low, high int
	rate      float32
}

// sampling は、縮小後の各点が、元のどの2点の間にあるかを求める（双線形補間）。
func sampling(size int) []sample {
	result := make([]sample, inputSide)
	for i := range result {
		position := max(0, (float64(i)+0.5)*float64(size)/inputSide-0.5)
		low := min(int(position), size-1)
		result[i] = sample{low, min(low+1, size-1), float32(position - float64(low))}
	}
	return result
}

type candidate struct {
	class int
	score float32
	box   [4]float32
}

// choose は、確信度の高い枠から順に残し、同じ種類で大きく重なる枠を捨てる（NMS）。
func choose(boxes, scores []float32, width, height int) []Detection {
	var found []candidate
	for i := range len(boxes) / 4 {
		for class := 1; class < len(codes); class++ {
			if score := scores[i*len(codes)+class]; score >= CandidateThreshold {
				found = append(found, candidate{class, score, [4]float32(boxes[i*4 : i*4+4])})
			}
		}
	}
	slices.SortStableFunc(found, func(a, b candidate) int { return cmp.Compare(b.score, a.score) })

	var kept []candidate
	for _, c := range found {
		if !slices.ContainsFunc(kept, func(k candidate) bool {
			return k.class == c.class && iou(k.box, c.box) > overlapMax
		}) {
			kept = append(kept, c)
		}
	}
	results := []Detection{}
	scale := [2]float64{float64(width) / inputSide, float64(height) / inputSide}
	for _, c := range kept {
		code := codes[c.class]
		d := Detection{Code: code, Name: names[code], Score: round(float64(c.score), 1000)}
		for i, v := range c.box {
			d.Box[i] = round(float64(v)*scale[i%2], 10)
		}
		results = append(results, d)
	}
	return results
}

// iou は2つの枠の重なりを0〜1で表す。
func iou(a, b [4]float32) float32 {
	w := min(a[2], b[2]) - max(a[0], b[0])
	h := min(a[3], b[3]) - max(a[1], b[1])
	if w <= 0 || h <= 0 {
		return 0
	}
	area := func(r [4]float32) float32 { return (r[2] - r[0]) * (r[3] - r[1]) }
	return w * h / (area(a) + area(b) - w*h)
}

func round(value, unit float64) float64 { return math.Round(value*unit) / unit }

// Judge は画像全体の判定。確信度が中途半端なものは人に回す。
func Judge(detections []Detection) string {
	if slices.ContainsFunc(detections, func(d Detection) bool { return d.Score >= DetectThreshold }) {
		return "detected"
	}
	if len(detections) > 0 {
		return "uncertain"
	}
	return "not_found"
}
