// Package server は道路損傷マップのAPI。頼まれた内容を確かめ、ほかの部品へ渡す。
package server

import (
	"context"
	"encoding/json"
	"errors"
	"image"
	"io"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"douro-map/internal/detector"
	"douro-map/internal/explain"
	"douro-map/internal/images"
	"douro-map/internal/photos"
	"douro-map/internal/store"
)

const (
	thumbnailSide = 320
	viewSide      = 1600
	// 送信時の付加情報の分だけ余裕を持たせ、写真の大きさは中身を見て判断する
	maxBody = images.MaxBytes + 100_000
)

// Detector と Store は、このパッケージが必要とする機能だけを並べた約束（インターフェース）。
// テストでは、同じ約束を守る偽物に差し替える。
type Detector interface {
	Version() string
	Detect(*image.RGBA) ([]detector.Detection, error)
}

type Store interface {
	Ping(context.Context) error
	Add(context.Context, store.Analysis) (*store.Analysis, error)
	Recent(context.Context) ([]store.Analysis, error)
	Get(context.Context, int64) (*store.Analysis, error)
	SetReview(ctx context.Context, id int64, review, note string) (*store.Analysis, error)
	Delete(context.Context, int64) (bool, error)
	Counts(context.Context) (map[store.PhotoKey]int, error)
	Positions(context.Context) (map[string]images.Position, error)
	SetPosition(context.Context, string, *images.Position) error
	DeletePhoto(ctx context.Context, source, name string) (int64, error)
}

type Server struct {
	Detector Detector
	Store    Store
	Photos   photos.Folders
}

// apiError は、番号と、利用者が読める文を持つエラー。
type apiError struct {
	status  int
	message string
}

func (e apiError) Error() string { return e.message }

var errNoRecord = apiError{http.StatusNotFound, "見つかりません。"}

type handler func(http.ResponseWriter, *http.Request) error

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	for pattern, h := range map[string]handler{
		"GET /api/health":                    s.health,
		"GET /api/photos":                    s.listPhotos,
		"POST /api/photos":                   s.addPhoto,
		"GET /api/photos/{source}/{name}":    s.showPhoto,
		"DELETE /api/photos/{source}/{name}": s.removePhoto,
		"POST /api/analyses":                 s.analyze,
		"GET /api/analyses":                  s.listAnalyses,
		"GET /api/analyses/{id}/photo":       s.analysisPhoto,
		"POST /api/analyses/{id}/ask":        s.ask,
		"PATCH /api/analyses/{id}":           s.review,
		"DELETE /api/analyses/{id}":          s.remove,
		"/":                                  func(http.ResponseWriter, *http.Request) error { return errNoRecord },
	} {
		mux.Handle(pattern, h)
	}
	return mux
}

// ServeHTTP は、各処理が返したエラーを1か所でJSONに変える。
func (h handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	err := h(w, r)
	if err == nil {
		return
	}
	var known apiError
	var invalid images.InvalidError
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &known):
	case errors.As(err, &tooLarge):
		known = apiError{http.StatusRequestEntityTooLarge, "画像は10MB以下にしてください。"}
	case errors.As(err, &invalid):
		known = apiError{http.StatusBadRequest, invalid.Error()}
	case errors.Is(err, photos.ErrNotFound):
		known = apiError{http.StatusNotFound, "写真が見つかりません。移動または削除された可能性があります。"}
	default:
		log.Printf("%s %s: %v", r.Method, r.URL.Path, err)
		known = apiError{http.StatusInternalServerError, "処理に失敗しました。"}
	}
	writeJSON(w, known.status, map[string]string{"error": known.message})
}

func writeJSON(w http.ResponseWriter, status int, value any) error {
	body, err := json.Marshal(value)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(body) // 相手が途中で閉じた場合にできることはない
	return nil
}

// database は、データベースの失敗を503に変える。
func database(err error) error {
	if err == nil {
		return nil
	}
	log.Printf("database: %v", err)
	return apiError{http.StatusServiceUnavailable, "データベースに接続できません。"}
}

