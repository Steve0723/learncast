package transcode

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/Steve0723/learncast/internal/media"
	"github.com/Steve0723/learncast/internal/store"
)

// Worker 轮询数据库里的待转码任务。
// 单机场景下不引 Redis/消息队列，用一张表 + 状态机就够了，
// 进程重启也不会丢任务。
type Worker struct {
	Store     *store.Store
	VideoDir  string
	PosterDir string
	Interval  time.Duration
	Log       *log.Logger
}

func New(st *store.Store, videoDir, posterDir string, logger *log.Logger) *Worker {
	return &Worker{
		Store:     st,
		VideoDir:  videoDir,
		PosterDir: posterDir,
		Interval:  2 * time.Second,
		Log:       logger,
	}
}

func (w *Worker) Run(ctx context.Context) {
	// 上次进程退出时可能留下 processing 状态，先放回队列
	if n, err := w.Store.RequeueStuckLessons(); err == nil && n > 0 {
		w.Log.Printf("[转码] 重新入队 %d 个中断任务", n)
	}

	ticker := time.NewTicker(w.Interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			for {
				done, err := w.step(ctx)
				if err != nil {
					w.Log.Printf("[转码] 错误: %v", err)
				}
				if !done {
					break
				}
			}
		}
	}
}

// step 处理一个任务，返回 false 表示当前没有待处理任务。
func (w *Worker) step(ctx context.Context) (bool, error) {
	lesson, err := w.Store.ClaimPendingLesson()
	if err != nil {
		return false, err
	}
	if lesson == nil {
		return false, nil
	}
	if err := w.Process(ctx, lesson); err != nil {
		w.Log.Printf("[转码] 第 %d 节失败: %v", lesson.ID, err)
		if e := w.Store.MarkLessonFailed(lesson.ID, err.Error()); e != nil {
			w.Log.Printf("[转码] 写入失败状态出错: %v", e)
		}
		return true, nil
	}
	return true, nil
}

// Process 把源文件统一成 H.264/AAC 的 MP4，索引前置（faststart），
// 这样浏览器可以边下边播，拖动进度条也能立刻响应。
func (w *Worker) Process(ctx context.Context, lesson *store.Lesson) error {
	src := filepath.Join(w.VideoDir, lesson.VideoFile)
	if _, err := os.Stat(src); err != nil {
		return fmt.Errorf("源文件不存在: %s", lesson.VideoFile)
	}

	info, err := media.Probe(src)
	if err != nil {
		return err
	}

	outName := fmt.Sprintf("%d.mp4", lesson.ID)
	outPath := filepath.Join(w.VideoDir, outName)

	// 源文件本身就能直接播：H.264 + AAC、MP4 容器、索引还在文件头部。
	// 这种情况不用碰它，直接改名接管，上传完立刻可看，也不多占一份磁盘。
	if !info.NeedsEncode() && info.IsMP4() && isFaststart(src) {
		return w.adoptAsIs(ctx, lesson, src, outName, outPath)
	}

	tmpOut := outPath + ".part"

	w.Log.Printf("[转码] 开始 #%d %q 时长 %.0fs 编码 %s/%s",
		lesson.ID, lesson.Title, info.Duration, info.VideoCodec, info.AudioCodec)

	args := []string{"-hide_banner", "-loglevel", "error", "-y", "-i", src}

	if info.NeedsEncode() {
		// 需要真正转码：限制最长边 1920，CRF 23 是画质/体积的平衡点，
		// veryfast 预设让转码速度接近实时，小团队够用。
		args = append(args,
			"-c:v", "libx264",
			"-preset", "veryfast",
			"-crf", "23",
			"-pix_fmt", "yuv420p",
			"-vf", "scale='min(1920,iw)':-2",
			"-c:a", "aac",
			"-b:a", "128k",
		)
		if !info.HasAudio {
			args = append(args, "-an")
		}
	} else {
		// 已经是 H.264/AAC，只重封装不重编码，通常几秒完成
		args = append(args, "-c", "copy")
	}

	args = append(args, "-movflags", "+faststart", "-f", "mp4", tmpOut)

	start := time.Now()
	if err := runFFmpeg(ctx, args...); err != nil {
		os.Remove(tmpOut)
		return err
	}
	if err := os.Rename(tmpOut, outPath); err != nil {
		os.Remove(tmpOut)
		return fmt.Errorf("重命名输出文件失败: %w", err)
	}

	finalInfo, err := media.Probe(outPath)
	if err != nil {
		return err
	}
	var size int64
	if st, err := os.Stat(outPath); err == nil {
		size = st.Size()
	}

	poster := w.makePoster(ctx, lesson.ID, outPath, finalInfo.Duration)

	if err := w.Store.MarkLessonReady(lesson.ID, outName, poster, finalInfo.Duration, size); err != nil {
		return err
	}

	// 源文件已经没用了，删掉省磁盘
	if src != outPath {
		os.Remove(src)
	}

	w.Log.Printf("[转码] 完成 #%d 用时 %.1fs 大小 %.1fMB",
		lesson.ID, time.Since(start).Seconds(), float64(size)/1024/1024)
	return nil
}

