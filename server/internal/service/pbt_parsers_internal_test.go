package service

import (
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"pgregory.net/rapid"
)

func genMentionUUID(t *rapid.T) uuid.UUID {
	var b [16]byte
	for i := range b {
		b[i] = rapid.Byte().Draw(t, fmt.Sprintf("u%d", i))
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return uuid.UUID(b)
}

func TestPBTNeutralDocMentionsIdempotentAndPreservesMentions(t *testing.T) {
	t.Parallel()
	rapid.Check(t, func(t *rapid.T) {
		docID := genMentionUUID(t)
		otherID := genMentionUUID(t)
		secretTitle := rapid.StringMatching(`[A-Za-z][A-Za-z0-9 _-]{5,24}`).Draw(t, "secretTitle")
		mentionType := rapid.SampledFrom([]string{"member", "agent", "squad", "issue", "project", "workflow"}).Draw(t, "mentionType")

		parts := rapid.SliceOfN(rapid.SampledFrom([]string{
			fmt.Sprintf("[%s](mention://doc/%s)", secretTitle, docID),
			fmt.Sprintf("[doc](mention://doc/%s)", docID),
			fmt.Sprintf("[@peer](mention://%s/%s)", mentionType, otherID),
			"[@all](mention://all/all)",
			fmt.Sprintf("```\n[%s](mention://doc/%s)\n```", secretTitle, docID),
			fmt.Sprintf("~~~\n[%s](mention://doc/%s)\n~~~", secretTitle, docID),
			fmt.Sprintf("> ```\n> [%s](mention://doc/%s)\n> ```", secretTitle, docID),
			fmt.Sprintf("`[%s](mention://doc/%s)`", secretTitle, docID),
			fmt.Sprintf("<!-- [%s](mention://doc/%s) -->", secretTitle, docID),
			"plain text [not a link] \\] (paren)",
			"> quoted paragraph",
			"- list item",
			"",
		}), 1, 10).Draw(t, "parts")

		body := strings.Join(parts, "\n\n")
		once := NeutralDocMentions(body)
		twice := NeutralDocMentions(once)
		if twice != once {
			t.Fatalf("NeutralDocMentions not idempotent:\nbody=%q\nonce=%q\ntwice=%q", body, once, twice)
		}
		if got, want := ParseMentions(once), ParseMentions(body); !reflect.DeepEqual(got, want) {
			t.Fatalf("NeutralDocMentions altered parsed mentions:\ngot =%#v\nwant=%#v\nbody=%q\nonce=%q", got, want, body, once)
		}

		// Plain top-level doc mention must scrub its secret title while keeping its target link.
		plainDoc := fmt.Sprintf("See [%s](mention://doc/%s) for details.", secretTitle, docID)
		scrubbed := NeutralDocMentions(plainDoc)
		if strings.Contains(scrubbed, secretTitle) {
			t.Fatalf("NeutralDocMentions leaked secret title %q in %q", secretTitle, scrubbed)
		}
		wantLink := fmt.Sprintf("[doc](mention://doc/%s)", docID)
		if !strings.Contains(scrubbed, wantLink) {
			t.Fatalf("NeutralDocMentions dropped target link %q in %q", wantLink, scrubbed)
		}
	})
}

func TestPBTParseMentionsWellFormedAndDeduplicated(t *testing.T) {
	t.Parallel()
	validTypes := map[string]bool{
		"member": true, "agent": true, "squad": true, "issue": true,
		"project": true, "workflow": true, "doc": true, "all": true,
	}
	rapid.Check(t, func(t *rapid.T) {
		tokens := rapid.SliceOfN(rapid.SampledFrom([]string{
			"[", "]", "![", "\\[", "\\]", "(", ")", "](mention://",
			"member/", "agent/", "squad/", "issue/", "project/", "workflow/", "doc/", "all/all",
			genMentionUUID(t).String(), "not-a-uuid",
			"`", "``", "```", "~~~", "<!--", "-->", "<!-->", "<!--->",
			"> ", "- ", "1. ", "\n", "\r\n", "\t", " ", "text",
		}), 1, 40).Draw(t, "tokens")
		body := strings.Join(tokens, "")

		mentions := ParseMentions(body)
		seen := make(map[Mention]bool, len(mentions))
		for _, m := range mentions {
			if !validTypes[m.Type] {
				t.Fatalf("unexpected mention type %q in %q", m.Type, body)
			}
			if m.Type == "all" && m.ID != uuid.Nil {
				t.Fatalf("audience mention had non-nil UUID %s", m.ID)
			}
			if m.Type != "all" && m.ID == uuid.Nil {
				t.Fatalf("entity mention %q had nil UUID", m.Type)
			}
			if seen[m] {
				t.Fatalf("duplicate mention %#v in %q", m, body)
			}
			seen[m] = true
		}
	})
}

func TestPBTCronParserInvariants(t *testing.T) {
	t.Parallel()
	base := time.Date(2026, 3, 2, 8, 50, 0, 0, time.UTC)
	locs := []*time.Location{time.UTC, time.FixedZone("UTC+8", 8*3600), time.FixedZone("UTC-5", -5*3600)}

	rapid.Check(t, func(t *rapid.T) {
		minField := rapid.OneOf(
			rapid.Just("*"),
			rapid.Map(rapid.IntRange(0, 59), func(v int) string { return fmt.Sprintf("%d", v) }),
			rapid.Map(rapid.IntRange(1, 30), func(s int) string { return fmt.Sprintf("*/%d", s) }),
		).Draw(t, "min")
		hourField := rapid.OneOf(
			rapid.Just("*"),
			rapid.Map(rapid.IntRange(0, 23), func(v int) string { return fmt.Sprintf("%d", v) }),
			rapid.Map(rapid.IntRange(1, 12), func(s int) string { return fmt.Sprintf("*/%d", s) }),
		).Draw(t, "hour")
		domField := rapid.OneOf(
			rapid.Just("*"),
			rapid.Map(rapid.IntRange(1, 28), func(v int) string { return fmt.Sprintf("%d", v) }),
		).Draw(t, "dom")
		monthField := rapid.OneOf(
			rapid.Just("*"),
			rapid.Map(rapid.IntRange(1, 12), func(v int) string { return fmt.Sprintf("%d", v) }),
		).Draw(t, "month")
		dowField := rapid.OneOf(
			rapid.Just("*"),
			rapid.Map(rapid.IntRange(0, 7), func(v int) string { return fmt.Sprintf("%d", v) }),
			rapid.Just("1-5"),
			rapid.Just("5-7"),
			rapid.Just("1-7/2"),
			rapid.Just("0,7"),
		).Draw(t, "dow")

		expr := fmt.Sprintf("%s %s %s %s %s", minField, hourField, domField, monthField, dowField)
		sched, err := ParseCron(expr)
		if err != nil {
			t.Fatalf("ParseCron(%q) unexpected error: %v", expr, err)
		}
		loc := rapid.SampledFrom(locs).Draw(t, "loc")
		t1, err := sched.Next(base, loc)
		if err != nil {
			t.Fatalf("sched.Next(%q) unexpected error: %v", expr, err)
		}
		if !t1.After(base) {
			t.Fatalf("first run %v not strictly after base %v for %q", t1, base, expr)
		}
		t2, err := sched.Next(t1, loc)
		if err != nil {
			t.Fatalf("second sched.Next(%q) unexpected error: %v", expr, err)
		}
		if !t2.After(t1) {
			t.Fatalf("second run %v not strictly after first run %v for %q", t2, t1, expr)
		}

		// POSIX Sunday 7 equivalence with 0.
		if dowField == "7" {
			zeroExpr := fmt.Sprintf("%s %s %s %s 0", minField, hourField, domField, monthField)
			p7 := PreviewCron(expr, "UTC", base, 3)
			p0 := PreviewCron(zeroExpr, "UTC", base, 3)
			if !p7.Valid || !p0.Valid || !reflect.DeepEqual(p7.NextRuns, p0.NextRuns) {
				t.Fatalf("DOW 7 != DOW 0: %+v vs %+v", p7, p0)
			}
		}
	})

	// Adversarial strings must never panic and must reject TZ= prefixes and wrong field counts.
	rapid.Check(t, func(t *rapid.T) {
		raw := rapid.StringOfN(rapid.RuneFrom([]rune("0123456789*/,- @TZ=CRON_abcdefgh \t\n")), 0, 48, 48).Draw(t, "raw")
		sched, err := ParseCron(raw)
		fields := strings.Fields(strings.TrimSpace(raw))
		if len(fields) != 5 && err == nil {
			t.Fatalf("ParseCron accepted non-5-field expr %q", raw)
		}
		if len(fields) == 5 && (strings.HasPrefix(strings.ToUpper(fields[0]), "TZ=") || strings.HasPrefix(strings.ToUpper(fields[0]), "CRON_TZ=")) && err == nil {
			t.Fatalf("ParseCron accepted TZ prefix expr %q", raw)
		}
		if err == nil {
			if next, nErr := sched.Next(base, time.UTC); nErr == nil && !next.After(base) {
				t.Fatalf("Next(%q) returned non-future time %v", raw, next)
			}
		}
	})
}

func TestPBTValidateSkillPathAndBundleCollisionFree(t *testing.T) {
	t.Parallel()
	rapid.Check(t, func(t *rapid.T) {
		segs := rapid.SliceOfN(rapid.SampledFrom([]string{
			"scripts", "README.md", "sub", ".", "..", "", "a\\b", "C:foo", "file\x00.txt", "ok-1_2.md", "dir\tname",
		}), 0, 5).Draw(t, "segs")
		p := strings.Join(segs, "/")
		err := validateSkillPath(p)
		if err == nil {
			if p == "" || len(p) > 2048 || !utf8.ValidString(p) {
				t.Fatalf("accepted invalid path %q", p)
			}
			if strings.ContainsRune(p, '\\') || strings.ContainsFunc(p, unicode.IsControl) {
				t.Fatalf("accepted backslash/control in path %q", p)
			}
			if filepath.ToSlash(filepath.Clean(p)) != p || strings.HasPrefix(p, "/") || strings.HasPrefix(p, "../") {
				t.Fatalf("accepted non-canonical relative path %q", p)
			}
		}
	})

	rapid.Check(t, func(t *rapid.T) {
		base := rapid.StringMatching(`[a-z]{2,8}`).Draw(t, "base")
		child := rapid.StringMatching(`[a-z]{2,8}`).Draw(t, "child")
		// Case-colliding duplicate file must always be rejected.
		if err := validateSkillFiles([]SkillFileInput{
			{RelPath: base + ".md", Content: "a"},
			{RelPath: strings.ToUpper(base) + ".md", Content: "b"},
		}); err == nil {
			t.Fatalf("validateSkillFiles accepted case-colliding paths %q / %q", base+".md", strings.ToUpper(base)+".md")
		}
		// File/directory prefix overlap must always be rejected.
		if err := validateSkillFiles([]SkillFileInput{
			{RelPath: base, Content: "a"},
			{RelPath: base + "/" + child, Content: "b"},
		}); err == nil {
			t.Fatalf("validateSkillFiles accepted file/dir overlap %q / %q", base, base+"/"+child)
		}
	})
}

func FuzzParseMentions(f *testing.F) {
	f.Add("[Secret](mention://doc/00000000-0000-4000-8000-000000000001)")
	f.Add("```\n[@a](mention://all/all)\n```\n<!-- [x](mention://doc/00000000-0000-4000-8000-000000000001) -->")
	f.Add("> ~~~\n> [x](mention://member/00000000-0000-4000-8000-000000000002)\nplain")
	f.Fuzz(func(t *testing.T, body string) {
		once := NeutralDocMentions(body)
		twice := NeutralDocMentions(once)
		if once != twice {
			t.Fatalf("NeutralDocMentions not idempotent on %q", body)
		}
		_ = ParseMentions(body)
	})
}
