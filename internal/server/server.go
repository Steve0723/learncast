package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"html/template"
	"io"
	"io/fs"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Steve0723/learncast/internal/fetch"
	"github.com/Steve0723/learncast/internal/store"
)

type Server struct {
	Store     *store.Store
	VideoDir  string
	PosterDir string
	Tmpl      *template.Template
	Static    fs.FS
	Log       *log.Logger
	Version   string
	// AssetVersion 是静态资源的指纹，拼在 css/js 的 URL 上，
	// 改了前端文件浏览器就会重新拉，不会继续用缓存里的旧脚本。
	AssetVersion string
	// 用于中断正在进行的下载，暂停功能需要
	Fetcher *fetch.Worker
}

type ctxKey string

const userKey ctxKey = "user"

func New(st *store.Store, rootFS embed.FS, videoDir, posterDir string, logger *log.Logger) (*Server, error) {
	webFS, err := fs.Sub(rootFS, "web")
	if err != nil {
		return nil, err
	}
	tmpl, err := template.New("").Funcs(funcMap).ParseFS(webFS, "templates/*.html")
	if err != nil {
		return nil, err
	}
	staticFS, err := fs.Sub(webFS, "static")
	if err != nil {
		return nil, err
	}
	return &Server{
		Store:        st,
		VideoDir:     videoDir,
		PosterDir:    posterDir,
		Tmpl:         tmpl,
		Static:       staticFS,
		Log:          logger,
		Version:      "1.0",
		AssetVersion: assetFingerprint(staticFS),
	}, nil
}

// assetFingerprint 把 web/static 下所有文件的内容算成一个短指纹，
// 用作 css / js 的版本号：前端一改，URL 就变，浏览器缓存自然失效。
func assetFingerprint(staticFS fs.FS) string {
	h := sha256.New()
	_ = fs.WalkDir(staticFS, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		f, err := staticFS.Open(path)
		if err != nil {
			return nil
		}
		defer f.Close()
		io.WriteString(h, path)
		io.Copy(h, f)
		return nil
	})
	return hex.EncodeToString(h.Sum(nil))[:10]
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	// 公开
	mux.HandleFunc("GET /login", s.handleLoginPage)
	mux.HandleFunc("POST /login", s.handleLogin)
	mux.HandleFunc("POST /logout", s.handleLogout)
	staticFiles := http.StripPrefix("/static/", http.FileServer(http.FS(s.Static)))
	mux.Handle("GET /static/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// URL 上带着内容指纹，正常情况下不会命中旧缓存；
		// 仍然要求浏览器回源校验，避免换版本后还拿着上一次的 app.js。
		w.Header().Set("Cache-Control", "no-cache")
		staticFiles.ServeHTTP(w, r)
	}))
	// 浏览器会无条件请求 /favicon.ico，重定向到 SVG 版，避免日志里刷 404
	mux.HandleFunc("GET /favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/static/favicon.svg", http.StatusMovedPermanently)
	})

	// 需要登录
	mux.HandleFunc("GET /{$}", s.requireAuth(s.handleHome))
	mux.HandleFunc("GET /courses/{id}", s.requireAuth(s.handleCourse))
	mux.HandleFunc("GET /watch/{id}", s.requireAuth(s.handleWatch))
	mux.HandleFunc("GET /history", s.requireAuth(s.handleHistory))
	mux.HandleFunc("POST /history/clear", s.requireAuth(s.handleClearHistory))
	mux.HandleFunc("POST /history/{id}/delete", s.requireAuth(s.handleDeleteHistoryItem))
	mux.HandleFunc("GET /stream/{id}", s.requireAuth(s.handleStream))
	mux.HandleFunc("GET /download/{id}", s.requireAuth(s.handleDownload))
	mux.HandleFunc("GET /poster/{name}", s.requireAuth(s.handlePoster))
	mux.HandleFunc("POST /api/progress", s.requireAuth(s.handleSaveProgress))
	mux.HandleFunc("POST /api/password", s.requireAuth(s.handleChangePassword))

	// 管理端
	admin := func(h http.HandlerFunc) http.HandlerFunc { return s.requireAdmin(h) }
	mux.HandleFunc("GET /admin", admin(s.handleAdminHome))
	mux.HandleFunc("POST /admin/courses", admin(s.handleCreateCourse))
	mux.HandleFunc("POST /admin/courses/{id}/delete", admin(s.handleDeleteCourse))
	mux.HandleFunc("POST /admin/courses/{id}/cover", admin(s.handleUploadCourseCover))
	mux.HandleFunc("GET /admin/courses/{id}", admin(s.handleAdminCourse))
	mux.HandleFunc("POST /admin/courses/{id}/upload", admin(s.handleUploadLesson))
	mux.HandleFunc("POST /admin/courses/{id}/import", admin(s.handleImportLessons))
	mux.HandleFunc("POST /admin/lessons/{id}/rename", admin(s.handleRenameLesson))
	mux.HandleFunc("POST /admin/lessons/{id}/delete", admin(s.handleDeleteLesson))
	mux.HandleFunc("POST /admin/lessons/{id}/retry", admin(s.handleRetryLesson))
	mux.HandleFunc("POST /admin/lessons/batch", admin(s.handleBatchLessons))
	mux.HandleFunc("POST /admin/lessons/{id}/move", admin(s.handleMoveLesson))
	mux.HandleFunc("POST /admin/lessons/{id}/stage", admin(s.handleMoveLessonStage))

	// 阶段（课程下的分组）
	mux.HandleFunc("POST /admin/stages", admin(s.handleCreateStage))
	mux.HandleFunc("POST /admin/stages/{id}/rename", admin(s.handleRenameStage))
	mux.HandleFunc("POST /admin/stages/{id}/delete", admin(s.handleDeleteStage))
	mux.HandleFunc("POST /admin/stages/{id}/move", admin(s.handleMoveStage))
	mux.HandleFunc("POST /admin/stages/reorder", admin(s.handleReorderStages))
	mux.HandleFunc("GET /admin/status/{id}", admin(s.handleStatusJSON))
	mux.HandleFunc("GET /admin/users", admin(s.handleAdminUsers))
	mux.HandleFunc("POST /admin/users", admin(s.handleCreateUser))
	mux.HandleFunc("POST /admin/users/{id}/delete", admin(s.handleDeleteUser))

	// 网盘
	mux.HandleFunc("GET /admin/pan", admin(s.handlePanPage))
	mux.HandleFunc("POST /admin/pan/cookie", admin(s.handleSavePanCookie))
	mux.HandleFunc("POST /admin/pan/download", admin(s.handlePanDownload))
	mux.HandleFunc("POST /admin/pan/import-recursive", admin(s.handlePanRecursiveImport))

	return s.withLogging(mux)
}

