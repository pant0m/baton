package pgconv_test

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"baton/server/pkg/db/pgconv"
)

func TestUUID(t *testing.T) {
	id := uuid.New()
	if got := pgconv.UUID(id); !got.Valid || got.Bytes != id {
		t.Fatalf("UUID(%s) = %+v", id, got)
	}
	if got := pgconv.UUID(uuid.Nil); !got.Valid {
		t.Fatal("UUID(uuid.Nil) must stay a non-NULL zero UUID")
	}
	if got := pgconv.UUIDIf(id, true); !got.Valid || got.Bytes != id {
		t.Fatalf("UUIDIf(id, true) = %+v", got)
	}
	if got := pgconv.UUIDIf(id, false); got.Valid || got.Bytes != uuid.Nil {
		t.Fatalf("UUIDIf(id, false) = %+v, want NULL", got)
	}
	if got := pgconv.NonNilUUID(id); !got.Valid || got.Bytes != id {
		t.Fatalf("NonNilUUID(id) = %+v", got)
	}
	if got := pgconv.NonNilUUID(uuid.Nil); got.Valid {
		t.Fatalf("NonNilUUID(uuid.Nil) = %+v, want NULL", got)
	}
	if got := pgconv.UUIDPtr(nil); got.Valid {
		t.Fatalf("UUIDPtr(nil) = %+v, want NULL", got)
	}
	if got := pgconv.UUIDPtr(&id); !got.Valid || got.Bytes != id {
		t.Fatalf("UUIDPtr(&id) = %+v", got)
	}
	if got := pgconv.PtrUUID(pgtype.UUID{}); got != nil {
		t.Fatalf("PtrUUID(NULL) = %v, want nil", got)
	}
	value := pgconv.UUID(id)
	got := pgconv.PtrUUID(value)
	if got == nil || *got != id {
		t.Fatalf("PtrUUID(%s) = %v", id, got)
	}
	*got = uuid.Nil
	if value.Bytes != id {
		t.Fatal("PtrUUID must return a copy")
	}
}

func TestText(t *testing.T) {
	if got := pgconv.Text(""); !got.Valid || got.String != "" {
		t.Fatalf(`Text("") = %+v, want non-NULL empty text`, got)
	}
	if got := pgconv.TextPtr(nil); got.Valid {
		t.Fatalf("TextPtr(nil) = %+v, want NULL", got)
	}
	s := "key"
	if got := pgconv.TextPtr(&s); !got.Valid || got.String != s {
		t.Fatalf("TextPtr(&s) = %+v", got)
	}
	if got := pgconv.PtrText(pgtype.Text{String: "ignored"}); got != nil {
		t.Fatalf("PtrText(NULL) = %q, want nil", *got)
	}
	if got := pgconv.PtrText(pgconv.Text(s)); got == nil || *got != s {
		t.Fatalf("PtrText(%q) = %v", s, got)
	}
}

func TestNumbers(t *testing.T) {
	if got := pgconv.Int4(7); !got.Valid || got.Int32 != 7 {
		t.Fatalf("Int4(7) = %+v", got)
	}
	if got := pgconv.Int8(0); !got.Valid || got.Int64 != 0 {
		t.Fatalf("Int8(0) = %+v, want non-NULL zero", got)
	}
	n := int64(42)
	if got := pgconv.Int8Ptr(&n); !got.Valid || got.Int64 != n {
		t.Fatalf("Int8Ptr(&n) = %+v", got)
	}
	if got := pgconv.Int8Ptr(nil); got.Valid {
		t.Fatalf("Int8Ptr(nil) = %+v, want NULL", got)
	}
	if got := pgconv.PtrInt8(pgconv.Int8(n)); got == nil || *got != n {
		t.Fatalf("PtrInt8 = %v", got)
	}
	if got := pgconv.PtrInt8(pgtype.Int8{}); got != nil {
		t.Fatalf("PtrInt8(NULL) = %v, want nil", *got)
	}
	f := 1.5
	if got := pgconv.Float8(f); !got.Valid || got.Float64 != f {
		t.Fatalf("Float8(%v) = %+v", f, got)
	}
	if got := pgconv.Float8Ptr(nil); got.Valid {
		t.Fatalf("Float8Ptr(nil) = %+v, want NULL", got)
	}
	if got := pgconv.PtrFloat8(pgconv.Float8Ptr(&f)); got == nil || *got != f {
		t.Fatalf("PtrFloat8 = %v", got)
	}
	if got := pgconv.PtrFloat8(pgtype.Float8{}); got != nil {
		t.Fatalf("PtrFloat8(NULL) = %v, want nil", *got)
	}
}

func TestTimestamptz(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	if got := pgconv.Timestamptz(now); !got.Valid || !got.Time.Equal(now) {
		t.Fatalf("Timestamptz = %+v", got)
	}
	if got := pgconv.TimestamptzIf(now, true); !got.Valid || !got.Time.Equal(now) {
		t.Fatalf("TimestamptzIf(now, true) = %+v", got)
	}
	if got := pgconv.TimestamptzIf(now, false); got.Valid || !got.Time.IsZero() {
		t.Fatalf("TimestamptzIf(now, false) = %+v, want NULL", got)
	}
	if got := pgconv.TimestamptzPtr(nil); got.Valid {
		t.Fatalf("TimestamptzPtr(nil) = %+v, want NULL", got)
	}
	if got := pgconv.PtrTimestamptz(pgconv.TimestamptzPtr(&now)); got == nil || !got.Equal(now) {
		t.Fatalf("PtrTimestamptz = %v", got)
	}
	if got := pgconv.PtrTimestamptz(pgtype.Timestamptz{Time: now}); got != nil {
		t.Fatalf("PtrTimestamptz(NULL) = %v, want nil", got)
	}
}
