package service

import (
	"context"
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
		return oidcDiscoveryDoc{}, fmt.Errorf("%w: invalid OIDC issuer URL", ErrOAuthExchangeFailed)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := s.oauthClient().Do(req)
	if err != nil {
		return oidcDiscoveryDoc{}, fmt.Errorf("%w: fetch OIDC discovery: %v", ErrOAuthExchangeFailed, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return oidcDiscoveryDoc{}, fmt.Errorf("%w: OIDC discovery returned HTTP %d", ErrOAuthExchangeFailed, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	if err != nil {
		return oidcDiscoveryDoc{}, fmt.Errorf("%w: read OIDC discovery: %v", ErrOAuthExchangeFailed, err)
	}
	var doc oidcDiscoveryDoc
	if err := json.Unmarshal(body, &doc); err != nil ||
		strings.TrimSpace(doc.AuthorizationEndpoint) == "" ||
		strings.TrimSpace(doc.TokenEndpoint) == "" ||
		strings.TrimSpace(doc.UserinfoEndpoint) == "" {
		return oidcDiscoveryDoc{}, fmt.Errorf("%w: incomplete OIDC discovery metadata", ErrOAuthExchangeFailed)
	}
	return doc, nil
}

func (s *AccountService) StartOAuthURL(ctx context.Context, provider, redirectURI, stateToken string) (string, error) {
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
			return "", fmt.Errorf("%w: invalid OIDC authorization endpoint", ErrOAuthExchangeFailed)
		}
		q := u.Query()
		q.Set("client_id", s.config.OIDCClientID)
		q.Set("redirect_uri", redirectURI)
		q.Set("response_type", "code")
		q.Set("scope", "openid email profile")
		q.Set("state", stateToken)
		u.RawQuery = q.Encode()
		return u.String(), nil

	default:
		return "", ErrOAuthProviderNotConfigured
	}
}

func (s *AccountService) ExchangeAndLoginOAuth(ctx context.Context, provider, code, redirectURI string) (db.User, error) {
	if strings.TrimSpace(code) == "" {
		return db.User{}, ErrOAuthExchangeFailed
	}
	var subject, email, displayName string
	var err error
	switch provider {
	case "github":
		if !s.githubConfigured() {
			return db.User{}, ErrOAuthProviderNotConfigured
		}
		subject, email, displayName, err = s.exchangeGitHub(ctx, code, redirectURI)
	case "oidc":
		if !s.oidcConfigured() {
			return db.User{}, ErrOAuthProviderNotConfigured
		}
		subject, email, displayName, err = s.exchangeOIDC(ctx, code, redirectURI)
	default:
		return db.User{}, ErrOAuthProviderNotConfigured
	}
	if err != nil {
		return db.User{}, err
	}
	return s.CompleteOAuthLogin(ctx, provider, subject, email, displayName)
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
		return "", "", "", ErrOAuthExchangeFailed
	}
	tokenReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	tokenReq.Header.Set("Accept", "application/json")

	tokenResp, err := s.oauthClient().Do(tokenReq)
	if err != nil {
		return "", "", "", fmt.Errorf("%w: exchange GitHub code: %v", ErrOAuthExchangeFailed, err)
	}
	defer tokenResp.Body.Close()
	tokenBody, err := io.ReadAll(io.LimitReader(tokenResp.Body, 64<<10))
	if err != nil || tokenResp.StatusCode != http.StatusOK {
		return "", "", "", fmt.Errorf("%w: GitHub token endpoint returned HTTP %d", ErrOAuthExchangeFailed, tokenResp.StatusCode)
	}
	var tokenPayload struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
	}
	if err := json.Unmarshal(tokenBody, &tokenPayload); err != nil || strings.TrimSpace(tokenPayload.AccessToken) == "" {
		return "", "", "", fmt.Errorf("%w: missing GitHub access token", ErrOAuthExchangeFailed)
	}

	userReq, err := http.NewRequestWithContext(reqCtx, http.MethodGet, apiURL+"/user", nil)
	if err != nil {
		return "", "", "", ErrOAuthExchangeFailed
	}
	userReq.Header.Set("Authorization", "Bearer "+tokenPayload.AccessToken)
	userReq.Header.Set("Accept", "application/vnd.github+json")
	userResp, err := s.oauthClient().Do(userReq)
	if err != nil {
		return "", "", "", fmt.Errorf("%w: fetch GitHub user: %v", ErrOAuthExchangeFailed, err)
	}
	defer userResp.Body.Close()
	userBody, err := io.ReadAll(io.LimitReader(userResp.Body, 256<<10))
	if err != nil || userResp.StatusCode != http.StatusOK {
		return "", "", "", fmt.Errorf("%w: GitHub /user returned HTTP %d", ErrOAuthExchangeFailed, userResp.StatusCode)
	}
	var ghUser struct {
		ID    json.Number `json:"id"`
		Login string      `json:"login"`
		Name  string      `json:"name"`
		Email string      `json:"email"`
	}
	if err := json.Unmarshal(userBody, &ghUser); err != nil || strings.TrimSpace(ghUser.ID.String()) == "" {
		return "", "", "", fmt.Errorf("%w: invalid GitHub user payload", ErrOAuthExchangeFailed)
	}
	subject = strings.TrimSpace(ghUser.ID.String())
	displayName = strings.TrimSpace(ghUser.Name)
	if displayName == "" {
		displayName = strings.TrimSpace(ghUser.Login)
	}

	emailsReq, err := http.NewRequestWithContext(reqCtx, http.MethodGet, apiURL+"/user/emails", nil)
	if err != nil {
		return "", "", "", ErrOAuthExchangeFailed
	}
	emailsReq.Header.Set("Authorization", "Bearer "+tokenPayload.AccessToken)
	emailsReq.Header.Set("Accept", "application/vnd.github+json")
	emailsResp, err := s.oauthClient().Do(emailsReq)
	if err != nil {
		return "", "", "", fmt.Errorf("%w: fetch GitHub emails: %v", ErrOAuthExchangeFailed, err)
	}
	defer emailsResp.Body.Close()
	emailsBody, err := io.ReadAll(io.LimitReader(emailsResp.Body, 256<<10))
	if err != nil || emailsResp.StatusCode != http.StatusOK {
		return "", "", "", fmt.Errorf("%w: GitHub /user/emails returned HTTP %d", ErrOAuthExchangeFailed, emailsResp.StatusCode)
	}
	var ghEmails []struct {
		Email    string `json:"email"`
		Primary  bool   `json:"primary"`
		Verified bool   `json:"verified"`
	}
	if err := json.Unmarshal(emailsBody, &ghEmails); err != nil {
		return "", "", "", fmt.Errorf("%w: invalid GitHub emails payload", ErrOAuthExchangeFailed)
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
		return "", "", "", fmt.Errorf("%w: GitHub account has no verified email", ErrOAuthExchangeFailed)
	}
	return subject, email, displayName, nil
}

