package media

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

type Info struct {
	Duration   float64
	VideoCodec string
	AudioCodec string
	Width      int
	Height     int
	HasVideo   bool
	HasAudio   bool
	// ffprobe 的 format_name，形如 "mov,mp4,m4a,3gp,3g2,mj2"
	FormatName string
}

type ffprobeOutput struct {
	Streams []struct {
		CodecType string `json:"codec_type"`
		CodecName string `json:"codec_name"`
		Width     int    `json:"width"`
		Height    int    `json:"height"`
	} `json:"streams"`
	Format struct {
		Duration   string `json:"duration"`
		FormatName string `json:"format_name"`
	} `json:"format"`
}

var (
	FFmpegPath  string
	FFprobePath string
)

// Locate 依次在 PATH、项目 bin 目录和常见安装位置查找 ffmpeg / ffprobe。
func Locate() error {
	if p, err := exec.LookPath(exeName("ffmpeg")); err == nil {
		FFmpegPath = p
	} else if p = searchCommonDirs("ffmpeg"); p != "" {
		FFmpegPath = p
	}

	if p, err := exec.LookPath(exeName("ffprobe")); err == nil {
		FFprobePath = p
	} else if p = searchCommonDirs("ffprobe"); p != "" {
		FFprobePath = p
	}

	if FFmpegPath == "" || FFprobePath == "" {
		return errors.New("未找到 ffmpeg/ffprobe，请先安装并加入 PATH")
	}
	return nil
}

func exeName(base string) string {
	if runtime.GOOS == "windows" {
		return base + ".exe"
	}
	return base
}

func searchCommonDirs(base string) string {
	name := exeName(base)
	candidates := []string{
		filepath.Join("bin", name),
		filepath.Join("ffmpeg", "bin", name),
		"/usr/local/bin/" + base,
		"/opt/homebrew/bin/" + base,
	}
	if runtime.GOOS == "windows" {
		candidates = append(candidates,
			`C:\ffmpeg\bin\`+name,
			`C:\Program Files\ffmpeg\bin\`+name,
		)
	}
	for _, c := range candidates {
		if abs, err := filepath.Abs(c); err == nil {
			if st, err := os.Stat(abs); err == nil && !st.IsDir() {
				return abs
			}
		}
	}
	return ""
}

// Probe 读取时长与编解码信息，用于决定能否免转码直接重封装。
func Probe(path string) (*Info, error) {
	cmd := exec.Command(FFprobePath,
		"-v", "quiet",
		"-print_format", "json",
		"-show_format", "-show_streams",
		path,
	)
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("ffprobe 失败: %v %s", err, truncate(errBuf.String(), 300))
	}

	var raw ffprobeOutput
	if err := json.Unmarshal(out.Bytes(), &raw); err != nil {
		return nil, fmt.Errorf("解析 ffprobe 输出失败: %w", err)
	}

	info := &Info{FormatName: raw.Format.FormatName}
	if d, err := strconv.ParseFloat(raw.Format.Duration, 64); err == nil {
		info.Duration = d
	}
	for _, st := range raw.Streams {
		switch st.CodecType {
		case "video":
			if !info.HasVideo {
				info.HasVideo = true
				info.VideoCodec = st.CodecName
				info.Width = st.Width
				info.Height = st.Height
			}
		case "audio":
			if !info.HasAudio {
				info.HasAudio = true
				info.AudioCodec = st.CodecName
			}
		}
	}
	if !info.HasVideo {
		return nil, errors.New("文件中没有视频流")
	}
	return info, nil
}

// NeedsEncode 判断是否必须重新编码。已是 H.264 + AAC 的 MP4
// 只需重封装（-c copy），几秒钟就能完成，不必吃满 CPU 转一遍。
func (i *Info) NeedsEncode() bool {
	if i.VideoCodec != "h264" {
		return true
	}
	if i.HasAudio && i.AudioCodec != "aac" {
		return true
	}
	return false
}

// IsMP4 判断容器是否属于浏览器能直接播的 MP4/MOV 家族。
// 光看扩展名不可靠 —— .mp4 里也可能装 H.265 或 AC3 音轨。
func (i *Info) IsMP4() bool {
	return strings.Contains(i.FormatName, "mp4") || strings.Contains(i.FormatName, "mov")
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
