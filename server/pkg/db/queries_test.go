package db_test

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"baton/server/internal/testutil"
	db "baton/server/pkg/db/generated"
)

const uniqueViolation = "23505"

// now is the clock every test passes to the queries. It is far from the real
// time on purpose: a query that used the database clock instead of its
// parameter would give different answers.
var now = time.Date(2031, 3, 14, 9, 0, 0, 0, time.UTC)

func timestamp(t time.Time) pgtype.Timestamptz {
	return pgtype.Timestamptz{Time: t, Valid: true}
}

func requireUniqueViolation(t *testing.T, err error) {
	t.Helper()
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != uniqueViolation {
		t.Fatalf("got error %v, want a unique violation", err)
	}
}

func createUser(t *testing.T, q *db.Queries, email string) db.User {
	t.Helper()
	user, err := q.CreateUser(t.Context(), db.CreateUserParams{Email: email, Name: "Test User"})
	if err != nil {
		t.Fatalf("create user %s: %v", email, err)
	}
	return user
}

func createToken(t *testing.T, q *db.Queries, userID uuid.UUID, hash string, expiresAt pgtype.Timestamptz) db.AccessToken {
	t.Helper()
	token, err := q.CreateAccessToken(t.Context(), db.CreateAccessTokenParams{
		UserID:      userID,
		Name:        "laptop",
		TokenHash:   hash,
		TokenPrefix: "bat_" + hash,
		ExpiresAt:   expiresAt,
	})
	if err != nil {
		t.Fatalf("create access token %s: %v", hash, err)
	}
	return token
}

func usableToken(t *testing.T, q *db.Queries, hash string, at time.Time) (db.AccessToken, error) {
	t.Helper()
	return q.GetUsableAccessTokenByHash(t.Context(), db.GetUsableAccessTokenByHashParams{
		TokenHash: hash,
		Now:       at,
	})
}

func requireNoRows(t *testing.T, err error, what string) {
	t.Helper()
	if !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("%s: got error %v, want pgx.ErrNoRows", what, err)
	}
}

func TestUserEmailIsUnique(t *testing.T) {
	t.Parallel()
	q := db.New(testutil.NewDB(t))
	createUser(t, q, "ada@example.com")

	_, err := q.CreateUser(t.Context(), db.CreateUserParams{Email: "ada@example.com", Name: "Another Ada"})
	requireUniqueViolation(t, err)
}

func TestWorkspaceSlugIsUnique(t *testing.T) {
	t.Parallel()
	q := db.New(testutil.NewDB(t))
	_, err := q.CreateWorkspace(t.Context(), db.CreateWorkspaceParams{Name: "Acme", Slug: "acme", IssuePrefix: "ACM"})
	if err != nil {
		t.Fatalf("create workspace: %v", err)
	}

	_, err = q.CreateWorkspace(t.Context(), db.CreateWorkspaceParams{Name: "Acme Two", Slug: "acme", IssuePrefix: "AC2"})
	requireUniqueViolation(t, err)
}

func TestUsableAccessTokenExcludesRevokedAndExpired(t *testing.T) {
	t.Parallel()
	q := db.New(testutil.NewDB(t))
	user := createUser(t, q, "ada@example.com")

	active := createToken(t, q, user.ID, "hash-active", timestamp(now.Add(time.Hour)))
	createToken(t, q, user.ID, "hash-expired", timestamp(now.Add(-time.Hour)))
	revoked := createToken(t, q, user.ID, "hash-revoked", timestamp(now.Add(time.Hour)))
	forever := createToken(t, q, user.ID, "hash-forever", pgtype.Timestamptz{})

	rows, err := q.RevokeAccessToken(t.Context(), db.RevokeAccessTokenParams{ID: revoked.ID, UserID: user.ID})
	if err != nil {
		t.Fatalf("revoke access token: %v", err)
	}
	if rows != 1 {
		t.Fatalf("revoke affected %d rows, want 1", rows)
	}

	got, err := usableToken(t, q, "hash-active", now)
	if err != nil {
		t.Fatalf("active token: %v", err)
	}
	if got.ID != active.ID {
		t.Errorf("active token: got id %v, want %v", got.ID, active.ID)
	}

	_, err = usableToken(t, q, "hash-expired", now)
	requireNoRows(t, err, "expired token")

	// A token stops working at the instant it expires, not one tick later.
	_, err = usableToken(t, q, "hash-active", now.Add(time.Hour))
	requireNoRows(t, err, "token at its expiry instant")

	_, err = usableToken(t, q, "hash-revoked", now)
	requireNoRows(t, err, "revoked token")

	got, err = usableToken(t, q, "hash-forever", now.AddDate(50, 0, 0))
	if err != nil {
		t.Fatalf("token without expiry: %v", err)
	}
	if got.ID != forever.ID {
		t.Errorf("token without expiry: got id %v, want %v", got.ID, forever.ID)
	}
}

