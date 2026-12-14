package minutes

import (
	"strings"
	"testing"
)

// TestSummaryHTML renders formatted text without embedding HTML or loading linked resources.
func TestSummaryHTML(t *testing.T) {
	t.Parallel()
	markdown := "由**「李工」**确认，[会议链接](https://example.com/room)\n" +
		"![会议资料](/attachments/test.png) <https://example.com/notes>\n" +
		"&lt;b&gt;文字&lt;/b&gt;\n\n" +
		"<div>正文</div>\n"
	rendered := summaryHTML(markdown)
	for _, text := range []string{"<strong>「李工」</strong>", "会议链接", "会议资料", "https://example.com/notes", "&lt;b&gt;文字&lt;/b&gt;"} {
		if !strings.Contains(rendered, text) {
			t.Errorf("rendered summary omitted %q: %s", text, rendered)
		}
	}
	for _, markup := range []string{"<a ", "<img", "<div>", "<b>"} {
		if strings.Contains(rendered, markup) {
			t.Errorf("rendered summary allows %q: %s", markup, rendered)
		}
	}
}
