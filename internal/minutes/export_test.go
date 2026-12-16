package minutes

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"encoding/xml"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestSectionExports exercises both saved sections through all three download formats.
func TestSectionExports(t *testing.T) {
	app, err := Open(t.TempDir(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { app.Close() })
	h := app.Handler(nil, false)
	const title = "例会 & 测试"
	var m Meeting
	err = json.Unmarshal(call(t, h, "POST", "/api/meetings", map[string]string{"title": title}, 201), &m)
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/meetings/" + m.ID + "/export"
	call(t, h, "GET", path+"?part=summary", nil, 404)
	call(t, h, "GET", path+"?part=transcript", nil, 404)
	call(t, h, "GET", path+"?part=notes", nil, 400)

	const summary = "## 决策\n\n3. **纪要内容**\n\n|事项|负责人|\n|---|---|\n|复核|李工|\n\n<img src=x onerror=alert(1)>"
	const transcript = "转录内容 <文字>\n下一行"
	segments, err := json.Marshal([]Segment{{Start: 3.25, Text: transcript, Speaker: "张工"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.db.Exec("UPDATE meetings SET summary=?, segments=?, notes=? WHERE id=?", summary, string(segments), "内部笔记", m.ID); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		part, label, format, contentType string
		required                         []string
	}{
		{"summary", "AI 纪要", "md", "text/markdown; charset=utf-8", []string{summary}},
		{"summary", "AI 纪要", "html", "text/html; charset=utf-8", []string{"<h2>决策</h2>", "<ol start=\"3\">", "<strong>纪要内容</strong>", "<table>", "<td>李工</td>"}},
		{"summary", "AI 纪要", "docx", docxContentType, []string{`<w:pStyle w:val="Heading2"/>`, "<w:numPr>", "<w:b/>", "纪要内容", "<w:tbl>", "李工"}},
		{"transcript", "转录原文", "md", "text/markdown; charset=utf-8", []string{`\[3.25s\] 张工: 转录内容 &lt;文字&gt;  ` + "\n下一行"}},
		{"transcript", "转录原文", "html", "text/html; charset=utf-8", []string{"[3.25s] 张工: 转录内容 &lt;文字&gt;<br>\n下一行"}},
		{"transcript", "转录原文", "docx", docxContentType, []string{"[3.25s] 张工: 转录内容 &lt;文字&gt;", "<w:br/>", "下一行"}},
	} {
		t.Run(tc.part+"/"+tc.format, func(t *testing.T) {
			res := httptest.NewRecorder()
			h.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "http://127.0.0.1"+path+"?part="+tc.part+"&format="+tc.format, nil))
			if res.Code != 200 || res.Header().Get("Content-Type") != tc.contentType {
				t.Fatalf("unexpected download response: %d %v %s", res.Code, res.Header(), res.Body)
			}
			disposition, params, err := mime.ParseMediaType(res.Header().Get("Content-Disposition"))
			if err != nil || disposition != "attachment" || params["filename"] != title+" - "+tc.label+"."+tc.format {
				t.Fatalf("invalid download name: %v (%v)", params, err)
			}
			text := res.Body.String()
			if tc.format == "docx" {
				parts := readWordParts(t, res.Body.Bytes())
				text = parts["word/document.xml"]
				if tc.part == "summary" && !strings.Contains(parts["word/numbering.xml"], `<w:startOverride w:val="3"/>`) {
					t.Fatal("Word list did not keep its starting number")
				}
			}
			for _, wanted := range tc.required {
				if !strings.Contains(text, wanted) {
					t.Errorf("download omitted %q: %s", wanted, text)
				}
			}
			other := "转录内容"
			if tc.part == "transcript" {
				other = "纪要内容"
			}
			if strings.Contains(text, other) || strings.Contains(text, "内部笔记") || (tc.format != "md" && strings.Contains(text, "onerror=")) {
				t.Errorf("section download included unrelated or active content: %s", text)
			}
		})
	}
	call(t, h, "GET", path+"?part=summary&format=txt", nil, 400)
	if body := call(t, h, "HEAD", path+"?part=summary&format=docx", nil, 200); len(body) != 0 {
		t.Fatal("HEAD unexpectedly returned a body")
	}
	if _, err := app.db.Exec("UPDATE meetings SET mode=? WHERE id=?", modeTranscript, m.ID); err != nil {
		t.Fatal(err)
	}
	call(t, h, "GET", path+"?part=summary", nil, 404)
	if data := call(t, h, "GET", path+"?part=transcript&format=html", nil, 200); bytes.Contains(data, []byte("张工")) {
		t.Fatal("pure transcription export included a speaker")
	}
}

// readWordParts checks the Open XML package and returns its document parts for content assertions.
func readWordParts(t *testing.T, data []byte) map[string]string {
	t.Helper()
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	parts := make(map[string]string)
	for _, name := range []string{"[Content_Types].xml", "_rels/.rels", "word/document.xml", "word/_rels/document.xml.rels", "word/styles.xml", "word/numbering.xml"} {
		part, err := archive.Open(name)
		if err != nil {
			t.Fatal(err)
		}
		content, err := io.ReadAll(part)
		_ = part.Close()
		if err != nil {
			t.Fatal(err)
		}
		var root struct{ XMLName xml.Name }
		if err := xml.Unmarshal(content, &root); err != nil {
			t.Fatalf("invalid XML in %s: %v", name, err)
		}
		parts[name] = string(content)
	}
	return parts
}
