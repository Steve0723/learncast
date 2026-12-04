package server

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Steve0723/learncast/internal/store"
)

const maxUploadBytes = 20 << 30 // 单个视频上限 20GB

var allowedVideoExt = map[string]bool{
	".mp4": true, ".m4v": true, ".mkv": true, ".mov": true,
	".avi": true, ".webm": true, ".flv": true, ".wmv": true,
	".ts": true, ".mpg": true, ".mpeg": true, ".m2ts": true,
}

var allowedImageExt = map[string]bool{
	".jpg": true, ".jpeg": true, ".png": true, ".webp": true,
}

func (s *Server) handleAdminHome(w http.ResponseWriter, r *http.Request) {
	courses, err := s.Store.ListCourses()
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, "读取课程失败")
		return
	}
	pending, _ := s.Store.CountLessonsByStatus(store.StatusPending)
	processing, _ := s.Store.CountLessonsByStatus(store.StatusProcessing)
	failed, _ := s.Store.CountLessonsByStatus(store.StatusFailed)
	ready, _ := s.Store.CountLessonsByStatus(store.StatusReady)
	queued, _ := s.Store.CountLessonsByStatus(store.StatusQueued)
	downloading, _ := s.Store.CountLessonsByStatus(store.StatusDownloading)

	s.render(w, r, "admin.html", map[string]any{
		"Courses":     courses,
		"Pending":     pending,
		"Processing":  processing,
		"Failed":      failed,
		"Ready":       ready,
		"Queued":      queued,
		"Downloading": downloading,
		"Message":     r.URL.Query().Get("msg"),
	})
}

func (s *Server) handleCreateCourse(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		s.renderError(w, r, http.StatusBadRequest, "参数错误")
		return
	}
	title := strings.TrimSpace(r.FormValue("title"))
	desc := strings.TrimSpace(r.FormValue("description"))
	if title == "" {
		http.Redirect(w, r, "/admin?msg="+urlMsg("课程名称不能为空"), http.StatusSeeOther)
		return
	}
	id, err := s.Store.CreateCourse(title, desc)
	if err != nil {
		http.Redirect(w, r, "/admin?msg="+urlMsg("创建失败："+err.Error()), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/admin/courses/"+itoa(id), http.StatusSeeOther)
}

func (s *Server) handleDeleteCourse(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		s.renderError(w, r, http.StatusBadRequest, "课程编号无效")
		return
	}
	// 先取出所有小节，删库之后再清理磁盘文件
	lessons, _ := s.Store.LessonsByCourse(id)
	course, _ := s.Store.GetCourse(id)

	if err := s.Store.DeleteCourse(id); err != nil {
		s.renderError(w, r, http.StatusInternalServerError, "删除失败："+err.Error())
		return
	}
	for _, l := range lessons {
		s.removeLessonFiles(&l)
	}
	if course != nil && course.Cover != "" {
		os.Remove(filepath.Join(s.PosterDir, filepath.Base(course.Cover)))
	}
	http.Redirect(w, r, "/admin?msg="+urlMsg("课程已删除"), http.StatusSeeOther)
}

func (s *Server) handleUploadCourseCover(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "课程编号无效"})
		return
	}
	if _, err := s.Store.GetCourse(id); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "课程不存在"})
		return
	}

	ext := strings.ToLower(filepath.Ext(r.URL.Query().Get("filename")))
	if !allowedImageExt[ext] {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "只支持 jpg/png/webp"})
		return
	}

	name := fmt.Sprintf("course_%d%s", id, ext)
	dst := filepath.Join(s.PosterDir, name)

	f, err := os.Create(dst)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	n, err := io.Copy(f, http.MaxBytesReader(w, r.Body, 20<<20))
	f.Close()
	if err != nil || n == 0 {
		os.Remove(dst)
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "封面上传失败"})
		return
	}

	if err := s.Store.SetCourseCover(id, name); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "cover": name})
}

func (s *Server) handleAdminCourse(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		s.renderError(w, r, http.StatusBadRequest, "课程编号无效")
		return
	}
	course, err := s.Store.GetCourse(id)
	if err != nil {
		s.renderError(w, r, http.StatusNotFound, "课程不存在")
		return
	}
	lessons, err := s.Store.LessonsByCourse(id)
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, "读取小节失败")
		return
	}
	stages, err := s.Store.StagesByCourse(id)
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, "读取阶段失败")
		return
	}

	s.render(w, r, "admin_course.html", map[string]any{
		"Course":  course,
		"Lessons": lessons,
		"Stages":  stages,
		"Groups":  groupLessons(stages, lessons),
		"Message": r.URL.Query().Get("msg"),
	})
}