func (w *Worker) makePoster(ctx context.Context, lessonID int64, videoPath string, duration float64) string {
	seek := 3.0
	if duration > 0 && duration < 6 {
		seek = duration / 2
	}
	name := fmt.Sprintf("%d.jpg", lessonID)
	dst := filepath.Join(w.PosterDir, name)

	args := []string{
		"-hide_banner", "-loglevel", "error", "-y",
		"-ss", fmt.Sprintf("%.2f", seek),
		"-i", videoPath,
		"-vframes", "1",
		"-vf", "scale=640:-2",
		"-q:v", "4",
		dst,
	}
	if err := runFFmpeg(ctx, args...); err != nil {
		w.Log.Printf("[转码] 生成封面失败 #%d: %v", lessonID, err)
		return ""
	}
	return name
}

// adoptAsIs 直接把源文件接管为可播放文件，不做任何复制或转码。
// 只生成一张封面，然后标记完成。
func (w *Worker) adoptAsIs(ctx context.Context, lesson *store.Lesson, src, outName, outPath string) error {
	start := time.Now()

	if err := os.Rename(src, outPath); err != nil {
		return fmt.Errorf("重命名源文件失败: %w", err)
	}

	finalInfo, err := media.Probe(outPath)
	if err != nil {
		return err
	}

	var size int64
	if st, err := os.Stat(outPath); err == nil {
		size = st.Size()
	}

	poster := w.makePoster(ctx, lesson.ID, outPath, finalInfo.Duration)

	if err := w.Store.MarkLessonReady(lesson.ID, outName, poster, finalInfo.Duration, size); err != nil {
		return err
	}

	w.Log.Printf("[转码] #%d 源文件已可直接播放，跳过转码（%.1fs）",
		lesson.ID, time.Since(start).Seconds())
	return nil
}

// isFaststart 判断 MP4 的索引（moov）是否排在数据（mdat）之前。
//
// 只有索引在前，浏览器才能边下边播、拖进度条立刻响应；
// 索引在末尾的话必须把整个文件下载完才能开始，而且每次 seek 都要重新拉。
// 很多剪辑软件导出的 MP4 默认就是索引在末尾，这类文件必须重封装。
func isFaststart(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()

	var offset int64
	seenMdat := false

	// 顶层的 atom 一般不超过十几个，16 次足够找到 moov 或 mdat
	for i := 0; i < 16; i++ {
		var hdr [8]byte
		if _, err := f.ReadAt(hdr[:], offset); err != nil {
			break
		}

		size := int64(binary.BigEndian.Uint32(hdr[:4]))
		atom := string(hdr[4:8])

		switch atom {
		case "moov":
			// moov 出现在 mdat 之前，才是 faststart
			return !seenMdat
		case "mdat":
			seenMdat = true
		}

		// size 为 1 表示真正的长度在随后的 8 字节里
		if size == 1 {
			var ext [8]byte
			if _, err := f.ReadAt(ext[:], offset+8); err != nil {
				break
			}
			size = int64(binary.BigEndian.Uint64(ext[:]))
		}
		if size < 8 {
			break
		}
		offset += size
	}
	return false
}

func runFFmpeg(ctx context.Context, args ...string) error {
	cmd := exec.CommandContext(ctx, media.FFmpegPath, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		if len(msg) > 500 {
			msg = msg[len(msg)-500:]
		}
		return fmt.Errorf("ffmpeg 失败: %s", msg)
	}
	return nil
}
