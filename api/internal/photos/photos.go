// Package photos は写真置き場を扱う。見本（samples）は読むだけ、自分の写真（photos）は追加と削除ができる。
package photos

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"douro-map/internal/images"
)

const (
	Samples   = "samples"
	Own       = "photos"
	maxListed = 500
)

var ErrNotFound = errors.New("写真が見つかりません")

// Folders は、置き場の名前とフォルダーの対応。
type Folders map[string]string

type Photo struct {
	Source    string   `json:"source"`
	Name      string   `json:"name"`
	Latitude  *float64 `json:"latitude"`
	Longitude *float64 `json:"longitude"`
	Analyses  int      `json:"analyses"`
}

func (p *Photo) SetPosition(position *images.Position) {
	if position != nil {
		p.Latitude, p.Longitude = &position.Latitude, &position.Longitude
	}
}

// Find は置き場の直下にある写真だけを返す。別の場所を指す名前は受け付けない。
func (f Folders) Find(source, name string) (string, error) {
	root, ok := f[source]
	if !ok || name == "" || strings.HasPrefix(name, ".") || strings.ContainsAny(name, "/\\\x00") {
		return "", ErrNotFound
	}
	if !slices.Contains([]string{".jpg", ".jpeg", ".png"}, strings.ToLower(filepath.Ext(name))) {
		return "", ErrNotFound
	}
	path := filepath.Join(root, name)
	// Lstatはリンクの先をたどらないので、リンクも「普通のファイルではない」と分かる
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return "", ErrNotFound
	}
	return path, nil
}

func (f Folders) Read(source, name string) ([]byte, error) {
	path, err := f.Find(source, name)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, ErrNotFound
	}
	if info.Size() > images.MaxBytes {
		return nil, images.InvalidError("画像は10MB以下にしてください。")
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNotFound
	}
	return data, err
}

func (f Folders) Remove(source, name string) error {
	path, err := f.Find(source, name)
	if err != nil {
		return err
	}
	return os.Remove(path)
}

// Digest は中身から計算する短い文字列。写真が入れ替わったことに気づくために使う。
func Digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// List は、使える写真（自分の写真は新しい順）と、使えないファイルの名前を返す。
func (f Folders) List(source string) (usable []Photo, skipped []string) {
	usable, skipped = []Photo{}, []string{}
	entries, err := os.ReadDir(f[source]) // 名前の順に並んでいる
	if err != nil {
		return
	}
	entries = slices.DeleteFunc(entries, func(e fs.DirEntry) bool {
		return e.IsDir() || strings.HasPrefix(e.Name(), ".")
	})
	if source == Samples {
		slices.SortStableFunc(entries, func(a, b fs.DirEntry) int {
			return order(a.Name()) - order(b.Name())
		})
	} else {
		modified := map[string]time.Time{}
		for _, e := range entries {
			if info, err := e.Info(); err == nil {
				modified[e.Name()] = info.ModTime()
			}
		}
		slices.SortStableFunc(entries, func(a, b fs.DirEntry) int {
			return modified[b.Name()].Compare(modified[a.Name()])
		})
	}
	for _, e := range entries[:min(len(entries), maxListed)] {
		data, err := f.Read(source, e.Name())
		if err != nil || images.Check(data) != nil {
			skipped = append(skipped, e.Name())
			continue
		}
		photo := Photo{Source: source, Name: e.Name()}
		photo.SetPosition(images.ReadPosition(data))
		usable = append(usable, photo)
	}
	return
}

func order(name string) int {
	if strings.HasPrefix(name, "sample_") {
		return 0
	}
	return 1
}

var (
	unsafeLetters = regexp.MustCompile(`[<>:"/\\|?*\x00-\x1f\x7f]`)
	reserved      = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com\d|lpt\d)$`)
)

// SafeStem は、Windowsでも使えるファイル名（拡張子なし）にする。
func SafeStem(fileName string) string {
	name := filepath.Base(strings.ReplaceAll(fileName, "\\", "/"))
	stem := strings.TrimSuffix(name, filepath.Ext(name))
	stem = strings.Trim(unsafeLetters.ReplaceAllString(strings.ToValidUTF8(stem, "_"), "_"), " .")
	letters := []rune(stem)
	stem = strings.Trim(string(letters[:min(len(letters), 60)]), " .")
	if stem == "" || reserved.MatchString(stem) {
		return "photo"
	}
	return stem
}

// Add は撮影情報を取り除いて保存する。同じ名前があれば日時を付け、上書きしない。
func (f Folders) Add(fileName string, data []byte) (string, *images.Position, error) {
	picture, err := images.Read(data)
	if err != nil {
		return "", nil, err
	}
	content, err := images.ToJPEG(picture, 0, 93)
	if err != nil {
		return "", nil, err
	}
	stem, root := SafeStem(fileName), f[Own]
	entries, err := os.ReadDir(root)
	if err != nil {
		return "", nil, err
	}
	stamp := time.Now().Format("20060102-150405")
	for i := range 100 {
		name := stem + ".jpg"
		if i > 0 {
			name = fmt.Sprintf("%s_%s.jpg", stem, stamp)
		}
		if i > 1 {
			name = fmt.Sprintf("%s_%s_%d.jpg", stem, stamp, i)
		}
		if slices.ContainsFunc(entries, func(e fs.DirEntry) bool { return strings.EqualFold(e.Name(), name) }) {
			continue
		}
		err := writeNew(filepath.Join(root, name), content)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		return name, images.ReadPosition(data), err
	}
	return "", nil, images.InvalidError("同じ名前の写真が多すぎます。名前を変えてください。")
}

// writeNew は、同じ名前のファイルがあれば失敗する（O_EXCL）。途中で失敗したら、書きかけを消す。
func writeNew(path string, content []byte) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = file.Write(content)
	if err = errors.Join(err, file.Close()); err != nil {
		os.Remove(path)
	}
	return err
}
