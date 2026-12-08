package service

import (
	"testing"

	"github.com/google/uuid"
)

func TestIssueHandoffTruthTable(t *testing.T) {
	t.Parallel()
	member := uuid.New()
	memberHandler := StepHandler{Type: "member", ID: &member}
	for _, tc := range []struct {
		name        string
		input       HandoffInput
		handler     StepHandler
		stillMember bool
		want        bool
	}{
		{"status change", HandoffInput{StatusChanged: true, HasProject: true}, memberHandler, true, true},
		{"unchanged status", HandoffInput{HasProject: true}, memberHandler, true, false},
		{"no project on update", HandoffInput{StatusChanged: true}, memberHandler, true, false},
		{"explicit assignee on update", HandoffInput{StatusChanged: true, HasProject: true, SetsAssignee: true}, memberHandler, true, false},
		{"project change", HandoffInput{StatusChanged: true, HasProject: true, ChangesProject: true}, memberHandler, true, false},
		{"departed member", HandoffInput{StatusChanged: true, HasProject: true}, memberHandler, false, false},
		{"create", HandoffInput{Creating: true, HasProject: true}, memberHandler, true, true},
		{"no project on create", HandoffInput{Creating: true}, memberHandler, true, false},
		{"explicit assignee on create", HandoffInput{Creating: true, HasProject: true, SetsAssignee: true}, memberHandler, true, false},
		{"agent handler", HandoffInput{StatusChanged: true, HasProject: true}, StepHandler{Type: "agent", ID: &member}, true, true},
		{"squad handler", HandoffInput{StatusChanged: true, HasProject: true}, StepHandler{Type: "squad", ID: &member}, true, true},
		{"no handler", HandoffInput{StatusChanged: true, HasProject: true}, StepHandler{Type: "none", ID: &member}, true, false},
		{"missing handler ID", HandoffInput{StatusChanged: true, HasProject: true}, StepHandler{Type: "member"}, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ShouldHandoff(tc.input, tc.handler, tc.stillMember); got != tc.want {
				t.Errorf("ShouldHandoff = %t, want %t", got, tc.want)
			}
		})
	}
}
