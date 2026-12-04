package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/Steve0723/learncast/internal/pan"
)

// handlePanPage 渲染网盘浏览页。
//
// 目录导航靠 query 参数里的 path 链（形如 0/fid1/fid2），
// 服务端渲染，不依赖前端状态，刷新和前进后退都正常。
func (s *Server) handlePanPage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	providerKey := q.Get("provider")
	if providerKey == "" {
		providerKey = "openlist"
	}
	pathChain := q.Get("path")
	courseID := q.Get("course")

	cookie, err := s.Store.PanCookie(providerKey)
	hasCookie := err == nil && cookie != ""

	var (
		entries       []pan.Entry
		loadErr       string
		olURL, olUser string
	)

	if hasCookie {
		if providerKey == "openlist" {
			var cfg struct{ URL, Username, Password string }
			if json.Unmarshal([]byte(cookie), &cfg) == nil {
				olURL, olUser = cfg.URL, cfg.Username
			}
		}

		provider, perr := pan.New(providerKey, cookie)
		if perr != nil {
			loadErr = perr.Error()
		} else {
			ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
			defer cancel()
			// 传完整的路径链，由各 Provider 自己决定怎么解析：
			// 夸克取最后一段 fid，OpenList 直接用整条路径
			entries, err = provider.List(ctx, pathChain)
			if err != nil {
				loadErr = err.Error()
			}
		}
	}

	courses, _ := s.Store.ListCourses()

	// 课程 / 阶段合并成一个下拉：值形如 "课程ID:阶段ID"，阶段 0 表示未分阶段
	type targetOption struct{ Value, Label string }
	var targets []targetOption
	for _, c := range courses {
		targets = append(targets, targetOption{
			Value: itoa(c.ID) + ":0",
			Label: c.Title + "（未分阶段）",
		})
		sts, _ := s.Store.StagesByCourse(c.ID)
		for _, st := range sts {
			targets = append(targets, targetOption{
				Value: itoa(c.ID) + ":" + itoa(st.ID),
				Label: c.Title + " / " + st.Title,
			})
		}
	}

	target := ""
	if courseID != "" {
		stageParam := q.Get("stage")
		if stageParam == "" {
			stageParam = "0"
		}
		target = courseID + ":" + stageParam
	}

	// 凭证类错误才自动展开配置区，路径错误没必要打扰
	needConfig := loadErr != "" && (strings.Contains(loadErr, "登录") ||
		strings.Contains(loadErr, "密码") || strings.Contains(loadErr, "Cookie") ||
		strings.Contains(loadErr, "凭证"))

	s.render(w, r, "admin_pan.html", map[string]any{
		"Title":      "网盘",
		"Providers":  pan.Providers(),
		"Provider":   providerKey,
		"ProviderZh": providerLabel(providerKey),
		"HasCookie":  hasCookie,
		"NeedConfig": needConfig,
		"CookieMask": maskCookie(cookie),
		"OLUrl":      olURL,
		"OLUser":     olUser,
		"Entries":    entries,
		"LoadError":  loadErr,
		"PathChain":  pathChain,
		"ParentPath": parentPath(pathChain),
		"Courses":    courses,
		"CourseID":   courseID,
		"StageID":    q.Get("stage"),
		"Targets":    targets,
		"Target":     target,
		"Message":    q.Get("msg"),
	})
}

