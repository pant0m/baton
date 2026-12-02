package docmerge

import (
	"bytes"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	extast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// Capture source offsets before Markdown parser consumption. Rendering the AST
// would normalize delimiters and could discard whitespace or raw HTML.
type sourceParser struct {
	parser.BlockParser
	starts map[ast.Node]int
}

func (p sourceParser) Open(parent ast.Node, r text.Reader, ctx parser.Context) (ast.Node, parser.State) {
	_, pos := r.Position()
	previous := ctx.LastOpenedBlock().Node
	node, state := p.BlockParser.Open(parent, r, ctx)
	if node != nil && parent.Kind() == ast.KindDocument {
		start := pos.Start
		if state&parser.RequireParagraph != 0 && previous != nil {
			start = p.starts[previous]
		}
		p.starts[node] = start
	}
	return node, state
}

// GFM can split a table from the preceding paragraph even without a blank line.
// Goldmark rewrites the paragraph's line span, so keep the header's source offset.
type tableParser struct{ starts map[ast.Node]int }

func (p tableParser) Transform(paragraph *ast.Paragraph, r text.Reader, ctx parser.Context) {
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

// Blocks keeps separators with the preceding block, and leading whitespace
// with the first. Joining the result always reproduces the exact input.
func Blocks(input string) []string {
	if input == "" {
		return nil
	}
	starts := make(map[ast.Node]int)
	parsers := parser.DefaultBlockParsers()
	for i, p := range parsers {
		parsers[i].Value = sourceParser{p.Value.(parser.BlockParser), starts}
	}
	doc := parser.NewParser(parser.WithBlockParsers(parsers...), parser.WithParagraphTransformers(util.Prioritized(tableParser{starts}, 200))).Parse(text.NewReader([]byte(input)))
	var out []string
	start := 0
	for n := doc.FirstChild(); n != nil; n = n.NextSibling() {
		if next, ok := starts[n]; ok && next > start && n.PreviousSibling() != nil {
			out = append(out, input[start:next])
			start = next
		}
	}
	return append(out, input[start:])
}
