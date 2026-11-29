package auth

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

type sessionClaims struct {
	jwt.RegisteredClaims
	SessionID string      `json:"sid,omitempty"`
	Expiry    json.Number `json:"exp"`
}

// Preserve the clock's precision in the NumericDate without changing jwt.TimePrecision.
func numericDate(t time.Time) json.Number {
	seconds, nanos := t.Unix(), t.Nanosecond()
	if seconds < 0 && nanos != 0 {
		return json.Number(fmt.Sprintf("-%d.%09d", -(seconds + 1), 1e9-nanos))
	}
	return json.Number(fmt.Sprintf("%d.%09d", seconds, nanos))
}

func (c sessionClaims) GetExpirationTime() (*jwt.NumericDate, error) {
	if c.Expiry == "" {
		return nil, nil
	}
	whole, fraction, hasFraction := strings.Cut(c.Expiry.String(), ".")
	seconds, err := strconv.ParseInt(whole, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("parse session expiration seconds: %w", err)
	}
	var nanos time.Duration
	if hasFraction {
		nanos, err = time.ParseDuration("0." + fraction + "s")
		if err != nil {
			return nil, fmt.Errorf("parse session expiration fraction: %w", err)
		}
		if strings.HasPrefix(whole, "-") {
			nanos = -nanos
		}
	}
	return &jwt.NumericDate{Time: time.Unix(seconds, int64(nanos)).UTC()}, nil
}

func SignSession(secret []byte, userID uuid.UUID, now time.Time, ttl time.Duration) (string, error) {
	return SignSessionWithID(secret, userID, uuid.Nil, now, ttl)
}

func SignSessionWithID(secret []byte, userID, sessionID uuid.UUID, now time.Time, ttl time.Duration) (string, error) {
	var sid string
	if sessionID != uuid.Nil {
		sid = sessionID.String()
	}
	claims := sessionClaims{
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:  userID.String(),
			IssuedAt: jwt.NewNumericDate(now),
		},
		SessionID: sid,
		Expiry:    numericDate(now.Add(ttl)),
	}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(secret)
	if err != nil {
		return "", fmt.Errorf("sign session: %w", err)
	}
	return token, nil
}

func ParseSession(secret []byte, token string, now time.Time) (uuid.UUID, time.Time, error) {
	userID, _, expiresAt, err := ParseSessionWithID(secret, token, now)
	return userID, expiresAt, err
}

func ParseSessionWithID(secret []byte, token string, now time.Time) (uuid.UUID, uuid.UUID, time.Time, error) {
	var claims sessionClaims
	_, err := jwt.ParseWithClaims(token, &claims, func(*jwt.Token) (any, error) {
		return secret, nil
	}, jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithExpirationRequired(), jwt.WithTimeFunc(func() time.Time { return now }))
	if err != nil {
		return uuid.Nil, uuid.Nil, time.Time{}, fmt.Errorf("parse session: %w", err)
	}
	userID, err := uuid.Parse(claims.Subject)
	if err != nil {
		return uuid.Nil, uuid.Nil, time.Time{}, fmt.Errorf("parse session subject: %w", err)
	}
	var sessionID uuid.UUID
	if claims.SessionID != "" {
		sessionID, err = uuid.Parse(claims.SessionID)
		if err != nil || sessionID == uuid.Nil {
			return uuid.Nil, uuid.Nil, time.Time{}, fmt.Errorf("parse session id: %w", err)
		}
	}
	expiresAt, err := claims.GetExpirationTime()
	if err != nil {
		return uuid.Nil, uuid.Nil, time.Time{}, err
	}
	return userID, sessionID, expiresAt.Time, nil
}

type oauthStateClaims struct {
	jwt.RegisteredClaims
	Provider string      `json:"prv"`
	Nonce    string      `json:"nce"`
	Next     string      `json:"nxt,omitempty"`
	Expiry   json.Number `json:"exp"`
}

func (c oauthStateClaims) GetExpirationTime() (*jwt.NumericDate, error) {
	return sessionClaims{Expiry: c.Expiry}.GetExpirationTime()
}

func SignOAuthState(secret []byte, provider, nonce, next string, now time.Time, ttl time.Duration) (string, error) {
	claims := oauthStateClaims{
		RegisteredClaims: jwt.RegisteredClaims{
			IssuedAt: jwt.NewNumericDate(now),
		},
		Provider: provider,
		Nonce:    nonce,
		Next:     next,
		Expiry:   numericDate(now.Add(ttl)),
	}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(secret)
	if err != nil {
		return "", fmt.Errorf("sign oauth state: %w", err)
	}
	return token, nil
}

func ParseOAuthState(secret []byte, token, expectedProvider string, now time.Time) (nonce string, next string, err error) {
	var claims oauthStateClaims
	_, err = jwt.ParseWithClaims(token, &claims, func(*jwt.Token) (any, error) {
		return secret, nil
	}, jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithExpirationRequired(), jwt.WithTimeFunc(func() time.Time { return now }))
	if err != nil {
		return "", "", fmt.Errorf("parse oauth state: %w", err)
	}
	if claims.Provider == "" || claims.Provider != expectedProvider || claims.Nonce == "" {
		return "", "", fmt.Errorf("invalid oauth state claims")
	}
	return claims.Nonce, claims.Next, nil
}
