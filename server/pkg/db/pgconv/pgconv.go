// Package pgconv converts between Go values and the nullable pgtype values
// sqlc generates, so callers do not spell out pgtype literals and Valid
// checks by hand.
//
// Value constructors (UUID, Text, ...) always return a valid (non-NULL)
// value. Ptr-suffixed constructors (UUIDPtr, TextPtr, ...) map nil to NULL.
// Ptr-prefixed readers (PtrUUID, PtrText, ...) map NULL to nil and return a
// pointer to a fresh copy otherwise.
package pgconv

import (
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
)

// UUID returns id as a non-NULL UUID, including uuid.Nil.
func UUID(id uuid.UUID) pgtype.UUID {
	return pgtype.UUID{Bytes: id, Valid: true}
}

// UUIDIf returns id when valid is true, or NULL otherwise.
func UUIDIf(id uuid.UUID, valid bool) pgtype.UUID {
	if !valid {
		return pgtype.UUID{}
	}
	return UUID(id)
}

// NonNilUUID returns id, or NULL when id is uuid.Nil.
func NonNilUUID(id uuid.UUID) pgtype.UUID {
	return UUIDIf(id, id != uuid.Nil)
}

// UUIDPtr returns *id, or NULL when id is nil.
func UUIDPtr(id *uuid.UUID) pgtype.UUID {
	if id == nil {
		return pgtype.UUID{}
	}
	return UUID(*id)
}

// PtrUUID returns a copy of v, or nil when v is NULL.
func PtrUUID(v pgtype.UUID) *uuid.UUID {
	if !v.Valid {
		return nil
	}
	id := uuid.UUID(v.Bytes)
	return &id
}

// Text returns s as non-NULL text, including "".
func Text(s string) pgtype.Text {
	return pgtype.Text{String: s, Valid: true}
}

// TextPtr returns *s, or NULL when s is nil.
func TextPtr(s *string) pgtype.Text {
	if s == nil {
		return pgtype.Text{}
	}
	return Text(*s)
}

// PtrText returns a copy of v, or nil when v is NULL.
func PtrText(v pgtype.Text) *string {
	if !v.Valid {
		return nil
	}
	s := v.String
	return &s
}

// Int4 returns n as a non-NULL int4.
func Int4(n int32) pgtype.Int4 {
	return pgtype.Int4{Int32: n, Valid: true}
}

// PtrInt4 returns a copy of v, or nil when v is NULL.
func PtrInt4(v pgtype.Int4) *int32 {
	if !v.Valid {
		return nil
	}
	n := v.Int32
	return &n
}

// Int8 returns n as a non-NULL int8.
func Int8(n int64) pgtype.Int8 {
	return pgtype.Int8{Int64: n, Valid: true}
}

// Int8Ptr returns *n, or NULL when n is nil.
func Int8Ptr(n *int64) pgtype.Int8 {
	if n == nil {
		return pgtype.Int8{}
	}
	return Int8(*n)
}

// PtrInt8 returns a copy of v, or nil when v is NULL.
func PtrInt8(v pgtype.Int8) *int64 {
	if !v.Valid {
		return nil
	}
	n := v.Int64
	return &n
}

// Float8 returns f as a non-NULL float8.
func Float8(f float64) pgtype.Float8 {
	return pgtype.Float8{Float64: f, Valid: true}
}

// Float8Ptr returns *f, or NULL when f is nil.
func Float8Ptr(f *float64) pgtype.Float8 {
	if f == nil {
		return pgtype.Float8{}
	}
	return Float8(*f)
}

// PtrFloat8 returns a copy of v, or nil when v is NULL.
func PtrFloat8(v pgtype.Float8) *float64 {
	if !v.Valid {
		return nil
	}
	f := v.Float64
	return &f
}

// Timestamptz returns t as a non-NULL timestamptz.
func Timestamptz(t time.Time) pgtype.Timestamptz {
	return pgtype.Timestamptz{Time: t, Valid: true}
}

// TimestamptzIf returns t when valid is true, or NULL otherwise.
func TimestamptzIf(t time.Time, valid bool) pgtype.Timestamptz {
	if !valid {
		return pgtype.Timestamptz{}
	}
	return Timestamptz(t)
}

// TimestamptzPtr returns *t, or NULL when t is nil.
func TimestamptzPtr(t *time.Time) pgtype.Timestamptz {
	if t == nil {
		return pgtype.Timestamptz{}
	}
	return Timestamptz(*t)
}

// PtrTimestamptz returns a copy of v's time, or nil when v is NULL.
func PtrTimestamptz(v pgtype.Timestamptz) *time.Time {
	if !v.Valid {
		return nil
	}
	t := v.Time
	return &t
}
