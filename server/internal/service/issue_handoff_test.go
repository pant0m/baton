package service

import (
	"fmt"
	"testing"

	"github.com/google/uuid"
)

func TestIssueHandoffTruthTable(t *testing.T) {
	member := uuid.New()
	for flags := 0; flags < 64; flags++ {
		create, changed, project, setsAssignee, movesProject, present := flags&1 != 0, flags&2 != 0, flags&4 != 0, flags&8 != 0, flags&16 != 0, flags&32 != 0
		for _, kind := range []string{"none", "member", "agent", "squad"} {
			want := project && !setsAssignee && kind == "member" && present && (create || changed && !movesProject)
			step := StepHandler{Type: kind, ID: &member}
			got := ShouldHandoff(HandoffInput{Creating: create, StatusChanged: changed, HasProject: project, SetsAssignee: setsAssignee, ChangesProject: movesProject}, step, present)
			if got != want {
				t.Errorf("%s: got %v, want %v", fmt.Sprintf("flags=%06b kind=%s", flags, kind), got, want)
			}
		}
	}
	if ShouldHandoff(HandoffInput{Creating: true, HasProject: true}, StepHandler{Type: "member"}, true) {
		t.Error("missing handler ID allowed handoff")
	}
}
