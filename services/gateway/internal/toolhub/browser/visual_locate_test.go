package browser

import "testing"

func TestBrowserVisualLabelMatches(t *testing.T) {
	for _, item := range []struct {
		target, label string
		want          bool
	}{
		{"设置", "设置", true},
		{"设置菜单", "设置", true},
		{"提交按钮", "提交报名", true},
		{"调色板里的红色", "红色", true},
		{"Save button", "SAVE", true},
		{"齿轮图标", "", true},
		{"画布菜单", "视图", false},
		{"导出", "帮助", false},
	} {
		if got := browserVisualLabelMatches(item.target, item.label); got != item.want {
			t.Errorf("browserVisualLabelMatches(%q, %q) = %v, want %v", item.target, item.label, got, item.want)
		}
	}
}
