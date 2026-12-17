package update

import (
	"slices"
	"strings"
	"testing"
)

// TestHighlights checks human-readable notes, GitHub boilerplate and the dialog's length limits.
func TestHighlights(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		want       []string
	}{
		{"markdown", "## 更新内容\r\n介绍文字\r\n- **实时字幕**\r\n* [分轨回听](https://example.org)\n1. 支持 `DOCX` 导出\n- 更多功能", []string{"实时字幕", "分轨回听", "支持 DOCX 导出"}},
		{"compare only", "**Full Changelog**: https://github.com/owner/project/compare/v1...v2", nil},
		{"plain", "优化设备选择\n修复回听问题", []string{"优化设备选择", "修复回听问题"}},
		{"generated", "## What's Changed\n* 更新说明 by @dev in https://github.com/owner/project/pull/1\n- 更新说明\n- https://example.org\n```\n- 跳过示例\n```", []string{"更新说明"}},
		{"long", "- " + strings.Repeat("声", 43), []string{strings.Repeat("声", 41) + "…"}},
		{"empty", "", nil},
	} {
		if got := highlights(tc.body); !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestReleaseNotes prevents older notes being used for unrelated builds and repositories.
func TestReleaseNotes(t *testing.T) {
	const repo = "zhanggc2019/shengji"
	const body = "**Full Changelog**: https://github.com/zhanggc2019/shengji/compare/v0.2.0...v0.2.1"
	if got := releaseNotes(repo, "0.2.1", body); len(got) != 3 || !strings.Contains(got[0], "x64") {
		t.Fatalf("missing bundled highlights: %q", got)
	}
	if got := releaseNotes(repo, "0.2.1", "- 在线内容"); !slices.Equal(got, []string{"在线内容"}) {
		t.Fatalf("published notes should take precedence: %q", got)
	}
	if len(releaseNotes(repo, "99.0.0", body)) != 0 || len(releaseNotes("another/project", "0.2.1", body)) != 0 {
		t.Fatal("unrelated release received bundled highlights")
	}
}