// 小节行带上课内序号，按阶段分组后编号从 1 开始。
type lessonRow struct {
	store.Lesson
	Index int
}

// 一个阶段（或「未分阶段」）以及它下面的小节。
type stageGroup struct {
	ID      int64
	Title   string
	Lessons []lessonRow
	IsStage bool // false 表示「未分阶段」
	Ready   int  // 可播放的数量
	Failed  int  // 失败的数量
	Busy    int  // 还在下载 / 转码的数量
}

func groupLessons(stages []store.Stage, lessons []store.Lesson) []stageGroup {
	byStage := make(map[int64][]store.Lesson, len(stages))
	for _, l := range lessons {
		byStage[l.StageID] = append(byStage[l.StageID], l)
	}

	build := func(id int64, title string, list []store.Lesson, isStage bool) stageGroup {
		g := stageGroup{ID: id, Title: title, IsStage: isStage, Lessons: toRows(list)}
		for _, l := range list {
			switch l.Status {
			case store.StatusReady:
				g.Ready++
			case store.StatusFailed:
				g.Failed++
			case store.StatusPending, store.StatusQueued, store.StatusDownloading, store.StatusProcessing:
				g.Busy++
			}
		}
		return g
	}

	out := make([]stageGroup, 0, len(stages)+1)
	for _, st := range stages {
		out = append(out, build(st.ID, st.Title, byStage[st.ID], true))
	}

	// 未分阶段：只有真的有零散小节、或者整个课程还没有阶段时才显示
	if rest := byStage[0]; len(rest) > 0 || len(stages) == 0 {
		out = append(out, build(0, "未分阶段", rest, false))
	}
	return out
}

func toRows(lessons []store.Lesson) []lessonRow {
	rows := make([]lessonRow, len(lessons))
	for i, l := range lessons {
		rows[i] = lessonRow{Lesson: l, Index: i + 1}
	}
	return rows
}

// stageOfCourse 校验阶段确实属于这门课程，不合法就当作未分阶段。
func (s *Server) stageOfCourse(courseID, stageID int64) int64 {
	if stageID <= 0 {
		return 0
	}
	st, err := s.Store.GetStage(stageID)
	if err != nil || st.CourseID != courseID {
		return 0
	}
	return stageID
}

// handleUploadLesson 接收原始文件流（不是 multipart），直接落盘，
// 全程不把视频读进内存，几百 MB 到几 GB 的文件都能稳定处理。
func (s *Server) handleUploadLesson(w http.ResponseWriter, r *http.Request) {
	courseID, err := pathID(r, "id")
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "课程编号无效"})
		return
	}
	if _, err := s.Store.GetCourse(courseID); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "课程不存在"})
		return
	}

	filename := sanitizeFilename(r.URL.Query().Get("filename"))
	title := strings.TrimSpace(r.URL.Query().Get("title"))
	stageID := s.stageOfCourse(courseID, int64(parseIntDefault(r.URL.Query().Get("stage"), 0)))
	ext := strings.ToLower(filepath.Ext(filename))
	if !allowedVideoExt[ext] {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"ok": false, "error": "不支持的视频格式：" + ext,
		})
		return
	}
	if title == "" {
		title = strings.TrimSuffix(filepath.Base(filename), filepath.Ext(filename))
	}

	tmpDir := filepath.Join(s.VideoDir, ".tmp")
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}

	tmp, err := os.CreateTemp(tmpDir, "upload-*"+ext)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	tmpPath := tmp.Name()
	cleanup := func() { os.Remove(tmpPath) }

	written, err := io.Copy(tmp, http.MaxBytesReader(w, r.Body, maxUploadBytes))
	closeErr := tmp.Close()
	if err != nil {
		cleanup()
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "上传中断：" + err.Error()})
		return
	}
	if closeErr != nil {
		cleanup()
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": closeErr.Error()})
		return
	}
	if written == 0 {
		cleanup()
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "文件内容为空"})
		return
	}

	lessonID, err := s.Store.CreateLesson(courseID, stageID, title, filename)
	if err != nil {
		cleanup()
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}

	finalName := fmt.Sprintf("%d_src%s", lessonID, ext)
	finalPath := filepath.Join(s.VideoDir, finalName)
	if err := os.Rename(tmpPath, finalPath); err != nil {
		cleanup()
		s.Store.DeleteLesson(lessonID)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "保存文件失败：" + err.Error()})
		return
	}

	if err := s.Store.SetLessonSource(lessonID, finalName, written); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}

	s.Log.Printf("[上传] 课程 %d 新增小节 #%d %q (%.1fMB)，已加入转码队列",
		courseID, lessonID, title, float64(written)/1024/1024)

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"id":     lessonID,
		"title":  title,
		"status": store.StatusPending,
	})
}

