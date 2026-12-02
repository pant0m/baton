package docmerge

import (
	"bytes"
	"strings"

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

// Open tables at their delimiter, so subsequent rows never become a paragraph
// that Goldmark can retroactively turn into a setext heading.
type tableParser struct {
	starts    map[ast.Node]int
	rowParser parser.Parser
}

func (p tableParser) Trigger() []byte                             { return []byte("|:-") }
func (p tableParser) CanInterruptParagraph() bool                 { return true }
func (p tableParser) CanAcceptIndentedLine() bool                 { return false }
func (p tableParser) Close(ast.Node, text.Reader, parser.Context) {}
func (p tableParser) Open(parent ast.Node, r text.Reader, ctx parser.Context) (ast.Node, parser.State) {
	previous, ok := ctx.LastOpenedBlock().Node.(*ast.Paragraph)
	if !ok || previous.Parent() != parent || parent.Kind() != ast.KindDocument {
		return nil, parser.NoChildren
	}
	lines := previous.Lines()
	header := lines.At(lines.Len() - 1)
	line, delim := r.PeekLine()
	if len(bytes.Trim(line, " |:-\t\r\n")) != 0 {
		return nil, parser.NoChildren
	}
	pair := ast.NewParagraph()
	temp := ast.NewDocument()
	temp.AppendChild(temp, pair)
	pair.Lines().Append(header)
	pair.Lines().Append(delim)
	extension.NewTableParagraphTransformer().Transform(pair, r, ctx)
	// Goldmark pads a short header with cells that have no source segment.
	// GFM requires the header and delimiter to have the same cell count.
	table := temp.FirstChild()
	if table == nil || table.Kind() != extast.KindTable || table.FirstChild().LastChild().Lines().Len() == 0 {
		return nil, parser.NoChildren
	}
	lines.SetSliced(0, lines.Len()-1)
	p.starts[table] = bytes.LastIndexByte(r.Source()[:header.Start], '\n') + 1
	r.AdvanceToEOL()
	return table, parser.NoChildren
}
func (p tableParser) Continue(_ ast.Node, r text.Reader, _ parser.Context) parser.State {
	line, _ := r.PeekLine()
	if util.IsBlank(line) {
		return parser.Close
	}
	// A row can omit pipes. It ends the table only if it opens a flow block.
	if node := p.rowParser.Parse(text.NewReader(line)).FirstChild(); node == nil || node.Kind() != ast.KindParagraph {
		return parser.Close
	}
	r.AdvanceToEOL()
	return parser.Continue | parser.NoChildren
}

// Blocks keeps separators with the preceding block, and leading whitespace
// with the first. Joining the result always reproduces the exact input.
func Blocks(input string) []string { return blocks(input, false) }

// LegacyBlocks reconstructs boundaries only for unversioned revision metadata.
func LegacyBlocks(input string) []string { return blocks(input, true) }

func blocks(input string, legacy bool) []string {
	if input == "" {
		return nil
	}
	bom := !legacy && strings.HasPrefix(input, "\uFEFF")
	if bom {
		input = input[len("\uFEFF"):]
	}
	starts := make(map[ast.Node]int)
	parsers := parser.DefaultBlockParsers()
	for i, p := range parsers {
		parsers[i].Value = sourceParser{p.Value.(parser.BlockParser), starts}
	}
	var options []parser.Option
	if legacy {
		options = append(options, parser.WithParagraphTransformers(util.Prioritized(legacyTableParser{starts}, 200)))
	} else {
		rowParser := parser.NewParser(parser.WithBlockParsers(parser.DefaultBlockParsers()...))
		parsers = append(parsers, util.Prioritized(tableParser{starts, rowParser}, 950))
	}
	options = append(options, parser.WithBlockParsers(parsers...))
	doc := parser.NewParser(options...).Parse(text.NewReader([]byte(input)))
	var out []string
	start := 0
	for n := doc.FirstChild(); n != nil; n = n.NextSibling() {
		if next, ok := starts[n]; ok && next > start && n.PreviousSibling() != nil {
			out = append(out, input[start:next])
			start = next
		}
	}
	out = append(out, input[start:])
	if bom {
		out[0] = "\uFEFF" + out[0]
	}
	return out
}