func (s *AccountService) exchangeOIDC(ctx context.Context, code, redirectURI string) (subject, email, displayName string, err error) {
	doc, err := s.discoverOIDC(ctx)
	if err != nil {
		return "", "", "", err
	}

	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", redirectURI)
	form.Set("client_id", s.config.OIDCClientID)
	form.Set("client_secret", s.config.OIDCClientSecret)

	reqCtx, cancel := context.WithTimeout(ctx, oauthHTTPTimeout)
	defer cancel()
	tokenReq, err := http.NewRequestWithContext(reqCtx, http.MethodPost, doc.TokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return "", "", "", ErrOAuthExchangeFailed
	}
	tokenReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	tokenReq.Header.Set("Accept", "application/json")

	tokenResp, err := s.oauthClient().Do(tokenReq)
	if err != nil {
		return "", "", "", fmt.Errorf("%w: exchange OIDC code: %v", ErrOAuthExchangeFailed, err)
	}
	defer tokenResp.Body.Close()
	tokenBody, err := io.ReadAll(io.LimitReader(tokenResp.Body, 64<<10))
	if err != nil || tokenResp.StatusCode != http.StatusOK {
		return "", "", "", fmt.Errorf("%w: OIDC token endpoint returned HTTP %d", ErrOAuthExchangeFailed, tokenResp.StatusCode)
	}
	var tokenPayload struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(tokenBody, &tokenPayload); err != nil || strings.TrimSpace(tokenPayload.AccessToken) == "" {
		return "", "", "", fmt.Errorf("%w: missing OIDC access token", ErrOAuthExchangeFailed)
	}

	infoReq, err := http.NewRequestWithContext(reqCtx, http.MethodGet, doc.UserinfoEndpoint, nil)
	if err != nil {
		return "", "", "", ErrOAuthExchangeFailed
	}
	infoReq.Header.Set("Authorization", "Bearer "+tokenPayload.AccessToken)
	infoReq.Header.Set("Accept", "application/json")
	infoResp, err := s.oauthClient().Do(infoReq)
	if err != nil {
		return "", "", "", fmt.Errorf("%w: fetch OIDC userinfo: %v", ErrOAuthExchangeFailed, err)
	}
	defer infoResp.Body.Close()
	infoBody, err := io.ReadAll(io.LimitReader(infoResp.Body, 256<<10))
	if err != nil || infoResp.StatusCode != http.StatusOK {
		return "", "", "", fmt.Errorf("%w: OIDC userinfo returned HTTP %d", ErrOAuthExchangeFailed, infoResp.StatusCode)
	}
	var info struct {
		Sub               string `json:"sub"`
		Email             string `json:"email"`
		EmailVerified     *bool  `json:"email_verified"`
		Name              string `json:"name"`
		PreferredUsername string `json:"preferred_username"`
	}
	if err := json.Unmarshal(infoBody, &info); err != nil || strings.TrimSpace(info.Sub) == "" {
		return "", "", "", fmt.Errorf("%w: invalid OIDC userinfo payload", ErrOAuthExchangeFailed)
	}
	// A provider that does not say the email is verified is treated like one that says it is not:
	// the email decides which account the person signs in to.
	if info.EmailVerified == nil || !*info.EmailVerified {
		return "", "", "", fmt.Errorf("%w: OIDC email is not verified", ErrOAuthExchangeFailed)
	}
	displayName = strings.TrimSpace(info.Name)
	if displayName == "" {
		displayName = strings.TrimSpace(info.PreferredUsername)
	}
	return strings.TrimSpace(info.Sub), info.Email, displayName, nil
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
		return db.User{}, ErrOAuthExchangeFailed
	}
	email, err := validateEmail(rawEmail)
	if err != nil {
		return db.User{}, fmt.Errorf("%w: %v", ErrOAuthExchangeFailed, err)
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