// ---------- 中间件 ----------

func (s *Server) withLogging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 视频流请求非常频繁，不逐条打日志
		if strings.HasPrefix(r.URL.Path, "/stream/") || strings.HasPrefix(r.URL.Path, "/static/") {
			next.ServeHTTP(w, r)
			return
		}
		start := time.Now()
		next.ServeHTTP(w, r)
		s.Log.Printf("%s %s %s", r.Method, r.URL.Path, time.Since(start).Round(time.Millisecond))
	})
}

func (s *Server) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie("sid")
		if err != nil {
			s.redirectLogin(w, r)
			return
		}
		user, err := s.Store.UserBySession(c.Value)
		if err != nil {
			s.clearSessionCookie(w)
			s.redirectLogin(w, r)
			return
		}
		ctx := context.WithValue(r.Context(), userKey, user)
		next(w, r.WithContext(ctx))
	}
}

func (s *Server) requireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return s.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if u := userFrom(r); u == nil || u.Role != "admin" {
			http.Error(w, "需要管理员权限", http.StatusForbidden)
			return
		}
		next(w, r)
	})
}

func (s *Server) redirectLogin(w http.ResponseWriter, r *http.Request) {
	target := "/login"
	if r.Method == http.MethodGet {
		target += "?next=" + r.URL.Path
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

func (s *Server) clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name: "sid", Value: "", Path: "/", MaxAge: -1, HttpOnly: true,
	})
}

func userFrom(r *http.Request) *store.User {
	u, _ := r.Context().Value(userKey).(*store.User)
	return u
}

// ---------- 渲染 ----------

