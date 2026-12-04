package server

import (
	"net/http"
	"os"
	"path/filepath"

	"github.com/Steve0723/learncast/internal/store"
)

// handleStream 是整个站点最关键的一个接口。
//
// http.ServeContent 原生实现了 HTTP Range 语义：浏览器拖动进度条时
// 发来 `Range: bytes=1048576-`，它会自动返回 206 Partial Content 和
// 对应的字节区间。如果这里换成 io.Copy 直接吐文件，播放器就只能
// 从头播，一拖就卡死 —— 这是自建视频站最常见的坑。
func (s *Server) handleStream(w http.ResponseWriter, r *http.Request) {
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

	// 只允许访问视频目录内的文件，杜绝 ../ 穿越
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

	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.Header().Set("Accept-Ranges", "bytes")

	http.ServeContent(w, r, lesson.VideoFile, info.ModTime(), f)
}
