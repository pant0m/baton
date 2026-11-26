package auth

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"testing"
)

func TestNewAccessTokenShape(t *testing.T) {
	plain, hash, prefix, err := NewAccessToken()
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^bat_[0-9a-f]{40}$`).MatchString(plain) {
		t.Fatal("unexpected access token format")
	}
	digest := sha256.Sum256([]byte(plain))
	if hash != hex.EncodeToString(digest[:]) || HashAccessToken(plain) != hash || prefix != plain[:12] {
		t.Fatal("access token hash or prefix does not match the plaintext")
	}
	second, _, _, err := NewAccessToken()
	if err != nil {
		t.Fatal(err)
	}
	if plain == second {
		t.Fatal("two generated access tokens were identical")
	}
}
