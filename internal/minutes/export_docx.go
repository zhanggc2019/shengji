package minutes

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"strconv"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

const wordNS = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"

type wordDocument struct {
	strings.Builder
	lists []wordList
}

type wordList struct {
	ordered bool
	start   int
}

type wordFont uint8

const (
	wordBold wordFont = 1 << iota
	wordItalic
	wordCode
)

// exportDOCX packages the rendered headings, paragraphs, lists and tables as native Word content.
func exportDOCX(fragment string) ([]byte, error) {
	nodes, err := html.ParseFragment(strings.NewReader(fragment), &html.Node{
		Type: html.ElementNode, Data: "div", DataAtom: atom.Div,
	})
	if err != nil {
		return nil, err
	}
	var document wordDocument
	document.WriteString(`<w:document xmlns:w="` + wordNS + `"><w:body>`)
	for index, node := range nodes {
		if index == 0 && node.DataAtom == atom.H1 {
			document.writeParagraph(node, "Title", 0)
		} else {
			document.writeBlock(node)
		}
	}
	document.WriteString(`<w:sectPr><w:pgSz w:w="11906" w:h="16838"/><w:pgMar w:top="1134" w:right="1134" w:bottom="1134" w:left="1134" w:header="567" w:footer="567" w:gutter="0"/></w:sectPr></w:body></w:document>`)

	var output bytes.Buffer
	archive := zip.NewWriter(&output)
	for _, part := range []struct{ name, content string }{
		{"[Content_Types].xml", wordContentTypes},
		{"_rels/.rels", wordPackageRels},
		{"word/document.xml", document.String()},
		{"word/_rels/document.xml.rels", wordDocumentRels},
		{"word/styles.xml", wordStyles()},
		{"word/numbering.xml", wordNumbering(document.lists)},
	} {
		entry, err := archive.Create(part.name)
		if err != nil {
			return nil, err
		}
		if _, err := io.WriteString(entry, xml.Header+part.content); err != nil {
			return nil, err
		}
	}
	if err := archive.Close(); err != nil {
		return nil, err
	}
	return output.Bytes(), nil
}

// writeBlock converts one block from the same HTML used for the saved summary preview.
func (d *wordDocument) writeBlock(node *html.Node) {
	switch node.DataAtom {
	case atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6:
		d.writeParagraph(node, "Heading"+node.Data[1:], 0)
	case atom.P:
		d.writeParagraph(node, "", 0)
	case atom.Pre:
		d.writeParagraph(node, "Code", wordCode)
	case atom.Blockquote:
		for child := range node.ChildNodes() {
			if child.DataAtom == atom.P {
				d.writeParagraph(child, "Quote", 0)
			} else {
				d.writeBlock(child)
			}
		}
	case atom.Ul, atom.Ol:
		d.writeList(node, 0)
	case atom.Table:
		d.writeTable(node)
	case atom.Hr:
		d.WriteString(`<w:p><w:pPr><w:pBdr><w:bottom w:val="single" w:sz="4" w:space="1" w:color="C7CBD1"/></w:pBdr></w:pPr></w:p>`)
	default:
		if node.Type == html.TextNode && strings.TrimSpace(node.Data) != "" {
			d.writeParagraph(node, "", 0)
		}
	}
}

// writeParagraph applies an optional Word paragraph style and writes its formatted runs.
func (d *wordDocument) writeParagraph(node *html.Node, style string, font wordFont) {
	d.WriteString("<w:p>")
	if style != "" {
		fmt.Fprintf(d, `<w:pPr><w:pStyle w:val="%s"/></w:pPr>`, style)
	}
	d.writeInline(node, font)
	d.WriteString("</w:p>")
}

// writeInline preserves emphasis, code and explicit line breaks without adding active links.
func (d *wordDocument) writeInline(node *html.Node, font wordFont) {
	if node.Type == html.TextNode {
		text := node.Data
		if font&wordCode == 0 {
			if node.PrevSibling != nil && node.PrevSibling.DataAtom == atom.Br {
				text = strings.TrimPrefix(text, "\n")
			}
			text = strings.ReplaceAll(text, "\n", " ")
		}
		for index, line := range strings.Split(text, "\n") {
			if index > 0 {
				d.WriteString("<w:r><w:br/></w:r>")
			}
			d.writeRun(line, font)
		}
		return
	}
	switch node.DataAtom {
	case atom.Br:
		d.WriteString("<w:r><w:br/></w:r>")
	case atom.Strong, atom.B:
		font |= wordBold
	case atom.Em, atom.I:
		font |= wordItalic
	case atom.Code:
		font |= wordCode
	}
	for child := range node.ChildNodes() {
		d.writeInline(child, font)
	}
}

