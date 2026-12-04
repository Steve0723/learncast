package store

import (
	"database/sql"
	"errors"
	"strings"
)

const (
	StatusQueued      = "queued"
	StatusDownloading = "downloading"
	StatusPending     = "pending"
	StatusProcessing  = "processing"
	StatusReady       = "ready"
	StatusFailed      = "failed"
	StatusPaused      = "paused"
)

type Lesson struct {
	ID         int64
	CourseID   int64
	StageID    int64 // 0 表示未分阶段
	Title      string
	SourceName string
	VideoFile  string
	PosterFile string
	Duration   float64
	SizeBytes  int64
	Status     string
	ErrMsg     string
	Sort       int
	CreatedAt  int64

	// 从网盘 / 直链导入时使用
	RemoteURL  string
	BytesDone  int64
	BytesTotal int64

	// 网盘来源（非空时下载前会动态换取直链，避免签名过期）
	SourceProvider string
	SourceFileID   string
	SourcePickCode string
}

const lessonCols = `id, course_id, stage_id, title, source_name, video_file, poster_file,
	duration_sec, size_bytes, status, err_msg, sort, created_at,
	remote_url, bytes_done, bytes_total,
	source_provider, source_file_id, source_pick_code`

func scanLesson(row interface{ Scan(...any) error }) (*Lesson, error) {
	var l Lesson
	err := row.Scan(&l.ID, &l.CourseID, &l.StageID, &l.Title, &l.SourceName, &l.VideoFile,
		&l.PosterFile, &l.Duration, &l.SizeBytes, &l.Status, &l.ErrMsg,
		&l.Sort, &l.CreatedAt, &l.RemoteURL, &l.BytesDone, &l.BytesTotal,
		&l.SourceProvider, &l.SourceFileID, &l.SourcePickCode)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &l, nil
}

func (s *Store) LessonsByCourse(courseID int64) ([]Lesson, error) {
	// 课程内的顺序 = 阶段顺序 → 阶段内 sort；未分阶段（没有对应 stage 行）排最后
	rows, err := s.DB.Query(
		`SELECT `+lessonCols+` FROM lessons l WHERE l.course_id = ?
		 ORDER BY (SELECT COALESCE(s.sort, 999999) FROM stages s WHERE s.id = l.stage_id), l.sort, l.id`,
		courseID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Lesson
	for rows.Next() {
		l, err := scanLesson(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *l)
	}
	return out, rows.Err()
}

func (s *Store) GetLesson(id int64) (*Lesson, error) {
	return scanLesson(s.DB.QueryRow(
		`SELECT `+lessonCols+` FROM lessons WHERE id = ?`, id))
}

func (s *Store) CreateLesson(courseID, stageID int64, title, sourceName string) (int64, error) {
	res, err := s.DB.Exec(
		`INSERT INTO lessons(course_id, stage_id, title, source_name, sort)
		 VALUES(?, ?, ?, ?, (SELECT COALESCE(MAX(sort),0)+1 FROM lessons WHERE course_id = ? AND stage_id = ?))`,
		courseID, stageID, title, sourceName, courseID, stageID,
	)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// MoveLessonToStage 把小节挪到另一个阶段（stageID 传 0 表示挪回未分阶段），
// 并排到该阶段末尾。
func (s *Store) MoveLessonToStage(id, stageID int64) error {
	lesson, err := s.GetLesson(id)
	if err != nil {
		return err
	}
	if lesson.StageID == stageID {
		return nil
	}
	_, err = s.DB.Exec(
		`UPDATE lessons
		 SET stage_id = ?,
		     sort = (SELECT COALESCE(MAX(sort),0)+1 FROM lessons WHERE course_id = ? AND stage_id = ?)
		 WHERE id = ?`,
		stageID, lesson.CourseID, stageID, id,
	)
	return err
}

// MoveLessonsToStage 批量把小节挪到某个阶段（stageID 传 0 表示挪回未分阶段）。
// 已经在该阶段的小节跳过；阶段不属于小节所在课程、或小节不存在时也跳过，
// 返回实际改动的小节数，避免跨课程把 stage_id 写串。
func (s *Store) MoveLessonsToStage(ids []int64, stageID int64) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}

	var stageCourseID int64
	if stageID > 0 {
		err := s.DB.QueryRow(`SELECT course_id FROM stages WHERE id = ?`, stageID).Scan(&stageCourseID)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, ErrNotFound
		}
		if err != nil {
			return 0, err
		}
	}

	tx, err := s.DB.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	var moved int64
	for _, id := range ids {
		var courseID, currentStage int64
		err := tx.QueryRow(`SELECT course_id, stage_id FROM lessons WHERE id = ?`, id).Scan(&courseID, &currentStage)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return 0, err
		}
		if currentStage == stageID {
			continue
		}
		if stageID > 0 && courseID != stageCourseID {
			continue
		}
		if _, err := tx.Exec(
			`UPDATE lessons
			 SET stage_id = ?,
			     sort = (SELECT COALESCE(MAX(sort),0)+1 FROM lessons WHERE course_id = ? AND stage_id = ?)
			 WHERE id = ?`,
			stageID, courseID, stageID, id,
		); err != nil {
			return 0, err
		}
		moved++
	}

	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return moved, nil
}