func bad(message string) error { return apiError{http.StatusBadRequest, message} }

// readBody はJSONを読む。形が違うときは空として扱い、各処理の確認で断る。
func readBody(r *http.Request) map[string]any {
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	return body
}

func recordID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return 0, errNoRecord
	}
	return id, nil
}

func (s *Server) record(r *http.Request) (*store.Analysis, error) {
	id, err := recordID(r)
	if err != nil {
		return nil, err
	}
	record, err := s.Store.Get(r.Context(), id)
	if err != nil {
		return nil, database(err)
	}
	if record == nil {
		return nil, errNoRecord
	}
	return record, nil
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) error {
	if err := s.Store.Ping(r.Context()); err != nil {
		return database(err)
	}
	return writeJSON(w, 200, map[string]string{"status": "ok", "model_version": s.Detector.Version()})
}

func (s *Server) listPhotos(w http.ResponseWriter, r *http.Request) error {
	counts, err := s.Store.Counts(r.Context())
	if err != nil {
		return database(err)
	}
	positions, err := s.Store.Positions(r.Context())
	if err != nil {
		return database(err)
	}
	samples, _ := s.Photos.List(photos.Samples)
	own, skipped := s.Photos.List(photos.Own)
	for i, p := range own {
		if known, ok := positions[p.Name]; ok && p.Latitude == nil {
			own[i].SetPosition(&known)
		}
	}
	for _, list := range [][]photos.Photo{samples, own} {
		for i, p := range list {
			list[i].Analyses = counts[store.PhotoKey{Source: p.Source, Name: p.Name}]
		}
	}
	return writeJSON(w, 200, map[string]any{"samples": samples, "photos": own, "skipped": skipped})
}

func (s *Server) addPhoto(w http.ResponseWriter, r *http.Request) error {
	file, header, err := r.FormFile("image")
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return err
	}
	if err != nil {
		return bad("画像を選んでください。")
	}
	defer file.Close()
	data, err := io.ReadAll(file)
	if err != nil {
		return err
	}
	name, position, err := s.Photos.Add(header.Filename, data)
	if err != nil {
		return err
	}
	if err := s.Store.SetPosition(r.Context(), name, position); err != nil {
		return database(err)
	}
	photo := photos.Photo{Source: photos.Own, Name: name}
	photo.SetPosition(position)
	return writeJSON(w, http.StatusCreated, photo)
}

func (s *Server) showPhoto(w http.ResponseWriter, r *http.Request) error {
	data, err := s.Photos.Read(r.PathValue("source"), r.PathValue("name"))
	if err != nil {
		return err
	}
	side := viewSide
	if r.URL.Query().Get("size") == "thumbnail" {
		side = thumbnailSide
	}
	return writePicture(w, data, side)
}

// writePicture は表示用の画像を返す。撮影場所などの情報は含めない。
func writePicture(w http.ResponseWriter, data []byte, side int) error {
	picture, err := images.Read(data)
	if err != nil {
		return err
	}
	content, err := images.ToJPEG(picture, side, 88)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "private, no-cache")
	_, _ = w.Write(content)
	return nil
}

func (s *Server) removePhoto(w http.ResponseWriter, r *http.Request) error {
	source, name := r.PathValue("source"), r.PathValue("name")
	if source != photos.Own {
		return apiError{http.StatusForbidden, "見本の写真は削除できません。"}
	}
	if err := s.Photos.Remove(source, name); err != nil {
		return err
	}
	n, err := s.Store.DeletePhoto(r.Context(), source, name)
	if err != nil {
		return database(err)
	}
	return writeJSON(w, 200, map[string]int64{"deleted_analyses": n})
}

