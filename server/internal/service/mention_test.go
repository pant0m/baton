package service_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/service"
)

func TestParseMentions(t *testing.T) {
	t.Parallel()
	id := uuid.New()
	link := func(kind string) string { return fmt.Sprintf("[@Name](mention://%s/%s)", kind, id) }
	member := link("member")
	issue := fmt.Sprintf("[WOR-1](mention://issue/%s)", id)
	for _, tc := range []struct {
		name, body string
		kinds      []string
	}{
		{"member", member, []string{"member"}},
		{"all workspace members", "[@全体成员](mention://all/all)", []string{"all"}},
		{"noncanonical all", "@all [@Everyone](mention://all/other)", nil},
		{"all inside code", "`[@Everyone](mention://all/all)`", nil},
		{"duplicate target", member + " " + member, []string{"member"}},
		{"inline code", "`" + member + "` and `` x ` " + member + "``", nil},
		{"fenced code", "```go\n" + member + "\n```\n\n> ~~~~\n> " + member + "\n> ~~~~", nil},
		{"block quote", "> " + member, []string{"member"}},
		{"issue and other kinds", issue + " " + member + " " + link("agent") + " " + link("squad"), []string{"issue", "member", "agent", "squad"}},
		{"malformed", "[@Name](https://member/" + id.String() + ") [@Name](mention://member/bad) " + link("unknown") + " [@Name](mention://member/" + id.String() + "?x=1)", nil},
		{"plain text and image", "@Name !" + member, nil},
		{"escaped bracket", "\\" + member, nil},
		{"unclosed fence", "   ~~~lang\n" + member + "\n~~\n" + issue, nil},
		{"nested unequal runs", "``start ` " + member + " ```\nend`` " + issue, []string{"issue"}},
		{"unmatched run", "prefix ```literal `` " + member, []string{"member"}},
		{"blank line ends span", "start ` " + member + "\n \t\n` " + issue, []string{"member", "issue"}},
		{"mention split across lines", "[one\ntwo](mention://member/" + id.String() + ")", nil},
		{"next to a code span", "`code`" + member + "`more`", []string{"member"}},
		{"canonical uppercase", "[@Name](mention://member/" + strings.ToUpper(id.String()) + ")", []string{"member"}},
		{"exact destination", "[ref][r]\n\n[r]: mention://member/" + id.String() + "\n[link](<mention://issue/" + id.String() + ">)", nil},
		{"escaped closing bracket", fmt.Sprintf("[a\\](mention://member/%s)", id), nil},
		{"escaped brackets in label", "[@Bob \\[Contractor\\]](mention://member/" + id.String() + ")", []string{"member"}},
		{"escaped exclamation before mention", "\\!" + member, []string{"member"}},
		{"escaped exclamation after pending link text", "[x \\!" + member, []string{"member"}},
		{"after image", "![alt](image.png)" + member, []string{"member"}},
		{"after no-break-space line", "\u00a0\n" + member, []string{"member"}},
		{"image after pending link text", "[x !" + member, nil},
		{"fence closer with info text", "```\n```go\n" + member + "\n```", nil},
		{"after fence closer with spaces and tabs", "```\n```go\n" + member + "\n``` \t\n" + issue, []string{"issue"}},
		{"backtick in fence info", "```x`\n```\n" + member + "\n```", nil},
		{"after invalid backtick fence opener", "```x`\n" + issue, []string{"issue"}},
		{"fence after quote ends", "> ~~~\n~~~\n> ~~~\n" + member + "\n~~~", nil},
		{"after quoted fence ends at lower depth", "> > ~~~\n> " + issue, []string{"issue"}},
		{"quote fence with four additional spaces", ">     ~~~\n> ~~~\n> " + member + "\n> ~~~", nil},
		{"accepted: tab after a quote marker is not treated as fence indentation", "> \t~~~\n> ~~~\n> " + member + "\n> ~~~", nil},
		{"quoted fence with three additional spaces", ">    ~~~\n> " + member + "\n>    ~~~", nil},
		{"after quoted fence with three additional spaces", ">    ~~~\n> " + member + "\n>    ~~~ \t\n" + issue, []string{"issue"}},
		{"after overindented quote fence candidate", ">     ~~~\n> " + issue, []string{"issue"}},
		{"accepted: mention inside a tab-indented quoted fence is stored", "> \t~~~\n> " + issue, []string{"issue"}},
		{"no-break space inside span", "start `\n\u00a0\n" + member + " `", nil},
		{"form feed inside span", "start `\n\f\n" + member + " `", nil},
		{"accepted: tab between quote markers ends nested fence", "> > ~~~\n>\t> " + member + "\n> > ~~~", []string{"member"}},
		{"accepted: code span crosses heading boundary", "# title `\n" + member + " `", nil},
		{"accepted: escaped backtick next to a run", "\\`` " + member + " `", []string{"member"}},
		{"accepted: fence on unordered list marker", "- ```\n  " + member + "\n  ```", []string{"member"}},
		{"accepted: fence on ordered list marker", "1. ~~~\n   " + member + "\n   ~~~", []string{"member"}},
		{"accepted: fence indented inside list item", "- item\n\n    ~~~\n    " + member + "\n    ~~~", []string{"member"}},
		{"accepted: indented code block", "text\n\n    " + member, []string{"member"}},
		{"accepted: tab-indented code block", "text\n\n\t" + member, []string{"member"}},
		{"inline HTML comment", "text <!-- " + member + " -->", nil},
		{"closed inline HTML comment followed by mention", "x <!-- comment --> " + member, []string{"member"}},
		{"short inline HTML comment", "x <!--> " + member + " <!-- y " + issue + " -->", []string{"member"}},
		{"short inline HTML comment with an extra hyphen", "x <!---> " + member + " <!-- y " + issue + " -->", []string{"member"}},
		{"short inline HTML comment without a later closer", "x <!--> " + member, []string{"member"}},
		{"short inline HTML comment with an extra hyphen without a later closer", "x <!---> " + member, []string{"member"}},
		{"short inline HTML comments after an unclosed comment paragraph", "x <!--\n\nx <!--> " + member + " <!---> " + issue, []string{"member", "issue"}},
		{"escaped HTML comment opener", "\\<!-- " + member + " -->", []string{"member"}},
		{"unclosed inline HTML comment", "x <!-- " + member, []string{"member"}},
		{"unclosed inline HTML comment inside label", "[@Name <!--](mention://member/" + id.String() + ")", []string{"member"}},
		{"inline HTML comment cannot cross a paragraph break", issue + " <!--\n\n" + member + " -->", []string{"issue", "member"}},
		{"inline HTML comment cannot cross a quoted blank line", "> x <!--\n>\n> " + member + " -->", []string{"member"}},
		{"inline HTML comment cannot cross a quoted blank line with spaces", "> > x <!--\n> >   \n> > " + member + " -->", []string{"member"}},
		{"multiline inline HTML comment", "x <!--\n" + member + "\n--> " + issue, []string{"issue"}},
		{"HTML comment inside a visible link label", "[@Name <!-- text -->](mention://member/" + id.String() + ")", []string{"member"}},
		{"HTML comment block", "<!--\n" + member + "\n-->", nil},
		{"short HTML comment block closes on its opening line", "<!--> " + issue + "\n" + member, []string{"member"}},
		{"short HTML comment block with an extra hyphen closes on its opening line", "<!---> " + issue + "\n" + member, []string{"member"}},
		{"HTML comment block consumes its whole closing line", "<!--\n\n~~~\n" + member + "\n--> " + issue + "\n" + member, []string{"member"}},
		{"unclosed HTML comment block", "<!--\n\n" + member, nil},
		{"quoted HTML comment block continues across a quoted blank line", "> <!--\n>\n> " + member, nil},
		{"list item HTML comment block ends at a sibling item", "- <!-- " + issue + "\n- " + member, []string{"member"}},
		{"list item HTML comment block hides an indented line", "- <!--\n  " + issue + "\n- " + member, []string{"member"}},
		{"list item HTML comment block ends at dedent after a blank line", "- <!--\n\n" + member, []string{"member"}},
		{"list item HTML comment block continues across a blank line", "- <!--\n\n  " + member, nil},
		{"ordered list item HTML comment block", "1. <!-- " + issue + "\n2. " + member, []string{"member"}},
		{"ordered list starting at two cannot interrupt a paragraph", "text\n2. <!-- " + member, []string{"member"}},
		{"ordered list starting at zero-padded one cannot interrupt a paragraph", "text\n01. <!-- " + member, []string{"member"}},
		{"ordered list starting at two can open a block", "2. <!-- " + issue + "\n3. " + member, []string{"member"}},
		{"ordered list starting at two after a blank line can open a block", "text\n\n2. <!-- " + issue, nil},
		{"ordered list starting at one can interrupt a paragraph", "text\n1. <!-- " + issue, nil},
		{"ordered list starting at one with a parenthesis can interrupt a paragraph", "text\n1) <!-- " + issue, nil},
		{"ordered comment list item can follow an ordered comment sibling", "2. <!--\n3. <!-- " + issue + "\n4. " + member, []string{"member"}},
		{"ordered comment list item can follow list item text", "1. text\n   continued\n2. <!-- " + issue, nil},
		{"non-one ordered marker inside a list item cannot interrupt its paragraph", "1. text\n   2. <!-- " + member, []string{"member"}},
		{"quoted list item HTML comment block", "> - <!-- " + issue + "\n> - " + member, []string{"member"}},
		{"tab directly after quote dedents from ordered list comment", "> 1. <!--\n>\t" + member, []string{"member"}},
		{"tab directly after quote continues bullet list comment", "> - <!--\n>\t" + issue, nil},
		{"tab and space directly after quote continue ordered list comment", "> 1. <!--\n>\t " + issue, nil},
		{"tab directly after quote indents a bullet list comment opener", ">\t- <!--\n>\t    " + issue, nil},
		{"tab between quote markers preserves nested list comment", "> > - <!--\n>\t>\t" + issue, nil},
		{"indented list item HTML comment block counts marker indent and padding", " +  <!--\n    " + issue + "\n   " + member, []string{"member"}},
		{"quoted list item HTML comment block counts tabs from the line start", "> *\t<!--\n>   " + issue + "\n> \t" + issue + "\n>  " + member, []string{"member"}},
		{"list item HTML comment block treats a quote marker on a continuation as text", "- <!--\n  > " + issue + "\n- " + member, []string{"member"}},
		{"list item HTML comment block consumes its closing line", "123456789) <!--\n           --> " + issue + "\n           " + member, []string{"member"}},
		{"list marker needs whitespace before an HTML comment block", "-<!-- " + member, []string{"member"}},
		{"ten digits do not start an ordered list item HTML comment block", "1234567890) <!-- " + member, []string{"member"}},
		{"five spaces after a list marker start indented code", "-     <!--\n  " + member, []string{"member"}},
		{"unclosed inline HTML comment before a blank line", issue + " <!--\n\n" + member, []string{"issue", "member"}},
		{"HTML comment block interrupts a code span", "` " + member + "\n<!--\n`\n-->", []string{"member"}},
		{"quote ends an unclosed HTML comment block", "> <!--\n\n" + member, []string{"member"}},
		{"lower quote depth ends an unclosed HTML comment block", "> >    <!--\n> > " + issue + "\n> " + member, []string{"member"}},
		{"single-line HTML comment block", "   <!-- comment --> " + issue + "\n" + member, []string{"member"}},
		{"single-line quoted HTML comment block", "> <!-- comment --> " + issue + "\n> " + member, []string{"member"}},
		{"HTML comment starts inside a span", "`<!--` " + member, []string{"member"}},
		{"HTML comment starts inside a fence", "~~~\n<!--\n~~~\n" + member, []string{"member"}},
		{"first inline HTML comment closer ends the comment", "x <!-- <!-- " + member + " --> " + issue, []string{"issue"}},
		{"accepted: HTML block", "<div>\n" + member + "\n</div>", []string{"member"}},
		{"accepted: HTML attribute", "text <span title='" + member + "'>text</span>", []string{"member"}},
		{"accepted: link title", "[outer](/path '" + member + "')", []string{"member"}},
		{"accepted: link destination", "[outer](/path/" + member + ")", []string{"member"}},
		{"accepted: autolink", "<https://example.org/" + member + ">", []string{"member"}},
		{"accepted: reference definition", "[ref]: /path '" + member + "'", []string{"member"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want := make([]service.Mention, 0, len(tc.kinds))
			for _, kind := range tc.kinds {
				target := id
				if kind == "all" {
					target = uuid.Nil
				}
				want = append(want, service.Mention{Type: kind, ID: target})
			}
			if got := service.ParseMentions(tc.body); !slices.Equal(got, want) {
				t.Fatalf("mentions = %+v, want %+v", got, want)
			}
		})
	}
}