func (s *Server) handleSavePanCookie(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		s.renderError(w, r, http.StatusBadRequest, "参数错误")
		return
	}
	providerKey := r.FormValue("provider")
	credential := strings.TrimSpace(r.FormValue("cookie"))

	// OpenList 是三段式配置，拼成 JSON 存
	if providerKey == "openlist" {
		baseURL := strings.TrimSpace(r.FormValue("ol_url"))
		username := strings.TrimSpace(r.FormValue("ol_user"))
		password := r.FormValue("ol_password")

		if baseURL == "" {
			s.Store.DeletePanCookie(providerKey)
			http.Redirect(w, r, "/admin/pan?provider="+providerKey+"&msg="+urlMsg("已清除配置"), http.StatusSeeOther)
			return
		}

		// 密码框留空表示沿用旧密码
		if password == "" {
			if old, err := s.Store.PanCookie(providerKey); err == nil {
				var prev struct{ Password string }
				if json.Unmarshal([]byte(old), &prev) == nil {
					password = prev.Password
				}
			}
		}

		buf, err := json.Marshal(map[string]string{
			"url":      baseURL,
			"username": username,
			"password": password,
		})
		if err != nil {
			s.renderError(w, r, http.StatusInternalServerError, "保存失败")
			return
		}
		credential = string(buf)
	} else if credential == "" {
		s.Store.DeletePanCookie(providerKey)
		http.Redirect(w, r, "/admin/pan?provider="+providerKey+"&msg="+urlMsg("已清除 Cookie"), http.StatusSeeOther)
		return
	}

	// 先验证再保存，避免存进去一个错的让人以为配好了
	provider, err := pan.New(providerKey, credential)
	if err != nil {
		http.Redirect(w, r, "/admin/pan?provider="+providerKey+"&msg="+urlMsg(err.Error()), http.StatusSeeOther)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	if err := provider.Test(ctx); err != nil {
		msg := "连接失败：" + err.Error()
		http.Redirect(w, r, "/admin/pan?provider="+providerKey+"&msg="+urlMsg(msg), http.StatusSeeOther)
		return
	}

	if err := s.Store.SavePanCookie(providerKey, credential); err != nil {
		http.Redirect(w, r, "/admin/pan?provider="+providerKey+"&msg="+urlMsg("保存失败："+err.Error()), http.StatusSeeOther)
		return
	}

	s.Log.Printf("[网盘] %s 配置已验证并保存", provider.Label())
	http.Redirect(w, r, "/admin/pan?provider="+providerKey+"&msg="+urlMsg("连接成功，配置已保存"), http.StatusSeeOther)
}

// handlePanDownload 把勾选的文件 / 文件夹加入下载队列。
//
// 勾选文件夹时会把该文件夹（含所有子目录）里的视频一起加入，
// 相当于只针对这几个目录执行一次「导入本目录全部」。
func (s *Server) handlePanDownload(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		s.renderError(w, r, http.StatusBadRequest, "参数错误")
		return
	}

	providerKey := r.FormValue("provider")
	courseID, stageID := panTarget(r)
	pathChain := r.FormValue("path")

	if courseID == 0 {
		http.Redirect(w, r, "/admin/pan?provider="+providerKey+"&path="+pathChain+"&msg="+urlMsg("请先选择要导入的课程"), http.StatusSeeOther)
		return
	}
	stageID = s.stageOfCourse(int64(courseID), stageID)
	if _, err := s.Store.GetCourse(int64(courseID)); err != nil {
		s.renderError(w, r, http.StatusNotFound, "课程不存在")
		return
	}

	// 1) 勾选的单个文件
	created := 0
	for _, raw := range r.Form["file"] {
		// 格式：文件ID|pickcode|文件名
		parts := strings.SplitN(raw, "|", 3)
		if len(parts) < 3 {
			continue
		}
		fileID := strings.TrimSpace(parts[0])
		pickCode := strings.TrimSpace(parts[1])
		name := strings.TrimSpace(parts[2])
		if fileID == "" || name == "" {
			continue
		}
		title := strings.TrimSuffix(name, fileExt(name))
		if _, err := s.Store.CreatePanLesson(int64(courseID), stageID, title, providerKey, fileID, pickCode); err != nil {
			continue
		}
		created++
	}

	// 2) 勾选的文件夹：递归展开里面的视频
	dirs := r.Form["dir"]
	if len(dirs) > 0 {
		// 遍历多个目录可能比较慢，给足时间
		ctx, cancel := context.WithTimeout(r.Context(), 120*time.Second)
		n, err := s.importPanDirs(ctx, providerKey, int64(courseID), stageID, dirs)
		cancel()
		if err != nil && n == 0 {
			msg := "文件夹导入失败：" + err.Error()
			if errors.Is(err, pan.ErrNoCredential) {
				msg = err.Error()
			}
			http.Redirect(w, r, panBack(providerKey, pathChain, courseID, stageID, msg), http.StatusSeeOther)
			return
		}
		created += n
	}

	var msg string
	switch {
	case created == 0 && len(dirs) > 0:
		msg = "没有找到可导入的视频文件"
	case created == 0:
		msg = "没有选中文件"
	case len(dirs) > 0:
		msg = "已加入下载队列 " + itoa(int64(created)) + " 个（文件夹已递归展开）"
		if created >= maxRecursiveFiles {
			msg += "，已达单次上限 " + itoa(int64(maxRecursiveFiles)) + " 个"
		}
	default:
		msg = "已加入下载队列 " + itoa(int64(created)) + " 个"
	}

	if created > 0 {
		s.Log.Printf("[网盘] 课程 %d 阶段 %d 新增 %d 个下载任务", courseID, stageID, created)
		http.Redirect(w, r, "/admin/courses/"+itoa(int64(courseID))+"?msg="+urlMsg(msg), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, panBack(providerKey, pathChain, courseID, stageID, msg), http.StatusSeeOther)
}

