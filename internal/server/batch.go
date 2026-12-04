package server

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

// handleBatchLessons 处理任务列表的批量操作。
// action: pause / resume / retry / stage / delete
func (s *Server) handleBatchLessons(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		s.renderError(w, r, http.StatusBadRequest, "参数错误")
		return
	}

	courseID := parseIntDefault(r.FormValue("course_id"), 0)
	back := "/admin"
	if courseID > 0 {
		back = "/admin/courses/" + itoa(int64(courseID))
	}

	ids := parseIDs(r.Form["ids"])
	if len(ids) == 0 {
		http.Redirect(w, r, back+"?msg="+urlMsg("没有选中任何任务"), http.StatusSeeOther)
		return
	}

	action := r.FormValue("action")
	var msg string

	switch action {
	case "pause":
		// 先中断正在下载的，worker 会把状态写成 paused
		if s.Fetcher != nil {
			for _, id := range ids {
				s.Fetcher.Pause(id)
			}
		}
		// 再统一处理排队中/待转码的（它们没有运行中的任务可中断）
		n, err := s.Store.PauseLessons(ids)
		if err != nil {
			s.renderError(w, r, http.StatusInternalServerError, "暂停失败")
			return
		}
		msg = fmt.Sprintf("已暂停 %d 个任务", n)

	case "resume":
		n, err := s.Store.ResumeLessons(ids)
		if err != nil {
			s.renderError(w, r, http.StatusInternalServerError, "恢复失败")
			return
		}
		msg = fmt.Sprintf("已恢复 %d 个任务", n)

	case "retry":
		n := 0
		for _, id := range ids {
			lesson, err := s.Store.GetLesson(id)
			if err != nil {
				continue
			}
			if lesson.VideoFile == "" {
				// 源文件还没下来：网盘任务重新排队下载
				if lesson.RemoteURL != "" || lesson.SourceProvider != "" {
					if s.Store.RequeueDownload(id) == nil {
						n++
					}
				}
				continue
			}
			// 已有源文件：重新转码
			if s.Store.RequeueLesson(id) == nil {
				n++
			}
		}
		msg = fmt.Sprintf("已重新加入队列 %d 个任务", n)

	case "stage":
		// 批量换阶段：stage_id=0 表示挪回未分阶段，空值表示用户没选
		raw := strings.TrimSpace(r.FormValue("stage_id"))
		if raw == "" {
			http.Redirect(w, r, back+"?msg="+urlMsg("请先选择要移动到的阶段"), http.StatusSeeOther)
			return
		}
		stageID := int64(parseIntDefault(raw, 0))
		where := "「未分阶段」"
		if stageID > 0 {
			stage, err := s.Store.GetStage(stageID)
			if err != nil || stage.CourseID != int64(courseID) {
				http.Redirect(w, r, back+"?msg="+urlMsg("目标阶段不属于这门课程"), http.StatusSeeOther)
				return
			}
			where = "「" + stage.Title + "」"
		}
		n, err := s.Store.MoveLessonsToStage(ids, stageID)
		if err != nil {
			s.renderError(w, r, http.StatusInternalServerError, "移动阶段失败")
			return
		}
		msg = fmt.Sprintf("已把 %d 个小节移动到%s", n, where)

	case "delete":
		n := 0
		for _, id := range ids {
			lesson, err := s.Store.GetLesson(id)
			if err != nil {
				continue
			}
			if s.Fetcher != nil {
				s.Fetcher.Pause(id)
			}
			if s.Store.DeleteLesson(id) == nil {
				s.removeLessonFiles(lesson)
				n++
			}
		}
		msg = fmt.Sprintf("已删除 %d 个任务", n)

	default:
		s.renderError(w, r, http.StatusBadRequest, "未知操作")
		return
	}

	s.Log.Printf("[任务] 课程 %d 批量 %s：%d 个", courseID, action, len(ids))
	http.Redirect(w, r, back+"?msg="+urlMsg(msg), http.StatusSeeOther)
}

// parseIDs 解析表单里的 id 列表，支持 ids=1&ids=2 和 ids=1,2 两种写法。
func parseIDs(values []string) []int64 {
	var out []int64
	seen := make(map[int64]bool)

	for _, v := range values {
		for _, part := range strings.Split(v, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			id, err := strconv.ParseInt(part, 10, 64)
			if err != nil || id <= 0 || seen[id] {
				continue
			}
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}
