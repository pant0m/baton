package service_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/service"
)

func workflowSteps(keys ...string) []service.Step {
	steps := make([]service.Step, 0, len(keys))
	for _, key := range keys {
		steps = append(steps, service.Step{StatusKey: key, Handler: service.StepHandler{Type: "none"}})
	}
	return steps
}

func stepKeys(steps []service.Step) []string {
	keys := make([]string, 0, len(steps))
	for _, step := range steps {
		keys = append(keys, step.StatusKey)
	}
	return keys
}

func TestNormalizeStepsFixesHeadAndTail(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ input, want []string }{
		{[]string{"done", "review", "todo", "cancelled", "backlog", "blocked", "in_progress"},
			[]string{"backlog", "todo", "review", "in_progress", "blocked", "done", "cancelled"}},
		{[]string{"cancelled", "done", "review", "todo"}, []string{"todo", "review", "done", "cancelled"}},
	} {
		steps := workflowSteps(tc.input...)
		got := service.NormalizeSteps(steps)
		if !slices.Equal(stepKeys(got), tc.want) || !slices.Equal(stepKeys(steps), tc.input) {
			t.Fatalf("NormalizeSteps = %v, input = %v, want %v with input preserved", stepKeys(got), stepKeys(steps), tc.want)
		}
		for i, step := range got {
			if int(step.Position) != i {
				t.Errorf("%q position = %d, want %d", step.StatusKey, step.Position, i)
			}
		}
	}
}

func TestRequiredStatuses(t *testing.T) {
	t.Parallel()
	required := []string{"todo", "done", "cancelled"}
	for i, missing := range required {
		t.Run(missing, func(t *testing.T) {
			keys := slices.Delete(slices.Clone(required), i, i+1)
			err := service.ValidateSteps(workflowSteps(keys...))
			requireStatusValidation(t, err, "steps")
			if err == nil || !strings.Contains(err.Error(), missing) {
				t.Errorf("error = %v, want missing key %q", err, missing)
			}
		})
	}
	err := service.ValidateSteps(workflowSteps("todo", "done", "cancelled", "todo"))
	requireStatusValidation(t, err, "steps")
}

func TestWorkflowNoHandoffOnBacklogDoneCancelled(t *testing.T) {
	t.Parallel()
	for _, i := range []int{0, 2, 3} {
		steps := workflowSteps("backlog", "todo", "done", "cancelled")
		t.Run(steps[i].StatusKey, func(t *testing.T) {
			for _, kind := range []string{"member", "agent", "squad"} {
				steps[i].Handler = service.StepHandler{Type: kind, ID: new(uuid.New())}
				requireStatusValidation(t, service.ValidateSteps(steps), fmt.Sprintf("steps[%d].handler_type", i))
			}
		})
	}
}

func TestWorkflowSquadHandlerRequiresID(t *testing.T) {
	t.Parallel()
	steps := workflowSteps("todo", "in_review", "done", "cancelled")
	for _, id := range []*uuid.UUID{nil, new(uuid.Nil)} {
		steps[1].Handler = service.StepHandler{Type: "squad", ID: id}
		requireStatusValidation(t, service.ValidateSteps(steps), "steps[1].handler_id")
	}
	for _, kind := range []string{"agent", "squad"} {
		steps[1].Handler = service.StepHandler{Type: kind, ID: new(uuid.New())}
		if err := service.ValidateSteps(steps); err != nil {
			t.Fatalf("in_review with %s handler: %v", kind, err)
		}
	}
}

func TestNextAndBackMustBeOtherStepsOfTheWorkflow(t *testing.T) {
	t.Parallel()
	for _, field := range []string{"next_status_key", "back_status_key"} {
		for _, target := range []string{"todo", "unknown", "done"} {
			t.Run(field+"/"+target, func(t *testing.T) {
				steps := workflowSteps("todo", "done", "cancelled")
				if field == "next_status_key" {
					steps[0].NextStatusKey = &target
				} else {
					steps[0].BackStatusKey = &target
				}
				err := service.ValidateSteps(steps)
				if target == "done" {
					if err != nil {
						t.Fatal(err)
					}
				} else {
					requireStatusValidation(t, err, "steps[0]."+field)
				}
			})
		}
	}
}

func TestDefaultNext(t *testing.T) {
	t.Parallel()
	steps := workflowSteps("backlog", "todo", "in_progress", "in_review", "custom_closed", "blocked", "custom_done", "done", "cancelled")
	steps[4].Category, steps[6].Category, steps[7].Category, steps[8].Category = "closed", "done", "done", "closed"
	for _, tc := range []struct{ key, want string }{
		{"backlog", "todo"}, {"todo", "in_progress"}, {"in_progress", "in_review"}, {"in_review", "custom_done"}, {"blocked", "custom_done"},
		{"done", ""}, {"cancelled", ""}, {"custom_closed", ""}, {"custom_done", ""}, {"missing", ""},
	} {
		t.Run(tc.key, func(t *testing.T) {
			got, ok := service.DefaultNext(steps, tc.key)
			if got != tc.want || ok != (tc.want != "") {
				t.Errorf("DefaultNext = %q, %t, want %q", got, ok, tc.want)
			}
		})
	}
}

func TestStepLimit(t *testing.T) {
	t.Parallel()
	keys := []string{"todo", "done", "cancelled"}
	for i := range 48 {
		keys = append(keys, fmt.Sprintf("custom_%d", i))
	}
	if err := service.ValidateSteps(workflowSteps(keys[:50]...)); err != nil {
		t.Fatal(err)
	}
	requireStatusValidation(t, service.ValidateSteps(workflowSteps(keys...)), "steps")
}

func TestWorkflowRejectsStoredForbiddenHandler(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	for _, key := range []string{"backlog", "done", "cancelled"} {
		t.Run(key, func(t *testing.T) {
			in := workflowInput("Forbidden "+key, "backlog")
			workflow := f.create(t, in)
			id := uuid.New()
			if _, err := f.pool.Exec(t.Context(), `UPDATE workflow_steps SET handler_type = 'agent', handler_id = $1
				WHERE workspace_id = $2 AND workflow_id = $3 AND status_key = $4`, id, f.ws, workflow.ID, key); err != nil {
				t.Fatal(err)
			}
			stored, err := f.Get(t.Context(), f.ws, workflow.ID)
			if err != nil {
				t.Fatal(err)
			}
			in.Steps = stored.Steps
			if _, err := f.Update(t.Context(), f.ws, workflow.ID, in); err == nil ||
				!strings.Contains(err.Error(), key+" requires a none handler") {
				t.Fatalf("resubmitting %s handler: %v", key, err)
			}
		})
	}
}
