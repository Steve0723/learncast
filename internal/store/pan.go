package store

import (
	"database/sql"
	"errors"
)

type PanAccount struct {
	Provider  string
	Cookie    string
	UpdatedAt int64
}

func (s *Store) SavePanCookie(provider, cookie string) error {
	_, err := s.DB.Exec(`
		INSERT INTO pan_accounts(provider, cookie, updated_at)
		VALUES(?, ?, strftime('%s','now'))
		ON CONFLICT(provider) DO UPDATE SET
			cookie = excluded.cookie,
			updated_at = excluded.updated_at`,
		provider, cookie,
	)
	return err
}

func (s *Store) PanCookie(provider string) (string, error) {
	var cookie string
	err := s.DB.QueryRow(
		`SELECT cookie FROM pan_accounts WHERE provider = ?`, provider,
	).Scan(&cookie)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return cookie, err
}

func (s *Store) ListPanAccounts() ([]PanAccount, error) {
	rows, err := s.DB.Query(`SELECT provider, cookie, updated_at FROM pan_accounts`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []PanAccount
	for rows.Next() {
		var a PanAccount
		if err := rows.Scan(&a.Provider, &a.Cookie, &a.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) DeletePanCookie(provider string) error {
	_, err := s.DB.Exec(`DELETE FROM pan_accounts WHERE provider = ?`, provider)
	return err
}

// CreatePanLesson 从网盘文件建一条下载任务。
// 只记录"哪个网盘的哪个文件"，直链等 worker 真正开始下载时再换，
// 避免排队久了签名过期。
func (s *Store) CreatePanLesson(courseID, stageID int64, title, provider, fileID, pickCode string) (int64, error) {
	res, err := s.DB.Exec(
		`INSERT INTO lessons(course_id, stage_id, title, source_name, source_provider,
			source_file_id, source_pick_code, status, sort)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?,
			(SELECT COALESCE(MAX(sort),0)+1 FROM lessons WHERE course_id = ? AND stage_id = ?))`,
		courseID, stageID, title, title, provider, fileID, pickCode, StatusQueued, courseID, stageID,
	)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}
