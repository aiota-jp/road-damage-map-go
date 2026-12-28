// Package explain は、検出結果だけを根拠に質問へ答える。
//
// 外部のLLMは使わず、決まった文を組み立てる。
// LLMに置き換えるときも、渡す情報は facts の内容に限定する。
package explain

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"douro-map/internal/detector"
)

const disclaimer = "これは学習・デモ用の結果で、道路の安全性を判定するものではありません。"

var verdicts = map[string]string{
	"detected":  "損傷の可能性がある箇所を検出しました。",
	"uncertain": "候補はありますが確信度が低く、判定できません。人の確認が必要です。",
	"not_found": "損傷の候補は見つかりませんでした。損傷がないことの証明ではありません。",
}

var (
	outOfScope = []string{"安全", "危険", "費用", "いくら", "原因", "いつ", "寿命", "深さ", "責任"}
	nextAction = []string{"次", "どうすれ", "確認", "対応"}
)

func Answer(question, verdict string, detections []detector.Detection) string {
	has := func(words []string) bool {
		return slices.ContainsFunc(words, func(w string) bool { return strings.Contains(question, w) })
	}
	switch {
	case has(outOfScope):
		return "その質問は、画像の検出結果だけでは答えられません。分かっているのは次の内容です。" +
			facts(detections) + disclaimer
	case has(nextAction):
		return "別の角度と近い距離から撮り直し、検出枠と実物が合っているかを見比べてください。" +
			"車道には立ち入らず、損傷が疑われる場合は道路の管理者へ連絡してください。" + disclaimer
	default:
		return verdicts[verdict] + facts(detections) + disclaimer
	}
}

func facts(detections []detector.Detection) string {
	if len(detections) == 0 {
		return "検出された候補は0件です。"
	}
	var order []string
	counts, best := map[string]int{}, detections[0]
	for _, d := range detections {
		if counts[d.Name] == 0 {
			order = append(order, d.Name)
		}
		counts[d.Name]++
		if d.Score > best.Score {
			best = d
		}
	}
	parts := make([]string, len(order))
	for i, name := range order {
		parts[i] = fmt.Sprintf("%sが%d件", name, counts[name])
	}
	return fmt.Sprintf("候補は%sです。最も確信度が高いのは%sの%.0f%%です。",
		strings.Join(parts, "、"), best.Name, math.Round(best.Score*100))
}