func (s *Server) render(w http.ResponseWriter, r *http.Request, name string, data map[string]any) {
	if data == nil {
		data = map[string]any{}
	}
	data["CurrentUser"] = userFrom(r)
	data["Asset"] = s.AssetVersion
	if _, ok := data["Path"]; !ok {
		data["Path"] = r.URL.Path
	}

	var buf bytes.Buffer
	if err := s.Tmpl.ExecuteTemplate(&buf, name, data); err != nil {
		s.Log.Printf("模板 %s 渲染失败: %v", name, err)
		http.Error(w, "页面渲染失败", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	buf.WriteTo(w)
}

func (s *Server) renderError(w http.ResponseWriter, r *http.Request, code int, msg string) {
	var buf bytes.Buffer
	data := map[string]any{
		"Code":        code,
		"Message":     msg,
		"CurrentUser": userFrom(r),
		"Path":        r.URL.Path,
	}
	if err := s.Tmpl.ExecuteTemplate(&buf, "error.html", data); err != nil {
		http.Error(w, msg, code)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	buf.WriteTo(w)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func pathID(r *http.Request, key string) (int64, error) {
	return strconv.ParseInt(r.PathValue(key), 10, 64)
}

// ---------- 模板辅助函数 ----------

var funcMap = template.FuncMap{
	"fmtDuration": func(sec float64) string {
		if sec <= 0 {
			return "00:00"
		}
		total := int(sec + 0.5)
		h := total / 3600
		m := (total % 3600) / 60
		s := total % 60
		if h > 0 {
			return strconv.Itoa(h) + ":" + pad(m) + ":" + pad(s)
		}
		return pad(m) + ":" + pad(s)
	},
	"fmtSize": func(n int64) string {
		switch {
		case n <= 0:
			return "-"
		case n >= 1<<30:
			return strconv.FormatFloat(float64(n)/(1<<30), 'f', 1, 64) + " GB"
		case n >= 1<<20:
			return strconv.FormatFloat(float64(n)/(1<<20), 'f', 1, 64) + " MB"
		case n >= 1<<10:
			return strconv.FormatFloat(float64(n)/(1<<10), 'f', 0, 64) + " KB"
		default:
			return strconv.FormatInt(n, 10) + " B"
		}
	},
	"percent": func(pos, total float64) int {
		if total <= 0 {
			return 0
		}
		p := int(pos / total * 100)
		if p > 100 {
			p = 100
		}
		return p
	},
	"statusText": func(st string) string {
		switch st {
		case store.StatusQueued:
			return "待下载"
		case store.StatusDownloading:
			return "下载中"
		case store.StatusPending:
			return "排队中"
		case store.StatusProcessing:
			return "转码中"
		case store.StatusReady:
			return "可播放"
		case store.StatusFailed:
			return "失败"
		case store.StatusPaused:
			return "已暂停"
		}
		return st
	},
	"pct64": func(done, total int64) int {
		if total <= 0 {
			return 0
		}
		p := int(done * 100 / total)
		if p > 100 {
			p = 100
		}
		if p < 0 {
			p = 0
		}
		return p
	},
	"add": func(a, b int) int { return a + b },
	// 模板里判断文件是不是视频，非视频在网盘列表里灰显且不可勾选
	"isVideo": isVideoName,
	"timeAgo": func(ts int64) string {
		if ts <= 0 {
			return ""
		}
		d := time.Since(time.Unix(ts, 0))
		switch {
		case d < time.Minute:
			return "刚刚"
		case d < time.Hour:
			return strconv.Itoa(int(d.Minutes())) + " 分钟前"
		case d < 24*time.Hour:
			return strconv.Itoa(int(d.Hours())) + " 小时前"
		case d < 48*time.Hour:
			return "昨天"
		case d < 7*24*time.Hour:
			return strconv.Itoa(int(d.Hours()/24)) + " 天前"
		default:
			return time.Unix(ts, 0).Format("2006-01-02")
		}
	},
	"hasPrefix": func(s, prefix string) bool {
		return strings.HasPrefix(s, prefix)
	},
	"seq": func(n int) []int {
		out := make([]int, n)
		for i := range out {
			out[i] = i + 1
		}
		return out
	},
}

func pad(n int) string {
	if n < 10 {
		return "0" + strconv.Itoa(n)
	}
	return strconv.Itoa(n)
}
