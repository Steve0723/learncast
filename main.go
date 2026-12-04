package main

import (
	"context"
	"embed"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/Steve0723/learncast/internal/fetch"
	"github.com/Steve0723/learncast/internal/media"
	"github.com/Steve0723/learncast/internal/server"
	"github.com/Steve0723/learncast/internal/store"
	"github.com/Steve0723/learncast/internal/transcode"
)

//go:embed all:web
var webFS embed.FS

func main() {
	addr := flag.String("addr", ":8080", "监听地址，例如 :8080 或 127.0.0.1:9000")
	dataDir := flag.String("data", "data", "数据目录（数据库与视频存放位置）")
	flag.Parse()

	logger := log.New(os.Stdout, "", log.LstdFlags)

	absData, err := filepath.Abs(*dataDir)
	if err != nil {
		logger.Fatalf("解析数据目录失败: %v", err)
	}
	videoDir := filepath.Join(absData, "videos")
	posterDir := filepath.Join(absData, "posters")
	for _, d := range []string{videoDir, posterDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			logger.Fatalf("创建目录 %s 失败: %v", d, err)
		}
	}
	// 清理上次异常退出遗留的临时上传文件
	os.RemoveAll(filepath.Join(videoDir, ".tmp"))

	st, err := store.Open(filepath.Join(absData, "app.db"))
	if err != nil {
		logger.Fatalf("初始化数据库失败: %v", err)
	}
	defer st.Close()

	if err := media.Locate(); err != nil {
		logger.Printf("⚠  %v", err)
		logger.Printf("⚠  视频上传后会一直停在「排队中」，请安装 FFmpeg 后重启。")
		logger.Printf("   Windows: winget install Gyan.FFmpeg     macOS: brew install ffmpeg")
	} else {
		logger.Printf("FFmpeg: %s", media.FFmpegPath)
	}

	if n, err := st.CountUsers(); err == nil && n == 0 {
		if _, err := st.CreateUser("admin@local", "admin123", "admin"); err != nil {
			logger.Printf("创建初始管理员失败: %v", err)
		} else {
			logger.Printf("已创建初始管理员账号 →  admin@local / admin123   （请登录后立即修改密码）")
		}
	}

	srv, err := server.New(st, webFS, videoDir, posterDir, logger)
	if err != nil {
		logger.Fatalf("加载页面模板失败: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	worker := transcode.New(st, videoDir, posterDir, logger)
	go worker.Run(ctx)

	// 从网盘 / 直链把视频拉到本地，完成后自动交给上面的转码 worker
	fetcher := fetch.New(st, videoDir, logger)
	go fetcher.Run(ctx)

	// 让页面能中断正在下载的任务（暂停功能）
	srv.Fetcher = fetcher

	httpServer := &http.Server{
		Addr:              *addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 20 * time.Second,
		// 上传大文件可能持续很久，不设 WriteTimeout 以免长传被掐断
	}

	go func() {
		logger.Printf("LearnCast 已启动 → http://localhost%s", *addr)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Fatalf("服务启动失败: %v", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop

	logger.Println("正在关闭...")
	cancel()
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()
	httpServer.Shutdown(shutdownCtx)
	logger.Println("已退出")
}
