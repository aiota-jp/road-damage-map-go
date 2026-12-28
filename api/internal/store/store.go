// Package store は結果をPostgreSQLに保存する。写真そのものは写真置き場にあり、ここには名前だけを残す。
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	_ "github.com/lib/pq"

	"douro-map/internal/detector"
	"douro-map/internal/images"
)

type Analysis struct {
	ID           int64                `json:"id"`
	CreatedAt    time.Time            `json:"created_at"`
	FileName     string               `json:"file_name"`
	Width        int                  `json:"width"`
	Height       int                  `json:"height"`
	Latitude     *float64             `json:"latitude"`
	Longitude    *float64             `json:"longitude"`
	ModelVersion string               `json:"model_version"`
	InferenceMS  int64                `json:"inference_ms"`
	Verdict      string               `json:"verdict"`
	Detections   []detector.Detection `json:"detections"`
	Review       string               `json:"review"`
	ReviewNote   string               `json:"review_note"`
	PhotoSource  string               `json:"photo_source"`
	PhotoName    string               `json:"photo_name"`
	PhotoHash    string               `json:"-"` // 画面には返さない
}

// PhotoKey は写真1枚を指す。
type PhotoKey struct{ Source, Name string }

const columns = `id, created_at, file_name, width, height, latitude, longitude, model_version,
	inference_ms, verdict, detections, review, review_note, photo_source, photo_name, photo_hash`

type Store struct{ db *sql.DB }

// Open の接続先は、環境変数 PGHOST / PGUSER / PGPASSWORD / PGDATABASE から読む。
func Open() (*Store, error) {
	db, err := sql.Open("postgres", "sslmode=disable connect_timeout=5")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(8)
	return &Store{db}, nil
}

func (s *Store) Ping(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, "SELECT 1 FROM analyses LIMIT 1")
	return err
}

func scan(row interface{ Scan(...any) error }) (*Analysis, error) {
	var a Analysis
	var detections []byte
	err := row.Scan(&a.ID, &a.CreatedAt, &a.FileName, &a.Width, &a.Height, &a.Latitude, &a.Longitude,
		&a.ModelVersion, &a.InferenceMS, &a.Verdict, &detections, &a.Review, &a.ReviewNote,
		&a.PhotoSource, &a.PhotoName, &a.PhotoHash)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &a, json.Unmarshal(detections, &a.Detections)
}

func (s *Store) Add(ctx context.Context, a Analysis) (*Analysis, error) {
	detections, err := json.Marshal(a.Detections)
	if err != nil {
		return nil, err
	}
	return scan(s.db.QueryRowContext(ctx, `
		INSERT INTO analyses (file_name, width, height, latitude, longitude, model_version,
			inference_ms, verdict, detections, photo_source, photo_name, photo_hash)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
		RETURNING `+columns,
		a.FileName, a.Width, a.Height, a.Latitude, a.Longitude, a.ModelVersion,
		a.InferenceMS, a.Verdict, detections, a.PhotoSource, a.PhotoName, a.PhotoHash))
}

func (s *Store) Recent(ctx context.Context) ([]Analysis, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+columns+" FROM analyses ORDER BY id DESC LIMIT 500")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Analysis{}
	for rows.Next() {
		a, err := scan(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, *a)
	}
	return result, rows.Err()
}

// Get は1件を返す。なければnil。
func (s *Store) Get(ctx context.Context, id int64) (*Analysis, error) {
	return scan(s.db.QueryRowContext(ctx, "SELECT "+columns+" FROM analyses WHERE id = $1", id))
}

func (s *Store) SetReview(ctx context.Context, id int64, review, note string) (*Analysis, error) {
	return scan(s.db.QueryRowContext(ctx,
		"UPDATE analyses SET review = $1, review_note = $2 WHERE id = $3 RETURNING "+columns,
		review, note, id))
}

func (s *Store) Delete(ctx context.Context, id int64) (bool, error) {
	result, err := s.db.ExecContext(ctx, "DELETE FROM analyses WHERE id = $1", id)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

// Counts は、写真ごとに何回解析したかを返す。
func (s *Store) Counts(ctx context.Context) (map[PhotoKey]int, error) {
	result := map[PhotoKey]int{}
	rows, err := s.db.QueryContext(ctx,
		"SELECT photo_source, photo_name, count(*) FROM analyses GROUP BY 1, 2")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var key PhotoKey
		var n int
		if err := rows.Scan(&key.Source, &key.Name, &n); err != nil {
			return nil, err
		}
		result[key] = n
	}
	return result, rows.Err()
}

// Positions は、画面から追加した写真の撮影場所。写真からは取り除いてあるため、ここに残す。
func (s *Store) Positions(ctx context.Context) (map[string]images.Position, error) {
	result := map[string]images.Position{}
	rows, err := s.db.QueryContext(ctx, "SELECT name, latitude, longitude FROM photo_positions")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var p images.Position
		if err := rows.Scan(&name, &p.Latitude, &p.Longitude); err != nil {
			return nil, err
		}
		result[name] = p
	}
	return result, rows.Err()
}

// SetPosition は撮影場所を入れ替える。nilなら消すだけ。
func (s *Store) SetPosition(ctx context.Context, name string, p *images.Position) error {
	return s.together(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM photo_positions WHERE name = $1", name); err != nil || p == nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO photo_positions VALUES ($1, $2, $3)",
			name, p.Latitude, p.Longitude)
		return err
	})
}

// DeletePhoto は、自分の写真の撮影場所と記録を消し、消した記録の数を返す。
func (s *Store) DeletePhoto(ctx context.Context, source, name string) (n int64, err error) {
	err = s.together(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM photo_positions WHERE name = $1", name); err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx,
			"DELETE FROM analyses WHERE photo_source = $1 AND photo_name = $2", source, name)
		if err != nil {
			return err
		}
		n, err = result.RowsAffected()
		return err
	})
	return n, err
}

// together は、複数のSQLをまとめて行う。1つでも失敗したら、すべて取り消す。
func (s *Store) together(ctx context.Context, work func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() // Commitの後は何もしない
	if err := work(tx); err != nil {
		return err
	}
	return tx.Commit()
}
