package server

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/Steve0723/learncast/internal/store"
)

const sessionTTL = 7 * 24 * time.Hour

func (s *Server) handleLoginPage(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie("sid"); err == nil {
		if _, err := s.Store.UserBySession(c.Value); err == nil {
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
	}
	s.render(w, r, "login.html", map[string]any{
		"Next": r.URL.Query().Get("next"),
	})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		s.renderError(w, r, http.StatusBadRequest, "请求格式有误")
		return
	}
	email := r.FormValue("email")
	password := r.FormValue("password")
	next := r.FormValue("next")
	if next == "" || !strings.HasPrefix(next, "/") {
		next = "/"
	}

	user, err := s.Store.Authenticate(email, password)
	if err != nil {
		msg := "邮箱或密码不正确"
		if !errors.Is(err, store.ErrInvalidCredentials) {
			msg = "登录失败：" + err.Error()
		}
		w.WriteHeader(http.StatusUnauthorized)
		s.render(w, r, "login.html", map[string]any{
			"Error": msg,
			"Email": email,
			"Next":  next,
		})
		return
	}

	token, err := s.Store.CreateSession(user.ID, sessionTTL)
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, "创建会话失败")
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     "sid",
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(sessionTTL.Seconds()),
	})
	s.Log.Printf("[登录] %s (%s)", user.Email, user.Role)
	http.Redirect(w, r, next, http.StatusSeeOther)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie("sid"); err == nil {
		s.Store.DeleteSession(c.Value)
	}
	s.clearSessionCookie(w)
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	user := userFrom(r)
	if user == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "未登录"})
		return
	}
	if err := r.ParseForm(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "参数错误"})
		return
	}
	oldPwd := r.FormValue("old_password")
	newPwd := r.FormValue("new_password")

	if _, err := s.Store.Authenticate(user.Email, oldPwd); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "原密码不正确"})
		return
	}
	if len(newPwd) < 6 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "新密码至少 6 位"})
		return
	}
	if err := s.Store.UpdatePassword(user.ID, newPwd); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
