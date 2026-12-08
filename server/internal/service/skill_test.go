package service_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
)

func TestSkillConflictsBindingsAndAtomicLimits(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	q := db.New(f.pool)
	s := service.NewSkillService(f.pool, q, statusClock)
	agent, err := service.NewAgentService(f.pool, q, statusClock).Create(t.Context(), f.ws, f.owner, service.AgentInput{Name: new("Reviewer")})
	if err != nil {
		t.Fatal(err)
	}
	name := strings.Repeat("a", 64)
	input := service.SkillImportBundle{Name: name, Description: "Review changes", Content: "# Start here",
		Files: []service.SkillFileInput{{RelPath: "docs/first.md", Content: "first"}}}
	importSkill := func(actor uuid.UUID, in service.SkillImportBundle, policy string) (service.ImportSkillResult, error) {
		return s.ImportBundle(t.Context(), f.ws, actor, in, policy)
	}
	result, err := importSkill(f.owner, input, "")
	if err != nil || result.Action != "created" || result.Skill == nil || !strings.HasPrefix(result.Skill.Content, "---\nname: ") {
		t.Fatalf("create result = %+v, %v", result, err)
	}
	original := *result.Skill
	if _, err := s.BindSkill(t.Context(), f.ws, agent.ID, original.ID, true); err != nil {
		t.Fatal(err)
	}
	_, err = importSkill(f.owner, input, "abort")
	var conflict service.ErrSkillNameConflict
	if !errors.As(err, &conflict) || conflict.ExistingID != original.ID {
		t.Fatalf("abort conflict = %v", err)
	}
	result, err = importSkill(f.owner, input, "skip")
	if err != nil || result.Action != "skipped" || result.ExistingID == nil || *result.ExistingID != original.ID {
		t.Fatalf("skip = %+v, %v", result, err)
	}
	for _, suffix := range []string{"-2", "-3"} {
		result, err := importSkill(f.owner, input, "rename")
		if err != nil || result.Action != "renamed" || result.Skill == nil || result.Skill.Name != name[:62]+suffix ||
			!strings.Contains(result.Skill.Content, result.Skill.Name) {
			t.Fatalf("rename = %+v, %v", result, err)
		}
	}
	tooLarge := strings.Repeat("x", service.MaxSkillFileBytes+1)
	bad := input
	bad.Files = []service.SkillFileInput{{RelPath: "oversized", Content: tooLarge}}
	_, err = importSkill(f.owner, bad, "overwrite")
	requireStatusValidation(t, err, "files")
	if _, err := s.PutFile(t.Context(), f.ws, original.ID, service.UpsertSkillFileInput{SkillFileInput: bad.Files[0]}); err == nil {
		t.Fatal("oversized file upsert succeeded")
	}
	bad.Files = make([]service.SkillFileInput, 9)
	chunk := strings.Repeat("s", service.MaxSkillFileBytes)
	for i := range bad.Files {
		bad.Files[i] = service.SkillFileInput{RelPath: fmt.Sprintf("file-%d", i), Content: chunk}
	}
	_, err = importSkill(f.owner, bad, "overwrite")
	requireStatusValidation(t, err, "files")
	bad.Files = make([]service.SkillFileInput, service.MaxSkillFiles+1)
	for i := range bad.Files {
		bad.Files[i].RelPath = fmt.Sprintf("file-%d", i)
	}
	_, err = importSkill(f.owner, bad, "overwrite")
	requireStatusValidation(t, err, "files")
	stored, err := s.Get(t.Context(), f.ws, original.ID)
	if err != nil || !reflect.DeepEqual(stored, original) {
		t.Fatalf("rejected writes modified skill: %+v, %v", stored, err)
	}

	input.SourceKind = "runtime"
	input.Files = []service.SkillFileInput{{RelPath: "second.md", Content: "second"}}
	result, err = importSkill(uuid.New(), input, "overwrite")
	if err != nil || result.Action != "overwritten" || result.Skill == nil ||
		result.Skill.ID != original.ID || result.Skill.CreatedBy != original.CreatedBy ||
		!result.Skill.CreatedAt.Equal(original.CreatedAt) || result.Skill.SourceKind != "runtime" ||
		!result.Skill.UpdatedAt.Equal(original.UpdatedAt.Add(time.Microsecond)) ||
		len(result.Skill.Files) != 1 || result.Skill.Files[0].RelPath != "second.md" {
		t.Fatalf("overwrite = %+v, %v", result, err)
	}

	err = pgx.BeginTxFunc(t.Context(), f.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		skills, err := service.LoadEnabledAgentSkills(t.Context(), q.WithTx(tx), f.ws, agent.ID)
		if err != nil || len(skills) != 1 || skills[0].ID != original.ID || len(skills[0].Files) != 1 {
			t.Fatalf("enabled snapshot = %+v, %v", skills, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.BindSkill(t.Context(), uuid.New(), agent.ID, original.ID, true); !errors.Is(err, service.ErrAgentNotFound) {
		t.Fatalf("foreign agent = %v", err)
	}
	if _, err := s.BindSkill(t.Context(), f.ws, agent.ID, uuid.New(), false); !errors.Is(err, service.ErrSkillNotFound) {
		t.Fatalf("missing skill = %v", err)
	}
	if _, err := s.BindSkill(t.Context(), f.ws, agent.ID, original.ID, false); err != nil {
		t.Fatal(err)
	}
	rows, err := service.LoadEnabledAgentSkills(t.Context(), q, f.ws, agent.ID)
	if err != nil || len(rows) != 0 {
		t.Fatalf("disabled skill appeared in snapshot: %+v, %v", rows, err)
	}
	if err := s.DeleteFile(t.Context(), f.ws, original.ID, "second.md"); err != nil {
		t.Fatal(err)
	}
	afterDelete, err := s.Get(t.Context(), f.ws, original.ID)
	if err != nil || len(afterDelete.Files) != 0 || !afterDelete.UpdatedAt.Equal(result.Skill.UpdatedAt.Add(time.Microsecond)) {
		t.Fatalf("delete file revision = %+v, %v", afterDelete, err)
	}
	if err := s.DeleteSkill(t.Context(), f.ws, original.ID); err != nil {
		t.Fatal(err)
	}
	bindings, err := s.ListAgentSkills(t.Context(), f.ws, agent.ID)
	if err != nil || len(bindings) != 0 {
		t.Fatalf("bindings remaining after delete: %+v, %v", bindings, err)
	}
	files, err := q.ListSkillFiles(t.Context(), db.ListSkillFilesParams{WorkspaceID: f.ws, SkillID: original.ID})
	if err != nil || len(files) != 0 {
		t.Fatalf("files remaining after delete: %+v, %v", files, err)
	}
}

type skillConflictLookup struct {
	db.DBTX
	beforeLookup func()
}

func (q skillConflictLookup) QueryRow(ctx context.Context, query string, args ...any) pgx.Row {
	if strings.HasPrefix(query, "-- name: GetSkillIDByName ") {
		q.beforeLookup()
	}
	return q.DBTX.QueryRow(ctx, query, args...)
}

func TestSkillUpdateRetriesDisappearingNameConflict(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	s := service.NewSkillService(f.pool, db.New(f.pool), statusClock)
	create := func(name string) *service.SkillDetail {
		t.Helper()
		result, err := s.ImportBundle(t.Context(), f.ws, f.owner, service.SkillImportBundle{
			Name: name, Description: "Review changes",
		}, "")
		if err != nil {
			t.Fatal(err)
		}
		return result.Skill
	}
	original, occupied := create("review"), create("taken")
	lookups := 0
	retrying := service.NewSkillService(f.pool, db.New(skillConflictLookup{DBTX: f.pool, beforeLookup: func() {
		lookups++
		if err := s.DeleteSkill(t.Context(), f.ws, occupied.ID); err != nil {
			t.Fatal(err)
		}
	}}), statusClock)
	got, err := retrying.Update(t.Context(), f.ws, original.ID, service.SkillPatch{Name: new("taken")})
	if err != nil || lookups != 1 || got.Name != "taken" || !got.UpdatedAt.Equal(original.UpdatedAt.Add(time.Microsecond)) {
		t.Fatalf("rename after %d conflict lookups = %+v, %v", lookups, got, err)
	}
}

func TestSkillUploadRejectsUnicodePathAliases(t *testing.T) {
	t.Parallel()
	for _, paths := range [][2]string{{"Σ.md", "ς.md"}, {"Σ/a.md", "ς"}, {"café.md", "cafe\u0301.md"}, {"ᾳ\u0315.md", "α\u0315ι.md"}} {
		t.Run(paths[0], func(t *testing.T) {
			_, err := service.ParseSkillUpload([]service.SkillFileInput{
				{RelPath: "SKILL.md", Content: "---\nname: review\ndescription: Review changes\n---\n"},
				{RelPath: paths[0]}, {RelPath: paths[1]},
			}, "", "")
			requireStatusValidation(t, err, "files")
		})
	}
}

type skillZIPEntry struct {
	name    string
	body    string
	symlink bool
}

func skillZIP(t *testing.T, entries ...skillZIPEntry) []byte {
	t.Helper()
	var data bytes.Buffer
	w := zip.NewWriter(&data)
	for _, entry := range entries {
		header := &zip.FileHeader{Name: entry.name, Method: zip.Deflate}
		if entry.symlink {
			header.CreatorVersion = 3 << 8
			header.ExternalAttrs = 0120777 << 16
		}
		f, err := w.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(entry.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

func TestSkillZIPValidation(t *testing.T) {
	t.Parallel()
	const manifest = "---\nname: release-checks\ndescription: >-\n  Review the\n  release checklist.\nmetadata:\n  version: '1'\n---\n# Checklist\n"
	for _, entry := range []skillZIPEntry{
		{name: "../out"}, {name: "/absolute"}, {name: "C:/drive"}, {name: "back\\slash"},
		{name: "skill.md"}, {name: "SKILL.md/child"}, {name: "SKILL.md"},
		{name: "symlink", body: "target", symlink: true},
		{name: "bomb", body: strings.Repeat("z", service.MaxSkillFileBytes+1)},
		{name: "invalid-utf8", body: "\xff"}, {name: "nul", body: "\x00"},
		{name: "other/SKILL.md", body: manifest},
	} {
		t.Run(entry.name, func(t *testing.T) {
			archive := skillZIP(t, skillZIPEntry{name: "SKILL.md", body: manifest}, entry)
			if _, err := service.ParseSkillZIP(archive, "", ""); err == nil {
				t.Fatal("invalid ZIP accepted")
			}
		})
	}
	archive := skillZIP(t, skillZIPEntry{name: "wrapper/"}, skillZIPEntry{name: "wrapper/docs/guide.md", body: "guide"},
		skillZIPEntry{name: "wrapper/SKILL.md", body: manifest})
	bundle, err := service.ParseSkillZIP(archive, "override", "")
	if err != nil || bundle.Name != "override" || bundle.Description != "Review the release checklist." ||
		len(bundle.Files) != 1 || bundle.Files[0].RelPath != "docs/guide.md" ||
		!strings.Contains(bundle.Content, "metadata:\n  version: '1'\n") || !strings.HasSuffix(bundle.Content, "# Checklist\n") {
		t.Fatalf("wrapped ZIP = %+v, %v", bundle, err)
	}
}

func TestSkillZIPCentralDirectoryEntryLimit(t *testing.T) {
	t.Parallel()
	entries := []skillZIPEntry{{name: "SKILL.md", body: "---\nname: review\ndescription: Review changes\n---\n"}}
	for i := range 2047 {
		entries = append(entries, skillZIPEntry{name: fmt.Sprintf("dir-%d/", i)})
	}
	atLimit := skillZIP(t, entries...)
	overLimit := skillZIP(t, append(entries, skillZIPEntry{name: "extra/"})...)
	for _, format := range []struct {
		name   string
		encode func([]byte, uint16) []byte
	}{
		{"ZIP", func(archive []byte, reported uint16) []byte {
			archive = bytes.Clone(archive)
			eocd := archive[len(archive)-22:]
			binary.LittleEndian.PutUint16(eocd[8:], reported)
			binary.LittleEndian.PutUint16(eocd[10:], reported)
			return archive
		}},
		{"ZIP64", skillZIP64End},
	} {
		t.Run(format.name, func(t *testing.T) {
			if _, err := service.ParseSkillZIP(format.encode(atLimit, 2048), "", ""); err != nil {
				t.Fatalf("ZIP at entry limit: %v", err)
			}
			// Underreport the count so archive/zip alone would return a format error.
			_, err := service.ParseSkillZIP(format.encode(overLimit, 1), "", "")
			var validation service.ErrValidation
			if !errors.As(err, &validation) || validation.Field != "archive" ||
				validation.Message != "ZIP has more than 2048 central directory entries" {
				t.Fatalf("ZIP over entry limit = %v", err)
			}
		})
	}
}

// Promote a fixture's classic directory trailer to ZIP64 while keeping its entries.
func skillZIP64End(archive []byte, reported uint16) []byte {
	le := binary.LittleEndian
	end := len(archive) - 22
	eocd := bytes.Clone(archive[end:])
	var end64 [56]byte
	le.PutUint32(end64[:], 0x06064b50)
	le.PutUint64(end64[4:], 44)
	le.PutUint16(end64[12:], 45)
	le.PutUint16(end64[14:], 45)
	le.PutUint64(end64[24:], uint64(reported))
	le.PutUint64(end64[32:], uint64(reported))
	le.PutUint64(end64[40:], uint64(le.Uint32(eocd[12:])))
	le.PutUint64(end64[48:], uint64(le.Uint32(eocd[16:])))
	var locator [20]byte
	le.PutUint32(locator[:], 0x07064b50)
	le.PutUint64(locator[8:], uint64(end))
	le.PutUint32(locator[16:], 1)
	le.PutUint16(eocd[8:], 0xffff)
	le.PutUint16(eocd[10:], 0xffff)
	le.PutUint32(eocd[12:], 0xffffffff)
	le.PutUint32(eocd[16:], 0xffffffff)
	return bytes.Join([][]byte{archive[:end], end64[:], locator[:], eocd}, nil)
}

func TestSkillGitHubPinnedRefreshAndRejectedTrees(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	q := db.New(f.pool)
	s := service.NewSkillService(f.pool, q, statusClock)
	agent, err := service.NewAgentService(f.pool, q, statusClock).Create(t.Context(), f.ws, f.owner, service.AgentInput{Name: new("Reviewer")})
	if err != nil {
		t.Fatal(err)
	}
	const repo = "/repos/example/skills"
	const source = "https://github.com/example/skills/tree/main/catalog/review"
	oldSHA, newSHA := strings.Repeat("a", 40), strings.Repeat("b", 40)
	oldMain, newMain := strings.Repeat("c", 40), strings.Repeat("f", 40)
	oldFile, newFile := strings.Repeat("d", 40), strings.Repeat("e", 40)
	var mode atomic.Int32
	var apiRequests atomic.Int32
	var blobRequests atomic.Int32
	var redirected atomic.Int32
	fetchStarted, resumeFetch := make(chan struct{}), make(chan struct{})
	redirectTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirected.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer redirectTarget.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		apiRequests.Add(1)
		state := mode.Load()
		version := oldSHA
		manifest := "---\nname: review\ndescription: Old version\n---\nold"
		fileName, fileSHA, mainBlob := "old.md", oldFile, oldMain
		if state != 0 {
			version = newSHA
			manifest = "---\nname: review-next\ndescription: New version\n---\nnew"
			fileName, fileSHA, mainBlob = "new.md", newFile, newMain
		}
		var body any
		switch r.URL.Path {
		case repo:
			body = map[string]string{"default_branch": "main"}
		case repo + "/commits/main":
			if state == 8 {
				close(fetchStarted)
				select {
				case <-resumeFetch:
				case <-r.Context().Done():
					return
				}
			}
			if state == 4 {
				http.Redirect(w, r, redirectTarget.URL, http.StatusFound)
				return
			}
			body = map[string]string{"sha": version}
		case repo + "/git/trees/" + version:
			if r.URL.Query().Get("recursive") != "1" {
				t.Error("tree request is not recursive")
			}
			fileMode, fileType, fileSize := "100644", "blob", len(fileName)
			if state == 2 {
				fileMode = "120000"
			}
			if state == 5 {
				fileSize = service.MaxSkillFileBytes + 1
			}
			if state == 6 {
				fileMode, fileType = "160000", "commit"
			}
			if state == 7 {
				body = map[string]any{"tree": []map[string]any{
					{"path": "SKILL.md", "mode": "100644", "type": "blob", "sha": mainBlob, "size": len(manifest)},
				}}
				break
			}
			body = map[string]any{"truncated": state == 3, "tree": []map[string]any{
				{"path": "outside", "mode": "120000", "type": "blob"},
				{"path": "catalog/review/SKILL.md", "mode": "100644", "type": "blob", "sha": mainBlob, "size": len(manifest)},
				{"path": "catalog/review/" + fileName, "mode": fileMode, "type": fileType, "sha": fileSHA, "size": fileSize},
			}}
		case repo + "/git/blobs/" + mainBlob, repo + "/git/blobs/" + fileSHA:
			blobRequests.Add(1)
			content := fileName
			if r.URL.Path == repo+"/git/blobs/"+mainBlob {
				content = manifest
			}
			body = map[string]string{"encoding": "base64", "content": base64.StdEncoding.EncodeToString([]byte(content))}
		default:
			t.Errorf("unexpected GitHub request %s", r.URL)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if err := json.NewEncoder(w).Encode(body); err != nil {
			t.Errorf("encode mock response: %v", err)
		}
	}))
	defer server.Close()
	s.GitHubHTTPClient, s.GitHubAPIBase = server.Client(), server.URL

	input, err := s.ImportFromGitHub(t.Context(), f.ws, f.owner, source, "")
	if err != nil || input.Skill == nil || input.Skill.SourceURL != source || input.Skill.SourceRef != "main" {
		t.Fatalf("GitHub import = %+v, %v", input, err)
	}
	id := input.Skill.ID
	if _, err := s.BindSkill(t.Context(), f.ws, agent.ID, id, true); err != nil {
		t.Fatal(err)
	}
	mode.Store(1)
	occupied, err := s.ImportBundle(t.Context(), f.ws, f.owner, service.SkillImportBundle{
		Name: "review-next", Description: "Already in use",
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	var conflict service.ErrSkillNameConflict
	if _, err := s.RefreshFromGitHub(t.Context(), f.ws, id); !errors.As(err, &conflict) || conflict.ExistingID != occupied.Skill.ID {
		t.Fatalf("refresh name conflict = %v", err)
	}
	stillOld, err := s.Get(t.Context(), f.ws, id)
	if err != nil || !reflect.DeepEqual(stillOld, *input.Skill) {
		t.Fatalf("conflicted refresh changed skill: %+v, %v", stillOld, err)
	}
	if err := s.DeleteSkill(t.Context(), f.ws, occupied.Skill.ID); err != nil {
		t.Fatal(err)
	}
	mode.Store(8)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	refreshErr := make(chan error, 1)
	go func() {
		_, err := s.RefreshFromGitHub(ctx, f.ws, id)
		refreshErr <- err
	}()
	select {
	case <-fetchStarted:
	case err := <-refreshErr:
		t.Fatalf("refresh returned before fetching: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	_, err = s.PutFile(t.Context(), f.ws, id, service.UpsertSkillFileInput{SkillFileInput: service.SkillFileInput{RelPath: "old.md", Content: "local edit"}})
	close(resumeFetch)
	if err != nil {
		t.Fatal(err)
	}
	if err := <-refreshErr; !errors.Is(err, service.ErrSkillStaleRevision) {
		t.Fatalf("refresh after concurrent file edit = %v", err)
	}
	edited, err := s.Get(t.Context(), f.ws, id)
	if err != nil || len(edited.Files) != 1 || edited.Files[0].Content != "local edit" ||
		!edited.UpdatedAt.Equal(stillOld.UpdatedAt.Add(time.Microsecond)) {
		t.Fatalf("concurrent file edit = %+v, %v", edited, err)
	}

	mode.Store(1)
	refreshed, err := s.RefreshFromGitHub(t.Context(), f.ws, id)
	if err != nil || refreshed.ID != id || refreshed.Name != "review-next" || len(refreshed.Files) != 1 ||
		!refreshed.UpdatedAt.Equal(edited.UpdatedAt.Add(time.Microsecond)) ||
		refreshed.Files[0].RelPath != "new.md" || !strings.HasSuffix(refreshed.Content, "new") {
		t.Fatalf("GitHub refresh = %+v, %v", refreshed, err)
	}
	bindings, err := s.ListAgentSkills(t.Context(), f.ws, agent.ID)
	if err != nil || len(bindings) != 1 || bindings[0].SkillID != id || !bindings[0].Enabled {
		t.Fatalf("refresh changed bindings: %+v, %v", bindings, err)
	}
	if _, sources := skillRevisionSources(t, s, f.ws, id); !slices.Equal(sources,
		[]string{service.RevisionSourceRefresh, service.RevisionSourceUpdate, service.RevisionSourceImport}) {
		t.Fatalf("history after the stale and successful refreshes = %v", sources)
	}

	count := blobRequests.Load()
	for _, state := range []int32{2, 3, 4, 5, 6} {
		mode.Store(state)
		if _, err := s.RefreshFromGitHub(t.Context(), f.ws, id); err == nil {
			t.Fatalf("refresh mode %d was accepted", state)
		}
	}
	safeRequests := apiRequests.Load()
	for _, badURL := range []string{
		"http://github.com/example/skills", "https://example.com/example/skills", "https://github.com:443/example/skills",
		"https://user@github.com/example/skills", source + "?x=1", source + "#",
		"https://github.com/example/skills/tree/main/%2e%2e",
	} {
		if _, err := s.ImportFromGitHub(t.Context(), f.ws, f.owner, badURL, ""); err == nil {
			t.Fatalf("invalid URL accepted: %q", badURL)
		}
	}
	if blobRequests.Load() != count || redirected.Load() != 0 || apiRequests.Load() != safeRequests {
		t.Fatal("validation fetched a blob or followed a redirect")
	}
	stored, err := s.Get(t.Context(), f.ws, id)
	if err != nil || !reflect.DeepEqual(stored, refreshed) {
		t.Fatalf("failed refresh changed skill: %+v, %v", stored, err)
	}
	mode.Store(7)
	root, err := s.ImportFromGitHub(t.Context(), f.ws, f.owner, "https://github.com/example/skills", "rename")
	if err != nil || root.Skill == nil || root.Skill.SourceRef != "main" || root.Skill.Name != "review-next-2" {
		t.Fatalf("default branch import = %+v, %v", root, err)
	}
}

func TestSkillCreateOnlySerializesEquivalentPaths(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	s := service.NewSkillService(f.pool, db.New(f.pool), statusClock)
	out, err := s.ImportBundle(t.Context(), f.ws, f.owner, service.SkillImportBundle{
		Name: "create-only", Description: "Concurrent create", Content: "Body",
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	type result struct {
		file service.SkillFile
		err  error
	}
	start := make(chan struct{})
	results := make(chan result, 2)
	for _, path := range []string{"docs/Café.md", "DOCS/cafe\u0301.md"} {
		go func() {
			<-start
			file, err := s.PutFile(t.Context(), f.ws, out.Skill.ID, service.UpsertSkillFileInput{
				SkillFileInput: service.SkillFileInput{RelPath: path, Content: path}, CreateOnly: true,
			})
			results <- result{file, err}
		}()
	}
	close(start)
	winner, loser := <-results, <-results
	if winner.err != nil {
		winner, loser = loser, winner
	}
	if winner.err != nil || !errors.Is(loser.err, service.ErrSkillFileExists) {
		t.Fatalf("concurrent puts: %v, %v", winner.err, loser.err)
	}
	detail, err := s.Get(t.Context(), f.ws, out.Skill.ID)
	if err != nil || len(detail.Files) != 1 || detail.Files[0].Content != winner.file.Content {
		t.Fatalf("winning file was not preserved: %+v, %v", detail.Files, err)
	}
}

func TestSkillAutoBindPreservedOnOverwriteAndAgentCreate(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	q := db.New(f.pool)
	s := service.NewSkillService(f.pool, q, statusClock)
	agents := service.NewAgentService(f.pool, q, statusClock)

	created, err := s.ImportBundle(t.Context(), f.ws, f.owner, service.SkillImportBundle{
		Name: "workspace-default", Description: "Initial", Content: "# Initial", AutoBind: true,
	}, "")
	if err != nil || created.Skill == nil || !created.Skill.AutoBind {
		t.Fatalf("create auto_bind skill = %+v, %v", created, err)
	}

	// Overwriting without setting AutoBind preserves existing AutoBind=true.
	overwritten, err := s.ImportBundle(t.Context(), f.ws, f.owner, service.SkillImportBundle{
		Name: "workspace-default", Description: "Updated", Content: "# Updated", SourceKind: "runtime",
	}, "overwrite")
	if err != nil || overwritten.Skill == nil || !overwritten.Skill.AutoBind || overwritten.Skill.Description != "Updated" {
		t.Fatalf("overwrite did not preserve auto_bind = %+v, %v", overwritten, err)
	}

	// Creating an agent binds the auto_bind skill in the same transaction.
	agent, err := agents.Create(t.Context(), f.ws, f.owner, service.AgentInput{Name: new("Worker")})
	if err != nil {
		t.Fatal(err)
	}
	bound, err := s.ListAgentSkills(t.Context(), f.ws, agent.ID)
	if err != nil || len(bound) != 1 || bound[0].SkillID != created.Skill.ID || !bound[0].Enabled || !bound[0].AutoBind {
		t.Fatalf("bound skills = %+v, %v", bound, err)
	}

	// Opting out skips default bindings.
	optOut, err := agents.Create(t.Context(), f.ws, f.owner, service.AgentInput{
		Name:             new("CleanWorker"),
		AutoBindDefaults: new(false),
	})
	if err != nil {
		t.Fatal(err)
	}
	boundOptOut, err := s.ListAgentSkills(t.Context(), f.ws, optOut.ID)
	if err != nil || len(boundOptOut) != 0 {
		t.Fatalf("opt-out bound skills = %+v, %v", boundOptOut, err)
	}
}