func (s *Server) analyze(w http.ResponseWriter, r *http.Request) error {
	body := readBody(r)
	source, ok1 := body["source"].(string)
	name, ok2 := body["name"].(string)
	if !ok1 || !ok2 {
		return bad("写真を選んでください。")
	}
	latitude, longitude, err := parsePosition(body)
	if err != nil {
		return err
	}
	data, err := s.Photos.Read(source, name)
	if err != nil {
		return err
	}
	picture, err := images.Read(data)
	if err != nil {
		return err
	}
	started := time.Now()
	detections, err := s.Detector.Detect(picture)
	if err != nil {
		return err
	}
	record, err := s.Store.Add(r.Context(), store.Analysis{
		FileName: name, Width: picture.Rect.Dx(), Height: picture.Rect.Dy(),
		Latitude: latitude, Longitude: longitude,
		ModelVersion: s.Detector.Version(), InferenceMS: time.Since(started).Milliseconds(),
		Verdict: detector.Judge(detections), Detections: detections,
		PhotoSource: source, PhotoName: name, PhotoHash: photos.Digest(data),
	})
	if err != nil {
		return database(err)
	}
	return writeJSON(w, http.StatusCreated, record)
}

// parsePosition は緯度と経度を確かめる。両方ないときは「場所なし」。
func parsePosition(body map[string]any) (latitude, longitude *float64, err error) {
	if body["latitude"] == nil && body["longitude"] == nil {
		return nil, nil, nil
	}
	lat, ok1 := body["latitude"].(float64)
	lng, ok2 := body["longitude"].(float64)
	if !ok1 || !ok2 {
		return nil, nil, bad("緯度と経度は両方とも数値で入力してください。")
	}
	if lat < -90 || lat > 90 || lng < -180 || lng > 180 {
		return nil, nil, bad("緯度または経度が範囲外です。")
	}
	return &lat, &lng, nil
}

func (s *Server) listAnalyses(w http.ResponseWriter, r *http.Request) error {
	records, err := s.Store.Recent(r.Context())
	if err != nil {
		return database(err)
	}
	return writeJSON(w, 200, records)
}

func (s *Server) analysisPhoto(w http.ResponseWriter, r *http.Request) error {
	record, err := s.record(r)
	if err != nil {
		return err
	}
	data, err := s.Photos.Read(record.PhotoSource, record.PhotoName)
	if err != nil {
		return err
	}
	if photos.Digest(data) != record.PhotoHash {
		// 同じ名前の別の写真に、古い検出枠を重ねない
		return apiError{http.StatusConflict, "解析した後に、写真が別の内容に変わっています。"}
	}
	return writePicture(w, data, viewSide)
}

func (s *Server) ask(w http.ResponseWriter, r *http.Request) error {
	question, _ := readBody(r)["question"].(string)
	if strings.TrimSpace(question) == "" || utf8.RuneCountInString(question) > 500 {
		return bad("質問は1〜500文字で入力してください。")
	}
	record, err := s.record(r)
	if err != nil {
		return err
	}
	return writeJSON(w, 200, map[string]string{
		"answer": explain.Answer(question, record.Verdict, record.Detections)})
}

func (s *Server) review(w http.ResponseWriter, r *http.Request) error {
	id, err := recordID(r)
	if err != nil {
		return err
	}
	body := readBody(r)
	review, _ := body["review"].(string)
	if !slices.Contains([]string{"unreviewed", "correct", "wrong"}, review) {
		return bad("確認結果の値が正しくありません。")
	}
	note, _ := body["note"].(string)
	letters := []rune(note)
	record, err := s.Store.SetReview(r.Context(), id, review, string(letters[:min(len(letters), 500)]))
	if err != nil {
		return database(err)
	}
	if record == nil {
		return errNoRecord
	}
	return writeJSON(w, 200, record)
}

func (s *Server) remove(w http.ResponseWriter, r *http.Request) error {
	id, err := recordID(r)
	if err != nil {
		return err
	}
	deleted, err := s.Store.Delete(r.Context(), id)
	if err != nil {
		return database(err)
	}
	if !deleted {
		return errNoRecord
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
