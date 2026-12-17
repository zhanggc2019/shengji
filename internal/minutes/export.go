package minutes

import (
	"fmt"
	"html"
	"io"
	"mime"
	"net/http"
	"slices"
	"strings"
)

const docxContentType = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"

var markdownLiteral = strings.NewReplacer(`\`, `\\`, "`", "\\`", "*", `\*`, "_", `\_`,
	"[", `\[`, "]", `\]`, "#", `\#`, "<", "&lt;", ">", "&gt;", "&", "&amp;",
	"\r\n", "  \n", "\n", "  \n")

// export downloads either the complete record or the selected saved section.
func (a *App) export(w http.ResponseWriter, r *http.Request) {
	m, ok := a.lookup(w, r)
	if !ok {
		return
	}
	query := r.URL.Query()
	format, part := query.Get("format"), query.Get("part")
	if format != "json" {
		m.Segments = slices.DeleteFunc(m.Segments, func(s Segment) bool { return s.Echo })
	}
	if format == "" {
		format = "md"
	}
	if part == "" {
		exportRecord(w, r, m, format)
		return
	}
	var label string
	switch part {
	case "transcript":
		label = "转录原文"
		if len(m.Segments) == 0 {
			fail(w, 404, "暂无可导出的转录原文")
			return
		}
	case "summary":
		label = "AI 纪要"
		if m.Mode == modeTranscript || strings.TrimSpace(m.Summary) == "" {
			fail(w, 404, "暂无可导出的 AI 纪要")
			return
		}
	default:
		fail(w, 400, "不支持该导出内容")
		return
	}
	var contentType string
	switch format {
	case "md":
		contentType = "text/markdown; charset=utf-8"
	case "html":
		contentType = "text/html; charset=utf-8"
	case "docx":
		contentType = docxContentType
	default:
		fail(w, 400, "不支持该导出格式")
		return
	}
	var data []byte
	if r.Method != http.MethodHead {
		var err error
		data, err = renderSection(m, part, format)
		if err != nil {
			serverFailure(w, err)
			return
		}
	}
	setExportHeaders(w, m.Title+" - "+label+"."+format, contentType)
	_, _ = w.Write(data)
}

// setExportHeaders supplies a UTF-8 download name and keeps saved content out of caches.
func setExportHeaders(w http.ResponseWriter, filename, contentType string) {
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename}))
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-store")
}

// exportRecord retains the full meeting formats used by existing clients.
func exportRecord(w http.ResponseWriter, r *http.Request, m Meeting, format string) {
	if format != "txt" && format != "md" && format != "json" {
		fail(w, 400, "不支持该导出格式")
		return
	}
	filename := m.Title + "." + format
	if format == "json" {
		setExportHeaders(w, filename, "application/json; charset=utf-8")
		if r.Method != http.MethodHead {
			respond(w, 200, m)
		}
		return
	}
	setExportHeaders(w, filename, "text/plain; charset=utf-8")
	if r.Method == http.MethodHead {
		return
	}
	if format == "md" {
		fmt.Fprintf(w, "# %s\n\n## 转录\n\n", m.Title)
	} else {
		fmt.Fprintf(w, "%s\n\n转录\n\n", m.Title)
	}
	if len(m.Segments) != 0 {
		for _, line := range transcriptMetadata(m) {
			fmt.Fprintln(w, line)
		}
		fmt.Fprintln(w)
	}
	for _, segment := range m.Segments {
		fmt.Fprintln(w, transcriptLine(segment, m.Mode != modeTranscript))
	}
	if m.Notes != "" {
		fmt.Fprintf(w, "\n笔记\n%s\n", m.Notes)
	}
	if m.Summary != "" {
		fmt.Fprintf(w, "\n摘要\n%s\n", m.Summary)
	}
}

// transcriptMetadata gives exported transcripts the same source and measurements as full records.
func transcriptMetadata(m Meeting) []string {
	model := "未记录"
	if m.TranscriptionSource != nil {
		model = m.TranscriptionSource.Label
	}
	lines := []string{"转录模型：" + model}
	if m.Duration > 0 {
		lines = append(lines, fmt.Sprintf("音频时长：%.3f 秒", m.Duration))
	}
	if m.TranscriptionMetrics != nil {
		lines = append(lines, fmt.Sprintf("转录耗时：%.3f 秒", float64(m.TranscriptionMetrics.ElapsedMS)/1000))
	}
	return lines
}

// transcriptLine formats one saved segment with its start time and available speaker.
func transcriptLine(segment Segment, showSpeaker bool) string {
	text := segment.Text
	if showSpeaker && segment.Speaker != "" {
		text = segment.Speaker + ": " + text
	}
	return fmt.Sprintf("[%.2fs] %s", segment.Start, text)
}

// renderSection uses the saved Markdown or builds a transcript for the selected document format.
func renderSection(m Meeting, part, format string) ([]byte, error) {
	if format == "md" {
		var document strings.Builder
		fmt.Fprintf(&document, "# %s\n\n", markdownLiteral.Replace(m.Title))
		if part == "summary" {
			document.WriteString(m.Summary)
		} else {
			fmt.Fprintln(&document, "## 转录原文")
			for _, line := range transcriptMetadata(m) {
				fmt.Fprintf(&document, "\n%s\n", markdownLiteral.Replace(line))
			}
			for _, segment := range m.Segments {
				fmt.Fprintf(&document, "\n%s\n", markdownLiteral.Replace(transcriptLine(segment, m.Mode != modeTranscript)))
			}
		}
		return []byte(document.String()), nil
	}
	var body strings.Builder
	fmt.Fprintf(&body, "<h1>%s</h1>\n", html.EscapeString(m.Title))
	if part == "summary" {
		if rendered := summaryHTML(m.Summary); strings.TrimSpace(rendered) != "" {
			body.WriteString(rendered)
		} else {
			writeExportParagraph(&body, m.Summary)
		}
	} else {
		body.WriteString("<h2>转录原文</h2>\n")
		for _, line := range transcriptMetadata(m) {
			writeExportParagraph(&body, line)
		}
		for _, segment := range m.Segments {
			writeExportParagraph(&body, transcriptLine(segment, m.Mode != modeTranscript))
		}
	}
	if format == "docx" {
		return exportDOCX(body.String())
	}
	return []byte(fmt.Sprintf(exportHTML, html.EscapeString(m.Title), body.String())), nil
}

// writeExportParagraph preserves text and line breaks without embedding it as HTML.
func writeExportParagraph(w io.Writer, text string) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	fmt.Fprintf(w, "<p>%s</p>\n", strings.ReplaceAll(html.EscapeString(text), "\n", "<br>\n"))
}

const exportHTML = `<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>%s</title>
<style>
  body { margin: 2rem auto; max-width: 52rem; padding: 0 1rem; color: #202124; font: 1rem/1.65 system-ui, "Microsoft YaHei", sans-serif; }
  main { overflow-wrap: anywhere; }
  h1, h2, h3, h4, h5, h6 { line-height: 1.3; }
  table { border-collapse: collapse; }
  th, td { border: 1px solid #c7cbd1; padding: .35rem .6rem; }
  th { background: #f1f3f5; }
  pre { white-space: pre-wrap; }
  blockquote { margin-inline: 0; padding-inline-start: 1rem; border-inline-start: 3px solid #c7cbd1; }
  @media print { body { margin: 0; max-width: none; } tr { break-inside: avoid; } }
</style>
</head>
<body><main>
%s</main></body>
</html>
`
