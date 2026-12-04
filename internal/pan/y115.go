package pan

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const y115UA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 " +
	"(KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"

type Y115 struct {
	Cookie string
}

func (y *Y115) Key() string   { return "115" }
func (y *Y115) Label() string { return "115 网盘" }

func (y *Y115) do(ctx context.Context, method, rawURL string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Cookie", y.Cookie)
	req.Header.Set("Referer", "https://115.com/")
	req.Header.Set("User-Agent", y115UA)
	req.Header.Set("Accept", "application/json, text/javascript, */*; q=0.01")
	req.Header.Set("X-Requested-With", "XMLHttpRequest")

	client := &http.Client{Timeout: 25 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("连接 115 失败: %w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, ErrAuthExpired
	}
	return raw, nil
}

func (y *Y115) Test(ctx context.Context) error {
	_, err := y.List(ctx, "")
	return err
}

// DownloadHeaders 115 的 CDN 同样要求 Cookie 和 Referer。
func (y *Y115) DownloadHeaders(ctx context.Context) (map[string]string, error) {
	return map[string]string{
		"Cookie":  y.Cookie,
		"Referer": "https://115.com/",
	}, nil
}

// List 接收 cid 链（形如 0/cid1/cid2），115 接口只认最后一段的 cid。
func (y *Y115) List(ctx context.Context, pathChain string) ([]Entry, error) {
	chain := strings.Trim(pathChain, "/")
	if chain == "" {
		chain = "0"
	}
	dirID := lastSegment(chain)
	if dirID == "" {
		dirID = "0"
	}

	api := fmt.Sprintf(
		"https://webapi.115.com/files?aid=1&cid=%s&o=user_ptime&asc=0&offset=0&limit=200&show_dir=1",
		url.QueryEscape(dirID),
	)

	raw, err := y.do(ctx, http.MethodGet, api)
	if err != nil {
		return nil, err
	}

	var payload struct {
		State bool   `json:"state"`
		Error string `json:"error"`
		Data  []struct {
			CID   string `json:"cid"`
			FID   string `json:"fid"`
			Name  string `json:"n"`
			Size  int64  `json:"s"`
			PC    string `json:"pc"`
			IsDir int    `json:"isdir"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, fmt.Errorf("115 返回了非预期内容，Cookie 可能已失效")
	}
	if !payload.State {
		if payload.Error != "" {
			if strings.Contains(payload.Error, "登录") {
				return nil, ErrAuthExpired
			}
			return nil, fmt.Errorf("115 接口返回：%s", payload.Error)
		}
		return nil, ErrAuthExpired
	}

	out := make([]Entry, 0, len(payload.Data))
	for _, f := range payload.Data {
		isDir := f.IsDir == 1
		id := f.FID
		if isDir {
			id = f.CID
		}
		out = append(out, Entry{
			ID:       id,
			Path:     chain + "/" + id,
			Name:     f.Name,
			IsDir:    isDir,
			Size:     f.Size,
			PickCode: f.PC,
		})
	}
	sortDirsFirst(out)
	return out, nil
}

func (y *Y115) Resolve(ctx context.Context, e Entry) (string, error) {
	if e.PickCode == "" {
		return "", fmt.Errorf("缺少 pickcode，无法获取 115 下载地址")
	}
	api := "https://webapi.115.com/files/download?pickcode=" + url.QueryEscape(e.PickCode)

	raw, err := y.do(ctx, http.MethodPost, api)
	if err != nil {
		return "", err
	}

	var payload struct {
		State   bool   `json:"state"`
		Error   string `json:"error"`
		FileURL string `json:"file_url"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return "", fmt.Errorf("解析 115 下载地址失败")
	}
	if !payload.State || payload.FileURL == "" {
		msg := payload.Error
		if msg == "" {
			msg = "没有返回下载地址"
		}
		return "", fmt.Errorf("115 拒绝提供下载地址：%s（非会员账号可能被限制）", msg)
	}
	return payload.FileURL, nil
}
