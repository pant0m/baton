package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"baton/server/pkg/protocol"
	"github.com/google/uuid"
)

func TestClaimAdvertisesSkillBundleAndPlatformCapabilities(t *testing.T) {
	t.Parallel()
	runID := uuid.New()
	var gotClaim protocol.ClaimRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/daemon/runs/claim" {
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&gotClaim); err != nil {
			t.Errorf("decode claim: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		respond(t, w, protocol.RunExecutionBundle{Run: protocol.RunDescriptor{ID: runID}})
	}))
	defer server.Close()

	client, err := newClient(Config{APIURL: server.URL}, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Claim(t.Context(), uuid.New(), 1); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(gotClaim.Capabilities, protocol.DaemonCapabilitySkillBundlesV1) ||
		!slices.Contains(gotClaim.Capabilities, protocol.DaemonCapabilityPlatformSkillV1) {
		t.Fatalf("ClaimRequest.Capabilities = %v, want %q and %q",
			gotClaim.Capabilities, protocol.DaemonCapabilitySkillBundlesV1, protocol.DaemonCapabilityPlatformSkillV1)
	}
}

func TestCollectRunSkillsAndRefsDeduplicateWithoutEmbeddedFallback(t *testing.T) {
	t.Parallel()
	builtin := protocol.SkillBundle{
		ID:          protocol.ChiefOfStaffSkillID,
		Name:        protocol.ChiefOfStaffSkillName,
		Description: "Built-in",
		Source:      protocol.SkillSourceBuiltin,
		Content:     "---\nname: baton-chief-of-staff\ndescription: Built-in\n---\nPlaybook\n",
	}
	skillA := protocol.SkillBundle{ID: uuid.New(), Name: "skill-a", Description: "A", Source: protocol.SkillSourceWorkspace, Content: "---\nname: skill-a\ndescription: A\n---\nBody A"}
	skillB := protocol.SkillBundle{ID: uuid.New(), Name: "skill-b", Description: "B", Source: protocol.SkillSourceWorkspace, Content: "---\nname: skill-b\ndescription: B\n---\nBody B"}

	// Old-server-shaped chief claim without built-in skill must NOT inject an embedded fallback.
	oldServerChief := collectRunSkills(&protocol.RunExecutionBundle{
		Agent:  protocol.AgentExecutionConfig{IsChiefOfStaff: true},
		Skills: []protocol.SkillBundle{skillA},
		Chat:   &protocol.ChatExecutionSnapshot{RequestedSkill: &skillB},
	})
	if len(oldServerChief) != 2 || oldServerChief[0].ID != skillA.ID || oldServerChief[1].ID != skillB.ID {
		t.Fatalf("oldServerChief skills = %+v, want [skill-a, skill-b]", oldServerChief)
	}

	// Server-delivered built-in skill stays first and deduplicates duplicates by ID.
	withBuiltin := collectRunSkills(&protocol.RunExecutionBundle{
		Agent:  protocol.AgentExecutionConfig{IsChiefOfStaff: true},
		Skills: []protocol.SkillBundle{builtin, skillA, builtin},
		Chat:   &protocol.ChatExecutionSnapshot{RequestedSkill: &skillA},
	})
	if len(withBuiltin) != 2 || withBuiltin[0].ID != protocol.ChiefOfStaffSkillID || withBuiltin[1].ID != skillA.ID {
		t.Fatalf("withBuiltin skills = %+v, want [builtin, skill-a]", withBuiltin)
	}

	// SkillRefs preserve order and deduplicate RequestedSkillRef by ID.
	refBuiltin := protocol.SkillRefFromBundle(builtin)
	refA := protocol.SkillRefFromBundle(skillA)
	refB := protocol.SkillRefFromBundle(skillB)
	refs := collectRunSkillRefs(&protocol.RunExecutionBundle{
		Agent:     protocol.AgentExecutionConfig{IsChiefOfStaff: true},
		SkillRefs: []protocol.SkillRef{refBuiltin, refA, refBuiltin},
		Chat:      &protocol.ChatExecutionSnapshot{RequestedSkillRef: &refB},
	})
	if len(refs) != 3 || refs[0].ID != refBuiltin.ID || refs[1].ID != refA.ID || refs[2].ID != refB.ID {
		t.Fatalf("collectRunSkillRefs = %+v, want [builtin, skill-a, skill-b]", refs)
	}
	dedupRefs := collectRunSkillRefs(&protocol.RunExecutionBundle{
		SkillRefs: []protocol.SkillRef{refA},
		Chat:      &protocol.ChatExecutionSnapshot{RequestedSkillRef: &refA},
	})
	if len(dedupRefs) != 1 || dedupRefs[0].ID != refA.ID {
		t.Fatalf("dedupRefs = %+v, want [skill-a]", dedupRefs)
	}
}

