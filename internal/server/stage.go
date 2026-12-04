package server

import (
	"net/http"
	"strings"
)

// 课程「阶段」相关的后台接口。
// 阶段只是分组：删除阶段不会删视频，阶段里的小节会退回「未分阶段」。

func (s *Server) handleCreateStage(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		s.renderError(w, r, http.StatusBadRequest, "参数错误")
		return
	}
	courseID := int64(parseIntDefault(r.FormValue("course_id"), 0))
	if _, err := s.Store.GetCourse(courseID); err != nil {
		s.renderError(w, r, http.StatusNotFound, "课程不存在")
		return
	}

	title := strings.TrimSpace(r.FormValue("title"))
	if title == "" {
		http.Redirect(w, r, backCourse(courseID, "阶段名称不能为空"), http.StatusSeeOther)
		return
	}
	if _, err := s.Store.CreateStage(courseID, title); err != nil {
		http.Redirect(w, r, backCourse(courseID, "创建阶段失败："+err.Error()), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, backCourse(courseID, "已创建阶段「"+title+"」"), http.StatusSeeOther)
}

func (s *Server) handleRenameStage(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		s.renderError(w, r, http.StatusBadRequest, "阶段编号无效")
		return
	}
	stage, err := s.Store.GetStage(id)
	if err != nil {
		s.renderError(w, r, http.StatusNotFound, "阶段不存在")
		return
	}
	if err := r.ParseForm(); err != nil {
		s.renderError(w, r, http.StatusBadRequest, "参数错误")
		return
	}

	title := strings.TrimSpace(r.FormValue("title"))
	if title == "" {
		http.Redirect(w, r, backCourse(stage.CourseID, "阶段名称不能为空"), http.StatusSeeOther)
		return
	}
	if err := s.Store.RenameStage(id, title); err != nil {
		http.Redirect(w, r, backCourse(stage.CourseID, "重命名失败："+err.Error()), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, backCourse(stage.CourseID, "阶段已重命名"), http.StatusSeeOther)
}

func (s *Server) handleDeleteStage(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		s.renderError(w, r, http.StatusBadRequest, "阶段编号无效")
		return
	}
	stage, err := s.Store.GetStage(id)
	if err != nil {
		s.renderError(w, r, http.StatusNotFound, "阶段不存在")
		return
	}
	if err := s.Store.DeleteStage(id); err != nil {
		http.Redirect(w, r, backCourse(stage.CourseID, "删除阶段失败"), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, backCourse(stage.CourseID, "阶段已删除，里面的视频退回「未分阶段」"), http.StatusSeeOther)
}

func (s *Server) handleMoveStage(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		s.renderError(w, r, http.StatusBadRequest, "阶段编号无效")
		return
	}
	stage, err := s.Store.GetStage(id)
	if err != nil {
		s.renderError(w, r, http.StatusNotFound, "阶段不存在")
		return
	}
	delta := 1
	if r.URL.Query().Get("dir") == "up" {
		delta = -1
	}
	s.Store.MoveStage(id, delta)
	http.Redirect(w, r, backCourse(stage.CourseID, ""), http.StatusSeeOther)
}

// handleReorderStages 接收拖拽后的阶段顺序（前台 AJAX 调用）。
func (s *Server) handleReorderStages(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "参数错误"})
		return
	}
	courseID := int64(parseIntDefault(r.FormValue("course_id"), 0))
	if _, err := s.Store.GetCourse(courseID); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "课程不存在"})
		return
	}

	var ids []int64
	for _, raw := range strings.Split(r.FormValue("ids"), ",") {
		if id := int64(parseIntDefault(strings.TrimSpace(raw), 0)); id > 0 {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "没有要排序的阶段"})
		return
	}

	if err := s.Store.ReorderStages(courseID, ids); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "count": len(ids)})
}

// handleMoveLessonStage 把小节挪到另一个阶段。
func (s *Server) handleMoveLessonStage(w http.ResponseWriter, r *http.Request) {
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

	stageID := s.stageOfCourse(lesson.CourseID, int64(parseIntDefault(r.FormValue("stage_id"), 0)))
	if err := s.Store.MoveLessonToStage(id, stageID); err != nil {
		http.Redirect(w, r, backCourse(lesson.CourseID, "移动失败："+err.Error()), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, backCourse(lesson.CourseID, "已移动小节"), http.StatusSeeOther)
}

func backCourse(courseID int64, msg string) string {
	u := "/admin/courses/" + itoa(courseID)
	if msg != "" {
		u += "?msg=" + urlMsg(msg)
	}
	return u
}
