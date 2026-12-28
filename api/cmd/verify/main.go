// verify は、起動中のコンテナ一式を、利用者と同じ入口（web）から検証して結果を保存する。
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
	_ "time/tzdata"

	"douro-map/internal/detector"
	"douro-map/internal/images"
	"douro-map/internal/testimage"
)

type object = map[string]any

type result struct {
	name, detail string
	ok           bool
}

type verifier struct {
	base, photos string
	client       http.Client
	results      []result
	analyses     map[int64]bool  // 検証で作った記録
	added        map[string]bool // 検証で追加した写真
}

type answer struct {
	status int
	kind   string
	body   []byte
}

func (a answer) object() object {
	var o object
	_ = json.Unmarshal(a.body, &o)
	return o
}

func main() {
	v := &verifier{
		base: env("VERIFY_URL", "http://web"), photos: env("PHOTOS_DIR", "/photos"),
		client:   http.Client{Timeout: 2 * time.Minute},
		analyses: map[int64]bool{}, added: map[string]bool{},
	}
	if err := v.run(); err != nil {
		v.check("検証の実行", false, err.Error())
	}
	v.cleanUp()
	if !v.report(env("VERIFY_REPORT", "/reports/verify_result.md")) {
		os.Exit(1)
	}
}

func env(name, standard string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return standard
}

func (v *verifier) check(name string, ok bool, detail string) {
	v.results = append(v.results, result{name, detail, ok})
	mark := "NG"
	if ok {
		mark = "OK"
	}
	fmt.Println(mark, name, detail)
}

func (v *verifier) send(method, path, kind string, body io.Reader) (answer, error) {
	request, err := http.NewRequest(method, v.base+path, body)
	if err != nil {
		return answer{}, err
	}
	request.Header.Set("Content-Type", kind)
	response, err := v.client.Do(request)
	if err != nil {
		return answer{}, err
	}
	defer response.Body.Close()
	content, err := io.ReadAll(response.Body)
	return answer{response.StatusCode, response.Header.Get("Content-Type"), content}, err
}

func (v *verifier) call(method, path string, body object) (answer, error) {
	content, err := json.Marshal(body)
	if err != nil {
		return answer{}, err
	}
	return v.send(method, "/api"+path, "application/json", bytes.NewReader(content))
}

func (v *verifier) analyze(source, name string, position object) (answer, int64, error) {
	body := object{"source": source, "name": name}
	for key, value := range position {
		body[key] = value
	}
	a, err := v.call("POST", "/analyses", body)
	id, _ := a.object()["id"].(float64)
	if a.status == http.StatusCreated {
		v.analyses[int64(id)] = true
	}
	return a, int64(id), err
}

func (v *verifier) upload(name string, data []byte) (answer, string, error) {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile("image", name)
	if err != nil {
		return answer{}, "", err
	}
	_, _ = part.Write(data)
	form.Close()
	a, err := v.send("POST", "/api/photos", form.FormDataContentType(), &body)
	saved, _ := a.object()["name"].(string)
	if a.status == http.StatusCreated {
		v.added[saved] = true
	}
	return a, saved, err
}

func (v *verifier) records() (map[int64]object, error) {
	a, err := v.call("GET", "/analyses", nil)
	var list []object
	result := map[int64]object{}
	if err == nil {
		err = json.Unmarshal(a.body, &list)
	}
	for _, r := range list {
		id, _ := r["id"].(float64)
		result[int64(id)] = r
	}
	return result, err
}

// list は写真の一覧を、名前から引ける形で返す。
func (v *verifier) list(source string) (map[string]object, error) {
	a, err := v.call("GET", "/photos", nil)
	result := map[string]object{}
	photos, _ := a.object()[source].([]any)
	for _, p := range photos {
		if photo, ok := p.(object); ok {
			result[fmt.Sprint(photo["name"])] = photo
		}
	}
	return result, err
}

func (v *verifier) exists(name string) bool {
	_, err := os.Stat(filepath.Join(v.photos, name))
	return name != "" && err == nil
}

