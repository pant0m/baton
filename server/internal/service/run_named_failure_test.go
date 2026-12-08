package service_test

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"

	"baton/server/internal/service"
	"baton/server/pkg/agent"
	db "baton/server/pkg/db/generated"
)

// Each named failure arrives from an executor that classified it and from one that only reports
// the CLI's words; both end the run for good with its own public text.
func TestNamedFailuresFinishPermanentlyWithTheirOwnText(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		message string
		code    string
		public  string
	}{
		{"model unavailable", "exit status 1: Model not found: grok-9", agent.FailureCodeModelUnavailable,
			"run failed (the model is not available in the runtime's CLI)"},
		{"model unresponsive", "exit status 1: The model did not answer within 300s, the headless retry deadline", agent.FailureCodeModelUnresponsive,
			"run failed (the model did not respond in time; check the model name and the provider, then retry)"},
		{"context exhausted", "Prompt is too long", agent.FailureCodeContextExhausted,
			"run failed (the conversation no longer fits the model's context window)"},
		{"content filtered", "Output blocked by content filtering policy", agent.FailureCodeContentFiltered,
			"run failed (the model provider refused the content)"},
	} {
		for _, classified := range []bool{true, false} {
			name := tc.name + "/older executor"
			if classified {
				name = tc.name + "/classified"
			}
			t.Run(name, func(t *testing.T) {
				f := newRunFixture(t)
				issue := f.createRunIssue(t, "todo")
				id := f.seedRun(t, issue.ID)
				f.mustClaim(t, id)
				req := f.finishRequest("failed", agent.FailureTransient)
				req.FailureMessage = tc.message
				if classified {
					req.FailureKind, req.FailureCode = agent.ClassifyFailure(tc.message), agent.ClassifyFailureCode(tc.message)
				}
				res, err := f.runs.FinishRun(t.Context(), f.ws, f.owner, id, req)
				if err != nil {
					t.Fatal(err)
				}
				if res.RetryRunID != nil {
					t.Fatalf("%s was retried automatically", tc.code)
				}
				r, err := f.q.GetRunInternal(t.Context(), db.GetRunInternalParams{WorkspaceID: f.ws, ID: id})
				if err != nil {
					t.Fatal(err)
				}
				if r.FailureKind != agent.FailurePermanent || r.FailureMessage != tc.public {
					t.Fatalf("stored %q / %q, want permanent / %q", r.FailureKind, r.FailureMessage, tc.public)
				}
				if got := service.PublicRunFailureMessage(r.Status, r.FailureKind, r.FailureMessage); got != tc.public {
					t.Fatalf("public message = %q", got)
				}
			})
		}
	}
}

// The executor's model check reports the code; the server names the model, the CLI and the machine
// from its own records.
func TestModelCheckFailuresNameTheModelCLIAndMachine(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		code, model, level, want string
	}{
		{agent.FailureCodeModelUnavailable, "grok-9", "", `run failed (model "grok-9" is not available in test-cli on Laptop)`},
		{agent.FailureCodeThinkingLevelUnsupported, "opus", "max", `run failed (thinking level "max" is not available for model "opus" in test-cli on Laptop)`},
		// Without a configured model nothing names it, so the plain text stands.
		{agent.FailureCodeModelUnavailable, "", "", "run failed (the model is not available in the runtime's CLI)"},
		{agent.FailureCodeThinkingLevelUnsupported, "", "max", "run failed (the thinking level is not available for the model)"},
	} {
		t.Run(tc.code+"/"+tc.model, func(t *testing.T) {
			f := newRunFixture(t)
			if _, err := f.agents.Update(service.WithMemberActor(t.Context(), f.owner), f.ws, f.agent, service.AgentInput{Model: &tc.model, ThinkingLevel: &tc.level}); err != nil {
				t.Fatal(err)
			}
			issue := f.createRunIssue(t, "todo")
			id := f.seedRun(t, issue.ID)
			f.mustClaim(t, id)
			req := f.finishRequest("failed", agent.FailurePermanent)
			req.FailureCode = tc.code
			req.FailureMessage = `model not available: "grok-9" is not in the CLI's model list (Grok on /Users/alice/private-host)`
			res, err := f.runs.FinishRun(t.Context(), f.ws, f.owner, id, req)
			if err != nil || res.RetryRunID != nil {
				t.Fatalf("finish = %+v, %v", res, err)
			}
			r, err := f.q.GetRunInternal(t.Context(), db.GetRunInternalParams{WorkspaceID: f.ws, ID: id})
			if err != nil {
				t.Fatal(err)
			}
			if r.FailureKind != agent.FailurePermanent || r.FailureMessage != tc.want {
				t.Fatalf("stored %q / %q, want permanent / %q", r.FailureKind, r.FailureMessage, tc.want)
			}
			if got := service.PublicRunFailureMessage(r.Status, r.FailureKind, r.FailureMessage); got != tc.want {
				t.Fatalf("public message = %q", got)
			}
		})
	}
}

