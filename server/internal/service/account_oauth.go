package service

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
)

var (
	ErrOAuthProviderNotConfigured = errors.New("OAuth provider is not configured")
	ErrOAuthExchangeFailed        = errors.New("OAuth authentication failed")
)

// Reasons an exchange with the identity provider fails, as the sign-in page
// names them.
const (
	OAuthReasonProviderError       = "provider_error"
	OAuthReasonProviderUnavailable = "provider_unavailable"
	OAuthReasonEmailNotVerified    = "email_not_verified"
)

// OAuthError is a failed exchange with the identity provider. Detail is for
// server logs only: it never holds the authorization code, tokens or the
// client secret.
type OAuthError struct {
	Reason string
	// UpstreamStatus is the provider's HTTP status, or 0 when it gave none.
	UpstreamStatus int
	Detail         string
}

func (e *OAuthError) Error() string {
	if e.UpstreamStatus != 0 {
		return fmt.Sprintf("%s: %s (HTTP %d)", ErrOAuthExchangeFailed, e.Detail, e.UpstreamStatus)
	}
	return fmt.Sprintf("%s: %s", ErrOAuthExchangeFailed, e.Detail)
}

func (e *OAuthError) Is(target error) bool { return target == ErrOAuthExchangeFailed }

func oauthFailure(reason, detail string) error {
	return &OAuthError{Reason: reason, Detail: detail}
}

// oauthTransportFailure is a request that got no answer from the provider.
func oauthTransportFailure(step string, err error) error {
	return &OAuthError{Reason: OAuthReasonProviderUnavailable, Detail: fmt.Sprintf("%s: %v", step, err)}
}

// oauthStatusFailure is an answer other than 200: the provider is down or
// overloaded, or it refused what Baton sent (client secret, redirect URI, code).
func oauthStatusFailure(step string, status int) error {
	reason := OAuthReasonProviderError
	if status >= 500 || status == http.StatusTooManyRequests {
		reason = OAuthReasonProviderUnavailable
	}
	return &OAuthError{Reason: reason, UpstreamStatus: status, Detail: step + " returned an error"}
}

const oauthHTTPTimeout = 10 * time.Second

type AuthProviderInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type AuthProviders struct {
	EmailCode bool               `json:"email_code"`
	Providers []AuthProviderInfo `json:"providers"`
}

func (s *AccountService) AuthProviders() AuthProviders {
	providers := make([]AuthProviderInfo, 0, 2)
	if s.githubConfigured() {
		providers = append(providers, AuthProviderInfo{ID: "github", Name: "GitHub"})
	}
	if s.oidcConfigured() {
		name := strings.TrimSpace(s.config.OIDCDisplayName)
		if name == "" {
			name = "SSO"
		}
		providers = append(providers, AuthProviderInfo{ID: "oidc", Name: name})
	}
	return AuthProviders{
		EmailCode: true,
		Providers: providers,
	}
}

func (s *AccountService) githubConfigured() bool {
	return strings.TrimSpace(s.config.GitHubClientID) != "" && strings.TrimSpace(s.config.GitHubClientSecret) != ""
}

func (s *AccountService) oidcConfigured() bool {
	return strings.TrimSpace(s.config.OIDCIssuerURL) != "" &&
		strings.TrimSpace(s.config.OIDCClientID) != "" &&
		strings.TrimSpace(s.config.OIDCClientSecret) != ""
}

func (s *AccountService) oauthClient() *http.Client {
	if s.OAuthHTTPClient != nil {
		return s.OAuthHTTPClient
	}
	return &http.Client{Timeout: oauthHTTPTimeout}
}

type oidcDiscoveryDoc struct {
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	UserinfoEndpoint      string `json:"userinfo_endpoint"`
	EndSessionEndpoint    string `json:"end_session_endpoint"`
}

// OAuthLogin is a completed provider sign-in.
type OAuthLogin struct {
	User db.User
	// IDToken is the OIDC ID token, kept for the session only to sign the
	// person out of the provider. It is never returned or logged.
	IDToken string
}

