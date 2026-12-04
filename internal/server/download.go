package server

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/Steve0723/learncast/internal/store"
)

// handleDownload 让登录用户把视频存到本地。
//
// 和 /stream 的区别只在响应头：这里用 Content-Disposition: attachment
// 让浏览器走"下载"而不是"播放"。底层仍然是 http.ServeContent，
// 所以下载支持断点续传 —— 下载工具中断后能接着下，不用从头来。
func (s *Server) handleDownload(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		http.NotFound(w, r)
		return
	}

	lesson, err := s.Store.GetLesson(id)
	if err != nil || lesson.Status != store.StatusReady || lesson.VideoFile == "" {
		http.NotFound(w, r)
		return
	}

	path := filepath.Join(s.VideoDir, filepath.Base(lesson.VideoFile))
	f, err := os.Open(path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		http.NotFound(w, r)
		return
	}

	// 文件名带上课程名，一次下载多节课时不会在下载目录里混成一堆
	name := lesson.Title
	if course, err := s.Store.GetCourse(lesson.CourseID); err == nil {
		name = course.Title + " - " + lesson.Title
	}
	name = safeFilename(name) + ".mp4"

	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Content-Disposition", contentDisposition(name))
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Cache-Control", "private, max-age=0")

	http.ServeContent(w, r, name, info.ModTime(), f)
}

// contentDisposition 同时给出 ASCII 回退名和 RFC 5987 编码名。
// 只写 filename="中文.mp4" 的话，中文在部分浏览器和下载工具里会变成乱码，
// 必须额外用 filename*=UTF-8'' 的形式带一份。
func contentDisposition(filename string) string {
	fallback := make([]rune, 0, len(filename))
	for _, r := range filename {
		if r < 32 || r > 126 {
			fallback = append(fallback, '_')
			continue
		}
		switch r {
		case '"', '\\', '/':
			fallback = append(fallback, '_')
		default:
			fallback = append(fallback, r)
		}
	}
	ascii := strings.TrimSpace(string(fallback))
	if ascii == "" || ascii == ".mp4" {
		ascii = "video.mp4"
	}
	return fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`,
		ascii, encodeRFC5987(filename))
}

// encodeRFC5987 按字节做 percent-encoding，只保留 unreserved 字符。
func encodeRFC5987(s string) string {
	var b strings.Builder
	b.Grow(len(s) * 3)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') ||
			(c >= '0' && c <= '9') || c == '-' || c == '.' || c == '_' || c == '~' {
			b.WriteByte(c)
			continue
		}
		fmt.Fprintf(&b, "%%%02X", c)
	}
	return b.String()
}

// safeFilename 去掉 Windows / macOS / Linux 文件系统里不能用的字符。
func safeFilename(s string) string {
	replacer := strings.NewReplacer(
		"/", "-", "\\", "-", ":", "-", "*", "",
		"?", "", "\"", "", "<", "", ">", "", "|", "-",
		"\n", " ", "\r", " ", "\t", " ",
	)
	out := strings.TrimSpace(replacer.Replace(s))
	// 文件名不能以点结尾，Windows 会拒绝创建
	out = strings.TrimRight(out, ". ")
	if out == "" {
		out = "video"
	}
	// 避免超长文件名（多数文件系统限制 255 字节）
	if len(out) > 120 {
		cut := 120
		for cut > 0 && !utf8RuneBoundary(out, cut) {
			cut--
		}
		out = out[:cut]
	}
	return out
}

// utf8RuneBoundary 判断位置 i 是否落在 UTF-8 字符边界上。
func utf8RuneBoundary(s string, i int) bool {
	if i <= 0 || i >= len(s) {
		return true
	}
	return s[i]&0xC0 != 0x80
}