// handleImportLessons 从网盘 / 直链批量导入。
//
// 只认一个能 HTTP 下载的地址，不绑定具体网盘 —— 夸克、115、百度
// 这类没有公开 API 的网盘，用 alist/OpenList 挂载后拿到的直链即可。
func (s *Server) handleImportLessons(w http.ResponseWriter, r *http.Request) {
	courseID, err := pathID(r, "id")
	if err != nil {
		s.renderError(w, r, http.StatusBadRequest, "课程编号无效")
		return
	}
	if _, err := s.Store.GetCourse(courseID); err != nil {
		s.renderError(w, r, http.StatusNotFound, "课程不存在")
		return
	}
	if err := r.ParseForm(); err != nil {
		s.renderError(w, r, http.StatusBadRequest, "参数错误")
		return
	}

	raw := r.FormValue("urls")
	stageID := s.stageOfCourse(courseID, int64(parseIntDefault(r.FormValue("stage_id"), 0)))
	created := 0
	var rejected []string

	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		// 支持 "自定义标题|地址" 的写法，方便一次导入时直接命名
		title, rawURL := "", line
		if idx := strings.Index(line, "|"); idx > 0 {
			title = strings.TrimSpace(line[:idx])
			rawURL = strings.TrimSpace(line[idx+1:])
		}

		u, err := url.Parse(rawURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			rejected = append(rejected, rawURL)
			continue
		}

		if title == "" {
			title = titleFromURL(u)
		}

		if _, err := s.Store.CreateRemoteLesson(courseID, stageID, title, title, rawURL); err != nil {
			rejected = append(rejected, rawURL)
			continue
		}
		created++
	}

	msg := ""
	if created > 0 {
		msg = fmt.Sprintf("已加入下载队列 %d 个", created)
	}
	if len(rejected) > 0 {
		if msg != "" {
			msg += "，"
		}
		msg += fmt.Sprintf("%d 个地址无效被跳过", len(rejected))
	}
	if msg == "" {
		msg = "没有检测到有效地址"
	}

	s.Log.Printf("[导入] 课程 %d 新增 %d 个下载任务", courseID, created)
	http.Redirect(w, r, "/admin/courses/"+itoa(courseID)+"?msg="+urlMsg(msg), http.StatusSeeOther)
}

// titleFromURL 从地址里推断一个像样的标题，去掉扩展名和查询串。
func titleFromURL(u *url.URL) string {
	base := path.Base(u.Path)
	if decoded, err := url.PathUnescape(base); err == nil {
		base = decoded
	}
	base = strings.TrimSuffix(base, path.Ext(base))
	base = strings.TrimSpace(base)
	if base == "" || base == "/" || base == "." {
		return "未命名小节"
	}
	return base
}

func (s *Server) handleRenameLesson(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		s.renderError(w, r, http.StatusBadRequest, "小节编号无效")
		return
	}
	lesson, err := s.Store.GetLesson(id)
	if err != nil {
		s.renderError(w, r, http.StatusNotFound, "小节不存在")
		return
	}
	if err := r.ParseForm(); err != nil {
		s.renderError(w, r, http.StatusBadRequest, "参数错误")
		return
	}
	title := strings.TrimSpace(r.FormValue("title"))
	if title != "" {
		s.Store.RenameLesson(id, title)
	}
	http.Redirect(w, r, "/admin/courses/"+itoa(lesson.CourseID)+"?msg="+urlMsg("已重命名"), http.StatusSeeOther)
}

