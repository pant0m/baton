package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math/big"

	"github.com/google/uuid"
)

func NewCode() (string, error) {
	value, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", fmt.Errorf("generate verification code: %w", err)
	}
	return fmt.Sprintf("%06d", value.Int64()), nil
}

func HashCode(plain string) string {
	sum := sha256.Sum256([]byte(plain))
	return hex.EncodeToString(sum[:])
}

// HashAccountDeletionCode keys the digest with the server secret and binds it to
// one account: six digits are too few to keep an unkeyed digest secret, and a
// digest made for one account never matches for another.
func HashAccountDeletionCode(secret []byte, userID uuid.UUID, plain string) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte("baton account deletion\x00"))
	mac.Write(userID[:])
	mac.Write([]byte(plain))
	return hex.EncodeToString(mac.Sum(nil))
}