func (v *verifier) run() error {
	page, err := v.send("GET", "/", "", nil)
	if err != nil {
		return err
	}
	v.check("画面が表示される", page.status == 200 && bytes.Contains(page.body, []byte("道路損傷マップ")), "")
	health, err := v.call("GET", "/health", nil)
	if err != nil {
		return err
	}
	v.check("APIとDBが動いている", health.object()["status"] == "ok",
		fmt.Sprintf("モデル: %v", health.object()["model_version"]))

	samples, err := v.list("samples")
	if err != nil {
		return err
	}
	var targets []string
	for name := range samples {
		if strings.HasPrefix(name, "sample_") {
			targets = append(targets, name)
		}
	}
	slices.Sort(targets)
	v.check("見本の写真が一覧に出る", len(targets) == 5, fmt.Sprintf("%d枚", len(samples)))
	if len(targets) == 0 {
		return errors.New("見本の写真がありません")
	}
	for _, name := range targets {
		if err := v.detect(name); err != nil {
			return err
		}
	}
	for _, step := range []func(string) error{v.recordFlow, v.photoFlow} {
		if err := step(targets[0]); err != nil {
			return err
		}
	}
	return nil
}

// detect は、ファイル名にある種類（例: sample_D40_穴.jpg）だけを検出するか確かめる。
func (v *verifier) detect(name string) error {
	a, _, err := v.analyze("samples", name, nil)
	if err != nil {
		return err
	}
	var record struct {
		Detections  []detector.Detection `json:"detections"`
		InferenceMS int                  `json:"inference_ms"`
	}
	if err := json.Unmarshal(a.body, &record); err != nil {
		return err
	}
	found := []string{}
	for _, d := range record.Detections {
		if d.Score >= detector.DetectThreshold && !slices.Contains(found, d.Code) {
			found = append(found, d.Code)
		}
	}
	want := []string{}
	if kind := strings.Split(name, "_")[1]; kind != "none" {
		want = append(want, kind)
	}
	shown := strings.Join(found, "、")
	if shown == "" {
		shown = "なし"
	}
	v.check("検出 "+name, a.status == 201 && slices.Equal(found, want),
		fmt.Sprintf("結果: %s / %dミリ秒", shown, record.InferenceMS))
	return nil
}

var tokyo = object{"latitude": 35.6812, "longitude": 139.7671}

// recordFlow は、解析の記録に関する操作を確かめる。
func (v *verifier) recordFlow(sample string) error {
	a, id, err := v.analyze("samples", sample, nil)
	if err != nil {
		return err
	}
	records, err := v.records()
	if err != nil {
		return err
	}
	v.check("場所なしで解析し、履歴に残せる",
		a.status == 201 && records[id] != nil && records[id]["latitude"] == nil, "")

	_, id, err = v.analyze("samples", sample, tokyo)
	if err != nil {
		return err
	}
	if records, err = v.records(); err != nil {
		return err
	}
	v.check("場所を付けて解析し、履歴に残せる", records[id]["latitude"] == tokyo["latitude"], "")

	path := fmt.Sprintf("/analyses/%d", id)
	for _, c := range []struct {
		name, method, path string
		body               object
		ok                 func(answer) bool
	}{
		{"記録から写真を表示できる", "GET", path + "/photo", nil,
			func(a answer) bool { return a.status == 200 && a.kind == "image/jpeg" }},
		{"人の確認結果を保存できる", "PATCH", path, object{"review": "correct"},
			func(a answer) bool { return a.object()["review"] == "correct" }},
		{"検出結果にもとづいて回答する", "POST", path + "/ask", object{"question": "何が見つかった？"},
			func(a answer) bool { return strings.Contains(fmt.Sprint(a.object()["answer"]), "候補は") }},
		{"根拠のない質問には答えない", "POST", path + "/ask", object{"question": "この道は安全？"},
			func(a answer) bool {
				return strings.Contains(fmt.Sprint(a.object()["answer"]), "答えられません")
			}},
		{"範囲外の緯度を拒否する", "POST", "/analyses",
			object{"source": "samples", "name": sample, "latitude": 91, "longitude": 0},
			func(a answer) bool { return a.status == 400 }},
		{"写真置き場の外を読ませない", "POST", "/analyses", object{"source": "photos", "name": "../models/demo.onnx"},
			func(a answer) bool { return a.status == 404 }},
	} {
		a, err := v.call(c.method, c.path, c.body)
		if err != nil {
			return err
		}
		v.check(c.name, c.ok(a), "")
	}

	a, err = v.call("DELETE", path, nil)
	if err != nil {
		return err
	}
	if records, err = v.records(); err != nil {
		return err
	}
	delete(v.analyses, id)
	v.check("解析結果を削除できる", a.status == 204 && records[id] == nil, "")
	return nil
}

