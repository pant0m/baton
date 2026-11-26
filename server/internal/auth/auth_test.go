package auth

import (
	"regexp"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

func TestNewCodeShape(t *testing.T) {
	shape := regexp.MustCompile(`^[0-9]{6}$`)
	for range 200 {
		code, err := NewCode()
		if err != nil || !shape.MatchString(code) {
			t.Fatalf("NewCode() = %q, %v", code, err)
		}
	}
}

func TestParseSessionReturnsExpiry(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 123456789, time.UTC)
	secret := []byte("0123456789abcdef0123456789abcdef")
	userID := uuid.New()
	token, err := SignSession(secret, userID, now, 2*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	gotID, expires, err := ParseSession(secret, token, now)
	if err != nil || gotID != userID || !expires.Equal(now.Add(2*time.Hour)) {
		t.Fatalf("ParseSession() = %v, %v, %v", gotID, expires, err)
	}
}

func TestParseSessionRejectsExpired(t *testing.T) {
	now := time.Unix(1700000000, 0)
	secret := []byte("0123456789abcdef0123456789abcdef")
	token, err := SignSession(secret, uuid.New(), now, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := ParseSession(secret, token, now.Add(time.Hour)); err == nil {
		t.Fatal("accepted an expired session")
	}
}

func TestParseSessionRejectsWrongSecret(t *testing.T) {
	now := time.Unix(1700000000, 0)
	token, err := SignSession([]byte("0123456789abcdef0123456789abcdef"), uuid.New(), now, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := ParseSession([]byte("abcdef0123456789abcdef0123456789"), token, now); err == nil {
		t.Fatal("accepted a session signed with another secret")
	}
}

func TestParseSessionRejectsGarbage(t *testing.T) {
	for _, token := range []string{"", "abc", "a.b.c"} {
		if _, _, err := ParseSession([]byte("0123456789abcdef0123456789abcdef"), token, time.Unix(1700000000, 0)); err == nil {
			t.Errorf("accepted malformed token %q", token)
		}
	}
}

func TestParseSessionRejectsNonHS256(t *testing.T) {
	now := time.Unix(1700000000, 0)
	secret := []byte("0123456789abcdef0123456789abcdef")
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS384, jwt.RegisteredClaims{
		Subject: uuid.NewString(), ExpiresAt: jwt.NewNumericDate(now.Add(time.Hour)),
	}).SignedString(secret)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := ParseSession(secret, token, now); err == nil {
		t.Fatal("accepted a session signed with HS384")
	}
}
