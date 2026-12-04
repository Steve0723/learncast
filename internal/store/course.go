package store

import (
	"database/sql"
	"errors"
)

type Course struct {
	ID          int64
	Title       string
	Description string
	Cover       string
	Sort        int
	LessonCount int
	StageCount  int
	TotalSec    float64
}

// stageCountExpr：课程下的阶段数，首页卡片用来显示「3 个阶段」。
const stageCountExpr = `(SELECT COUNT(*) FROM stages s WHERE s.course_id = c.id)`

// coverExpr：课程没设封面时，自动退回到第一节课转码生成的截图，
// 这样上传完视频就有一张能看的封面，不用再手动设置。
const coverExpr = `COALESCE(NULLIF(c.cover, ''), (
	SELECT l.poster_file FROM lessons l
	WHERE l.course_id = c.id AND l.poster_file <> ''
	ORDER BY l.sort, l.id LIMIT 1
), '')`

func (s *Store) ListCourses() ([]Course, error) {
	rows, err := s.DB.Query(`
		SELECT c.id, c.title, c.description, ` + coverExpr + `, c.sort,
		       COUNT(l.id), ` + stageCountExpr + `,
		       COALESCE(SUM(CASE WHEN l.status='ready' THEN l.duration_sec ELSE 0 END), 0)
		FROM courses c
		LEFT JOIN lessons l ON l.course_id = c.id
		GROUP BY c.id
		ORDER BY c.sort, c.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Course
	for rows.Next() {
		var c Course
		if err := rows.Scan(&c.ID, &c.Title, &c.Description, &c.Cover, &c.Sort,
			&c.LessonCount, &c.StageCount, &c.TotalSec); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) GetCourse(id int64) (*Course, error) {
	var c Course
	err := s.DB.QueryRow(`
		SELECT c.id, c.title, c.description, `+coverExpr+`, c.sort,
		       COUNT(l.id), `+stageCountExpr+`,
		       COALESCE(SUM(CASE WHEN l.status='ready' THEN l.duration_sec ELSE 0 END), 0)
		FROM courses c
		LEFT JOIN lessons l ON l.course_id = c.id
		WHERE c.id = ?
		GROUP BY c.id`, id,
	).Scan(&c.ID, &c.Title, &c.Description, &c.Cover, &c.Sort, &c.LessonCount, &c.StageCount, &c.TotalSec)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

func (s *Store) CreateCourse(title, description string) (int64, error) {
	res, err := s.DB.Exec(
		`INSERT INTO courses(title, description, sort)
		 VALUES(?, ?, (SELECT COALESCE(MAX(sort),0)+1 FROM courses))`,
		title, description,
	)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) UpdateCourse(id int64, title, description string) error {
	_, err := s.DB.Exec(
		`UPDATE courses SET title = ?, description = ? WHERE id = ?`,
		title, description, id,
	)
	return err
}

func (s *Store) SetCourseCover(id int64, cover string) error {
	_, err := s.DB.Exec(`UPDATE courses SET cover = ? WHERE id = ?`, cover, id)
	return err
}

func (s *Store) DeleteCourse(id int64) error {
	_, err := s.DB.Exec(`DELETE FROM courses WHERE id = ?`, id)
	return err
}
