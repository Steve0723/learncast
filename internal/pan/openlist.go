package pan

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"
	"time"
)

// OpenList 对接自建 OpenList / alist 服务。
//
// 它把各种网盘统一成一套文件系统，所以挂载好之后
// 站内就能像浏览本地目录一样整目录批量导入。
type OpenList struct {
	BaseURL  string
	Username string
	Password string
	token    string
}

// OpenListConfig 是存在数据库里的凭证格式
type OpenListConfig struct {
	URL      string `json:"url"`
	Username string `json:"username"`
	Password string `json:"password"`
}

func newOpenList(raw string) (*OpenList, error) {
	var cfg OpenListConfig
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return nil, errors.New("OpenList 配置格式有误")
	}
	if strings.TrimSpace(cfg.URL) == "" {
		return nil, errors.New("请填写 OpenList 地址")
	}
	return &OpenList{
		BaseURL:  strings.TrimRight(strings.TrimSpace(cfg.URL), "/"),
		Username: cfg.Username,
		Password: cfg.Password,
	}, nil
}

func (o *OpenList) Key() string   { return "openlist" }
func (o *OpenList) Label() string { return "OpenList" }

func (o *OpenList) post(ctx context.Context, endpoint string, body any, withAuth bool) (json.RawMessage, error) {
	buf, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.BaseURL+endpoint, bytes.NewReader(buf))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if withAuth && o.token != "" {
		req.Header.Set("Authorization", o.token)
	}

	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("连不上 OpenList（%s），确认服务已启动、地址和端口正确", o.BaseURL)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}

	var wrapper struct {
		Code    int             `json:"code"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &wrapper); err != nil {
		return nil, fmt.Errorf("OpenList 返回了非预期内容（HTTP %d），检查地址是否填对", resp.StatusCode)
	}
	if wrapper.Code != 200 {
		// 401/403 基本都是凭证失效
		if wrapper.Code == 401 || wrapper.Code == 403 {
			return nil, ErrLoginRejected
		}
		msg := wrapper.Message
		if msg == "" {
			msg = fmt.Sprintf("状态码 %d", wrapper.Code)
		}
		return nil, fmt.Errorf("OpenList 返回：%s", msg)
	}
	return wrapper.Data, nil
}

func (o *OpenList) login(ctx context.Context) error {
	if o.token != "" {
		return nil
	}

	data, err := o.post(ctx, "/api/auth/login", map[string]string{
		"username": o.Username,
		"password": o.Password,
	}, false)
	if err != nil {
		if errors.Is(err, ErrLoginRejected) {
			return errors.New("OpenList 账号或密码不正确")
		}
		return err
	}

	var payload struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(data, &payload); err != nil || payload.Token == "" {
		return errors.New("OpenList 登录失败，检查用户名和密码")
	}
	o.token = payload.Token
	return nil
}

func (o *OpenList) Test(ctx context.Context) error {
	return o.login(ctx)
}

// DownloadHeaders 带上 token 和 Referer。
// OpenList 的 /d/ 直链在开启鉴权或反代校验时，裸请求会被 403。
func (o *OpenList) DownloadHeaders(ctx context.Context) (map[string]string, error) {
	if err := o.login(ctx); err != nil {
		return nil, err
	}
	return map[string]string{
		"Authorization": o.token,
		"Referer":       o.BaseURL + "/",
	}, nil
}

// List 接收绝对路径（形如 /教程/第1章）。
//
// 这里必须保证路径以 / 开头：OpenList 会把不带前导斜杠的路径当成
// 相对路径去解析，找不到对应的挂载点就报 "storage not found"。
func (o *OpenList) List(ctx context.Context, pathChain string) ([]Entry, error) {
	if err := o.login(ctx); err != nil {
		return nil, err
	}

	dirPath := strings.TrimSpace(pathChain)
	if dirPath == "" {
		dirPath = "/"
	}
	if !strings.HasPrefix(dirPath, "/") {
		dirPath = "/" + dirPath
	}

	data, err := o.post(ctx, "/api/fs/list", map[string]any{
		"path":     dirPath,
		"password": "",
		"page":     1,
		"per_page": 0,
		"refresh":  false,
	}, true)
	if err != nil {
		return nil, err
	}

	var payload struct {
		Content []struct {
			Name  string `json:"name"`
			Size  int64  `json:"size"`
			IsDir bool   `json:"is_dir"`
		} `json:"content"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, fmt.Errorf("解析 OpenList 目录失败: %w", err)
	}

	out := make([]Entry, 0, len(payload.Content))
	for _, f := range payload.Content {
		full := path.Join(dirPath, f.Name)
		out = append(out, Entry{
			ID:    full,
			Path:  full,
			Name:  f.Name,
			IsDir: f.IsDir,
			Size:  f.Size,
		})
	}
	sortDirsFirst(out)
	return out, nil
}

// Resolve 用 /api/fs/get 拿 raw_url，而不是自己拼 /d/ 路径。
// 因为 OpenList 可能开了直链签名，只有接口返回的地址才带有效签名。
func (o *OpenList) Resolve(ctx context.Context, e Entry) (string, error) {
	if err := o.login(ctx); err != nil {
		return "", err
	}

	data, err := o.post(ctx, "/api/fs/get", map[string]any{
		"path":     e.ID,
		"password": "",
	}, true)
	if err != nil {
		return "", err
	}

	var payload struct {
		RawURL string `json:"raw_url"`
		Name   string `json:"name"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return "", fmt.Errorf("解析 OpenList 下载地址失败: %w", err)
	}
	if payload.RawURL == "" {
		return "", fmt.Errorf("OpenList 没有返回下载地址，检查存储状态是否为 work")
	}
	return payload.RawURL, nil
}
