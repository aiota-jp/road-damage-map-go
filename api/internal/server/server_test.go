package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"douro-map/internal/detector"
	"douro-map/internal/explain"
	"douro-map/internal/images"
	"douro-map/internal/photos"
	"douro-map/internal/server"
	"douro-map/internal/store"
	"douro-map/internal/testimage"
)

var hole = detector.Detection{Code: "D40", Name: "穴（ポットホール）", Score: 0.8, Box: [4]float64{1, 2, 3, 4}}

// fakeDetector は、いつも同じ答えを返す偽物のモデル。
type fakeDetector struct{}

func (fakeDetector) Version() string { return "test" }
func (fakeDetector) Detect(*image.RGBA) ([]detector.Detection, error) {
	return []detector.Detection{hole}, nil
}

// fakeStore は、最後の1件だけを覚える偽物のデータベース。使わない機能はstore.Storeに任せる。
type fakeStore struct {
	*store.Store
	saved *store.Analysis
	down  bool
}

func (f *fakeStore) Ping(context.Context) error {
	if f.down {
		return errors.New("つながらない")
	}
	return nil
}
func (f *fakeStore) Add(_ context.Context, a store.Analysis) (*store.Analysis, error) {
	a.ID, f.saved = 1, &a
	return &a, nil
}
func (f *fakeStore) Get(context.Context, int64) (*store.Analysis, error) { return f.saved, nil }
func (f *fakeStore) Counts(context.Context) (map[store.PhotoKey]int, error) {
	return map[store.PhotoKey]int{{Source: "samples", Name: "a.png"}: 2}, nil
}
func (f *fakeStore) Positions(context.Context) (map[string]images.Position, error) { return nil, nil }
func (f *fakeStore) SetPosition(context.Context, string, *images.Position) error   { return nil }
func (f *fakeStore) DeletePhoto(context.Context, string, string) (int64, error)    { return 3, nil }

type client struct {
	t       *testing.T
	folder  string
	store   *fakeStore
	handler http.Handler
}

