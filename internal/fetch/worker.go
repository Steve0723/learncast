package fetch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Steve0723/learncast/internal/pan"
	"github.com/Steve0723/learncast/internal/store"
)

// Worker 从网盘 / 直链把视频拉到本地。
//
// 不绑定任何一家网盘的私有 API —— 只认一个能 HTTP 下载的 URL。
// 夸克、115、百度这些没有公开接口的网盘，用 alist/OpenList 挂载后
// 会得到标准的直链，本站就能直接拉取。
type Worker struct {
	Store    *store.Store
	VideoDir string
	Interval time.Duration
	Log      *log.Logger
	Client   *http.Client

	// 正在下载的任务 → 取消函数，供 Pause 中断
	mu      sync.Mutex
	running map[int64]context.CancelFunc
}

func New(st *store.Store, videoDir string, logger *log.Logger) *Worker {
	return &Worker{
		Store:    st,
		VideoDir: videoDir,
		Interval: 2 * time.Second,
		Log:      logger,
		running:  make(map[int64]context.CancelFunc),
		Client: &http.Client{
			// 不设整体 Timeout：大文件下载可能持续几十分钟，
			// 只在等待响应头时超时，避免卡死在无响应的服务器上。
			Transport: &http.Transport{
				Proxy:                 http.ProxyFromEnvironment,
				ResponseHeaderTimeout: 30 * time.Second,
				IdleConnTimeout:       90 * time.Second,
				MaxIdleConnsPerHost:   4,
			},
			// OpenList 用 302 重定向模式时，/d/ 会跳到网盘 CDN。
			// Go 默认在跨域重定向时剥掉 Authorization 和 Cookie，
			// 结果 CDN 收到一个裸请求直接 403。这里手动补回去。
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 10 {
					return errors.New("重定向次数过多")
				}
				if len(via) == 0 {
					return nil
				}
				for _, key := range []string{"Authorization", "Cookie", "Referer"} {
					if v := via[0].Header.Get(key); v != "" {
						req.Header.Set(key, v)
					}
				}
				return nil
			},
		},
	}
}

func (w *Worker) Run(ctx context.Context) {
	if n, err := w.Store.RequeueStuckDownloads(); err == nil && n > 0 {
		w.Log.Printf("[下载] 重新入队 %d 个中断任务", n)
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
					w.Log.Printf("[下载] 错误: %v", err)
				}
				if !done {
					break
				}
			}
		}
	}
}

func (w *Worker) step(ctx context.Context) (bool, error) {
	lesson, err := w.Store.ClaimQueuedDownload()
	if err != nil {
		return false, err
	}
	if lesson == nil {
		return false, nil
	}

	// 给每个任务单独一个可取消的 context，暂停时从这里中断
	taskCtx, cancel := context.WithCancel(ctx)
	w.mu.Lock()
	w.running[lesson.ID] = cancel
	w.mu.Unlock()

	defer func() {
		w.mu.Lock()
		delete(w.running, lesson.ID)
		w.mu.Unlock()
		cancel()
	}()

	if err := w.Fetch(taskCtx, lesson); err != nil {
		// 用户主动暂停，不是失败，别标红
		if taskCtx.Err() == context.Canceled {
			w.Log.Printf("[下载] #%d 已暂停，已下载的部分保留", lesson.ID)
			if e := w.Store.MarkLessonPaused(lesson.ID); e != nil {
				w.Log.Printf("[下载] 写入暂停状态出错: %v", e)
			}
			return true, nil
		}
		w.Log.Printf("[下载] 第 %d 节失败: %v", lesson.ID, err)
		if e := w.Store.MarkLessonFailed(lesson.ID, err.Error()); e != nil {
			w.Log.Printf("[下载] 写入失败状态出错: %v", e)
		}
		return true, nil
	}
	return true, nil
}

// Pause 中断正在下载的任务。已下载的字节留在 .part 里，恢复后接着下。
// 返回 false 表示这个任务当前不在下载中（可能还在排队）。
func (w *Worker) Pause(id int64) bool {
	w.mu.Lock()
	cancel, ok := w.running[id]
	w.mu.Unlock()
	if ok {
		cancel()
	}
	return ok
}

