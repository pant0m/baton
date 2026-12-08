package service_test

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"testing"

	"baton/server/internal/service"
)

var sqlStringLiteral = regexp.MustCompile(`'([a-z_]+)'`)

func readServerFile(t *testing.T, rel string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", rel))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func sqlLiterals(fragment string) []string {
	var out []string
	for _, m := range sqlStringLiteral.FindAllStringSubmatch(fragment, -1) {
		out = append(out, m[1])
	}
	return out
}

// TestPrioritiesMatchIssueSortRank keeps service.Priorities in the order
// ListIssues ranks them: every named WHEN in rank order, then the ELSE branch
// for the least urgent priority.
func TestPrioritiesMatchIssueSortRank(t *testing.T) {
	t.Parallel()
	query := readServerFile(t, "pkg/db/queries/issues.sql")
	match := regexp.MustCompile(`(?s)CASE i\.priority (.*?) ELSE (\d+) END`).FindStringSubmatch(query)
	if match == nil {
		t.Fatal("issues.sql has no CASE i.priority ... ELSE n END rank; update this test")
	}
	whens := regexp.MustCompile(`WHEN '([a-z_]+)' THEN (\d+)`).FindAllStringSubmatch(match[1], -1)
	ranked := make([]string, 0, len(whens))
	for i, when := range whens {
		if want := i + 1; when[2] != strconv.Itoa(want) {
			t.Fatalf("priority %q has rank %s, want %d", when[1], when[2], want)
		}
		ranked = append(ranked, when[1])
	}
	if match[2] != strconv.Itoa(len(whens)+1) {
		t.Fatalf("ELSE rank %s, want %d", match[2], len(whens)+1)
	}
	want := service.Priorities[:len(service.Priorities)-1]
	if !slices.Equal(ranked, want) {
		t.Fatalf("issues.sql ranks %v, service.Priorities ranks %v", ranked, want)
	}
	if last := service.Priorities[len(service.Priorities)-1]; last != service.PriorityNone {
		t.Fatalf("least urgent priority is %q, want %q (the ELSE branch)", last, service.PriorityNone)
	}
}

// TestPrioritiesMatchCheckConstraints keeps service.Priorities equal to the
// values the issues and projects tables accept.
func TestPrioritiesMatchCheckConstraints(t *testing.T) {
	t.Parallel()
	for _, migration := range []string{"migrations/010_projects.up.sql", "migrations/011_issues.up.sql"} {
		match := regexp.MustCompile(`CHECK \(priority IN \(([^)]*)\)\)`).FindStringSubmatch(readServerFile(t, migration))
		if match == nil {
			t.Fatalf("%s has no priority CHECK constraint; update this test", migration)
		}
		if got := sqlLiterals(match[1]); !slices.Equal(got, service.Priorities) {
			t.Fatalf("%s accepts %v, service.Priorities is %v", migration, got, service.Priorities)
		}
	}
}

func TestValidPriority(t *testing.T) {
	t.Parallel()
	for _, p := range service.Priorities {
		if !service.ValidPriority(p) {
			t.Errorf("ValidPriority(%q) = false", p)
		}
	}
	for _, p := range []string{"", "URGENT", "critical", "none "} {
		if service.ValidPriority(p) {
			t.Errorf("ValidPriority(%q) = true", p)
		}
	}
}

func TestActorTypes(t *testing.T) {
	t.Parallel()
	cases := []struct {
		actorType         string
		actor, assignable bool
	}{
		{service.ActorMember, true, true},
		{service.ActorAgent, true, true},
		{service.ActorSquad, false, true},
		{"", false, false},
		{"issue", false, false},
		{"Member", false, false},
	}
	for _, c := range cases {
		if got := service.ValidActorType(c.actorType); got != c.actor {
			t.Errorf("ValidActorType(%q) = %v, want %v", c.actorType, got, c.actor)
		}
		if got := service.ValidAssigneeActorType(c.actorType); got != c.assignable {
			t.Errorf("ValidAssigneeActorType(%q) = %v, want %v", c.actorType, got, c.assignable)
		}
	}
}

func TestCanAdministerWorkspace(t *testing.T) {
	t.Parallel()
	for role, want := range map[string]bool{
		service.RoleOwner: true, service.RoleAdmin: true, service.RoleMember: false, "": false, "Owner": false,
	} {
		if got := service.CanAdministerWorkspace(role); got != want {
			t.Errorf("CanAdministerWorkspace(%q) = %v, want %v", role, got, want)
		}
	}
}