func (s *Store) RenameLesson(id int64, title string) error {
	_, err := s.DB.Exec(`UPDATE lessons SET title = ? WHERE id = ?`, title, id)
	return err
}

// SetLessonSource 记录刚上传完成的源文件，并把任务置为待转码。
func (s *Store) SetLessonSource(id int64, videoFile string, size int64) error {
	_, err := s.DB.Exec(`
		UPDATE lessons
		SET video_file = ?, size_bytes = ?, status = ?, err_msg = ''
		WHERE id = ?`,
		videoFile, size, StatusPending, id,
	)
	return err
}

// RequeueLesson 把失败的任务重新放回队列。
func (s *Store) RequeueLesson(id int64) error {
	_, err := s.DB.Exec(
		`UPDATE lessons SET status = ?, err_msg = '' WHERE id = ?`,
		StatusPending, id,
	)
	return err
}

func (s *Store) MarkLessonReady(id int64, videoFile, posterFile string, duration float64, size int64) error {
	_, err := s.DB.Exec(`
		UPDATE lessons
		SET video_file = ?, poster_file = ?, duration_sec = ?, size_bytes = ?,
		    status = ?, err_msg = ''
		WHERE id = ?`,
		videoFile, posterFile, duration, size, StatusReady, id,
	)
	return err
}

func (s *Store) MarkLessonFailed(id int64, msg string) error {
	_, err := s.DB.Exec(
		`UPDATE lessons SET status = ?, err_msg = ? WHERE id = ?`,
		StatusFailed, msg, id,
	)
	return err
}

func (s *Store) SetLessonPoster(id int64, poster string) error {
	_, err := s.DB.Exec(`UPDATE lessons SET poster_file = ? WHERE id = ?`, poster, id)
	return err
}

func (s *Store) SetLessonDuration(id int64, d float64) error {
	_, err := s.DB.Exec(`UPDATE lessons SET duration_sec = ? WHERE id = ?`, d, id)
	return err
}

func (s *Store) DeleteLesson(id int64) error {
	_, err := s.DB.Exec(`DELETE FROM lessons WHERE id = ?`, id)
	return err
}