func newClient(t *testing.T) *client {
	folder := t.TempDir()
	for _, name := range []string{"samples", "photos"} {
		if err := os.Mkdir(filepath.Join(folder, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	c := &client{t: t, folder: folder, store: &fakeStore{}}
	c.write("samples/a.png", testimage.PNG(color.Gray{128}))
	c.write("secret.png", testimage.PNG(color.Gray{128}))
	c.handler = (&server.Server{Detector: fakeDetector{}, Store: c.store, Photos: photos.Folders{
		"samples": filepath.Join(folder, "samples"), "photos": filepath.Join(folder, "photos"),
	}}).Handler()
	return c
}

func (c *client) write(name string, data []byte) {
	c.t.Helper()
	if err := os.WriteFile(filepath.Join(c.folder, name), data, 0o644); err != nil {
		c.t.Fatal(err)
	}
}

func (c *client) photoCount() int {
	entries, _ := os.ReadDir(filepath.Join(c.folder, "photos"))
	return len(entries)
}

func (c *client) send(r *http.Request) (int, map[string]any) {
	c.t.Helper()
	w := httptest.NewRecorder()
	c.handler.ServeHTTP(w, r)
	var body map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	return w.Code, body
}

func (c *client) call(method, path, body string) (int, map[string]any) {
	c.t.Helper()
	return c.send(httptest.NewRequest(method, path, strings.NewReader(body)))
}

func (c *client) upload(name string, data []byte) (int, map[string]any) {
	c.t.Helper()
	var b bytes.Buffer
	form := multipart.NewWriter(&b)
	part, _ := form.CreateFormFile("image", name)
	_, _ = part.Write(data)
	form.Close()
	r := httptest.NewRequest("POST", "/api/photos", &b)
	r.Header.Set("Content-Type", form.FormDataContentType())
	return c.send(r)
}

func (c *client) want(label string, got, want int) {
	c.t.Helper()
	if got != want {
		c.t.Errorf("%s: 番号 %d、期待は %d", label, got, want)
	}
}

func TestDatabaseDown(t *testing.T) {
	c := newClient(t)
	code, _ := c.call("GET", "/api/health", "")
	c.want("正常", code, 200)
	c.store.down = true
	code, _ = c.call("GET", "/api/health", "")
	c.want("停止中", code, 503)
}

func TestAddedPhotoKeepsPositionOnlyInAnswer(t *testing.T) {
	c := newClient(t)
	code, body := c.upload("道路.jpg", testimage.JPEG(40, 30, 1, &testimage.Tokyo))
	if code != 201 || body["name"] != "道路.jpg" || body["latitude"] != 35.6812 {
		t.Fatalf("%d %v", code, body)
	}
	saved, err := os.ReadFile(filepath.Join(c.folder, "photos", "道路.jpg"))
	if err != nil || images.ReadPosition(saved) != nil {
		t.Error("保存した写真に撮影場所が残っています", err)
	}
}

func TestSameNameIsNotOverwritten(t *testing.T) {
	c := newClient(t)
	names := map[any]bool{}
	for _, shade := range []uint8{10, 100, 200} {
		_, body := c.upload("a.jpg", testimage.PNG(color.Gray{shade}))
		names[body["name"]] = true
	}
	if len(names) != 3 || c.photoCount() != 3 {
		t.Errorf("名前 %v、枚数 %d", names, c.photoCount())
	}
}

func TestFileNameIsMadeSafe(t *testing.T) {
	for name, want := range map[string]string{
		"../../x.jpg": "x", `C:\a\b.png`: "b", "a:b?.jpg": "a_b_", "con.jpg": "photo", "": "photo",
	} {
		if got := photos.SafeStem(name); got != want {
			t.Errorf("%q → %q、期待は %q", name, got, want)
		}
	}
}

func TestBadFileIsNotSaved(t *testing.T) {
	c := newClient(t)
	for name, data := range map[string][]byte{
		"空": nil, "文字": []byte("text"), "途中まで": testimage.PNG(color.Black)[:50],
	} {
		code, _ := c.upload("a.jpg", data)
		c.want(name, code, 400)
	}
	code, _ := c.upload("a.jpg", make([]byte, images.MaxBytes+1))
	c.want("10MBより少し大きい", code, 400)
	code, _ = c.upload("a.jpg", make([]byte, images.MaxBytes+200_000))
	c.want("受け取る前に断る大きさ", code, 413)
	if c.photoCount() != 0 {
		t.Error("断った写真が保存されています")
	}
}

func TestUnreadableFilesAreReported(t *testing.T) {
	c := newClient(t)
	c.write("photos/note.heic", []byte("x"))
	_, body := c.call("GET", "/api/photos", "")
	if skipped := body["skipped"].([]any); len(skipped) != 1 || skipped[0] != "note.heic" {
		t.Errorf("使えないファイル: %v", skipped)
	}
	first := body["samples"].([]any)[0].(map[string]any)
	if first["name"] != "a.png" || first["analyses"] != 2.0 {
		t.Errorf("見本: %v", first)
	}
}

func TestOutsideOfFolderIsNotReadable(t *testing.T) {
	c := newClient(t)
	if err := os.Symlink(filepath.Join(c.folder, "secret.png"), filepath.Join(c.folder, "photos", "link.png")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"../secret.png", "..", "none.png", "", "link.png"} {
		body, _ := json.Marshal(map[string]string{"source": "photos", "name": name})
		code, _ := c.call("POST", "/api/analyses", string(body))
		c.want(name, code, 404)
	}
	code, _ := c.call("GET", "/api/photos/photos/..%2Fsecret.png", "")
	c.want("記号に変えた場所", code, 404)
}

func TestAnalyze(t *testing.T) {
	c := newClient(t)
	code, body := c.call("POST", "/api/analyses", `{"source":"samples","name":"a.png"}`)
	if code != 201 || body["verdict"] != "detected" || body["latitude"] != nil || body["photo_name"] != "a.png" {
		t.Errorf("%d %v", code, body)
	}
	for _, position := range []string{
		`"latitude":35`, `"latitude":"35","longitude":"139"`, `"latitude":91,"longitude":1`, `"latitude":true,"longitude":1`,
	} {
		code, _ := c.call("POST", "/api/analyses", `{"source":"samples","name":"a.png",`+position+`}`)
		c.want(position, code, 400)
	}
	for _, body := range []string{"", "[]", "{}", `{"source":1,"name":"a.png"}`} {
		code, _ := c.call("POST", "/api/analyses", body)
		c.want("写真なし "+body, code, 400)
	}
}

func TestReplacedPhotoIsNotShownWithOldResult(t *testing.T) {
	c := newClient(t)
	c.upload("a.jpg", testimage.PNG(color.Gray{128}))
	c.call("POST", "/api/analyses", `{"source":"photos","name":"a.jpg"}`)
	code, _ := c.call("GET", "/api/analyses/1/photo", "")
	c.want("同じ写真", code, 200)
	c.write("photos/a.jpg", testimage.PNG(color.Black))
	code, _ = c.call("GET", "/api/analyses/1/photo", "")
	c.want("入れ替わった写真", code, 409)
}

func TestDeleteOnlyOwnPhotos(t *testing.T) {
	c := newClient(t)
	c.upload("a.jpg", testimage.PNG(color.Gray{128}))
	code, _ := c.call("DELETE", "/api/photos/samples/a.png", "")
	c.want("見本", code, 403)
	code, body := c.call("DELETE", "/api/photos/photos/a.jpg", "")
	if code != 200 || body["deleted_analyses"] != 3.0 || c.photoCount() != 0 {
		t.Errorf("%d %v", code, body)
	}
}

func TestQuestion(t *testing.T) {
	c := newClient(t)
	code, _ := c.call("POST", "/api/analyses/1/ask", `{"question":"何？"}`)
	c.want("記録なし", code, 404)
	for _, body := range []string{"[]", "{}", `{"question":" "}`, `{"question":1}`} {
		code, _ := c.call("POST", "/api/analyses/1/ask", body)
		c.want(body, code, 400)
	}
	detections := []detector.Detection{hole}
	if a := explain.Answer("修理費用はいくら？", "detected", detections); !strings.Contains(a, "答えられません") {
		t.Error(a)
	}
	if a := explain.Answer("何が見つかった？", "detected", detections); !strings.Contains(a, "80%") {
		t.Error(a)
	}
}