func TestSkillRefCacheHitMissAndHashVerification(t *testing.T) {
	t.Parallel()
	workDir := t.TempDir()
	root, err := os.OpenRoot(workDir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	mgr := SkillManager{DataDir: t.TempDir()}

	builtinBundle := protocol.SkillBundle{
		ID:          protocol.ChiefOfStaffSkillID,
		Name:        protocol.ChiefOfStaffSkillName,
		Description: "Built-in workflow",
		Source:      protocol.SkillSourceBuiltin,
		Content:     "---\nname: baton-chief-of-staff\ndescription: Built-in workflow\n---\n# Playbook\n",
	}
	builtinBundle.ContentHash = protocol.SkillBundleHash(builtinBundle)
	builtinBundle.SizeBytes = protocol.SkillBundleSizeBytes(builtinBundle)

	wsV1 := protocol.SkillBundle{
		ID:          uuid.New(),
		Name:        "deploy-check",
		Description: "Deploy v1",
		Source:      protocol.SkillSourceWorkspace,
		Content:     "---\nname: deploy-check\ndescription: Deploy v1\n---\nVersion 1\n",
		Files:       []protocol.SkillFileBundle{{RelPath: "scripts/check.sh", Content: "#!/bin/sh\necho v1\n"}},
	}
	wsV1.ContentHash = protocol.SkillBundleHash(wsV1)
	wsV1.SizeBytes = protocol.SkillBundleSizeBytes(wsV1)

	wsV2 := wsV1
	wsV2.Content = "---\nname: deploy-check\ndescription: Deploy v2\n---\nVersion 2\n"
	wsV2.Description = "Deploy v2"
	wsV2.ContentHash = protocol.SkillBundleHash(wsV2)
	wsV2.SizeBytes = protocol.SkillBundleSizeBytes(wsV2)

	catalog := map[string]protocol.SkillBundle{
		builtinBundle.ContentHash: builtinBundle,
		wsV1.ContentHash:          wsV1,
		wsV2.ContentHash:          wsV2,
	}

	var fetchCalls int
	var lastFetched []protocol.ResolveRunSkillRef
	fetch := func(_ context.Context, refs []protocol.ResolveRunSkillRef) ([]protocol.SkillBundle, error) {
		fetchCalls++
		lastFetched = slices.Clone(refs)
		out := make([]protocol.SkillBundle, 0, len(refs))
		for _, ref := range refs {
			b, ok := catalog[ref.ContentHash]
			if !ok {
				return nil, errors.New("not found in test catalog")
			}
			out = append(out, b)
		}
		return out, nil
	}

	refsV1 := []protocol.SkillRef{protocol.SkillRefFromBundle(builtinBundle), protocol.SkillRefFromBundle(wsV1)}

	// 1. Cold cache: fetches both skills and stages them.
	staged1, err := mgr.injectRefs(t.Context(), root, refsV1, fetch)
	if err != nil {
		t.Fatalf("cold injectRefs failed: %v", err)
	}
	if fetchCalls != 1 || len(lastFetched) != 2 {
		t.Fatalf("cold fetchCalls=%d lastFetched=%+v, want 1 call with 2 refs", fetchCalls, lastFetched)
	}
	if len(staged1) != 2 || staged1[0].Name != protocol.ChiefOfStaffSkillName || staged1[0].Source != "platform" ||
		staged1[1].Name != "deploy-check" || staged1[1].Source != "bundle" {
		t.Fatalf("unexpected staged1 = %+v", staged1)
	}
	if data, err := os.ReadFile(filepath.Join(staged1[1].DirPath, "scripts", "check.sh")); err != nil || !strings.Contains(string(data), "v1") {
		t.Fatalf("staged supporting file mismatch: %q %v", data, err)
	}

	// 2. Warm cache: 0 resolve calls, identical staged paths!
	staged2, err := mgr.injectRefs(t.Context(), root, refsV1, fetch)
	if err != nil {
		t.Fatalf("warm injectRefs failed: %v", err)
	}
	if fetchCalls != 1 {
		t.Fatalf("warm cache made unexpected fetch call: count=%d", fetchCalls)
	}
	if !slices.Equal(staged1, staged2) {
		t.Fatalf("warm cache returned different staged skills:\n1: %+v\n2: %+v", staged1, staged2)
	}

	// 3. Partial cache miss (workspace skill updated to v2): fetches ONLY wsV2!
	refsV2 := []protocol.SkillRef{protocol.SkillRefFromBundle(builtinBundle), protocol.SkillRefFromBundle(wsV2)}
	staged3, err := mgr.injectRefs(t.Context(), root, refsV2, fetch)
	if err != nil {
		t.Fatalf("partial miss injectRefs failed: %v", err)
	}
	if fetchCalls != 2 || len(lastFetched) != 1 || lastFetched[0].ID != wsV2.ID || lastFetched[0].ContentHash != wsV2.ContentHash {
		t.Fatalf("partial miss fetchCalls=%d lastFetched=%+v", fetchCalls, lastFetched)
	}
	if staged3[0] != staged1[0] || staged3[1].DirPath == staged1[1].DirPath {
		t.Fatalf("expected reused builtin and new wsV2 dir: %+v vs %+v", staged3, staged1)
	}

	// 4. Missing staged file on disk triggers cache miss and transparent re-fetch.
	if err := os.Remove(filepath.Join(staged3[1].DirPath, "scripts", "check.sh")); err != nil {
		t.Fatal(err)
	}
	staged4, err := mgr.injectRefs(t.Context(), root, refsV2, fetch)
	if err != nil {
		t.Fatalf("re-fetch after file removal failed: %v", err)
	}
	if fetchCalls != 3 || len(lastFetched) != 1 || lastFetched[0].ContentHash != wsV2.ContentHash {
		t.Fatalf("expected cache miss re-fetch for damaged dir: calls=%d fetched=%+v", fetchCalls, lastFetched)
	}
	if _, err := os.Stat(filepath.Join(staged4[1].DirPath, "scripts", "check.sh")); err != nil {
		t.Fatalf("re-fetched skill did not restore supporting file: %v", err)
	}

	// 5. Hash mismatch returned by server is rejected and does NOT poison cache.
	tamperedRef := protocol.SkillRef{
		ID:          uuid.New(),
		Name:        "tampered",
		Source:      protocol.SkillSourceWorkspace,
		ContentHash: strings.Repeat("a", 64),
		SizeBytes:   12,
	}
	_, err = mgr.injectRefs(t.Context(), root, []protocol.SkillRef{tamperedRef}, func(_ context.Context, _ []protocol.ResolveRunSkillRef) ([]protocol.SkillBundle, error) {
		return []protocol.SkillBundle{{
			ID:      tamperedRef.ID,
			Name:    "tampered",
			Content: "different body",
			Source:  protocol.SkillSourceWorkspace,
		}}, nil
	})
	if !errors.Is(err, errSkillResolveMismatch) {
		t.Fatalf("tampered bundle err = %v, want errSkillResolveMismatch", err)
	}
}

func TestNewDaemonAgainstOldServerRunsWithoutChiefSkillAndLogsOnce(t *testing.T) {
	t.Parallel()
	workDir := t.TempDir()
	root, err := os.OpenRoot(workDir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	var logs bytes.Buffer
	client, err := newClient(Config{APIURL: "http://127.0.0.1:1"}, "")
	if err != nil {
		t.Fatal(err)
	}
	d := &daemon{
		cfg:    Config{Log: &logs},
		client: client,
		skills: SkillManager{DataDir: t.TempDir()},
	}

	wsSkill := protocol.SkillBundle{
		ID:          uuid.New(),
		Name:        "workspace-only",
		Description: "Regular skill",
		Content:     "---\nname: workspace-only\ndescription: Regular skill\n---\nBody\n",
	}
	oldServerClaim := &protocol.RunExecutionBundle{
		Run:    protocol.RunDescriptor{ID: uuid.New(), Scope: "chat"},
		Agent:  protocol.AgentExecutionConfig{IsChiefOfStaff: true, Name: "接力官"},
		Skills: []protocol.SkillBundle{wsSkill},
	}

	// First run: succeeds without chief built-in skill, logs warning once.
	staged1, err := d.prepareRunSkills(t.Context(), oldServerClaim.Run.ID, root, oldServerClaim)
	if err != nil {
		t.Fatalf("first old-server run failed: %v", err)
	}
	if len(staged1) != 1 || staged1[0].Name != "workspace-only" {
		t.Fatalf("unexpected staged skills on old server: %+v", staged1)
	}
	// Second run: succeeds and does NOT log the warning a second time.
	staged2, err := d.prepareRunSkills(t.Context(), uuid.New(), root, oldServerClaim)
	if err != nil || len(staged2) != 1 {
		t.Fatalf("second old-server run failed: %+v %v", staged2, err)
	}
	if count := strings.Count(logs.String(), "without server-delivered built-in skill"); count != 1 {
		t.Fatalf("expected warning logged once, got count=%d logs=%q", count, logs.String())
	}
}

func TestDaemonResolveRunSkillsOverHTTPWithCache(t *testing.T) {
	t.Parallel()
	runID1, runID2 := uuid.New(), uuid.New()
	rtID := uuid.New()

	builtin := protocol.SkillBundle{
		ID:          protocol.ChiefOfStaffSkillID,
		Name:        protocol.ChiefOfStaffSkillName,
		Description: "Built-in",
		Source:      protocol.SkillSourceBuiltin,
		Content:     "---\nname: baton-chief-of-staff\ndescription: Built-in\n---\nPlaybook\n",
	}
	builtin.ContentHash = protocol.SkillBundleHash(builtin)
	builtin.SizeBytes = protocol.SkillBundleSizeBytes(builtin)

	var resolveHits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/skills/resolve") {
			resolveHits.Add(1)
			var req protocol.ResolveRunSkillsRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Errorf("decode resolve request: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if req.RuntimeID != rtID || req.Generation != 2 || len(req.Refs) != 1 || req.Refs[0].ID != builtin.ID {
				t.Errorf("unexpected resolve request: %+v", req)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			respond(t, w, protocol.ResolveRunSkillsResponse{Skills: []protocol.SkillBundle{builtin}})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	var logs bytes.Buffer
	client, err := newClient(Config{APIURL: server.URL, PAT: "bat_test", WorkspaceID: uuid.NewString()}, "")
	if err != nil {
		t.Fatal(err)
	}
	d := &daemon{
		cfg:     Config{Log: &logs},
		client:  client,
		runtime: protocol.RegisteredRuntime{ID: rtID, Generation: 2},
		skills:  SkillManager{DataDir: t.TempDir()},
	}

	workDir := t.TempDir()
	root, err := os.OpenRoot(workDir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	bundle := &protocol.RunExecutionBundle{
		Run:       protocol.RunDescriptor{ID: runID1, Scope: "chat"},
		Agent:     protocol.AgentExecutionConfig{IsChiefOfStaff: true},
		SkillRefs: []protocol.SkillRef{protocol.SkillRefFromBundle(builtin)},
	}
	staged1, err := d.prepareRunSkills(t.Context(), runID1, root, bundle)
	if err != nil || len(staged1) != 1 || staged1[0].Source != "platform" {
		t.Fatalf("first resolve failed: %+v %v", staged1, err)
	}
	if resolveHits.Load() != 1 {
		t.Fatalf("resolveHits after run 1 = %d, want 1", resolveHits.Load())
	}

	// Second run reuses cache without calling /skills/resolve.
	bundle.Run.ID = runID2
	staged2, err := d.prepareRunSkills(t.Context(), runID2, root, bundle)
	if err != nil || !slices.Equal(staged1, staged2) {
		t.Fatalf("second resolve failed: %+v %v", staged2, err)
	}
	if resolveHits.Load() != 1 {
		t.Fatalf("resolveHits after run 2 = %d, want 1 (cache hit)", resolveHits.Load())
	}
	if logs.Len() != 0 {
		t.Fatalf("unexpected log output on server-delivered chief skill: %q", logs.String())
	}
}

func TestSkillResolveErrorClassification(t *testing.T) {
	t.Parallel()
	if !isTransientSkillResolveError(errSkillResolveMismatch) {
		t.Fatal("errSkillResolveMismatch must be transient")
	}
	for _, tc := range []struct {
		err       error
		transient bool
		ended     bool
	}{
		{&apiError{status: http.StatusNotFound, code: "not_found"}, false, true},
		{&apiError{status: http.StatusConflict, code: "run_not_active"}, false, true},
		{&apiError{status: http.StatusConflict, code: "run_already_finished"}, false, true},
		{&apiError{status: http.StatusNotFound, code: "skill_not_found"}, true, false},
		{&apiError{status: http.StatusConflict, code: "skill_hash_mismatch"}, true, false},
		{&apiError{status: http.StatusServiceUnavailable, code: "unavailable"}, true, false},
		{&apiError{status: http.StatusForbidden, code: "forbidden"}, false, false},
		{&skillResolveFetchError{err: errors.New("connection reset")}, true, false},
		{errors.New("invalid SKILL.md frontmatter"), false, false},
	} {
		if got := isTransientSkillResolveError(tc.err); got != tc.transient {
			t.Errorf("isTransientSkillResolveError(%v) = %t, want %t", tc.err, got, tc.transient)
		}
		if got := isSkillResolveRunEnded(tc.err); got != tc.ended {
			t.Errorf("isSkillResolveRunEnded(%v) = %t, want %t", tc.err, got, tc.ended)
		}
	}
}