func (s *AccountService) discoverOIDC(ctx context.Context) (oidcDiscoveryDoc, error) {
	issuer := strings.TrimRight(strings.TrimSpace(s.config.OIDCIssuerURL), "/")
	if issuer == "" {
		return oidcDiscoveryDoc{}, ErrOAuthProviderNotConfigured
	}
	reqCtx, cancel := context.WithTimeout(ctx, oauthHTTPTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, issuer+"/.well-known/openid-configuration", nil)
	if err != nil {
		return oidcDiscoveryDoc{}, oauthFailure(OAuthReasonProviderError, "invalid OIDC issuer URL")
	}
	req.Header.Set("Accept", "application/json")
	resp, err := s.oauthClient().Do(req)
	if err != nil {
		return oidcDiscoveryDoc{}, oauthTransportFailure("fetch OIDC discovery", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return oidcDiscoveryDoc{}, oauthStatusFailure("OIDC discovery", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	if err != nil {
		return oidcDiscoveryDoc{}, oauthTransportFailure("read OIDC discovery", err)
	}
	var doc oidcDiscoveryDoc
	if err := json.Unmarshal(body, &doc); err != nil ||
		strings.TrimSpace(doc.AuthorizationEndpoint) == "" ||
		strings.TrimSpace(doc.TokenEndpoint) == "" ||
		strings.TrimSpace(doc.UserinfoEndpoint) == "" {
		return oidcDiscoveryDoc{}, oauthFailure(OAuthReasonProviderError, "incomplete OIDC discovery metadata")
	}
	return doc, nil
}

// StartOAuthURL returns the provider's authorization URL. OIDC carries the S256
// challenge of pkceVerifier; the verifier itself goes only to the token endpoint.
func (s *AccountService) StartOAuthURL(ctx context.Context, provider, redirectURI, stateToken, pkceVerifier string) (string, error) {
	switch provider {
	case "github":
		if !s.githubConfigured() {
			return "", ErrOAuthProviderNotConfigured
		}
		baseURL := strings.TrimRight(strings.TrimSpace(s.config.GitHubBaseURL), "/")
		if baseURL == "" {
			baseURL = "https://github.com"
		}
		u, err := url.Parse(baseURL + "/login/oauth/authorize")
		if err != nil {
			return "", fmt.Errorf("parse GitHub authorize URL: %w", err)
		}
		q := u.Query()
		q.Set("client_id", s.config.GitHubClientID)
		q.Set("redirect_uri", redirectURI)
		q.Set("scope", "read:user user:email")
		q.Set("state", stateToken)
		u.RawQuery = q.Encode()
		return u.String(), nil

	case "oidc":
		if !s.oidcConfigured() {
			return "", ErrOAuthProviderNotConfigured
		}
		doc, err := s.discoverOIDC(ctx)
		if err != nil {
			return "", err
		}
		u, err := url.Parse(doc.AuthorizationEndpoint)
		if err != nil {
			return "", oauthFailure(OAuthReasonProviderError, "invalid OIDC authorization endpoint")
		}
		challenge := sha256.Sum256([]byte(pkceVerifier))
		q := u.Query()
		q.Set("client_id", s.config.OIDCClientID)
		q.Set("redirect_uri", redirectURI)
		q.Set("response_type", "code")
		q.Set("scope", "openid email profile")
		q.Set("state", stateToken)
		q.Set("code_challenge", base64.RawURLEncoding.EncodeToString(challenge[:]))
		q.Set("code_challenge_method", "S256")
		u.RawQuery = q.Encode()
		return u.String(), nil

	default:
		return "", ErrOAuthProviderNotConfigured
	}
}

func (s *AccountService) ExchangeAndLoginOAuth(ctx context.Context, provider, code, redirectURI, pkceVerifier string) (OAuthLogin, error) {
	if strings.TrimSpace(code) == "" {
		return OAuthLogin{}, oauthFailure(OAuthReasonProviderError, "missing authorization code")
	}
	var subject, email, displayName, idToken string
	var err error
	switch provider {
	case "github":
		if !s.githubConfigured() {
			return OAuthLogin{}, ErrOAuthProviderNotConfigured
		}
		subject, email, displayName, err = s.exchangeGitHub(ctx, code, redirectURI)
	case "oidc":
		if !s.oidcConfigured() {
			return OAuthLogin{}, ErrOAuthProviderNotConfigured
		}
		subject, email, displayName, idToken, err = s.exchangeOIDC(ctx, code, redirectURI, pkceVerifier)
	default:
		return OAuthLogin{}, ErrOAuthProviderNotConfigured
	}
	if err != nil {
		return OAuthLogin{}, err
	}
	user, err := s.CompleteOAuthLogin(ctx, provider, subject, email, displayName)
	if err != nil {
		return OAuthLogin{}, err
	}
	return OAuthLogin{User: user, IDToken: idToken}, nil
}

func (s *AccountService) exchangeGitHub(ctx context.Context, code, redirectURI string) (subject, email, displayName string, err error) {
	baseURL := strings.TrimRight(strings.TrimSpace(s.config.GitHubBaseURL), "/")
	if baseURL == "" {
		baseURL = "https://github.com"
	}
	apiURL := strings.TrimRight(strings.TrimSpace(s.config.GitHubAPIURL), "/")
	if apiURL == "" {
		apiURL = "https://api.github.com"
	}

	form := url.Values{}
	form.Set("client_id", s.config.GitHubClientID)
	form.Set("client_secret", s.config.GitHubClientSecret)
	form.Set("code", code)
	form.Set("redirect_uri", redirectURI)

	reqCtx, cancel := context.WithTimeout(ctx, oauthHTTPTimeout)
	defer cancel()
	tokenReq, err := http.NewRequestWithContext(reqCtx, http.MethodPost, baseURL+"/login/oauth/access_token", strings.NewReader(form.Encode()))
	if err != nil {
		return "", "", "", oauthFailure(OAuthReasonProviderError, "invalid GitHub token URL")
	}
	tokenReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	tokenReq.Header.Set("Accept", "application/json")

	tokenResp, err := s.oauthClient().Do(tokenReq)
	if err != nil {
		return "", "", "", oauthTransportFailure("exchange GitHub code", err)
	}
	defer tokenResp.Body.Close()
	if tokenResp.StatusCode != http.StatusOK {
		return "", "", "", oauthStatusFailure("GitHub token endpoint", tokenResp.StatusCode)
	}
	tokenBody, err := io.ReadAll(io.LimitReader(tokenResp.Body, 64<<10))
	if err != nil {
		return "", "", "", oauthTransportFailure("read GitHub token response", err)
	}
	var tokenPayload struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
	}
	// GitHub answers a rejected code or secret with 200 and an error field.
	if err := json.Unmarshal(tokenBody, &tokenPayload); err != nil || strings.TrimSpace(tokenPayload.AccessToken) == "" {
		return "", "", "", oauthFailure(OAuthReasonProviderError, "missing GitHub access token")
	}

	userReq, err := http.NewRequestWithContext(reqCtx, http.MethodGet, apiURL+"/user", nil)
	if err != nil {
		return "", "", "", oauthFailure(OAuthReasonProviderError, "invalid GitHub API URL")
	}
	userReq.Header.Set("Authorization", "Bearer "+tokenPayload.AccessToken)
	userReq.Header.Set("Accept", "application/vnd.github+json")
	userResp, err := s.oauthClient().Do(userReq)
	if err != nil {
		return "", "", "", oauthTransportFailure("fetch GitHub user", err)
	}
	defer userResp.Body.Close()
	if userResp.StatusCode != http.StatusOK {
		return "", "", "", oauthStatusFailure("GitHub /user", userResp.StatusCode)
	}
	userBody, err := io.ReadAll(io.LimitReader(userResp.Body, 256<<10))
	if err != nil {
		return "", "", "", oauthTransportFailure("read GitHub user", err)
	}
	var ghUser struct {
		ID    json.Number `json:"id"`
		Login string      `json:"login"`
		Name  string      `json:"name"`
		Email string      `json:"email"`
	}
	if err := json.Unmarshal(userBody, &ghUser); err != nil || strings.TrimSpace(ghUser.ID.String()) == "" {
		return "", "", "", oauthFailure(OAuthReasonProviderError, "invalid GitHub user payload")
	}
	subject = strings.TrimSpace(ghUser.ID.String())
	displayName = strings.TrimSpace(ghUser.Name)
	if displayName == "" {
		displayName = strings.TrimSpace(ghUser.Login)
	}

	emailsReq, err := http.NewRequestWithContext(reqCtx, http.MethodGet, apiURL+"/user/emails", nil)
	if err != nil {
		return "", "", "", oauthFailure(OAuthReasonProviderError, "invalid GitHub API URL")
	}
	emailsReq.Header.Set("Authorization", "Bearer "+tokenPayload.AccessToken)
	emailsReq.Header.Set("Accept", "application/vnd.github+json")
	emailsResp, err := s.oauthClient().Do(emailsReq)
	if err != nil {
		return "", "", "", oauthTransportFailure("fetch GitHub emails", err)
	}
	defer emailsResp.Body.Close()
	if emailsResp.StatusCode != http.StatusOK {
		return "", "", "", oauthStatusFailure("GitHub /user/emails", emailsResp.StatusCode)
	}
	emailsBody, err := io.ReadAll(io.LimitReader(emailsResp.Body, 256<<10))
	if err != nil {
		return "", "", "", oauthTransportFailure("read GitHub emails", err)
	}
	var ghEmails []struct {
		Email    string `json:"email"`
		Primary  bool   `json:"primary"`
		Verified bool   `json:"verified"`
	}
	if err := json.Unmarshal(emailsBody, &ghEmails); err != nil {
		return "", "", "", oauthFailure(OAuthReasonProviderError, "invalid GitHub emails payload")
	}
	for _, entry := range ghEmails {
		if entry.Verified && entry.Primary && strings.TrimSpace(entry.Email) != "" {
			email = entry.Email
			break
		}
	}
	if email == "" {
		for _, entry := range ghEmails {
			if entry.Verified && strings.TrimSpace(entry.Email) != "" {
				email = entry.Email
				break
			}
		}
	}
	if email == "" {
		return "", "", "", oauthFailure(OAuthReasonEmailNotVerified, "GitHub account has no verified email")
	}
	return subject, email, displayName, nil
}

func (s *AccountService) exchangeOIDC(ctx context.Context, code, redirectURI, pkceVerifier string) (subject, email, displayName, idToken string, err error) {
	doc, err := s.discoverOIDC(ctx)
	if err != nil {
		return "", "", "", "", err
	}

	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", redirectURI)
	form.Set("client_id", s.config.OIDCClientID)
	form.Set("client_secret", s.config.OIDCClientSecret)
	form.Set("code_verifier", pkceVerifier)

	reqCtx, cancel := context.WithTimeout(ctx, oauthHTTPTimeout)
	defer cancel()
	tokenReq, err := http.NewRequestWithContext(reqCtx, http.MethodPost, doc.TokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return "", "", "", "", oauthFailure(OAuthReasonProviderError, "invalid OIDC token endpoint")
	}
	tokenReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	tokenReq.Header.Set("Accept", "application/json")

	tokenResp, err := s.oauthClient().Do(tokenReq)
	if err != nil {
		return "", "", "", "", oauthTransportFailure("exchange OIDC code", err)
	}
	defer tokenResp.Body.Close()
	if tokenResp.StatusCode != http.StatusOK {
		return "", "", "", "", oauthStatusFailure("OIDC token endpoint", tokenResp.StatusCode)
	}
	tokenBody, err := io.ReadAll(io.LimitReader(tokenResp.Body, 64<<10))
	if err != nil {
		return "", "", "", "", oauthTransportFailure("read OIDC token response", err)
	}
	var tokenPayload struct {
		AccessToken string `json:"access_token"`
		IDToken     string `json:"id_token"`
	}
	if err := json.Unmarshal(tokenBody, &tokenPayload); err != nil || strings.TrimSpace(tokenPayload.AccessToken) == "" {
		return "", "", "", "", oauthFailure(OAuthReasonProviderError, "missing OIDC access token")
	}

	infoReq, err := http.NewRequestWithContext(reqCtx, http.MethodGet, doc.UserinfoEndpoint, nil)
	if err != nil {
		return "", "", "", "", oauthFailure(OAuthReasonProviderError, "invalid OIDC userinfo endpoint")
	}
	infoReq.Header.Set("Authorization", "Bearer "+tokenPayload.AccessToken)
	infoReq.Header.Set("Accept", "application/json")
	infoResp, err := s.oauthClient().Do(infoReq)
	if err != nil {
		return "", "", "", "", oauthTransportFailure("fetch OIDC userinfo", err)
	}
	defer infoResp.Body.Close()
	if infoResp.StatusCode != http.StatusOK {
		return "", "", "", "", oauthStatusFailure("OIDC userinfo", infoResp.StatusCode)
	}
	infoBody, err := io.ReadAll(io.LimitReader(infoResp.Body, 256<<10))
	if err != nil {
		return "", "", "", "", oauthTransportFailure("read OIDC userinfo", err)
	}
	var info struct {
		Sub               string `json:"sub"`
		Email             string `json:"email"`
		EmailVerified     *bool  `json:"email_verified"`
		Name              string `json:"name"`
		PreferredUsername string `json:"preferred_username"`
	}
	if err := json.Unmarshal(infoBody, &info); err != nil || strings.TrimSpace(info.Sub) == "" {
		return "", "", "", "", oauthFailure(OAuthReasonProviderError, "invalid OIDC userinfo payload")
	}
	// A provider that does not say the email is verified is treated like one that says it is not:
	// the email decides which account the person signs in to.
	if info.EmailVerified == nil || !*info.EmailVerified {
		return "", "", "", "", oauthFailure(OAuthReasonEmailNotVerified, "OIDC email is not verified")
	}
	displayName = strings.TrimSpace(info.Name)
	if displayName == "" {
		displayName = strings.TrimSpace(info.PreferredUsername)
	}
	return strings.TrimSpace(info.Sub), info.Email, displayName, strings.TrimSpace(tokenPayload.IDToken), nil
}

func normalizeOAuthDisplayName(displayName, email string) string {
	cleaned := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.TrimSpace(displayName))
	if cleaned == "" {
		local, _, _ := strings.Cut(email, "@")
		cleaned = strings.TrimSpace(local)
	}
	if cleaned == "" {
		cleaned = "User"
	}
	runes := []rune(cleaned)
	if len(runes) > maxDisplayNameRunes {
		runes = runes[:maxDisplayNameRunes]
	}
	return string(runes)
}

func (s *AccountService) CompleteOAuthLogin(ctx context.Context, provider, subject, rawEmail, displayName string) (db.User, error) {
	if provider != "github" && provider != "oidc" {
		return db.User{}, ErrValidation{Field: "provider", Message: "unsupported OAuth provider"}
	}
	subject = strings.TrimSpace(subject)
	if subject == "" {
		return db.User{}, oauthFailure(OAuthReasonProviderError, "missing subject")
	}
	email, err := validateEmail(rawEmail)
	if err != nil {
		return db.User{}, oauthFailure(OAuthReasonProviderError, "provider email is not a valid address")
	}
	name := normalizeOAuthDisplayName(displayName, email)

	var user db.User
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		now := s.now()
		identity, err := q.GetOAuthIdentity(ctx, db.GetOAuthIdentityParams{
			Provider: provider,
			Subject:  subject,
		})
		switch {
		case err == nil:
			user, err = q.GetUserByID(ctx, identity.UserID)
			// An identity left on a deleted account signs in by email instead.
			if err == nil && !user.DeletedAt.Valid {
				if identity.Email != email {
					_, _ = q.UpsertOAuthIdentity(ctx, db.UpsertOAuthIdentityParams{
						Provider:  provider,
						Subject:   subject,
						UserID:    user.ID,
						Email:     email,
						CreatedAt: now,
					})
				}
				return nil
			}
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("load OAuth user by ID: %w", err)
			}
		case !errors.Is(err, pgx.ErrNoRows):
			return fmt.Errorf("look up OAuth identity: %w", err)
		}

		user, err = q.GetUserByEmail(ctx, email)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			allowed, signupErr := s.signupAllowed(ctx, q, email, now)
			if signupErr != nil {
				return signupErr
			}
			if !allowed {
				return ErrSignupNotAllowed
			}
			user, err = q.CreateUser(ctx, db.CreateUserParams{
				Email: email,
				Name:  name,
			})
			if err != nil {
				return fmt.Errorf("create user from OAuth: %w", err)
			}
		case err != nil:
			return fmt.Errorf("look up user by email for OAuth: %w", err)
		case user.DeletedAt.Valid:
			return ErrSignupNotAllowed
		}

		if _, err := q.UpsertOAuthIdentity(ctx, db.UpsertOAuthIdentityParams{
			Provider:  provider,
			Subject:   subject,
			UserID:    user.ID,
			Email:     email,
			CreatedAt: now,
		}); err != nil {
			return fmt.Errorf("upsert OAuth identity: %w", err)
		}
		return nil
	})
	if errors.Is(err, ErrSignupNotAllowed) {
		return db.User{}, ErrSignupNotAllowed
	}
	if err != nil {
		return db.User{}, err
	}
	return user, nil
}