func TestRevokeAccessTokenRequiresOwner(t *testing.T) {
	t.Parallel()
	q := db.New(testutil.NewDB(t))
	owner := createUser(t, q, "owner@example.com")
	other := createUser(t, q, "other@example.com")
	token := createToken(t, q, owner.ID, "hash-owned", pgtype.Timestamptz{})

	rows, err := q.RevokeAccessToken(t.Context(), db.RevokeAccessTokenParams{ID: token.ID, UserID: other.ID})
	if err != nil {
		t.Fatalf("revoke as another user: %v", err)
	}
	if rows != 0 {
		t.Fatalf("revoke as another user affected %d rows, want 0", rows)
	}
	if _, err := usableToken(t, q, "hash-owned", now); err != nil {
		t.Fatalf("token after a foreign revoke: %v", err)
	}

	rows, err = q.RevokeAccessToken(t.Context(), db.RevokeAccessTokenParams{ID: token.ID, UserID: owner.ID})
	if err != nil {
		t.Fatalf("revoke as the owner: %v", err)
	}
	if rows != 1 {
		t.Fatalf("revoke as the owner affected %d rows, want 1", rows)
	}
	_, err = usableToken(t, q, "hash-owned", now)
	requireNoRows(t, err, "token after the owner revoked it")
}

// codes builds verification codes whose created_at is set explicitly, so the
// order between them does not depend on how fast the inserts ran.
type codes struct {
	t *testing.T
	q *db.Queries
}

// create inserts a code for email that was created age before now and expires
// at expiresAt.
func (c codes) create(email string, age time.Duration, expiresAt time.Time) db.VerificationCode {
	c.t.Helper()
	code, err := c.q.CreateVerificationCode(c.t.Context(), db.CreateVerificationCodeParams{
		Email:     email,
		CodeHash:  "hash",
		ExpiresAt: expiresAt,
		CreatedAt: now.Add(-age),
	})
	if err != nil {
		c.t.Fatalf("create verification code for %s: %v", email, err)
	}
	return code
}

func (c codes) latestUsable(email string) (db.VerificationCode, error) {
	c.t.Helper()
	return c.q.GetLatestUsableVerificationCode(c.t.Context(), db.GetLatestUsableVerificationCodeParams{
		Email: email,
		Now:   now,
	})
}

func (c codes) requireLatestUsable(email string, want db.VerificationCode) {
	c.t.Helper()
	got, err := c.latestUsable(email)
	if err != nil {
		c.t.Fatalf("latest usable code for %s: %v", email, err)
	}
	if got.ID != want.ID {
		c.t.Fatalf("latest usable code for %s: got id %v, want %v", email, got.ID, want.ID)
	}
}

