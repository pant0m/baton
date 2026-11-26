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
	id := uuid.New()
	link := func(kind string) string { return fmt.Sprintf("[@Name](mention://%s/%s)", kind, id) }
	member := link("member")
	issue := fmt.Sprintf("[WOR-1](mention://issue/%s)", id)
	for _, tc := range []struct {
		name, body string
		kinds      []string
	}{
		{"member", member, []string{"member"}},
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
	} {
		t.Run(tc.name, func(t *testing.T) {
			want := make([]service.Mention, 0, len(tc.kinds))
			for _, kind := range tc.kinds {
				want = append(want, service.Mention{Type: kind, ID: id})
			}
			if got := service.ParseMentions(tc.body); !slices.Equal(got, want) {
				t.Fatalf("mentions = %+v, want %+v", got, want)
			}
		})
	}
}

func TestParseMentionsPathologicalBodies(t *testing.T) {
	id := uuid.New()
	link := fmt.Sprintf("[@Name](mention://member/%s)", id)
	for _, shape := range []string{"[a](", ">"} {
		for _, suffix := range []string{"", link} {
			name := shape + "/plain"
			var want []service.Mention
			if suffix != "" {
				name = shape + "/with mention"
				want = []service.Mention{{Type: "member", ID: id}}
			}
			t.Run(name, func(t *testing.T) {
				prefix := strings.Repeat(shape, 100000/len(shape))
				body := prefix[:100000-len(suffix)] + suffix
				start := time.Now()
				got := service.ParseMentions(body)
				elapsed := time.Since(start)
				t.Logf("parse time: %s", elapsed)
				if elapsed > 200*time.Millisecond {
					t.Errorf("parse took %s, want under 200ms", elapsed)
				}
				if !slices.Equal(got, want) {
					t.Errorf("mentions = %+v, want %+v", got, want)
				}
			})
		}
	}
}

func TestIsNote(t *testing.T) {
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