// importPanDirs 把若干目录递归展开成视频并加入队列，返回实际新建的数量。
// 单个目录遍历失败不中断其余目录，只有全都没建成功时才把错误返回。
func (s *Server) importPanDirs(ctx context.Context, providerKey string, courseID, stageID int64, dirs []string) (int, error) {
	cookie, err := s.Store.PanCookie(providerKey)
	if err != nil || cookie == "" {
		return 0, pan.ErrNoCredential
	}
	provider, err := pan.New(providerKey, cookie)
	if err != nil {
		return 0, err
	}

	var files []pan.Entry
	var listErr error
	for _, dir := range dirs {
		dir = strings.TrimSpace(dir)
		if dir == "" || ctx.Err() != nil {
			continue
		}
		if e := collectVideos(ctx, provider, dir, 0, &files); e != nil && listErr == nil {
			listErr = e
		}
	}

	created := 0
	for _, f := range files {
		title := strings.TrimSuffix(f.Name, fileExt(f.Name))
		if _, err := s.Store.CreatePanLesson(courseID, stageID, title, providerKey, f.ID, f.PickCode); err != nil {
			continue
		}
		created++
	}

	if created == 0 && listErr != nil {
		return 0, listErr
	}
	return created, nil
}

// handlePanRecursiveImport 把当前目录（含所有子目录）里的视频一次性加入队列。
// 这是"导入整个文件夹"的入口，省得逐层点进去勾选。
func (s *Server) handlePanRecursiveImport(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		s.renderError(w, r, http.StatusBadRequest, "参数错误")
		return
	}

	providerKey := r.FormValue("provider")
	courseID, stageID := panTarget(r)
	rootPath := r.FormValue("path")

	if courseID == 0 {
		http.Redirect(w, r, "/admin/pan?provider="+providerKey+"&path="+rootPath+"&msg="+urlMsg("请先选择要导入的课程"), http.StatusSeeOther)
		return
	}
	if _, err := s.Store.GetCourse(int64(courseID)); err != nil {
		s.renderError(w, r, http.StatusNotFound, "课程不存在")
		return
	}
	stageID = s.stageOfCourse(int64(courseID), stageID)

	cookie, err := s.Store.PanCookie(providerKey)
	if err != nil {
		http.Redirect(w, r, panBack(providerKey, rootPath, courseID, stageID, "请先配置网盘"), http.StatusSeeOther)
		return
	}
	provider, err := pan.New(providerKey, cookie)
	if err != nil {
		s.renderError(w, r, http.StatusBadRequest, err.Error())
		return
	}

	// 递归可能比较慢，给足时间
	ctx, cancel := context.WithTimeout(r.Context(), 120*time.Second)
	defer cancel()

	var files []pan.Entry
	if err := collectVideos(ctx, provider, rootPath, 0, &files); err != nil && len(files) == 0 {
		http.Redirect(w, r, panBack(providerKey, rootPath, courseID, stageID, "遍历失败："+err.Error()), http.StatusSeeOther)
		return
	}

	created := 0
	for _, f := range files {
		title := strings.TrimSuffix(f.Name, fileExt(f.Name))
		if _, err := s.Store.CreatePanLesson(int64(courseID), stageID, title, providerKey, f.ID, f.PickCode); err != nil {
			continue
		}
		created++
	}

	msg := "这个目录里没有找到视频文件"
	if created > 0 {
		msg = "已加入下载队列 " + itoa(int64(created)) + " 个视频"
		if created >= maxRecursiveFiles {
			msg += "（已达单次上限 " + itoa(int64(maxRecursiveFiles)) + " 个）"
		}
		s.Log.Printf("[网盘] 课程 %d 阶段 %d 递归导入 %d 个视频", courseID, stageID, created)
		http.Redirect(w, r, "/admin/courses/"+itoa(int64(courseID))+"?msg="+urlMsg(msg), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, panBack(providerKey, rootPath, courseID, stageID, msg), http.StatusSeeOther)
}

