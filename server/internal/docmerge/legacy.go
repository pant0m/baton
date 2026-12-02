package docmerge

import (
	"bytes"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	extast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
)

// GFM can split a table from the preceding paragraph even without a blank line.
// Goldmark rewrites the paragraph's line span, so keep the header's source offset.
type legacyTableParser struct{ starts map[ast.Node]int }

func (p legacyTableParser) Transform(paragraph *ast.Paragraph, r text.Reader, ctx parser.Context) {
	lines := paragraph.Lines()
	if lines.Len() < 2 || paragraph.Parent().Kind() != ast.KindDocument {
		return
	}
	original := lines.Sliced(0, lines.Len())
	parent, prev := paragraph.Parent(), paragraph.PreviousSibling()
	extension.NewTableParagraphTransformer().Transform(paragraph, r, ctx)
	if lines.Len() == len(original) {
		return
	}
	table := paragraph.NextSibling()
	if paragraph.Parent() == nil {
		table = parent.FirstChild()
		if prev != nil {
			table = prev.NextSibling()
		}
	}
	if table != nil && table.Kind() == extast.KindTable {
		header := original[lines.Len()].Start
		p.starts[table] = bytes.LastIndexByte(r.Source()[:header], '\n') + 1
	}
}
