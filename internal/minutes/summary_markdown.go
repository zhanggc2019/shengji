package minutes

import (
	"html"
	"io"
	"log"
	"strings"

	"github.com/yuin/goldmark/v2/ast"
	"github.com/yuin/goldmark/v2/extension"
	"github.com/yuin/goldmark/v2/parser"
	"github.com/yuin/goldmark/v2/renderer"
	markdownHTML "github.com/yuin/goldmark/v2/renderer/html"
)

var summaryParser = parser.New(
	parser.WithParseDelimiterFunc(parser.ParseDelimiterSimple),
	parser.WithExtensions(extension.NewTableParser()),
)

var summaryRenderer = markdownHTML.New(
	markdownHTML.WithHardWraps(),
	markdownHTML.WithExtensions(extension.NewTableHTMLRenderer(
		extension.WithTableCellAlignMethod(extension.TableCellAlignAttribute),
	)),
	markdownHTML.WithNodeRenderers(map[ast.NodeKind]markdownHTML.NodeRenderer{
		ast.KindLink:     markdownHTML.NodeRendererFunc(renderSummaryLabel),
		ast.KindImage:    markdownHTML.NodeRendererFunc(renderSummaryLabel),
		ast.KindAutoLink: markdownHTML.NodeRendererFunc(renderSummaryAutoLink),
	}),
)

// renderSummaryLabel keeps the formatted label of a link or image without opening its destination.
func renderSummaryLabel(io.Writer, []byte, ast.Node, bool, renderer.Context) (ast.WalkStatus, error) {
	return ast.WalkContinue, nil
}

// renderSummaryAutoLink displays the escaped address of an automatic link as text.
func renderSummaryAutoLink(w io.Writer, source []byte, node ast.Node, entering bool, _ renderer.Context) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	_, err := io.WriteString(w, html.EscapeString(node.(*ast.AutoLink).Label.Value(source)))
	return ast.WalkContinue, err
}

// summaryHTML renders saved Markdown for the workspace with raw HTML disabled.
func summaryHTML(markdown string) string {
	if strings.TrimSpace(markdown) == "" {
		return ""
	}
	var rendered strings.Builder
	if err := summaryRenderer.RenderStringSource(&rendered, markdown, summaryParser.ParseStringSource(markdown)); err != nil {
		log.Printf("渲染纪要失败: %v", err)
		return ""
	}
	return rendered.String()
}