// resolveTarget 决定这次要下载的真实地址，以及拉取它需要的请求头。
//
// 网盘来源的任务不存直链，只存"哪个网盘的哪个文件"，
// 下载前现换一次 —— 网盘直链通常几小时就过期，存下来没意义。
// 顺便把该网盘要求的认证头取出来，否则裸请求容易吃 403。
func (w *Worker) resolveTarget(ctx context.Context, lesson *store.Lesson) (string, map[string]string, error) {
	if lesson.SourceProvider == "" || lesson.SourceFileID == "" {
		return strings.TrimSpace(lesson.RemoteURL), nil, nil
	}

	cookie, err := w.Store.PanCookie(lesson.SourceProvider)
	if err != nil {
		return "", nil, fmt.Errorf("网盘 Cookie 不存在，请到「网盘」页面重新设置")
	}

	provider, err := pan.New(lesson.SourceProvider, cookie)
	if err != nil {
		return "", nil, err
	}

	entry := pan.Entry{
		ID:       lesson.SourceFileID,
		Name:     lesson.Title,
		PickCode: lesson.SourcePickCode,
	}

	w.Log.Printf("[下载] 向 %s 换取直链 #%d %q", provider.Label(), lesson.ID, lesson.Title)

	target, err := provider.Resolve(ctx, entry)
	if err != nil {
		return "", nil, err
	}

	headers, herr := provider.DownloadHeaders(ctx)
	if herr != nil {
		w.Log.Printf("[下载] 获取请求头失败 #%d: %v（继续尝试裸请求）", lesson.ID, herr)
		headers = nil
	}
	return target, headers, nil
}

// Fetch 把远端文件流式拉到本地。先写到 .part 临时文件，
// 完整下完才改名，这样中途失败不会留下一个"看起来完整"的坏文件。
func (w *Worker) Fetch(ctx context.Context, lesson *store.Lesson) error {
	target, extraHeaders, err := w.resolveTarget(ctx, lesson)
	if err != nil {
		return err
	}
	if target == "" {
		return errors.New("缺少下载地址")
	}

	u, err := url.Parse(target)
	if err != nil {
		return fmt.Errorf("下载地址格式有误: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("只支持 http/https 地址，当前是 %q", u.Scheme)
	}

	partPath := filepath.Join(w.VideoDir, fmt.Sprintf("%d_src.part", lesson.ID))

	// 断点续传：上次下了一半的文件继续下，不用从头开始
	var offset int64
	if st, err := os.Stat(partPath); err == nil {
		offset = st.Size()
	}

	// 全新下载且文件够大时，走多连接并发。
	// 海外服务器到国内网盘的单条连接常被限速，多连接能叠出带宽。
	if offset == 0 {
		if size, ok := w.probeSize(ctx, target, extraHeaders); ok && size >= multiPartThreshold {
			w.Log.Printf("[下载] #%d 大小 %.1fMB，启用 %d 连接并发下载",
				lesson.ID, float64(size)/1024/1024, multiPartConns)
			if err := w.downloadMultipart(ctx, lesson, target, extraHeaders, size, partPath); err == nil {
				return w.finishDownload(lesson, partPath, target, nil, size)
			} else {
				w.Log.Printf("[下载] 并发下载失败，回退单连接: %v", err)
				os.Remove(partPath)
			}
		}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return err
	}
	// 部分网盘和 alist 对 UA 有要求，给一个常见的浏览器 UA
	req.Header.Set("User-Agent", downloadUA)
	req.Header.Set("Accept", "*/*")
	// 网盘要求的认证头 / Referer，缺了会被 403
	for k, v := range extraHeaders {
		req.Header.Set(k, v)
	}
	if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}

	w.Log.Printf("[下载] 开始 #%d %q", lesson.ID, lesson.Title)
	// 只打 scheme://host/path，不打印 query 里的签名，避免日志泄露
	w.Log.Printf("[下载] 实际请求 %s", redactURL(target))

	resp, err := w.Client.Do(req)
	if err != nil {
		return fmt.Errorf("连接失败: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable && offset > 0 {
		// 本地残留文件比远端还大，说明是脏数据，丢掉重来
		os.Remove(partPath)
		offset = 0
		return fmt.Errorf("断点数据异常，已重置，请重试")
	}
	if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusUnauthorized {
		// 把响应体前几百字节带出来，OpenList / Nginx / Cloudflare
		// 的拒绝理由通常就写在这里，比只看状态码有用得多
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		detail := strings.TrimSpace(string(body))
		if detail == "" {
			detail = "响应体为空"
		}

		hint := ""
		lower := strings.ToLower(detail)
		if strings.Contains(lower, "signature") || strings.Contains(lower, "sign") {
			hint = "。网盘 CDN 的签名校验没通过。这类 CDN（如 115）除了直链，还要求一个" +
				"按路径换取的专属 Cookie，只有 OpenList 内部才能正确生成。" +
				"请到 OpenList 存储设置里打开「网页代理」，让 OpenList 自己转发文件流，" +
				"而不是 302 跳转到 CDN"
		} else if strings.Contains(lower, "cloudflare") || strings.Contains(lower, "attention required") {
			hint = "。看起来是 Cloudflare 拦截了请求，检查 OpenList 前面是否套了 CF 防护"
		}
		return fmt.Errorf("服务器返回 %s。返回内容：%s%s", resp.Status, detail, hint)
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		return fmt.Errorf("服务器返回 %s", resp.Status)
	}
	// 服务器不支持续传时，只能从头写
	if offset > 0 && resp.StatusCode != http.StatusPartialContent {
		offset = 0
	}

	total := resp.ContentLength
	if total > 0 && resp.StatusCode == http.StatusPartialContent {
		total += offset
	}
	w.Store.UpdateDownloadProgress(lesson.ID, offset, total)

	flag := os.O_CREATE | os.O_WRONLY
	if offset == 0 {
		flag |= os.O_TRUNC
	}
	dst, err := os.OpenFile(partPath, flag, 0o644)
	if err != nil {
		return fmt.Errorf("创建临时文件失败: %w", err)
	}
	if offset > 0 {
		if _, err := dst.Seek(offset, io.SeekStart); err != nil {
			dst.Close()
			return err
		}
	}

	written, copyErr := w.copyWithProgress(ctx, dst, resp.Body, lesson.ID, offset, total)
	closeErr := dst.Close()

	if copyErr != nil {
		// 保留 .part 文件，下次可以从断点继续
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	if written == 0 {
		os.Remove(partPath)
		return errors.New("下载内容为空")
	}

	ext := guessExt(target, resp.Header, lesson.SourceName)
	finalName := fmt.Sprintf("%d_src%s", lesson.ID, ext)
	finalPath := filepath.Join(w.VideoDir, finalName)

	if err := os.Rename(partPath, finalPath); err != nil {
		return fmt.Errorf("保存文件失败: %w", err)
	}

	// 交给转码队列
	if err := w.Store.SetLessonSource(lesson.ID, finalName, written); err != nil {
		return err
	}

	w.Log.Printf("[下载] 完成 #%d 共 %.1fMB，已加入转码队列",
		lesson.ID, float64(written)/1024/1024)
	return nil
}

// finishDownload 把临时文件改名成正式文件，并交给转码队列。
func (w *Worker) finishDownload(lesson *store.Lesson, partPath, target string, hdr http.Header, written int64) error {
	ext := guessExt(target, hdr, lesson.SourceName)
	finalName := fmt.Sprintf("%d_src%s", lesson.ID, ext)
	finalPath := filepath.Join(w.VideoDir, finalName)

	if err := os.Rename(partPath, finalPath); err != nil {
		return fmt.Errorf("保存文件失败: %w", err)
	}
	if err := w.Store.SetLessonSource(lesson.ID, finalName, written); err != nil {
		return err
	}
	w.Log.Printf("[下载] 完成 #%d 共 %.1fMB，已加入转码队列",
		lesson.ID, float64(written)/1024/1024)
	return nil
}

// probeSize 用 Range: bytes=0-0 探出文件总大小。
// 拿不到或者服务端不支持 Range 就返回 false，调用方回退单连接。
func (w *Worker) probeSize(ctx context.Context, target string, headers map[string]string) (int64, bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return 0, false
	}
	req.Header.Set("User-Agent", downloadUA)
	req.Header.Set("Range", "bytes=0-0")
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	resp, err := w.Client.Do(req)
	if err != nil {
		return 0, false
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))

	if resp.StatusCode != http.StatusPartialContent {
		return 0, false
	}
	// Content-Range: bytes 0-0/123456
	cr := resp.Header.Get("Content-Range")
	slash := strings.LastIndex(cr, "/")
	if slash < 0 {
		return 0, false
	}
	size, err := strconv.ParseInt(strings.TrimSpace(cr[slash+1:]), 10, 64)
	if err != nil || size <= 0 {
		return 0, false
	}
	return size, true
}