// panTarget 解析网盘页的「课程 / 阶段」合并下拉（值形如 "12:3"），
// 同时兼容老表单里分开的 course_id / stage_id。
func panTarget(r *http.Request) (courseID int, stageID int64) {
	if target := strings.TrimSpace(r.FormValue("target")); target != "" {
		parts := strings.SplitN(target, ":", 2)
		courseID = parseIntDefault(parts[0], 0)
		if len(parts) == 2 {
			stageID = int64(parseIntDefault(parts[1], 0))
		}
		return courseID, stageID
	}
	courseID = parseIntDefault(r.FormValue("course_id"), 0)
	stageID = int64(parseIntDefault(r.FormValue("stage_id"), 0))
	return courseID, stageID
}

// panBack 拼回网盘页的地址，保留已选的课程与阶段。
func panBack(providerKey, pathChain string, courseID int, stageID int64, msg string) string {
	u := "/admin/pan?provider=" + providerKey + "&path=" + pathChain
	if courseID > 0 {
		u += "&course=" + itoa(int64(courseID))
	}
	if stageID > 0 {
		u += "&stage=" + itoa(stageID)
	}
	if msg != "" {
		u += "&msg=" + urlMsg(msg)
	}
	return u
}

const maxRecursiveFiles = 300

// videoExtSet 是「算作视频」的扩展名白名单。
// 递归导入只收这些，其余（字幕、封面、说明文档、种子）一律忽略。
var videoExtSet = map[string]bool{
	// 常见容器
	".mp4": true, ".m4v": true, ".mkv": true, ".mov": true,
	".avi": true, ".webm": true, ".flv": true, ".wmv": true,
	".mpg": true, ".mpeg": true, ".m2v": true,
	// 分片与广播格式
	".ts": true, ".m2ts": true, ".mts": true,
	// 老教程里很常见的 RealMedia
	".rmvb": true, ".rm": true,
	// 手机、DVD、其他
	".3gp": true, ".3g2": true, ".vob": true, ".ogv": true,
	".f4v": true, ".asf": true, ".divx": true,
}

func isVideoName(name string) bool {
	return videoExtSet[strings.ToLower(fileExt(name))]
}

// collectVideos 深度优先遍历目录，收集视频文件。
// 单个子目录出错不中断整体，避免一个坏目录毁掉整次导入。
func collectVideos(ctx context.Context, p pan.Provider, dir string, depth int, out *[]pan.Entry) error {
	if depth > 6 || len(*out) >= maxRecursiveFiles {
		return nil
	}

	entries, err := p.List(ctx, dir)
	if err != nil {
		return err
	}

	for _, e := range entries {
		if len(*out) >= maxRecursiveFiles {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if e.IsDir {
			collectVideos(ctx, p, e.ID, depth+1, out)
			continue
		}
		if isVideoName(e.Name) {
			*out = append(*out, e)
		}
	}
	return nil
}

func providerLabel(key string) string {
	for _, p := range pan.Providers() {
		if p.Key == key {
			return p.Label
		}
	}
	return key
}

// maskCookie 只露出开头一小段，避免整条 Cookie 显示在页面上。
func maskCookie(cookie string) string {
	if cookie == "" {
		return ""
	}
	if len(cookie) <= 24 {
		return cookie[:4] + "…"
	}
	return cookie[:24] + "…（共 " + itoa(int64(len(cookie))) + " 字符）"
}

// parentPath 去掉路径链的最后一段，用于「返回上一级」。
// 保留原有的前导斜杠：OpenList 需要 /教程/第1章 这样的绝对路径，
// 夸克则是 0/fid1 这样的 fid 链，两者都不能随便裁剪开头。
func parentPath(p string) string {
	p = strings.TrimSuffix(p, "/")
	if p == "" {
		return ""
	}
	i := strings.LastIndex(p, "/")
	if i < 0 {
		return "" // 只有一段，回根目录
	}
	if i == 0 {
		return "" // 形如 /教程，上一级就是根
	}
	return p[:i]
}

func fileExt(name string) string {
	if i := strings.LastIndex(name, "."); i >= 0 {
		return name[i:]
	}
	return ""
}