func (s *Server) handleDeleteLesson(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		s.renderError(w, r, http.StatusBadRequest, "小节编号无效")
		return
	}
	lesson, err := s.Store.GetLesson(id)
	if err != nil {
		s.renderError(w, r, http.StatusNotFound, "小节不存在")
		return
	}
	courseID := lesson.CourseID
	if err := s.Store.DeleteLesson(id); err != nil {
		s.renderError(w, r, http.StatusInternalServerError, "删除失败")
		return
	}
	s.removeLessonFiles(lesson)
	http.Redirect(w, r, "/admin/courses/"+itoa(courseID)+"?msg="+urlMsg("小节已删除"), http.StatusSeeOther)
}

func (s *Server) handleRetryLesson(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		s.renderError(w, r, http.StatusBadRequest, "小节编号无效")
		return
	}
	lesson, err := s.Store.GetLesson(id)
	if err != nil {
		s.renderError(w, r, http.StatusNotFound, "小节不存在")
		return
	}
	if lesson.VideoFile == "" {
		// 网盘来源的任务不存 remote_url（只存 provider + 文件 ID，
		// 直链在下载前现换），所以这两种情况都要能重新入队。
		if lesson.RemoteURL != "" || lesson.SourceProvider != "" {
			s.Store.RequeueDownload(id)
			http.Redirect(w, r, "/admin/courses/"+itoa(lesson.CourseID)+"?msg="+urlMsg("已重新加入下载队列"), http.StatusSeeOther)
			return
		}
		http.Redirect(w, r, "/admin/courses/"+itoa(lesson.CourseID)+"?msg="+urlMsg("源文件已丢失，请重新上传"), http.StatusSeeOther)
		return
	}
	s.Store.RequeueLesson(id)
	http.Redirect(w, r, "/admin/courses/"+itoa(lesson.CourseID)+"?msg="+urlMsg("已重新加入转码队列"), http.StatusSeeOther)
}

func (s *Server) handleMoveLesson(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		s.renderError(w, r, http.StatusBadRequest, "小节编号无效")
		return
	}
	lesson, err := s.Store.GetLesson(id)
	if err != nil {
		s.renderError(w, r, http.StatusNotFound, "小节不存在")
		return
	}
	delta := 1
	if r.URL.Query().Get("dir") == "up" {
		delta = -1
	}
	s.Store.MoveLesson(id, delta)
	http.Redirect(w, r, "/admin/courses/"+itoa(lesson.CourseID), http.StatusSeeOther)
}

func (s *Server) handleStatusJSON(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false})
		return
	}
	lesson, err := s.Store.GetLesson(id)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"id":       lesson.ID,
		"status":   lesson.Status,
		"duration": lesson.Duration,
		"size":     lesson.SizeBytes,
		"error":    lesson.ErrMsg,
	})
}

func (s *Server) handleAdminUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.Store.ListUsers()
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, "读取用户失败")
		return
	}
	s.render(w, r, "admin_users.html", map[string]any{
		"Users":   users,
		"Message": r.URL.Query().Get("msg"),
	})
}

func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		s.renderError(w, r, http.StatusBadRequest, "参数错误")
		return
	}
	email := strings.TrimSpace(r.FormValue("email"))
	password := r.FormValue("password")
	role := r.FormValue("role")
	if role != "admin" {
		role = "student"
	}
	if _, err := s.Store.CreateUser(email, password, role); err != nil {
		http.Redirect(w, r, "/admin/users?msg="+urlMsg(err.Error()), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/admin/users?msg="+urlMsg("已创建账号 "+email), http.StatusSeeOther)
}

func (s *Server) handleDeleteUser(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		s.renderError(w, r, http.StatusBadRequest, "用户编号无效")
		return
	}
	if u := userFrom(r); u != nil && u.ID == id {
		http.Redirect(w, r, "/admin/users?msg="+urlMsg("不能删除自己"), http.StatusSeeOther)
		return
	}
	s.Store.DeleteUser(id)
	http.Redirect(w, r, "/admin/users?msg="+urlMsg("已删除"), http.StatusSeeOther)
}

func (s *Server) removeLessonFiles(l *store.Lesson) {
	if l.VideoFile != "" {
		os.Remove(filepath.Join(s.VideoDir, filepath.Base(l.VideoFile)))
	}
	if l.PosterFile != "" {
		os.Remove(filepath.Join(s.PosterDir, filepath.Base(l.PosterFile)))
	}
}

func urlMsg(msg string) string {
	return strings.ReplaceAll(msg, " ", "+")
}

func parseIntDefault(s string, def int) int {
	if v, err := strconv.Atoi(s); err == nil {
		return v
	}
	return def
}