// downloadMultipart 把文件切成若干段并发拉取，各自写到目标文件的不同偏移。
// 任一分片失败就整体失败，由调用方回退到单连接。
func (w *Worker) downloadMultipart(
	ctx context.Context, lesson *store.Lesson, target string,
	headers map[string]string, size int64, dstPath string,
) error {
	f, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()

	// 先占位，保证并发写入的偏移都合法
	if err := f.Truncate(size); err != nil {
		return err
	}

	conns := multiPartConns
	partSize := (size + int64(conns) - 1) / int64(conns)

	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		errs []error
		done int64
	)

	for i := 0; i < conns; i++ {
		start := int64(i) * partSize
		if start >= size {
			break
		}
		end := start + partSize - 1
		if end >= size {
			end = size - 1
		}

		wg.Add(1)
		go func(start, end int64) {
			defer wg.Done()
			err := w.downloadRange(ctx, target, headers, start, end, f, &mu, &done, lesson.ID, size)
			if err != nil {
				mu.Lock()
				errs = append(errs, fmt.Errorf("分片 %d-%d: %w", start, end, err))
				mu.Unlock()
			}
		}(start, end)
	}

	wg.Wait()

	if len(errs) > 0 {
		return fmt.Errorf("%d/%d 个分片失败，首个错误：%w", len(errs), conns, errs[0])
	}
	return nil
}

