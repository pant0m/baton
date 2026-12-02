package service

import (
	"bytes"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
)

// Goldmark resolves titles, escapes and references into the same destination.
// Preserve the source delimiters so routing accepts the renderer's inline form.
type discussionLinks struct {
	parser.InlineParser
	starts []int
}

func (p *discussionLinks) Parse(parent ast.Node, r text.Reader, ctx parser.Context) ast.Node {
	line, seg := r.PeekLine()
	n := p.InlineParser.Parse(parent, r, ctx)
	if line[0] != ']' {
		if n != nil {
			p.starts = append(p.starts, seg.Start)
		}
		return n
	}
	if len(p.starts) == 0 {
		return n
	}
	start := p.starts[len(p.starts)-1]
	p.starts = p.starts[:len(p.starts)-1]
	link, ok := n.(*ast.Link)
	if !ok || !bytes.HasPrefix(line, []byte("]("+string(link.Destination)+")")) {
		return n
	}
	m, ok := inlineMention("(" + string(link.Destination) + ")")
	if !ok || len(link.Destination) != len("mention://")+len(m.Type)+1+36 {
		return n
	}
	label := r.Source()[start+1 : seg.Start]
	for i := 0; i < len(label); i++ {
		switch label[i] {
		case '\\':
			if i+1 < len(label) && (label[i+1] == '\\' || label[i+1] == ']' || label[i+1] == '!') {
				i++
			}
		case ']', '\r', '\n':
			return n
		case '!':
			if i+1 < len(label) && label[i+1] == '[' {
				return n
			}
		}
	}
	link.SetAttributeString("baton-mention", m)
	return n
}

func (p *discussionLinks) CloseBlock(parent ast.Node, r text.Reader, ctx parser.Context) {
	p.starts = p.starts[:0]
	p.InlineParser.(parser.CloseBlocker).CloseBlock(parent, r, ctx)
}

func discussionMentions(body string) []Mention {
	if !strings.Contains(body, "mention://") {
		return nil
	}
	inline := parser.DefaultInlineParsers()
	for i := range inline {
		if inline[i].Value == parser.NewLinkParser() {
			inline[i].Value = &discussionLinks{InlineParser: parser.NewLinkParser()}
		}
	}
	p := parser.NewParser(
		parser.WithInlineParsers(inline...),
		parser.WithBlockParsers(parser.DefaultBlockParsers()...),
		parser.WithParagraphTransformers(parser.DefaultParagraphTransformers()...),
	)
	md := goldmark.New(goldmark.WithParser(p), goldmark.WithExtensions(extension.GFM))
	tree := md.Parser().Parse(text.NewReader([]byte(body)))
	var mentions []Mention
	seen := map[Mention]bool{}
	_ = ast.Walk(tree, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if entering {
			switch n.Kind() {
			case ast.KindBlockquote, ast.KindImage:
				return ast.WalkSkipChildren, nil
			case ast.KindLink:
				if value, ok := n.AttributeString("baton-mention"); ok {
					m := value.(Mention)
					if !seen[m] {
						mentions = append(mentions, m)
						seen[m] = true
					}
				}
			}
		}
		return ast.WalkContinue, nil
	})
	return mentions
}
