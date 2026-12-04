package server

import (
	"testing"
	"testing/fstest"
)

// 静态资源指纹要能区分内容：内容一变URL就变，浏览器才不会继续用旧脚本。
func TestAssetFingerprint(t *testing.T) {
	a := fstest.MapFS{
		"app.js":  &fstest.MapFile{Data: []byte("var a = 1;")},
		"app.css": &fstest.MapFile{Data: []byte("body{}")},
	}
	b := fstest.MapFS{
		"app.js":  &fstest.MapFile{Data: []byte("var a = 2;")},
		"app.css": &fstest.MapFile{Data: []byte("body{}")},
	}

	fa, fb := assetFingerprint(a), assetFingerprint(b)
	if len(fa) != 10 {
		t.Fatalf("指纹长度不对: %q", fa)
	}
	if fa == fb {
		t.Errorf("内容变了指纹却没变: %s", fa)
	}
	if again := assetFingerprint(a); again != fa {
		t.Errorf("同样内容指纹不稳定: %s != %s", again, fa)
	}
}