// writeRun escapes a single piece of user text for WordprocessingML.
func (d *wordDocument) writeRun(text string, font wordFont) {
	if text == "" {
		return
	}
	d.WriteString("<w:r><w:rPr>")
	if font&wordCode != 0 {
		d.WriteString(`<w:rFonts w:ascii="Consolas" w:hAnsi="Consolas"/>`)
	}
	if font&wordBold != 0 {
		d.WriteString("<w:b/>")
	}
	if font&wordItalic != 0 {
		d.WriteString("<w:i/>")
	}
	d.WriteString(`</w:rPr><w:t xml:space="preserve">`)
	_ = xml.EscapeText(d, []byte(text))
	d.WriteString("</w:t></w:r>")
}

// writeList assigns each list its own Word numbering and indents nested items.
func (d *wordDocument) writeList(node *html.Node, depth int) {
	list := wordList{ordered: node.DataAtom == atom.Ol, start: 1}
	for _, attribute := range node.Attr {
		if attribute.Key == "start" {
			if start, err := strconv.Atoi(attribute.Val); err == nil {
				list.start = start
			}
		}
	}
	d.lists = append(d.lists, list)
	numberID := len(d.lists)
	for item := range node.ChildNodes() {
		if item.DataAtom != atom.Li {
			continue
		}
		fmt.Fprintf(d, `<w:p><w:pPr><w:numPr><w:ilvl w:val="0"/><w:numId w:val="%d"/></w:numPr><w:ind w:left="%d" w:hanging="280"/></w:pPr>`, numberID, 360*(depth+1))
		hasText := false
		for child := range item.ChildNodes() {
			if child.DataAtom == atom.Ul || child.DataAtom == atom.Ol || (child.Type == html.TextNode && strings.TrimSpace(child.Data) == "" && strings.Contains(child.Data, "\n")) {
				continue
			}
			if hasText && child.DataAtom == atom.P {
				d.WriteString("<w:r><w:br/></w:r>")
			}
			d.writeInline(child, 0)
			hasText = true
		}
		d.WriteString("</w:p>")
		for child := range item.ChildNodes() {
			if child.DataAtom == atom.Ul || child.DataAtom == atom.Ol {
				d.writeList(child, depth+1)
			}
		}
	}
}

// writeTable translates Markdown rows to a Word table with repeatable header cells.
func (d *wordDocument) writeTable(node *html.Node) {
	var rows []*html.Node
	columns := 0
	for row := range node.Descendants() {
		if row.DataAtom != atom.Tr {
			continue
		}
		count := 0
		for cell := range row.ChildNodes() {
			if cell.DataAtom == atom.Th || cell.DataAtom == atom.Td {
				count++
			}
		}
		if count > 0 {
			rows = append(rows, row)
			columns = max(columns, count)
		}
	}
	if len(rows) == 0 {
		return
	}
	d.WriteString(`<w:tbl><w:tblPr><w:tblW w:w="5000" w:type="pct"/><w:tblBorders>`)
	for _, edge := range []string{"top", "left", "bottom", "right", "insideH", "insideV"} {
		fmt.Fprintf(d, `<w:%s w:val="single" w:sz="4" w:color="C7CBD1"/>`, edge)
	}
	d.WriteString(`</w:tblBorders></w:tblPr><w:tblGrid>`)
	for range columns {
		fmt.Fprintf(d, `<w:gridCol w:w="%d"/>`, 9638/columns)
	}
	d.WriteString(`</w:tblGrid>`)
	for _, row := range rows {
		d.WriteString("<w:tr>")
		if row.Parent.DataAtom == atom.Thead {
			d.WriteString("<w:trPr><w:tblHeader/></w:trPr>")
		}
		for cell := range row.ChildNodes() {
			switch cell.DataAtom {
			case atom.Th:
				d.WriteString(`<w:tc><w:tcPr><w:shd w:val="clear" w:fill="F1F3F5"/></w:tcPr>`)
				d.writeParagraph(cell, "TableText", wordBold)
			case atom.Td:
				d.WriteString("<w:tc>")
				d.writeParagraph(cell, "TableText", 0)
			default:
				continue
			}
			d.WriteString("</w:tc>")
		}
		d.WriteString("</w:tr>")
	}
	d.WriteString("</w:tbl>")
}

