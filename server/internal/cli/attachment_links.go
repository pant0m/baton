package cli

import (
	"bytes"
	"context"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// Fix instructions for a rejected local file link, by whether the command
// takes --attachment.
const (
	attachLocalFilesHint = "Pass each file with --attachment <path> and link it inline as ![alt](<path>) or [label](<path>), " +
		"or run baton attachment upload <path> and link /api/attachments/<id>."
	uploadLocalFilesHint = "Run baton attachment upload <path> and link /api/attachments/<id> instead."
)

// attachmentArg is one --attachment value: an attachment UUID, or a local file
// the command uploads before it writes.
type attachmentArg struct {
	id          uuid.UUID
	path        string // absolute path of a local file
	info        os.FileInfo
	contentType string // detected by the server on upload
}

// attachmentArgs holds each attachment once, in the order given.
type attachmentArgs []*attachmentArg

func parseAttachmentArgs(values []string) (attachmentArgs, error) {
	var args attachmentArgs
	for _, value := range values {
		if id, err := uuid.Parse(strings.TrimSpace(value)); err == nil && id != uuid.Nil {
			if !slices.ContainsFunc(args, func(arg *attachmentArg) bool { return arg.path == "" && arg.id == id }) {
				args = append(args, &attachmentArg{id: id})
			}
			continue
		}
		file, err := localAttachmentFile(value)
		if err != nil {
			return nil, usageErrorf("--attachment takes an attachment UUID or a local file: %v", err)
		}
		if !slices.ContainsFunc(args, func(arg *attachmentArg) bool { return arg.info != nil && os.SameFile(arg.info, file.info) }) {
			args = append(args, file)
		}
	}
	return args, nil
}

func localAttachmentFile(value string) (*attachmentArg, error) {
	path, err := filepath.Abs(value)
	if err != nil {
		return nil, usageErrorf("%q is not a readable file", value)
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, usageErrorf("%q is not a readable file", value)
	}
	if !info.Mode().IsRegular() {
		return nil, usageErrorf("%q is not a regular file", value)
	}
	return &attachmentArg{path: path, info: info}, nil
}

func (args attachmentArgs) files() attachmentArgs {
	return slices.DeleteFunc(slices.Clone(args), func(arg *attachmentArg) bool { return arg.path == "" })
}

// uuids returns the attachments given by UUID.
func (args attachmentArgs) uuids() attachmentArgs {
	return slices.DeleteFunc(slices.Clone(args), func(arg *attachmentArg) bool { return arg.path != "" })
}

// ids lists the attachment IDs, in order. A file has one once it is uploaded.
func (args attachmentArgs) ids() []string {
	ids := make([]string, 0, len(args))
	for _, arg := range args {
		if arg.id != uuid.Nil {
			ids = append(ids, arg.id.String())
		}
	}
	return ids
}

func (args attachmentArgs) upload(ctx context.Context, client *Client) error {
	for _, file := range args.files() {
		uploaded, _, err := client.uploadAttachment(ctx, file.path)
		if err != nil {
			return err
		}
		file.id, file.contentType = uploaded.ID, uploaded.ContentType
	}
	return nil
}

// publishMarkdown readies text a command is about to write. An agent run may
// not link to files on its own machine, which no reader can open. Targets the
// baseline text already links stay, since a member may have meant a path the
// team shares. The --attachment files are then uploaded, and the inline links
// and images that name them point at the uploads.
func publishMarkdown(ctx context.Context, client *Client, what string, markdown *string, args attachmentArgs, baseline func() (string, error), hint string) error {
	dir, _ := os.Getwd()
	if markdown != nil && client.runAuthenticated() {
		if err := rejectLocalFileLinks(what, *markdown, args, dir, baseline, hint); err != nil {
			return err
		}
	}
	if err := args.upload(ctx, client); err != nil {
		return err
	}
	if markdown != nil {
		*markdown = rewriteAttachmentLinks(*markdown, args, dir)
	}
	return nil
}

func rejectLocalFileLinks(what, markdown string, args attachmentArgs, dir string, baseline func() (string, error), hint string) error {
	found := localFileLinks(markdown, args, dir)
	if len(found) > 0 && baseline != nil {
		previous, err := baseline()
		if err != nil {
			return err
		}
		for _, link := range markdownLinks([]byte(previous)) {
			found = slices.DeleteFunc(found, func(dest string) bool { return dest == link.dest })
		}
	}
	if len(found) == 0 {
		return nil
	}
	quoted := make([]string, len(found))
	for i, dest := range found {
		quoted[i] = strconv.Quote(dest)
	}
	return usageErrorf("the %s links to files on this machine, which readers cannot open: %s. %s Put paths meant as text in backticks.",
		what, strings.Join(quoted, ", "), hint)
}

// localFileLinks lists, once each, the link targets in markdown that name this
// machine's filesystem. Inline links to an --attachment file are left out: the
// upload replaces them.
func localFileLinks(markdown string, args attachmentArgs, dir string) []string {
	var found []string
	for _, link := range markdownLinks([]byte(markdown)) {
		if slices.Contains(found, link.dest) || link.start >= 0 && args.fileFor(link.dest, dir) != nil {
			continue
		}
		if resolveLinkTarget(link.dest, dir).namesLocalFile() {
			found = append(found, link.dest)
		}
	}
	return found
}

// rewriteAttachmentLinks points the inline links and images that name an
// uploaded --attachment file at the upload. Links to anything but an image
// ask for the download.
func rewriteAttachmentLinks(markdown string, args attachmentArgs, dir string) string {
	if len(args.files()) == 0 {
		return markdown
	}
	source := []byte(markdown)
	links := markdownLinks(source)
	slices.SortFunc(links, func(a, b markdownLink) int { return a.start - b.start })
	var out bytes.Buffer
	last := 0
	for _, link := range links {
		if link.start < last {
			continue
		}
		file := args.fileFor(link.dest, dir)
		if file == nil || file.id == uuid.Nil {
			continue
		}
		href := "/api/attachments/" + file.id.String()
		if !link.image && !strings.HasPrefix(file.contentType, "image/") {
			href += "?download=1"
		}
		out.Write(source[last:link.start])
		out.WriteString(href)
		last = link.end
	}
	if last == 0 {
		return markdown
	}
	out.Write(source[last:])
	return out.String()
}

// fileFor returns the local --attachment file a link destination names: the
// same file, or a bare file name that only one attachment has and that names
// no file in dir.
func (args attachmentArgs) fileFor(dest, dir string) *attachmentArg {
	files := args.files()
	if len(files) == 0 {
		return nil
	}
	target := resolveLinkTarget(dest, dir)
	exists := false
	for _, path := range target.paths {
		info, err := os.Stat(path)
		for _, file := range files {
			if file.path == path || err == nil && os.SameFile(info, file.info) {
				return file
			}
		}
		exists = exists || err == nil
	}
	if exists || len(target.paths) == 0 || strings.ContainsAny(strings.TrimPrefix(dest, "./"), `/\`) {
		return nil
	}
	var match *attachmentArg
	for _, file := range files {
		if slices.ContainsFunc(target.paths, func(path string) bool { return filepath.Base(path) == filepath.Base(file.path) }) {
			if match != nil {
				return nil
			}
			match = file
		}
	}
	return match
}

// localRoots are top-level directories that hold user and temporary files on
// macOS and Linux.
var localRoots = []string{"Users", "Volumes", "home", "root", "tmp", "var", "private", "mnt"}

// linkTarget is what a link destination can name on this machine.
type linkTarget struct {
	// local means the destination names this machine whether or not the file
	// exists: a file URL, a home or drive path, or an absolute path under a
	// local root or the working directory.
	local bool
	// paths are the files the destination can name, as written and without a
	// query, fragment or percent-encoding.
	paths []string
}

func (target linkTarget) namesLocalFile() bool {
	return target.local || slices.ContainsFunc(target.paths, func(path string) bool {
		info, err := os.Stat(path)
		return err == nil && info.Mode().IsRegular()
	})
}

func resolveLinkTarget(dest, dir string) linkTarget {
	dest = strings.TrimSpace(dest)
	switch {
	case dest == "" || dest[0] == '#' || dest[0] == '?' || strings.HasPrefix(dest, "//"):
		return linkTarget{}
	case isDrivePath(dest) || strings.HasPrefix(dest, `\\`):
		target := linkTarget{local: true}
		if filepath.IsAbs(dest) {
			target.paths = []string{filepath.Clean(dest)}
		}
		return target
	case dest == "~" || strings.HasPrefix(dest, "~/"):
		target := linkTarget{local: true}
		if home, err := os.UserHomeDir(); err == nil {
			target.paths = []string{filepath.Join(home, dest[1:])}
		}
		return target
	}
	if scheme := urlScheme(dest); scheme != "" {
		if scheme != "file" {
			return linkTarget{}
		}
		target := linkTarget{local: true}
		if u, err := url.Parse(dest); err == nil && u.Path != "" && (u.Host == "" || u.Host == "localhost") {
			path := u.Path
			if isDrivePath(path[1:]) {
				path = path[1:]
			}
			target.paths = []string{filepath.Clean(filepath.FromSlash(path))}
		}
		return target
	}

	plain := dest
	if i := strings.IndexAny(plain, "?#"); i >= 0 {
		plain = plain[:i]
	}
	absolute := strings.HasPrefix(dest, "/")
	if absolute && (strings.HasPrefix(plain, "/api/") || appLink(plain)) {
		return linkTarget{}
	}
	var target linkTarget
	for _, written := range []string{dest, plain} {
		decoded, _ := url.PathUnescape(written)
		for _, candidate := range []string{written, decoded} {
			if candidate == "" {
				continue
			}
			path := filepath.Clean(candidate)
			if !absolute && dir != "" {
				path = filepath.Join(dir, candidate)
			}
			if !slices.Contains(target.paths, path) {
				target.paths = append(target.paths, path)
			}
		}
	}
	if absolute {
		root, rest, _ := strings.Cut(plain[1:], "/")
		target.local = slices.Contains(localRoots, root) && rest != "" ||
			slices.ContainsFunc(target.paths, func(path string) bool { return within(dir, path) })
	}
	return target
}

// appLink reports whether an absolute path has the form of a Baton issue or
// document link. A workspace slug can be a local root such as "tmp".
func appLink(path string) bool {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	return len(parts) == 3 && (parts[1] == "issues" || parts[1] == "docs")
}

func isDrivePath(path string) bool {
	return len(path) >= 3 && (path[0]|0x20 >= 'a' && path[0]|0x20 <= 'z') && path[1] == ':' && (path[2] == '/' || path[2] == '\\')
}

// urlScheme returns the lower-case scheme of an absolute URL. A single letter
// before the colon is a drive, not a scheme.
func urlScheme(dest string) string {
	for i := 0; i < len(dest); i++ {
		c := dest[i]
		switch {
		case c == ':':
			if i < 2 {
				return ""
			}
			return strings.ToLower(dest[:i])
		case c|0x20 >= 'a' && c|0x20 <= 'z':
		case i > 0 && (c >= '0' && c <= '9' || c == '+' || c == '-' || c == '.'):
		default:
			return ""
		}
	}
	return ""
}

// within reports whether path lies in dir. A filesystem root holds every path,
// so it never counts.
func within(dir, path string) bool {
	if dir == "" || filepath.Dir(dir) == dir {
		return false
	}
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// markdownLink is the destination of a link, image or autolink outside code.
type markdownLink struct {
	dest  string // with backslash escapes and character references resolved
	image bool
	// start and end bound an inline link's destination in the source. Both
	// are -1 for reference links and autolinks.
	start, end int
}

// markdownLinks parses source as CommonMark with GFM, as the web client renders
// it, so nothing inside a code span or code block counts as a link.
func markdownLinks(source []byte) []markdownLink {
	spans := &destinationSpans{InlineParser: parser.NewLinkParser(), spans: map[ast.Node][2]int{}}
	inline := parser.DefaultInlineParsers()
	for i := range inline {
		if inline[i].Value == parser.NewLinkParser() {
			inline[i].Value = spans
		}
	}
	md := goldmark.New(goldmark.WithParser(parser.NewParser(
		parser.WithBlockParsers(parser.DefaultBlockParsers()...),
		parser.WithInlineParsers(inline...),
		parser.WithParagraphTransformers(parser.DefaultParagraphTransformers()...),
	)), goldmark.WithExtensions(extension.GFM))
	var links []markdownLink
	_ = ast.Walk(md.Parser().Parse(text.NewReader(source)), func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		link := markdownLink{start: -1, end: -1}
		switch node := n.(type) {
		case *ast.Link:
			link.dest = resolveDestination(node.Destination)
		case *ast.Image:
			link.dest, link.image = resolveDestination(node.Destination), true
		case *ast.AutoLink:
			if node.AutoLinkType != ast.AutoLinkURL {
				return ast.WalkContinue, nil
			}
			link.dest = string(node.URL(source))
		default:
			return ast.WalkContinue, nil
		}
		if span, ok := spans.spans[n]; ok {
			link.start, link.end = span[0], span[1]
		}
		links = append(links, link)
		return ast.WalkContinue, nil
	})
	return links
}

func resolveDestination(raw []byte) string {
	return string(util.ResolveEntityNames(util.ResolveNumericReferences(util.UnescapePunctuations(raw))))
}

// destinationSpans records where each inline link's destination sits in the
// source. Goldmark keeps only the destination's bytes.
type destinationSpans struct {
	parser.InlineParser
	spans map[ast.Node][2]int
}

func (p *destinationSpans) Parse(parent ast.Node, block text.Reader, pc parser.Context) ast.Node {
	line, segment := block.PeekLine()
	node := p.InlineParser.Parse(parent, block, pc)
	if len(line) == 0 || line[0] != ']' {
		return node
	}
	var destination []byte
	switch link := node.(type) {
	case *ast.Link:
		destination = link.Destination
	case *ast.Image:
		destination = link.Destination
	default:
		return node
	}
	if start, end, ok := inlineDestination(block.Source(), segment.Start+1, destination); ok {
		p.spans[node] = [2]int{start, end}
	}
	return node
}

func (p *destinationSpans) CloseBlock(parent ast.Node, block text.Reader, pc parser.Context) {
	p.InlineParser.(parser.CloseBlocker).CloseBlock(parent, block, pc)
}

// inlineDestination finds the destination of the inline link that opens with
// "(" at open, if it holds exactly dest. A reference link has no "(" there, and
// a destination after a container's line prefix does not match.
func inlineDestination(source []byte, open int, dest []byte) (int, int, bool) {
	if len(dest) == 0 || open >= len(source) || source[open] != '(' {
		return 0, 0, false
	}
	start := open + 1
	for start < len(source) && util.IsSpace(source[start]) {
		start++
	}
	end := start + len(dest)
	if start < len(source) && source[start] == '<' {
		end++
		if end < len(source) && source[end] == '>' && bytes.Equal(source[start+1:end], dest) {
			return start, end + 1, true
		}
		return 0, 0, false
	}
	if end <= len(source) && bytes.Equal(source[start:end], dest) {
		return start, end, true
	}
	return 0, 0, false
}