func TestLatestUsableVerificationCode(t *testing.T) {
	t.Parallel()
	pool := testutil.NewDB(t)
	q := db.New(pool)
	later := now.Add(10 * time.Minute)

	// In every case the unusable row is the newer one, so returning the
	// older row proves it was skipped rather than merely sorted behind.
	t.Run("returns the newest", func(t *testing.T) {
		c := codes{t, q}
		c.create("newest@example.com", 3*time.Minute, later)
		newest := c.create("newest@example.com", time.Minute, later)
		c.create("newest@example.com", 2*time.Minute, later)

		c.requireLatestUsable("newest@example.com", newest)
	})

	t.Run("skips consumed", func(t *testing.T) {
		c := codes{t, q}
		usable := c.create("consumed@example.com", 2*time.Minute, later)
		consumed := c.create("consumed@example.com", time.Minute, later)
		if err := q.ConsumeVerificationCode(t.Context(), consumed.ID); err != nil {
			t.Fatalf("consume verification code: %v", err)
		}

		c.requireLatestUsable("consumed@example.com", usable)
	})

	t.Run("skips invalidated", func(t *testing.T) {
		c := codes{t, q}
		c.create("invalidated@example.com", time.Minute, later)
		if err := q.InvalidateVerificationCodes(t.Context(), "invalidated@example.com"); err != nil {
			t.Fatalf("invalidate verification codes: %v", err)
		}
		usable := c.create("invalidated@example.com", 2*time.Minute, later)

		c.requireLatestUsable("invalidated@example.com", usable)
	})

	t.Run("skips expired", func(t *testing.T) {
		c := codes{t, q}
		usable := c.create("expired@example.com", 3*time.Minute, later)
		c.create("expired@example.com", 2*time.Minute, now.Add(-time.Second))
		// A code stops working at the instant it expires.
		c.create("expired@example.com", time.Minute, now)

		c.requireLatestUsable("expired@example.com", usable)
	})

	t.Run("other emails are not returned", func(t *testing.T) {
		c := codes{t, q}
		mine := c.create("mine@example.com", 2*time.Minute, later)
		c.create("theirs@example.com", time.Minute, later)

		c.requireLatestUsable("mine@example.com", mine)
		_, err := c.latestUsable("nobody@example.com")
		requireNoRows(t, err, "email without codes")
	})

	t.Run("no usable code left", func(t *testing.T) {
		c := codes{t, q}
		c.create("spent@example.com", time.Minute, later)
		if err := q.InvalidateVerificationCodes(t.Context(), "spent@example.com"); err != nil {
			t.Fatalf("invalidate verification codes: %v", err)
		}

		_, err := c.latestUsable("spent@example.com")
		requireNoRows(t, err, "email with only invalidated codes")
	})
}

func TestExtendAccessTokenKeepsLaterExpiry(t *testing.T) {
	t.Parallel()
	q := db.New(testutil.NewDB(t))
	user := createUser(t, q, "owner@example.com")
	token := createToken(t, q, user.ID, "hash-renewed", timestamp(now.Add(time.Hour)))

	later := now.Add(90 * 24 * time.Hour)
	for _, expiry := range []time.Time{later, later.Add(-time.Second)} {
		got, err := q.ExtendAccessToken(t.Context(), db.ExtendAccessTokenParams{
			ID: token.ID, ExpiresAt: timestamp(expiry),
		})
		if err != nil {
			t.Fatalf("extend access token: %v", err)
		}
		if !got.ExpiresAt.Valid || !got.ExpiresAt.Time.Equal(later) {
			t.Fatalf("expires_at = %v, want %v", got.ExpiresAt, later)
		}
	}
}

func TestExtendAccessTokenLeavesNullExpiry(t *testing.T) {
	t.Parallel()
	q := db.New(testutil.NewDB(t))
	user := createUser(t, q, "owner@example.com")
	token := createToken(t, q, user.ID, "hash-forever", pgtype.Timestamptz{})

	_, extendErr := q.ExtendAccessToken(t.Context(), db.ExtendAccessTokenParams{
		ID: token.ID, ExpiresAt: timestamp(now.Add(time.Hour)),
	})
	got, err := usableToken(t, q, token.TokenHash, now)
	if err != nil {
		t.Fatalf("load access token after extension: %v", err)
	}
	if got.ExpiresAt.Valid {
		t.Errorf("expires_at = %v, want NULL", got.ExpiresAt)
	}
	requireNoRows(t, extendErr, "extend access token without expiry")
}