// A conversation that no longer fits must not resume in the same session on the next run.
func TestContextExhaustedDropsTheIssueSession(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		message     string
		keepSession bool
	}{
		{"Prompt is too long", false},
		{"exit status 1: some other failure", true},
	} {
		t.Run(tc.message, func(t *testing.T) {
			f := newRunFixture(t)
			issue := f.createRunIssue(t, "todo")
			id := f.seedRun(t, issue.ID)
			f.mustClaim(t, id)
			req := f.finishRequest("failed", agent.ClassifyFailure(tc.message))
			req.FailureCode = agent.ClassifyFailureCode(tc.message)
			req.FailureMessage = tc.message
			req.SessionID = "session-1"
			if _, err := f.runs.FinishRun(t.Context(), f.ws, f.owner, id, req); err != nil {
				t.Fatal(err)
			}
			_, err := f.q.GetAgentIssueSession(t.Context(), db.GetAgentIssueSessionParams{WorkspaceID: f.ws, AgentID: f.agent, IssueID: issue.ID, RuntimeID: f.claim.RuntimeID})
			if kept := err == nil; kept != tc.keepSession {
				t.Fatalf("session kept = %v (%v), want %v", kept, err, tc.keepSession)
			}
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				t.Fatal(err)
			}
		})
	}
}

// Like an authentication failure, a model the runtime cannot run fails over to a route that names
// another runtime or model when the person asked for it.
func TestModelFailuresFailOverWhenARouteAsksForThem(t *testing.T) {
	t.Parallel()
	for _, code := range []string{agent.FailureCodeModelUnavailable, agent.FailureCodeThinkingLevelUnsupported} {
		t.Run(code, func(t *testing.T) {
			f := newRunFixture(t)
			routes := []service.FallbackRoute{{RuntimeID: f.claim.RuntimeID, Model: "grok-4.7", OnErrors: []string{code}}}
			if _, err := f.agents.Update(service.WithMemberActor(t.Context(), f.owner), f.ws, f.agent, service.AgentInput{FallbackRoutes: &routes}); err != nil {
				t.Fatal(err)
			}
			issue := f.createRunIssue(t, "todo")
			id := f.seedRun(t, issue.ID)
			f.mustClaim(t, id)
			req := f.finishRequest("failed", agent.FailurePermanent)
			req.FailureCode = code
			res, err := f.runs.FinishRun(t.Context(), f.ws, f.owner, id, req)
			if err != nil || res.RetryRunID == nil {
				t.Fatalf("finish = %+v, %v; want a failover run", res, err)
			}
			next, err := f.q.GetRunInternal(t.Context(), db.GetRunInternalParams{WorkspaceID: f.ws, ID: *res.RetryRunID})
			if err != nil || next.RouteReason != code || next.EffectiveModel != "grok-4.7" || next.TriggerKind != "failover" {
				t.Fatalf("failover run = %+v, %v", next, err)
			}
		})
	}
	t.Run("not without the route asking", func(t *testing.T) {
		f := newRunFixture(t)
		routes := []service.FallbackRoute{{RuntimeID: f.claim.RuntimeID, Model: "grok-4.7", OnErrors: []string{"transient", "auth_failed"}}}
		if _, err := f.agents.Update(service.WithMemberActor(t.Context(), f.owner), f.ws, f.agent, service.AgentInput{FallbackRoutes: &routes}); err != nil {
			t.Fatal(err)
		}
		issue := f.createRunIssue(t, "todo")
		id := f.seedRun(t, issue.ID)
		f.mustClaim(t, id)
		req := f.finishRequest("failed", agent.FailurePermanent)
		req.FailureCode = agent.FailureCodeModelUnavailable
		if res, err := f.runs.FinishRun(t.Context(), f.ws, f.owner, id, req); err != nil || res.RetryRunID != nil {
			t.Fatalf("finish = %+v, %v; want no further run", res, err)
		}
	})
}

func TestPublicRunFailureMessageKeepsOnlyKnownModelTexts(t *testing.T) {
	t.Parallel()
	for stored, want := range map[string]string{
		`run failed (model "grok-9" is not available in Grok on build-mac)`:                                 `run failed (model "grok-9" is not available in Grok on build-mac)`,
		`run failed (thinking level "max" is not available for model "opus" in Claude Code on Alice's Mac)`: `run failed (thinking level "max" is not available for model "opus" in Claude Code on Alice's Mac)`,
		`run failed (model "grok 9; rm" is not available in Grok on build-mac)`:                             "run failed (permanent error)",
		`model not available: "grok-9" (/Users/alice/private)`:                                              "run failed (permanent error)",
	} {
		if got := service.PublicRunFailureMessage("failed", "permanent", stored); got != want {
			t.Errorf("PublicRunFailureMessage(%q) = %q, want %q", stored, got, want)
		}
	}
}
