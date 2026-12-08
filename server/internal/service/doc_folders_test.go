package service_test

import (
	"errors"
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/service"
)

func TestDocFoldersCRUDCycleDepthAndAtomicDelete(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	docs := service.NewDocService(f.pool, f.q, nil, nil, statusClock)

	// 1. Create root and nested folders, and docs inside them.
	eng, err := docs.CreateFolder(ctx, f.ws, f.actor, service.CreateDocFolderInput{Name: "Engineering"})
	if err != nil {
		t.Fatalf("create root folder: %v", err)
	}
	if eng.ParentID != nil || eng.Name != "Engineering" {
		t.Fatalf("unexpected root folder: %+v", eng)
	}

	backend, err := docs.CreateFolder(ctx, f.ws, f.actor, service.CreateDocFolderInput{
		Name:     "Backend",
		ParentID: &eng.ID,
	})
	if err != nil {
		t.Fatalf("create nested folder: %v", err)
	}
	if backend.ParentID == nil || *backend.ParentID != eng.ID {
		t.Fatalf("unexpected nested folder: %+v", backend)
	}

	// Rename + reposition.
	renamedName := "Platform Engineering"
	newPos := 250.0
	eng, err = docs.UpdateFolder(ctx, f.ws, eng.ID, f.actor, service.UpdateDocFolderInput{
		Name:     &renamedName,
		Position: &newPos,
	})
	if err != nil {
		t.Fatalf("update folder: %v", err)
	}
	if eng.Name != renamedName || eng.Position != newPos {
		t.Fatalf("updated folder = %+v", eng)
	}

	// Cycle detection: self and descendant.
	if _, err := docs.MoveFolder(ctx, f.ws, eng.ID, f.actor, service.MoveDocFolderInput{ParentID: &eng.ID}); err == nil {
		t.Fatal("expected self-move folder to fail")
	}
	if _, err := docs.MoveFolder(ctx, f.ws, eng.ID, f.actor, service.MoveDocFolderInput{ParentID: &backend.ID}); err == nil {
		t.Fatal("expected descendant-move folder to fail")
	}

	// Create doc in folder and reject combining parent_id + folder_id.
	docInEng, err := docs.Create(ctx, f.ws, f.actor, service.CreateDocInput{
		Title:    "Architecture",
		Content:  "# Overview",
		FolderID: &eng.ID,
	})
	if err != nil {
		t.Fatalf("create doc in folder: %v", err)
	}
	if docInEng.FolderID == nil || *docInEng.FolderID != eng.ID || docInEng.ParentID != nil {
		t.Fatalf("unexpected doc in folder: %+v", docInEng)
	}
	if _, err := docs.Create(ctx, f.ws, f.actor, service.CreateDocInput{
		Title:    "Invalid",
		ParentID: &docInEng.ID,
		FolderID: &eng.ID,
	}); err == nil {
		t.Fatal("expected combining parent_id and folder_id on create to fail")
	}

	// Child doc inside docInEng stays in eng when docInEng is deleted.
	childDoc, err := docs.Create(ctx, f.ws, f.actor, service.CreateDocInput{
		Title:    "Sub-spec",
		ParentID: &docInEng.ID,
	})
	if err != nil {
		t.Fatalf("create child doc: %v", err)
	}
	if err := docs.Delete(ctx, f.ws, docInEng.ID, f.actor, service.RoleOwner); err != nil {
		t.Fatalf("delete parent doc: %v", err)
	}
	promotedChild, err := docs.Get(ctx, f.ws, childDoc.ID)
	if err != nil {
		t.Fatalf("get promoted child doc: %v", err)
	}
	if promotedChild.ParentID != nil || promotedChild.FolderID == nil || *promotedChild.FolderID != eng.ID {
		t.Fatalf("promoted child doc = %+v, want parent_id=nil folder_id=%s", promotedChild, eng.ID)
	}

	// Move doc into backend folder, then back to root.
	movedToBackend, err := docs.Move(ctx, f.ws, promotedChild.ID, f.actor, service.MoveDocInput{FolderID: &backend.ID})
	if err != nil {
		t.Fatalf("move doc to backend folder: %v", err)
	}
	if movedToBackend.FolderID == nil || *movedToBackend.FolderID != backend.ID {
		t.Fatalf("moved doc = %+v", movedToBackend)
	}

	// Delete eng folder -> atomically promotes backend folder to root (parent_id=nil)
	// and promotes any docs directly in eng to root.
	docDirectInEng, err := docs.Create(ctx, f.ws, f.actor, service.CreateDocInput{
		Title:    "Runbook",
		FolderID: &eng.ID,
	})
	if err != nil {
		t.Fatalf("create second doc in eng: %v", err)
	}
	if err := docs.DeleteFolder(ctx, f.ws, eng.ID, f.actor, service.RoleOwner); err != nil {
		t.Fatalf("delete eng folder: %v", err)
	}

	folders, err := docs.ListFolders(ctx, f.ws)
	if err != nil {
		t.Fatalf("list folders after delete: %v", err)
	}
	if len(folders) != 1 || folders[0].ID != backend.ID || folders[0].ParentID != nil {
		t.Fatalf("folders after delete = %+v, want only backend promoted to root", folders)
	}
	afterDirect, err := docs.Get(ctx, f.ws, docDirectInEng.ID)
	if err != nil {
		t.Fatalf("get doc after folder delete: %v", err)
	}
	if afterDirect.FolderID != nil {
		t.Fatalf("doc directly in deleted root folder has folder_id=%v, want nil", afterDirect.FolderID)
	}
	// Deleting a soft-deleted folder again returns ErrDocFolderNotFound.
	if err := docs.DeleteFolder(ctx, f.ws, eng.ID, f.actor, service.RoleOwner); !errors.Is(err, service.ErrDocFolderNotFound) {
		t.Fatalf("delete already deleted folder err = %v, want ErrDocFolderNotFound", err)
	}

	// Max depth 32 enforcement for folders.
	parent := backend.ID
	var depth30, depth31 uuid.UUID
	for depth := 2; depth <= 31; depth++ {
		next, err := docs.CreateFolder(ctx, f.ws, f.actor, service.CreateDocFolderInput{
			Name:     "Depth",
			ParentID: &parent,
		})
		if err != nil {
			t.Fatalf("create folder depth %d: %v", depth, err)
		}
		if depth == 30 {
			depth30 = next.ID
		}
		if depth == 31 {
			depth31 = next.ID
		}
		parent = next.ID
	}
	// Depth 32 succeeds, depth 33 fails.
	depth32, err := docs.CreateFolder(ctx, f.ws, f.actor, service.CreateDocFolderInput{
		Name:     "Depth32",
		ParentID: &depth31,
	})
	if err != nil {
		t.Fatalf("create folder depth 32: %v", err)
	}
	if _, err := docs.CreateFolder(ctx, f.ws, f.actor, service.CreateDocFolderInput{
		Name:     "Depth33",
		ParentID: &depth32.ID,
	}); err == nil {
		t.Fatal("expected folder depth 33 to fail")
	}
	// Moving a 2-level subtree under depth31 (total 33) fails, under depth30 (total 32) succeeds.
	subRoot, err := docs.CreateFolder(ctx, f.ws, f.actor, service.CreateDocFolderInput{Name: "SubRoot"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := docs.CreateFolder(ctx, f.ws, f.actor, service.CreateDocFolderInput{Name: "SubChild", ParentID: &subRoot.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := docs.MoveFolder(ctx, f.ws, subRoot.ID, f.actor, service.MoveDocFolderInput{ParentID: &depth31}); err == nil {
		t.Fatal("expected moving 2-level folder subtree under depth 31 to fail")
	}
	if _, err := docs.MoveFolder(ctx, f.ws, subRoot.ID, f.actor, service.MoveDocFolderInput{ParentID: &depth30}); err != nil {
		t.Fatalf("expected moving 2-level folder subtree under depth 30 to succeed: %v", err)
	}
}
