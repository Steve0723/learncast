package store

import (
	"database/sql"
	"errors"
)

type Progress struct {
	LessonID  int64
	Position  float64
	Duration  float64
	Completed bool
	UpdatedAt int64
}

func (s *Store) SaveProgress(userID, lessonID int64, position, duration float64) error {
	if position < 0 {
		position = 0
	}
	completed := 0
	if duration > 0 && position/duration >= 0.9 {
		completed = 1
	}
	_, err := s.DB.Exec(`
		INSERT INTO progress(user_id, lesson_id, position_sec, duration_sec, completed, updated_at)
		VALUES(?, ?, ?, ?, ?, strftime('%s','now'))
		ON CONFLICT(user_id, lesson_id) DO UPDATE SET
			position_sec = excluded.position_sec,
			duration_sec = excluded.duration_sec,
			completed    = MAX(progress.completed, excluded.completed),
			updated_at   = excluded.updated_at`,
		userID, lessonID, position, duration, completed,
	)
	return err
}

func (s *Store) ProgressForLesson(userID, lessonID int64) (*Progress, error) {
	var p Progress
	var done int
	err := s.DB.QueryRow(`
		SELECT lesson_id, position_sec, duration_sec, completed, updated_at
		FROM progress WHERE user_id = ? AND lesson_id = ?`, userID, lessonID,
	).Scan(&p.LessonID, &p.Position, &p.Duration, &done, &p.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return &Progress{LessonID: lessonID}, nil
	}
	if err != nil {
		return nil, err
	}
	p.Completed = done == 1
	return &p, nil
}

func (s *Store) ProgressForCourse(userID, courseID int64) (map[int64]Progress, error) {
	rows, err := s.DB.Query(`
		SELECT p.lesson_id, p.position_sec, p.duration_sec, p.completed, p.updated_at
		FROM progress p JOIN lessons l ON l.id = p.lesson_id
		WHERE p.user_id = ? AND l.course_id = ?`, userID, courseID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make(map[int64]Progress)
	for rows.Next() {
		var p Progress
		var done int
		if err := rows.Scan(&p.LessonID, &p.Position, &p.Duration, &done, &p.UpdatedAt); err != nil {
			return nil, err
		}
		p.Completed = done == 1
		out[p.LessonID] = p
	}
	return out, rows.Err()
}

// ContinueLesson 找出该用户最近观看且未完成的课程小节，用于首页「继续学习」。
func (s *Store) ContinueLesson(userID int64) (*Lesson, error) {
	return scanLesson(s.DB.QueryRow(`
		SELECT `+prefixed("l", lessonCols)+`
		FROM progress p JOIN lessons l ON l.id = p.lesson_id
		WHERE p.user_id = ? AND p.completed = 0 AND l.status = 'ready'
		ORDER BY p.updated_at DESC LIMIT 1`, userID))
}

// HistoryItem 是观看历史列表的一行。
type HistoryItem struct {
	LessonID    int64
	LessonTitle string
	CourseID    int64
	CourseTitle string
	Poster      string
	Position    float64
	Duration    float64
	Completed   bool
	UpdatedAt   int64
}

// HistoryForUser 按最后观看时间倒序返回记录。
func (s *Store) HistoryForUser(userID int64, limit int) ([]HistoryItem, error) {
	if limit <= 0 {
		limit = 200
	}
	rows, err := s.DB.Query(`
		SELECT p.lesson_id, l.title, l.course_id, c.title, l.poster_file,
		       p.position_sec, p.duration_sec, p.completed, p.updated_at
		FROM progress p
		JOIN lessons l ON l.id = p.lesson_id
		JOIN courses c ON c.id = l.course_id
		WHERE p.user_id = ? AND l.status = 'ready'
		ORDER BY p.updated_at DESC
		LIMIT ?`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []HistoryItem
	for rows.Next() {
		var (
			h    HistoryItem
			done int
		)
		if err := rows.Scan(&h.LessonID, &h.LessonTitle, &h.CourseID, &h.CourseTitle,
			&h.Poster, &h.Position, &h.Duration, &done, &h.UpdatedAt); err != nil {
			return nil, err
		}
		h.Completed = done == 1
		out = append(out, h)
	}
	return out, rows.Err()
}

// ClearHistory 清空该用户的全部观看记录。
func (s *Store) ClearHistory(userID int64) error {
	_, err := s.DB.Exec(`DELETE FROM progress WHERE user_id = ?`, userID)
	return err
}

// DeleteHistoryItem 删除单条观看记录。
func (s *Store) DeleteHistoryItem(userID, lessonID int64) error {
	_, err := s.DB.Exec(
		`DELETE FROM progress WHERE user_id = ? AND lesson_id = ?`, userID, lessonID)
	return err
}

func prefixed(alias, cols string) string {
	out := ""
	start := 0
	for i := 0; i <= len(cols); i++ {
		if i == len(cols) || cols[i] == ',' || cols[i] == '\n' {
			field := trimSpace(cols[start:i])
			if field != "" {
				if out != "" {
					out += ", "
				}
				out += alias + "." + field
			}
			start = i + 1
		}
	}
	return out
}

func trimSpace(s string) string {
	for len(s) > 0 && (s[0] == ' ' || s[0] == '\t' || s[0] == '\n' || s[0] == '\r') {
		s = s[1:]
	}
	for len(s) > 0 && (s[len(s)-1] == ' ' || s[len(s)-1] == '\t' || s[len(s)-1] == '\n' || s[len(s)-1] == '\r') {
		s = s[:len(s)-1]
	}
	return s
}
