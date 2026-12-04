package store

import (
	"database/sql"
	"errors"
	"strings"
)

// Stage 是课程下的一个阶段（分组），比如「第一阶段 · 入门」。
type Stage struct {
	ID          int64
	CourseID    int64
	Title       string
	Sort        int
	LessonCount int
}

func (s *Store) StagesByCourse(courseID int64) ([]Stage, error) {
	rows, err := s.DB.Query(`
		SELECT s.id, s.course_id, s.title, s.sort, COUNT(l.id)
		FROM stages s
		LEFT JOIN lessons l ON l.stage_id = s.id
		WHERE s.course_id = ?
		GROUP BY s.id
		ORDER BY s.sort, s.id`, courseID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Stage
	for rows.Next() {
		var st Stage
		if err := rows.Scan(&st.ID, &st.CourseID, &st.Title, &st.Sort, &st.LessonCount); err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, rows.Err()
}

func (s *Store) GetStage(id int64) (*Stage, error) {
	var st Stage
	err := s.DB.QueryRow(
		`SELECT id, course_id, title, sort FROM stages WHERE id = ?`, id,
	).Scan(&st.ID, &st.CourseID, &st.Title, &st.Sort)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &st, nil
}

func (s *Store) CreateStage(courseID int64, title string) (int64, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return 0, errors.New("阶段名称不能为空")
	}
	res, err := s.DB.Exec(
		`INSERT INTO stages(course_id, title, sort)
		 VALUES(?, ?, (SELECT COALESCE(MAX(sort),0)+1 FROM stages WHERE course_id = ?))`,
		courseID, title, courseID,
	)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) RenameStage(id int64, title string) error {
	title = strings.TrimSpace(title)
	if title == "" {
		return errors.New("阶段名称不能为空")
	}
	_, err := s.DB.Exec(`UPDATE stages SET title = ? WHERE id = ?`, title, id)
	return err
}

// DeleteStage 删除阶段，阶段里的小节退回「未分阶段」，不会连带删掉视频。
func (s *Store) DeleteStage(id int64) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`UPDATE lessons SET stage_id = 0 WHERE stage_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM stages WHERE id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// ReorderStages 按给定顺序重排课程下的阶段（拖拽排序用）。
// 不在列表里的阶段（比如拖拽期间被别人新建的）保持原有相对位置，排在后面。
func (s *Store) ReorderStages(courseID int64, ids []int64) error {
	rows, err := s.DB.Query(`SELECT id FROM stages WHERE course_id = ? ORDER BY sort, id`, courseID)
	if err != nil {
		return err
	}
	defer rows.Close()

	var current []int64
	belongs := make(map[int64]bool)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return err
		}
		current = append(current, id)
		belongs[id] = true
	}
	if err := rows.Err(); err != nil {
		return err
	}

	// 先按传入顺序排，再把没传到的补在后面，保证 sort 不重复
	order := make([]int64, 0, len(current))
	used := make(map[int64]bool, len(ids))
	for _, id := range ids {
		if !belongs[id] || used[id] {
			continue
		}
		used[id] = true
		order = append(order, id)
	}
	for _, id := range current {
		if !used[id] {
			order = append(order, id)
		}
	}

	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	for i, id := range order {
		if _, err := tx.Exec(`UPDATE stages SET sort = ? WHERE id = ?`, i+1, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// MoveStage 在同一课程内上移 / 下移阶段。
func (s *Store) MoveStage(id int64, delta int) error {
	st, err := s.GetStage(id)
	if err != nil {
		return err
	}

	var neighborID int64
	var neighborSort int
	q := `SELECT id, sort FROM stages WHERE course_id = ? AND sort > ? ORDER BY sort LIMIT 1`
	if delta < 0 {
		q = `SELECT id, sort FROM stages WHERE course_id = ? AND sort < ? ORDER BY sort DESC LIMIT 1`
	}
	err = s.DB.QueryRow(q, st.CourseID, st.Sort).Scan(&neighborID, &neighborSort)
	if errors.Is(err, sql.ErrNoRows) {
		return nil // 已经在两端
	}
	if err != nil {
		return err
	}

	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`UPDATE stages SET sort = ? WHERE id = ?`, neighborSort, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE stages SET sort = ? WHERE id = ?`, st.Sort, neighborID); err != nil {
		return err
	}
	return tx.Commit()
}