// wordNumbering defines ordered and bulleted list levels and restarts each list independently.
func wordNumbering(lists []wordList) string {
	var out strings.Builder
	out.WriteString(`<w:numbering xmlns:w="` + wordNS + `">`)
	for id, format := range []struct{ kind, label string }{{"bullet", "•"}, {"decimal", "%1."}} {
		fmt.Fprintf(&out, `<w:abstractNum w:abstractNumId="%d"><w:multiLevelType w:val="singleLevel"/><w:lvl w:ilvl="0"><w:start w:val="1"/><w:numFmt w:val="%s"/><w:suff w:val="space"/><w:lvlText w:val="%s"/><w:lvlJc w:val="left"/></w:lvl></w:abstractNum>`, id, format.kind, format.label)
	}
	for index, list := range lists {
		abstractID := 0
		if list.ordered {
			abstractID = 1
		}
		fmt.Fprintf(&out, `<w:num w:numId="%d"><w:abstractNumId w:val="%d"/><w:lvlOverride w:ilvl="0"><w:startOverride w:val="%d"/></w:lvlOverride></w:num>`, index+1, abstractID, list.start)
	}
	out.WriteString("</w:numbering>")
	return out.String()
}

// wordStyles defines consistent typography and semantic headings for both exported documents.
func wordStyles() string {
	var out strings.Builder
	out.WriteString(`<w:styles xmlns:w="` + wordNS + `">
<w:docDefaults><w:rPrDefault><w:rPr><w:rFonts w:ascii="Calibri" w:hAnsi="Calibri" w:eastAsia="等线"/><w:sz w:val="22"/><w:lang w:val="en-US" w:eastAsia="zh-CN"/></w:rPr></w:rPrDefault><w:pPrDefault><w:pPr><w:spacing w:after="130" w:line="330" w:lineRule="auto"/></w:pPr></w:pPrDefault></w:docDefaults>
<w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:name w:val="Normal"/></w:style>
<w:style w:type="paragraph" w:styleId="Title"><w:name w:val="Title"/><w:basedOn w:val="Normal"/><w:pPr><w:keepNext/><w:spacing w:after="260"/></w:pPr><w:rPr><w:b/><w:sz w:val="42"/></w:rPr></w:style>
<w:style w:type="paragraph" w:styleId="Code"><w:name w:val="Code"/><w:basedOn w:val="Normal"/><w:pPr><w:ind w:left="240"/></w:pPr></w:style>
<w:style w:type="paragraph" w:styleId="Quote"><w:name w:val="Quote"/><w:basedOn w:val="Normal"/><w:pPr><w:ind w:left="360"/></w:pPr></w:style>
<w:style w:type="paragraph" w:styleId="TableText"><w:name w:val="Table Text"/><w:basedOn w:val="Normal"/><w:pPr><w:spacing w:before="65" w:after="65"/></w:pPr></w:style>`)
	for index, size := range []int{32, 28, 26, 24, 22, 22} {
		fmt.Fprintf(&out, `<w:style w:type="paragraph" w:styleId="Heading%d"><w:name w:val="heading %d"/><w:basedOn w:val="Normal"/><w:next w:val="Normal"/><w:pPr><w:keepNext/><w:keepLines/><w:spacing w:before="240" w:after="100"/><w:outlineLvl w:val="%d"/></w:pPr><w:rPr><w:b/><w:sz w:val="%d"/></w:rPr></w:style>`, index+1, index+1, index, size)
	}
	out.WriteString("</w:styles>")
	return out.String()
}

const wordContentTypes = `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">
<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>
<Default Extension="xml" ContentType="application/xml"/>
<Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/>
<Override PartName="/word/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.styles+xml"/>
<Override PartName="/word/numbering.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.numbering+xml"/>
</Types>`

const wordPackageRels = `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/>
</Relationships>`

const wordDocumentRels = `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/>
<Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/numbering" Target="numbering.xml"/>
</Relationships>`