func TestParseMentionsPathologicalBodies(t *testing.T) {
	t.Parallel()
	id := uuid.New()
	link := fmt.Sprintf("[@Name](mention://member/%s)", id)
	const size = 100000
	var runs strings.Builder
	for width := 1; width <= 445; width++ {
		runs.WriteString(" " + strings.Repeat("`", width))
	}
	runs.WriteString(strings.Repeat(" ", size-runs.Len()-len(link)))
	deepQuote := strings.Repeat(">", 994) + " ~~~\n\n"
	quotes := strings.Repeat(deepQuote, 99)
	quotes += strings.Repeat(">", size-len(quotes)-len(" ~~~\n")-len(link)) + " ~~~\n"
	want := []service.Mention{{Type: "member", ID: id}}
	for _, tc := range []struct {
		name, prefix string
		hidden       bool
	}{
		{"repeated incomplete links", strings.Repeat("[a](", size/4)[:size-len(link)], false},
		{"repeated quote markers", strings.Repeat(">", size-len(link)), false},
		{"unmatched backtick runs", runs.String(), false},
		{"unclosed link labels", strings.Repeat("[", 50000), false},
		{"deep quote prefixes with fence openers", quotes, false},
		{"repeated unclosed inline HTML comments", "x " + strings.Repeat("<!--", (size-len(link)-2)/4), false},
		{"repeated unclosed HTML comment block openers", strings.Repeat("<!--\n", (size-len(link))/5), true},
		{"repeated closed HTML comment blocks", strings.Repeat("<!-- -->\n", (size-len(link))/9), false},
		{"repeated list item HTML comment blocks", strings.Repeat("- <!--\n", (size-len(link))/7), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := tc.prefix + link
			start := time.Now()
			got := service.ParseMentions(body)
			elapsed := time.Since(start)
			t.Logf("parse time: %s", elapsed)
			if elapsed > 200*time.Millisecond {
				t.Errorf("parse took %s, want under 200ms", elapsed)
			}
			expected := want
			if tc.hidden {
				expected = nil
			}
			if !slices.Equal(got, expected) {
				t.Errorf("mentions = %+v, want %+v", got, expected)
			}
		})
	}
}

func TestIsNote(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		body string
		want bool
	}{
		{"/note x", true}, {"  /NOTE x", true}, {"/note", true}, {"\t/note\ntext", true},
		{"/notes x", false}, {"x /note", false}, {"/notex", false}, {"/note!", false}, {"", false},
	} {
		if got := service.IsNote(tc.body); got != tc.want {
			t.Errorf("IsNote(%q) = %v, want %v", tc.body, got, tc.want)
		}
	}
}
