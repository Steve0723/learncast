package server

import (
	"context"
	"html/template"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Steve0723/learncast/internal/pan"
	"github.com/Steve0723/learncast/internal/store"
)

func newTestServer(t *testing.T) *Server {
	t.Helper()
	tmpl, err := template.New("").Funcs(funcMap).ParseGlob(filepath.Join("..", "..", "web", "templates", "*.html"))
	if err != nil {
		t.Fatalf("解析模板失败: %v", err)
	}
	return &Server{
		Tmpl: tmpl,
		Log:  log.New(io.Discard, "", 0),
		Store: func() *store.Store {
			st, err := store.Open(filepath.Join(t.TempDir(), "app.db"))
			if err != nil {
				t.Fatalf("打开测试库失败: %v", err)
			}
			t.Cleanup(func() { st.Close() })
			return st
		}(),
	}
}

// 目录行必须渲染出勾选框，且文件名 / 目录名各走各的表单字段。
func TestPanPageRendersFolderCheckbox(t *testing.T) {
	s := newTestServer(t)

	entries := []pan.Entry{
		{ID: "/课程/第1章", Path: "/课程/第1章", Name: "第1章", IsDir: true},
		{ID: "fid1", Path: "/课程/fid1", Name: "01.mp4", Size: 1024, PickCode: "pc1"},
		{ID: "/课程/说明.pdf", Path: "/课程/说明.pdf", Name: "说明.pdf", Size: 512},
	}

	req := httptest.NewRequest(http.MethodGet, "/admin/pan", nil)
	req = req.WithContext(context.WithValue(req.Context(), userKey, &store.User{ID: 1, Email: "a@b.c", Role: "admin"}))
	rec := httptest.NewRecorder()

	s.render(rec, req, "admin_pan.html", map[string]any{
		"Title":      "网盘",
		"Providers":  pan.Providers(),
		"Provider":   "openlist",
		"ProviderZh": "OpenList",
		"HasCookie":  true,
		"Entries":    entries,
		"PathChain":  "/课程",
		"ParentPath": "",
		"Courses":    []store.Course{{ID: 1, Title: "测试课程"}},
	})

	if rec.Code != http.StatusOK {
		t.Fatalf("渲染失败，状态码 %d", rec.Code)
	}
	body := rec.Body.String()

	for _, want := range []string{
		`data-check-all=".pan-check"`,
		`name="dir" value="/课程/第1章"`,
		`class="pan-enter"`,
		`name="file" value="fid1|pc1|01.mp4"`,
		`class="pan-tag pan-tag-dir"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("页面里没找到 %s", want)
		}
	}

	// 目录不应该再整行包成链接，否则点勾选框会直接进目录
	if strings.Contains(body, `<a class="pan-item" href="/admin/pan?provider=openlist&amp;path=/课程/第1章`) {
		t.Error("目录行仍然是整行链接，勾选框会和跳转冲突")
	}
}

// 网盘页的目标下拉要把「课程 / 阶段」合并展示，并回显当前选中项。
func TestPanPageRendersStageTarget(t *testing.T) {
	s := newTestServer(t)

	req := httptest.NewRequest(http.MethodGet, "/admin/pan", nil)
	req = req.WithContext(context.WithValue(req.Context(), userKey, &store.User{ID: 1, Email: "a@b.c", Role: "admin"}))
	rec := httptest.NewRecorder()

	s.render(rec, req, "admin_pan.html", map[string]any{
		"Title":     "网盘",
		"Providers": pan.Providers(),
		"Provider":  "openlist",
		"HasCookie": true,
		"Entries":   []pan.Entry{{ID: "f1", Path: "/f1", Name: "01.mp4", PickCode: "pc"}},
		"Targets": []struct{ Value, Label string }{
			{Value: "1:0", Label: "测试课程（未分阶段）"},
			{Value: "1:2", Label: "测试课程 / 第一阶段"},
		},
		"Target": "1:2",
	})

	body := rec.Body.String()
	for _, want := range []string{
		`name="target"`,
		`value="1:0"`,
		`value="1:2"`,
		"测试课程 / 第一阶段",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("页面里没找到 %s", want)
		}
	}
	if !strings.Contains(body, `value="1:2" selected`) {
		t.Error("当前选中的课程/阶段没有回显")
	}
}

// 勾了文件夹但还没配置网盘时，要明确提示去配置，而不是静默失败。
func TestPanDownloadFolderWithoutCredential(t *testing.T) {
	s := newTestServer(t)
	courseID, err := s.Store.CreateCourse("测试课程", "")
	if err != nil {
		t.Fatalf("建课程失败: %v", err)
	}

	form := url.Values{
		"provider":  {"openlist"},
		"course_id": {itoa(courseID)},
		"path":      {"/课程"},
		"dir":       {"/课程/第1章"},
	}
	req := httptest.NewRequest(http.MethodPost, "/admin/pan/download", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()

	s.handlePanDownload(rec, req)

	if rec.Code != http.StatusSeeOther {
		t.Fatalf("期望 303 跳转，实际 %d", rec.Code)
	}
	loc, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatalf("跳转地址解析失败: %v", err)
	}
	if got := loc.Query().Get("msg"); got != pan.ErrNoCredential.Error() {
		t.Errorf("提示文案不对，期望 %q，实际 %q", pan.ErrNoCredential.Error(), got)
	}
	if n, _ := s.Store.LessonsByCourse(courseID); len(n) != 0 {
		t.Errorf("未配置网盘时不应该建任务，实际建了 %d 个", len(n))
	}
}

// 单独勾文件时不需要网盘凭证，直接建任务即可。
func TestPanDownloadFilesWithoutCredential(t *testing.T) {
	s := newTestServer(t)
	courseID, err := s.Store.CreateCourse("测试课程", "")
	if err != nil {
		t.Fatalf("建课程失败: %v", err)
	}

	form := url.Values{
		"provider":  {"openlist"},
		"course_id": {itoa(courseID)},
		"file":      {"/课程/01.mp4|pc1|01.mp4"},
	}
	req := httptest.NewRequest(http.MethodPost, "/admin/pan/download", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()

	s.handlePanDownload(rec, req)

	if rec.Code != http.StatusSeeOther {
		t.Fatalf("期望 303 跳转，实际 %d", rec.Code)
	}
	lessons, err := s.Store.LessonsByCourse(courseID)
	if err != nil {
		t.Fatalf("查任务失败: %v", err)
	}
	if len(lessons) != 1 || lessons[0].Title != "01" {
		t.Fatalf("期望建出 1 个标题为 01 的任务，实际 %+v", lessons)
	}
}
