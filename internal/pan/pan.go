package pan

import (
	"context"
	"errors"
	"sort"
	"strings"
)

// Entry 是网盘里的一个条目，目录或文件。
type Entry struct {
	ID       string // 夸克是 fid，115 是 cid/fid，OpenList 是绝对路径
	Name     string
	IsDir    bool
	Size     int64
	PickCode string // 115 下载必需

	// Path 是「进入这个目录后应该使用的路径链」。
	// 各家网盘的寻址方式不同，所以由 Provider 自己算好：
	//   夸克   → fid 链，形如 0/fid1/fid2
	//   OpenList → 绝对路径，形如 /教程/第1章
	// 页面直接用它跳转，不再自己拼接。
	Path string
}

// Provider 是各家网盘的最小适配接口。
//
// 只抽象四件事：列目录、把文件换成直链、验证凭证、给出下载时需要的请求头。
// 新增一家网盘只要实现这四个方法。
type Provider interface {
	Key() string
	Label() string
	// List 列出目录内容，pathChain 为空表示根目录
	List(ctx context.Context, pathChain string) ([]Entry, error)
	// Resolve 把条目换成可直接下载的直链
	Resolve(ctx context.Context, e Entry) (string, error)
	// Test 验证凭证是否可用
	Test(ctx context.Context) error
	// DownloadHeaders 返回拉取直链时需要附加的请求头。
	// 有些服务的直链要求带登录态或 Referer，裸请求会被 403。
	DownloadHeaders(ctx context.Context) (map[string]string, error)
}

var (
	ErrAuthExpired   = errors.New("Cookie 已失效，请重新从浏览器复制")
	ErrLoginRejected = errors.New("登录凭证被拒绝")
	ErrUnsupported   = errors.New("不支持的网盘")
	// ErrNoCredential 表示还没配置这个网盘，需要先去页面上填 Cookie / 账号。
	ErrNoCredential = errors.New("请先配置网盘")
)

// New 按名称创建 Provider。
func New(key, credential string) (Provider, error) {
	switch key {
	case "openlist":
		return newOpenList(credential)
	case "quark":
		return &Quark{Cookie: credential}, nil
	case "115":
		return &Y115{Cookie: credential}, nil
	}
	return nil, ErrUnsupported
}

// Providers 返回支持的网盘清单，用于页面渲染。
func Providers() []struct{ Key, Label, Hint string } {
	return []struct{ Key, Label, Hint string }{
		{"openlist", "OpenList", "自建服务，支持整目录导入"},
		{"quark", "夸克网盘", "pan.quark.cn"},
		{"115", "115 网盘", "115.com"},
	}
}

// sortDirsFirst 目录排在文件前面，同类按名称排序。
func sortDirsFirst(list []Entry) {
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].IsDir != list[j].IsDir {
			return list[i].IsDir
		}
		return strings.ToLower(list[i].Name) < strings.ToLower(list[j].Name)
	})
}

// lastSegment 取路径链的最后一段。
// 夸克/115 的目录 ID 就在最后一段，OpenList 则直接用整条路径。
func lastSegment(chain string) string {
	chain = strings.Trim(chain, "/")
	if chain == "" {
		return ""
	}
	if i := strings.LastIndex(chain, "/"); i >= 0 {
		return chain[i+1:]
	}
	return chain
}
