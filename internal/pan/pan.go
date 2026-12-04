package pan

import (
	"context"
	"errors"
	"sort"
	"strings"
)

// Entry 是网盘里的一个条目，目录或文件。
type Entry struct {
	ID       string // 夸克是 fid，115 是 cid/fid
	Name     string
	IsDir    bool
	Size     int64
	PickCode string // 115 下载必需
}

// Provider 是各家网盘的最小适配接口。
//
// 只抽象三件事：列目录、把文件换成直链、验证凭证是否还有效。
// 新增一家网盘只要实现这三个方法。
type Provider interface {
	Key() string
	Label() string
	// List 列出目录内容，dirID 为空表示根目录
	List(ctx context.Context, dirID string) ([]Entry, error)
	// Resolve 把条目换成可直接下载的直链
	Resolve(ctx context.Context, e Entry) (string, error)
	// Test 验证 Cookie 是否可用
	Test(ctx context.Context) error
}

var (
	ErrAuthExpired   = errors.New("Cookie 已失效，请重新从浏览器复制")
	ErrLoginRejected = errors.New("登录凭证被拒绝")
	ErrUnsupported   = errors.New("不支持的网盘")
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