// downloadRange 拉取一个字节区间并写入文件的对应偏移。
func (w *Worker) downloadRange(
	ctx context.Context, target string, headers map[string]string,
	start, end int64, f *os.File, mu *sync.Mutex, done *int64,
	lessonID, total int64,
) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", downloadUA)
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, end))
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	resp, err := w.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusPartialContent && resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
		return fmt.Errorf("返回 %s: %s", resp.Status, strings.TrimSpace(string(body)))
	}

	buf := make([]byte, 128*1024)
	offset := start
	lastReport := time.Now()

	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			mu.Lock()
			_, werr := f.WriteAt(buf[:n], offset)
			offset += int64(n)
			*done += int64(n)
			cur := *done
			mu.Unlock()

			if werr != nil {
				return fmt.Errorf("写入失败: %w", werr)
			}
			// 每秒汇报一次总进度，别把数据库写爆
			if time.Since(lastReport) >= time.Second {
				w.Store.UpdateDownloadProgress(lessonID, cur, total)
				lastReport = time.Now()
			}
		}
		if readErr == io.EOF {
			return nil
		}
		if readErr != nil {
			return readErr
		}
	}
}

// copyWithProgress 边下载边写盘，并定期把进度写进数据库供前端轮询。
func (w *Worker) copyWithProgress(
	ctx context.Context, dst io.Writer, src io.Reader,
	lessonID, offset, total int64,
) (int64, error) {
	buf := make([]byte, 256*1024)
	var written int64
	lastReport := time.Now()
	lastBytes := int64(0)

	for {
		if ctx.Err() != nil {
			return written, ctx.Err()
		}
		n, readErr := src.Read(buf)
		if n > 0 {
			if _, werr := dst.Write(buf[:n]); werr != nil {
				return written, fmt.Errorf("写入失败: %w", werr)
			}
			written += int64(n)

			// 每 2 秒或每 8MB 更新一次进度，避免高频写库
			if time.Since(lastReport) > 2*time.Second || written-lastBytes > 8<<20 {
				w.Store.UpdateDownloadProgress(lessonID, offset+written, total)
				lastReport = time.Now()
				lastBytes = written
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			return written, fmt.Errorf("读取中断: %w", readErr)
		}
	}

	w.Store.UpdateDownloadProgress(lessonID, offset+written, total)
	return written, nil
}

// redactURL 去掉 query 和 fragment，只留 scheme://host/path。
// 直链里的 sign/token 属于凭据，不该进日志。
func redactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "(无法解析的地址)"
	}
	return u.Scheme + "://" + u.Host + u.Path
}

const (
	// 超过这个大小才值得分片：小文件多连接的开销比收益大
	multiPartThreshold = 16 << 20
	// 并发连接数。海外到国内网盘单连接常被限到几百 KB/s，
	// 6 条连接通常能叠出几倍带宽；再多容易被 CDN 判成异常。
	multiPartConns = 6
	// 下载时统一使用的 UA，部分网盘会校验
	downloadUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Safari/537.36"
)

var mimeExt = map[string]string{
	"video/mp4":                ".mp4",
	"video/x-matroska":         ".mkv",
	"video/webm":               ".webm",
	"video/quicktime":          ".mov",
	"video/x-msvideo":          ".avi",
	"video/x-flv":              ".flv",
	"video/mp2t":               ".ts",
	"application/octet-stream": "",
}

var knownExt = map[string]bool{
	".mp4": true, ".m4v": true, ".mkv": true, ".mov": true,
	".avi": true, ".webm": true, ".flv": true, ".wmv": true,
	".ts": true, ".mpg": true, ".mpeg": true, ".m2ts": true,
}

// guessExt 依次从 URL 路径、Content-Disposition、Content-Type 推断扩展名。
func guessExt(rawURL string, header http.Header, sourceName string) string {
	candidates := []string{}

	if u, err := url.Parse(rawURL); err == nil {
		candidates = append(candidates, u.Path)
	}
	if cd := header.Get("Content-Disposition"); cd != "" {
		candidates = append(candidates, cd)
	}
	candidates = append(candidates, sourceName)

	for _, c := range candidates {
		ext := strings.ToLower(filepath.Ext(strings.TrimSpace(strings.Trim(c, `"'`))))
		if knownExt[ext] {
			return ext
		}
	}

	if ext, ok := mimeExt[strings.ToLower(strings.TrimSpace(
		strings.Split(header.Get("Content-Type"), ";")[0]))]; ok && ext != "" {
		return ext
	}
	return ".mp4"
}