// photoFlow は、自分の写真の追加と削除を確かめる。
func (v *verifier) photoFlow(sample string) error {
	original := testimage.JPEG(320, 240, 1, &testimage.Tokyo)
	a, name, err := v.upload("verify_動作検証.jpg", original)
	if err != nil {
		return err
	}
	v.check("写真を追加すると専用フォルダーに入る", a.status == 201 && v.exists(name), name)
	v.check("写真から撮影場所を読み取る", a.object()["latitude"] == tokyo["latitude"], "")
	saved, err := os.ReadFile(filepath.Join(v.photos, name))
	v.check("保存した写真に撮影場所を残さない", err == nil && images.ReadPosition(saved) == nil, "")
	_, second, err := v.upload("verify_動作検証.jpg", original)
	if err != nil {
		return err
	}
	v.check("同じ名前の写真を上書きしない", second != name && v.exists(name) && v.exists(second), second)
	own, err := v.list("photos")
	if err != nil {
		return err
	}
	v.check("追加した写真と場所が一覧に出る", own[name]["latitude"] == tokyo["latitude"], "")

	_, id, err := v.analyze("photos", name, tokyo)
	if err != nil {
		return err
	}
	a, err = v.call("DELETE", "/photos/photos/"+url.PathEscape(name), nil)
	if err != nil {
		return err
	}
	delete(v.added, name)
	records, err := v.records()
	if err != nil {
		return err
	}
	v.check("写真を削除すると、その記録も消える", a.status == 200 && !v.exists(name) && records[id] == nil, "")
	delete(v.analyses, id)
	a, err = v.call("DELETE", "/photos/samples/"+url.PathEscape(sample), nil)
	if err != nil {
		return err
	}
	v.check("見本の写真は削除できない", a.status == 403, "")

	a, _, err = v.upload("verify_fake.jpg", []byte("not an image"))
	if err != nil {
		return err
	}
	v.check("画像でないファイルを拒否する", a.status == 400, "")
	a, _, err = v.upload("verify_big.jpg", make([]byte, images.MaxBytes+1))
	if err != nil {
		return err
	}
	v.check("10MBを超える写真を拒否する", a.status == 400 || a.status == 413, "")
	return nil
}

// cleanUp は、検証で作った記録と写真だけを消す。
func (v *verifier) cleanUp() {
	var problems []error
	for id := range v.analyses {
		_, err := v.call("DELETE", fmt.Sprintf("/analyses/%d", id), nil)
		problems = append(problems, err)
	}
	for name := range v.added {
		_, err := v.call("DELETE", "/photos/photos/"+url.PathEscape(name), nil)
		problems = append(problems, err)
	}
	if err := errors.Join(problems...); err != nil {
		v.check("検証データの片付け", false, err.Error())
	}
}

func (v *verifier) report(path string) bool {
	passed := 0
	var rows strings.Builder
	for _, r := range v.results {
		mark := "不合格"
		if r.ok {
			passed++
			mark = "合格"
		}
		fmt.Fprintf(&rows, "| %s | %s | %s |\n", r.name, mark, strings.ReplaceAll(r.detail, "|", "/"))
	}
	text := fmt.Sprintf(`# 動作検証結果（Go言語版）

- 実施日時：%s
- 結果：%d / %d 項目が合格
- 環境：%s/%s、%s
- 注意：サンプルは合成画像です。実際の道路写真での精度を示すものではありません。

| 項目 | 結果 | 詳細 |
|---|---|---|
%s`, time.Now().Format("2006-01-02 15:04:05"), passed, len(v.results),
		runtime.GOOS, runtime.GOARCH, runtime.Version(), rows.String())
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		fmt.Println("結果を保存できません:", err)
		return false
	}
	fmt.Printf("%d/%d 合格  %s\n", passed, len(v.results), path)
	return passed == len(v.results)
}