func (s *Store) MoveLesson(id int64, delta int) error {
	lesson, err := s.GetLesson(id)
	if err != nil {
		return err
	}
	var neighborID int64
	var neighborSort int
	// 只在同一阶段内交换，避免「上移」把小节挪进上一个阶段
	q := `SELECT id, sort FROM lessons WHERE course_id = ? AND stage_id = ? AND sort > ? ORDER BY sort LIMIT 1`
	if delta < 0 {
		q = `SELECT id, sort FROM lessons WHERE course_id = ? AND stage_id = ? AND sort < ? ORDER BY sort DESC LIMIT 1`
	}
	err = s.DB.QueryRow(q, lesson.CourseID, lesson.StageID, lesson.Sort).Scan(&neighborID, &neighborSort)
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

	if _, err := tx.Exec(`UPDATE lessons SET sort = ? WHERE id = ?`, neighborSort, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE lessons SET sort = ? WHERE id = ?`, lesson.Sort, neighborID); err != nil {
		return err
	}
	return tx.Commit()
}

// ClaimPendingLesson 原子地取出一条待转码任务并置为 processing，
// 保证多 worker 或多个进程实例不会重复处理同一条。
func (s *Store) ClaimPendingLesson() (*Lesson, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var id int64
	err = tx.QueryRow(
		`SELECT id FROM lessons WHERE status = ? ORDER BY id LIMIT 1`, StatusPending,
	).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	res, err := tx.Exec(
		`UPDATE lessons SET status = ? WHERE id = ? AND status = ?`,
		StatusProcessing, id, StatusPending,
	)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, nil
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetLesson(id)
}

// RequeueStuckLessons 在启动时把上次进程退出时卡在 processing 的任务放回队列。
func (s *Store) RequeueStuckLessons() (int64, error) {
	res, err := s.DB.Exec(
		`UPDATE lessons SET status = ? WHERE status = ?`,
		StatusPending, StatusProcessing,
	)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (s *Store) CountLessonsByStatus(status string) (int, error) {
	var n int
	err := s.DB.QueryRow(`SELECT COUNT(*) FROM lessons WHERE status = ?`, status).Scan(&n)
	return n, err
}

// ---------- 从网盘 / 直链导入 ----------

// CreateRemoteLesson 建一条"待下载"的记录，下载完成后再由转码 worker 接手。
func (s *Store) CreateRemoteLesson(courseID, stageID int64, title, sourceName, remoteURL string) (int64, error) {
	res, err := s.DB.Exec(
		`INSERT INTO lessons(course_id, stage_id, title, source_name, remote_url, status, sort)
		 VALUES(?, ?, ?, ?, ?, ?, (SELECT COALESCE(MAX(sort),0)+1 FROM lessons WHERE course_id = ? AND stage_id = ?))`,
		courseID, stageID, title, sourceName, remoteURL, StatusQueued, courseID, stageID,
	)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// ClaimQueuedDownload 原子地领走一条待下载任务。
func (s *Store) ClaimQueuedDownload() (*Lesson, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var id int64
	err = tx.QueryRow(
		`SELECT id FROM lessons WHERE status = ? ORDER BY id LIMIT 1`, StatusQueued,
	).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	res, err := tx.Exec(
		`UPDATE lessons SET status = ?, bytes_done = 0 WHERE id = ? AND status = ?`,
		StatusDownloading, id, StatusQueued,
	)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, nil
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetLesson(id)
}

func (s *Store) UpdateDownloadProgress(id int64, done, total int64) error {
	_, err := s.DB.Exec(
		`UPDATE lessons SET bytes_done = ?, bytes_total = ? WHERE id = ?`,
		done, total, id,
	)
	return err
}

// RequeueDownload 把下载失败的任务重新放回下载队列。
func (s *Store) RequeueDownload(id int64) error {
	_, err := s.DB.Exec(
		`UPDATE lessons SET status = ?, err_msg = '', bytes_done = 0 WHERE id = ?`,
		StatusQueued, id,
	)
	return err
}

// RequeueStuckDownloads 把进程退出时卡在 downloading 的任务放回队列。
func (s *Store) RequeueStuckDownloads() (int64, error) {
	res, err := s.DB.Exec(
		`UPDATE lessons SET status = ?, bytes_done = 0 WHERE status = ?`,
		StatusQueued, StatusDownloading,
	)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// placeholders 生成 ?,?,? 形式的占位符，供 IN 子句使用。
func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

func toArgs(ids []int64) []any {
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	return args
}

// PauseLessons 把任务挂起。排队中、下载中、待转码的都能暂停，
// 已经完成或失败的跳过。正在下载的由 fetch worker 中断，
// 已下载的字节保留在 .part 里，恢复后接着下。
func (s *Store) PauseLessons(ids []int64) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	query := `UPDATE lessons SET status = ? WHERE id IN (` + placeholders(len(ids)) + `)
		AND status IN (?, ?, ?)`
	args := append([]any{StatusPaused}, toArgs(ids)...)
	args = append(args, StatusQueued, StatusDownloading, StatusPending)

	res, err := s.DB.Exec(query, args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// ResumeLessons 恢复暂停的任务。
// 已经下载好源文件的回到转码队列，还没下的回到下载队列。
func (s *Store) ResumeLessons(ids []int64) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	query := `UPDATE lessons SET
			status = CASE WHEN video_file = '' THEN ? ELSE ? END,
			err_msg = ''
		WHERE id IN (` + placeholders(len(ids)) + `) AND status = ?`
	args := append([]any{StatusQueued, StatusPending}, toArgs(ids)...)
	args = append(args, StatusPaused)

	res, err := s.DB.Exec(query, args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// MarkLessonPaused 供 fetch worker 在检测到主动中断时调用。
func (s *Store) MarkLessonPaused(id int64) error {
	_, err := s.DB.Exec(
		`UPDATE lessons SET status = ?, bytes_done = 0 WHERE id = ?`,
		StatusPaused, id,
	)
	return err
}

// DeleteLessons 批量删除，返回实际删掉的行数。
func (s *Store) DeleteLessons(ids []int64) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	query := `DELETE FROM lessons WHERE id IN (` + placeholders(len(ids)) + `)`
	res, err := s.DB.Exec(query, toArgs(ids)...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
