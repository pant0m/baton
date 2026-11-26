package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
)

func NewAccessToken() (plain string, hash string, prefix string, err error) {
	var secret [20]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return "", "", "", fmt.Errorf("generate access token: %w", err)
	}
	plain = "bat_" + hex.EncodeToString(secret[:])
	return plain, HashAccessToken(plain), plain[:12], nil
}

func HashAccessToken(plain string) string {
	sum := sha256.Sum256([]byte(plain))
	return hex.EncodeToString(sum[:])
}
