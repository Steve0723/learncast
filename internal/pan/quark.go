package pan

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// 夸克网页端对 UA 有校验，用官方客户端的 UA 最稳
const quarkUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 " +
	"(KHTML, like Gecko) quark-cloud-drive/2.5.20 Chrome/100.0.4896.160 " +
	"Electron/18.3.5.4-b478491100 Safari/537.36 Channel/pckk_other_ch"

type Quark struct {
	Cookie string
}

func (q *Quark) Key() string   { return "quark" }
func (q *Quark) Label() string { return "夸克网盘" }

type quarkResp struct {
	Status  int             `json:"status"`
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

func (q *Quark) do(ctx context.Context, method, rawURL string, body any) (json.RawMessage, error) {
	var reader io.Reader
	if body != nil {
		buf, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(buf)
	}

	req, err := http.NewRequestWithContext(ctx, method, rawURL, reader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Cookie", q.Cookie)
	req.Header.Set("Referer", "https://pan.quark.cn/")
	req.Header.Set("Origin", "https://pan.quark.cn")
	req.Header.Set("User-Agent", quarkUA)
	req.Header.Set("Accept", "application/json, text/plain, */*")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	client := &http.Client{Timeout: 25 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("连接夸克失败: %w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}

	var parsed quarkResp
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("夸克返回了非预期内容（HTTP %d），Cookie 可能已失效", resp.StatusCode)
	}

	if parsed.Status != 200 && parsed.Code != 0 {
		msg := strings.TrimSpace(parsed.Message)
		if msg == "" {
			msg = fmt.Sprintf("状态码 %d", parsed.Status)
		}
		if strings.Contains(strings.ToLower(msg), "login") ||
			strings.Contains(msg, "登录") || parsed.Status == 401 {
			return nil, ErrAuthExpired
		}
		return nil, fmt.Errorf("夸克接口返回：%s", msg)
	}

	return parsed.Data, nil
}

func (q *Quark) Test(ctx context.Context) error {
	_, err := q.List(ctx, "")
	return err
}

// DownloadHeaders 夸克的 CDN 直链会校验 Cookie 和 Referer，
// 只带 UA 的话经常直接 403。
func (q *Quark) DownloadHeaders(ctx context.Context) (map[string]string, error) {
	return map[string]string{
		"Cookie":  q.Cookie,
		"Referer": "https://pan.quark.cn/",
	}, nil
}

// List 接收的是 fid 链（形如 0/fid1/fid2），夸克接口只认最后一段的 fid。
func (q *Quark) List(ctx context.Context, pathChain string) ([]Entry, error) {
	chain := strings.Trim(pathChain, "/")
	if chain == "" {
		chain = "0"
	}
	dirID := lastSegment(chain)
	if dirID == "" {
		dirID = "0"
	}

	api := fmt.Sprintf(
		"https://drive.quark.cn/1/clouddrive/file/sort?pr=ucpro&fr=pc&uc_param_str="+
			"&pdir_fid=%s&_page=1&_size=200&_fetch_total=1&_sort=file_type:asc,updated_at:desc",
		url.QueryEscape(dirID),
	)

	data, err := q.do(ctx, http.MethodGet, api, nil)
	if err != nil {
		return nil, err
	}

	var payload struct {
		List []struct {
			Fid      string `json:"fid"`
			FileName string `json:"file_name"`
			Dir      bool   `json:"dir"`
			Size     int64  `json:"size"`
		} `json:"list"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, fmt.Errorf("解析夸克文件列表失败: %w", err)
	}

	out := make([]Entry, 0, len(payload.List))
	for _, f := range payload.List {
		out = append(out, Entry{
			ID:    f.Fid,
			Path:  chain + "/" + f.Fid,
			Name:  f.FileName,
			IsDir: f.Dir,
			Size:  f.Size,
		})
	}
	// 目录排在前面
	sortDirsFirst(out)
	return out, nil
}

func (q *Quark) Resolve(ctx context.Context, e Entry) (string, error) {
	api := "https://drive.quark.cn/1/clouddrive/file/download?pr=ucpro&fr=pc&uc_param_str="
	data, err := q.do(ctx, http.MethodPost, api, map[string]any{
		"fids": []string{e.ID},
	})
	if err != nil {
		return "", err
	}

	var payload []struct {
		DownloadURL string `json:"download_url"`
		FileName    string `json:"file_name"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return "", fmt.Errorf("解析夸克下载地址失败: %w", err)
	}
	if len(payload) == 0 || payload[0].DownloadURL == "" {
		return "", fmt.Errorf("夸克没有返回下载地址，可能该文件需要会员或已被限制")
	}
	return payload[0].DownloadURL, nil
}
