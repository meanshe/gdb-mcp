package paths

import "testing"

// U10：双向翻译、最长前缀、大小写不敏感、未命中透传。
func TestTranslator(t *testing.T) {
	tr := NewTranslator(`Z:/=/srv/workspaces/,Z:\=/srv/workspaces/`)

	cases := []struct{ in, want string }{
		{"Z:/app/build/hello", "/srv/workspaces/app/build/hello"},
		{`Z:\app\build\hello.exe`, "/srv/workspaces/app/build/hello.exe"},
		{"z:/App/x", "/srv/workspaces/App/x"}, // 大小写不敏感
		{"/srv/workspaces/x", "/srv/workspaces/x"},
		{"/usr/bin/tool", "/usr/bin/tool"},                   // 未命中透传
		{"C:/Windows/notepad.exe", "C:/Windows/notepad.exe"}, // 非映射盘透传
		{"", ""},
	}
	for _, tc := range cases {
		if got := tr.ToLinux(tc.in); got != tc.want {
			t.Errorf("ToLinux(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	// 反译
	if got := tr.ToWindows("/srv/workspaces/app/x"); got != "Z:/app/x" {
		t.Errorf("ToWindows = %q", got)
	}
	if got := tr.ToWindows("/tmp/core"); got != "/tmp/core" {
		t.Errorf("ToWindows unknown prefix = %q", got)
	}
}

// U11：最长前缀优先（Z:/work 不被 Z:/ 抢先）。
func TestLongestPrefixWins(t *testing.T) {
	tr := NewTranslator(`Z:/work=/deep/,Z:/=/base/`)
	if got := tr.ToLinux("Z:/work/a"); got != "/deep/a" {
		t.Fatalf("longest prefix: got %q", got)
	}
	if got := tr.ToLinux("Z:/other/a"); got != "/base/other/a" {
		t.Fatalf("short prefix: got %q", got)
	}
}

// U12：盘符根路径（无尾斜杠）。
func TestDriveRoot(t *testing.T) {
	tr := NewTranslator(`Z:/=/srv/workspaces/`)
	if got := tr.ToLinux("Z:"); got != "/srv/workspaces/" {
		t.Fatalf("root: got %q", got)
	}
	if got := tr.ToLinux("z:"); got != "/srv/workspaces/" {
		t.Fatalf("root lower: got %q", got)
	}
}

// U13：恒等翻译器（未配置）。
func TestIdentity(t *testing.T) {
	tr := NewTranslator("")
	if got := tr.ToLinux("Z:/x"); got != "Z:/x" {
		t.Fatalf("identity must not translate: %q", got)
	}
}
