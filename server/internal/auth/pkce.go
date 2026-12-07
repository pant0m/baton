package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
)

// PKCEVerifier derives the PKCE code verifier of one sign-in from the nonce in
// its signed state. Only the server can compute it, so the verifier needs no
// cookie and never appears in a URL.
func PKCEVerifier(secret []byte, nonce string) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte("baton-oidc-pkce\x00" + nonce))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}
