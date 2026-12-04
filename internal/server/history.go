package server

import (
	"net/http"
)

func (s *Server) handleHistory(w http.ResponseWriter, r *http.Request) {
	user := userFrom(r)

	items, err := s.Store.HistoryForUser(user.ID, 200)
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, "读取观看记录失败")
		return
	}

	finished := 0
	for _, it := range items {
		if it.Completed {
			finished++
		}
	}

	s.render(w, r, "history.html", map[string]any{
		"Title":    "观看历史",
		"Items":    items,
		"Total":    len(items),
		"Finished": finished,
		"Message":  r.URL.Query().Get("msg"),
	})
}

func (s *Server) handleClearHistory(w http.ResponseWriter, r *http.Request) {
	user := userFrom(r)
	if err := s.Store.ClearHistory(user.ID); err != nil {
		s.renderError(w, r, http.StatusInternalServerError, "清空失败")
		return
	}
	http.Redirect(w, r, "/history?msg="+urlMsg("观看记录已清空"), http.StatusSeeOther)
}

func (s *Server) handleDeleteHistoryItem(w http.ResponseWriter, r *http.Request) {
	user := userFrom(r)
	id, err := pathID(r, "id")
	if err != nil {
		s.renderError(w, r, http.StatusBadRequest, "记录编号无效")
		return
	}
	if err := s.Store.DeleteHistoryItem(user.ID, id); err != nil {
		s.renderError(w, r, http.StatusInternalServerError, "删除失败")
		return
	}
	http.Redirect(w, r, "/history", http.StatusSeeOther)
}
