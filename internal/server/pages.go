package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/Steve0723/learncast/internal/store"
)

type lessonView struct {
	store.Lesson
	Position  float64
	Percent   int
	Completed bool
	Active    bool
}

// 播放页侧栏按阶段分组；Title 为空表示「未分阶段」且课程本身没有阶段。
type watchGroup struct {
	ID      int64
	Title   string
	Total   int
	Done    int
	Percent int
	Lessons []lessonView
}

func (s *Server) handleHome(w http.ResponseWriter, r *http.Request) {
	user := userFrom(r)
	courses, err := s.Store.ListCourses()
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, "读取课程失败")
		return
	}

	type courseView struct {
		store.Course
		DoneCount int
		Pct       int
	}

	var views []courseView
	for _, c := range courses {
		prog, _ := s.Store.ProgressForCourse(user.ID, c.ID)
		done := 0
		for _, p := range prog {
			if p.Completed {
				done++
			}
		}
		views = append(views, courseView{
			Course:    c,
			DoneCount: done,
			Pct:       percentOf(float64(done), float64(c.LessonCount)),
		})
	}

	var resume *store.Lesson
	var resumeCourse *store.Course
	if l, err := s.Store.ContinueLesson(user.ID); err == nil && l != nil {
		resume = l
		if c, err := s.Store.GetCourse(l.CourseID); err == nil {
			resumeCourse = c
		}
	}

	s.render(w, r, "home.html", map[string]any{
		"Courses":      views,
		"Resume":       resume,
		"ResumeCourse": resumeCourse,
	})
}

// handleCourse 把课程入口重定向到第一节可播放的小节。
func (s *Server) handleCourse(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		s.renderError(w, r, http.StatusBadRequest, "课程编号无效")
		return
	}
	lessons, err := s.Store.LessonsByCourse(id)
	if err != nil || len(lessons) == 0 {
		s.renderError(w, r, http.StatusNotFound, "该课程下还没有小节，请先在后台上传视频")
		return
	}
	for _, l := range lessons {
		if l.Status == store.StatusReady {
			http.Redirect(w, r, "/watch/"+itoa(l.ID), http.StatusSeeOther)
			return
		}
	}
	s.renderError(w, r, http.StatusAccepted, "该课程的视频正在转码，稍后再来")
}

func (s *Server) handleWatch(w http.ResponseWriter, r *http.Request) {
	user := userFrom(r)
	id, err := pathID(r, "id")
	if err != nil {
		s.renderError(w, r, http.StatusBadRequest, "小节编号无效")
		return
	}

	lesson, err := s.Store.GetLesson(id)
	if err != nil {
		s.renderError(w, r, http.StatusNotFound, "找不到这个小节")
		return
	}
	course, err := s.Store.GetCourse(lesson.CourseID)
	if err != nil {
		s.renderError(w, r, http.StatusNotFound, "找不到所属课程")
		return
	}

	lessons, err := s.Store.LessonsByCourse(course.ID)
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, "读取目录失败")
		return
	}
	progressMap, err := s.Store.ProgressForCourse(user.ID, course.ID)
	if err != nil {
		progressMap = map[int64]store.Progress{}
	}

	views := make([]lessonView, 0, len(lessons))
	var prevID, nextID int64
	for i, l := range lessons {
		p := progressMap[l.ID]
		v := lessonView{
			Lesson:   l,
			Position: p.Position,
			Percent:  percentOf(p.Position, l.Duration),
			Active:   l.ID == lesson.ID,
		}
		v.Completed = p.Completed
		views = append(views, v)

		if l.ID == lesson.ID {
			if i > 0 {
				prevID = lessons[i-1].ID
			}
			if i < len(lessons)-1 {
				nextID = lessons[i+1].ID
			}
		}
	}

	myProgress := progressMap[lesson.ID]
	readyCount := 0
	doneCount := 0
	for _, l := range lessons {
		if l.Status == store.StatusReady {
			readyCount++
		}
		if progressMap[l.ID].Completed {
			doneCount++
		}
	}

	stages, err := s.Store.StagesByCourse(course.ID)
	if err != nil {
		stages = nil
	}

	s.render(w, r, "watch.html", map[string]any{
		"Course":     course,
		"Lesson":     lesson,
		"Lessons":    views,
		"Groups":     groupLessonsForWatch(stages, views),
		"HasStages":  len(stages) > 0,
		"PrevID":     prevID,
		"NextID":     nextID,
		"ResumeAt":   myProgress.Position,
		"TotalCount": len(lessons),
		"ReadyCount": readyCount,
		"DoneCount":  doneCount,
	})
}

// groupLessonsForWatch 把侧栏小节按阶段分组，空阶段不显示。
func groupLessonsForWatch(stages []store.Stage, views []lessonView) []watchGroup {
	byStage := make(map[int64][]lessonView, len(stages))
	for _, v := range views {
		byStage[v.StageID] = append(byStage[v.StageID], v)
	}

	out := make([]watchGroup, 0, len(stages)+1)
	add := func(id int64, title string, list []lessonView) {
		if len(list) == 0 {
			return
		}
		g := watchGroup{ID: id, Title: title, Total: len(list), Lessons: list}
		for _, v := range list {
			if v.Completed {
				g.Done++
			}
		}
		if g.Total > 0 {
			g.Percent = g.Done * 100 / g.Total
		}
		out = append(out, g)
	}

	for _, st := range stages {
		add(st.ID, st.Title, byStage[st.ID])
	}
	// 课程还没有阶段时不显示「未分阶段」标题，保持原来的平铺观感
	restTitle := ""
	if len(stages) > 0 {
		restTitle = "未分阶段"
	}
	add(0, restTitle, byStage[0])
	return out
}

func (s *Server) handleSaveProgress(w http.ResponseWriter, r *http.Request) {
	user := userFrom(r)
	var payload struct {
		LessonID int64   `json:"lesson_id"`
		Position float64 `json:"position"`
		Duration float64 `json:"duration"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "参数错误"})
		return
	}
	if payload.LessonID <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "缺少小节编号"})
		return
	}
	if err := s.Store.SaveProgress(user.ID, payload.LessonID, payload.Position, payload.Duration); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

var safeName = regexp.MustCompile(`^[0-9a-zA-Z_\-]+\.(jpg|jpeg|png|webp)$`)

func (s *Server) handlePoster(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !safeName.MatchString(name) {
		http.NotFound(w, r)
		return
	}
	path := filepath.Join(s.PosterDir, name)
	if _, err := os.Stat(path); err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=86400")
	http.ServeFile(w, r, path)
}

func percentOf(pos, total float64) int {
	if total <= 0 {
		return 0
	}
	p := int(pos / total * 100)
	if p > 100 {
		p = 100
	}
	if p < 0 {
		p = 0
	}
	return p
}

func itoa(v int64) string {
	if v == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	neg := v < 0
	if neg {
		v = -v
	}
	for v > 0 {
		i--
		b[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

func sanitizeFilename(name string) string {
	name = strings.ReplaceAll(name, "\\", "/")
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	return strings.TrimSpace(name)
}
