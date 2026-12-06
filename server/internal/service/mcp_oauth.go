package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

const (
	mcpOAuthStateTTL     = 10 * time.Minute
	mcpOAuthHTTPTimeout  = 15 * time.Second
	mcpOAuthRefreshGrace = 10 * time.Second
)

var (
	ErrMCPOAuthStateInvalid   = errors.New("invalid or expired MCP OAuth state")
	ErrMCPOAuthForbidden      = errors.New("not authorized to complete this MCP OAuth flow")
	ErrMCPOAuthExchangeFailed = errors.New("MCP OAuth token exchange failed")
)

type MCPOAuthStartResult struct {
	AuthorizeURL string `json:"authorize_url"`
	State        string `json:"state"`
}

type MCPOAuthCallbackResult struct {
	Status        string    `json:"status"`
	MCPServerID   uuid.UUID `json:"mcp_server_id"`
	WorkspaceSlug string    `json:"-"`
	AccountScope  string    `json:"account_scope"`
	ReturnTo      string    `json:"return_to"`
}

type mcpOAuthRuntimeOpts struct {
	jwtSecret        []byte
	env              string
	allowPrivateURLs bool
	httpClient       *http.Client
	safeClient       *http.Client
	now              func() time.Time
}

func defaultMCPOAuthRuntimeOpts() mcpOAuthRuntimeOpts {
	return mcpOAuthRuntimeOpts{
		now:        time.Now,
		safeClient: newWebhookHTTPClient(false),
	}
}

func (o mcpOAuthRuntimeOpts) allowLoopbackHTTP() bool {
	return o.httpClient != nil || o.env == "development"
}

func (o mcpOAuthRuntimeOpts) client() *http.Client {
	if o.httpClient != nil {
		return o.httpClient
	}
	if o.env == "development" {
		return &http.Client{Timeout: mcpOAuthHTTPTimeout}
	}
	if o.safeClient != nil {
		return o.safeClient
	}
	return newWebhookHTTPClient(o.allowPrivateURLs)
}

func validateMCPOAuthURL(field, raw string, allowLoopbackHTTP, allowPrivate bool) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", ErrValidation{Field: field, Message: field + " is required when OAuth is enabled"}
	}
	if len(raw) > 2048 || strings.ContainsFunc(raw, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}) {
		return "", ErrValidation{Field: field, Message: field + " must be a valid URL of at most 2048 bytes"}
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil {
		return "", ErrValidation{Field: field, Message: field + " must be a valid URL without embedded credentials"}
	}
	host := strings.ToLower(u.Hostname())
	switch u.Scheme {
	case "https":
		if !allowLoopbackHTTP && !allowPrivate && isBlockedWebhookHostname(host) {
			return "", ErrValidation{Field: field, Message: field + " cannot point to a private or loopback host"}
		}
		return u.String(), nil
	case "http":
		isLoopback := host == "127.0.0.1" || host == "localhost" || host == "::1"
		if allowLoopbackHTTP && isLoopback {
			return u.String(), nil
		}
		return "", ErrValidation{Field: field, Message: field + " must use https"}
	default:
		return "", ErrValidation{Field: field, Message: field + " must use https"}
	}
}

// StartOAuth connects the team account. returnTo names the page the callback
// sends the browser back to: "settings" or "apps".
func (s *MCPService) StartOAuth(ctx context.Context, wsID, serverID, userID uuid.UUID, redirectURI, returnTo string) (MCPOAuthStartResult, error) {
	if returnTo != "settings" && returnTo != "apps" {
		return MCPOAuthStartResult{}, ErrValidation{Field: "return_to", Message: "return_to must be settings or apps"}
	}
	return s.startAppOAuth(ctx, wsID, serverID, userID, redirectURI, "team", returnTo, false)
}
func (s *MCPService) StartPersonalOAuth(ctx context.Context, wsID, serverID, userID uuid.UUID, redirectURI string, shared bool) (MCPOAuthStartResult, error) {
	return s.startAppOAuth(ctx, wsID, serverID, userID, redirectURI, "personal", "apps", shared)
}
func (s *MCPService) startAppOAuth(ctx context.Context, wsID, serverID, userID uuid.UUID, redirectURI, scope, returnTo string, shared bool) (MCPOAuthStartResult, error) {
	opts := s.oauthOpts()
	now := s.clock()

	var stateBytes [32]byte
	if _, err := rand.Read(stateBytes[:]); err != nil {
		return MCPOAuthStartResult{}, fmt.Errorf("generate MCP OAuth state: %w", err)
	}
	state := hex.EncodeToString(stateBytes[:])

	var verifierBytes [32]byte
	if _, err := rand.Read(verifierBytes[:]); err != nil {
		return MCPOAuthStartResult{}, fmt.Errorf("generate PKCE code_verifier: %w", err)
	}
	codeVerifier := base64.RawURLEncoding.EncodeToString(verifierBytes[:])
	challengeSum := sha256.Sum256([]byte(codeVerifier))
	codeChallenge := base64.RawURLEncoding.EncodeToString(challengeSum[:])

	var authURLStr string
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if err := lockAppMember(ctx, q, wsID, userID, scope); err != nil {
			return err
		}
		row, err := q.LockMCPServerForWrite(ctx, db.LockMCPServerForWriteParams{
			WorkspaceID: wsID,
			ID:          serverID,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrMCPNotFound
		}
		if err != nil {
			return err
		}
		if !allowsAppScope(row.AllowedAccounts, scope) {
			return ErrMCPOAuthForbidden
		}
		if !row.OauthEnabled || (row.Transport != "http" && row.Transport != "sse") {
			return ErrValidation{Field: "oauth_enabled", Message: "OAuth is not enabled on this MCP server"}
		}
		cleanAuthURL, err := validateMCPOAuthURL("oauth_auth_url", row.OauthAuthUrl, opts.allowLoopbackHTTP(), opts.allowPrivateURLs)
		if err != nil {
			return err
		}
		if _, err := validateMCPOAuthURL("oauth_token_url", row.OauthTokenUrl, opts.allowLoopbackHTTP(), opts.allowPrivateURLs); err != nil {
			return err
		}
		if strings.TrimSpace(row.OauthClientID) == "" {
			return ErrValidation{Field: "oauth_client_id", Message: "oauth_client_id is required"}
		}

		if err := q.DeleteExpiredMCPOAuthStates(ctx, db.DeleteExpiredMCPOAuthStatesParams{WorkspaceID: wsID, ExpiresAt: now}); err != nil {
			return err
		}
		if err := q.DeleteAppOAuthStates(ctx, db.DeleteAppOAuthStatesParams{WorkspaceID: wsID, McpServerID: serverID, UserID: userID, AccountScope: scope}); err != nil {
			return err
		}
		if _, err := q.InsertMCPOAuthState(ctx, db.InsertMCPOAuthStateParams{
			State: state, AccountScope: scope, AllowSharedMachines: shared, ReturnTo: returnTo,
			WorkspaceID:  wsID,
			McpServerID:  serverID,
			UserID:       userID,
			CodeVerifier: codeVerifier,
			ExpiresAt:    now.Add(mcpOAuthStateTTL),
			CreatedAt:    now,
		}); err != nil {
			return fmt.Errorf("insert MCP OAuth state: %w", err)
		}
		// A stored team token stays in use until the new flow completes, so its status is left as it is.
		if scope == "team" && row.OauthAccessTokenEnc == "" {
			if _, err := q.UpdateMCPOAuthTokens(ctx, db.UpdateMCPOAuthTokensParams{
				WorkspaceID:          wsID,
				ID:                   serverID,
				OauthStatus:          "pending",
				OauthAccessTokenEnc:  row.OauthAccessTokenEnc,
				OauthRefreshTokenEnc: row.OauthRefreshTokenEnc,
				OauthExpiresAt:       row.OauthExpiresAt,
				OauthLastError:       "",
				UpdatedAt:            now,
			}); err != nil {
				return fmt.Errorf("set MCP OAuth pending status: %w", err)
			}
		}

		parsedAuth, err := url.Parse(cleanAuthURL)
		if err != nil {
			return ErrValidation{Field: "oauth_auth_url", Message: "invalid oauth_auth_url"}
		}
		qParams := parsedAuth.Query()
		qParams.Set("response_type", "code")
		qParams.Set("resource", row.Url)
		qParams.Set("client_id", row.OauthClientID)
		qParams.Set("redirect_uri", redirectURI)
		qParams.Set("state", state)
		qParams.Set("code_challenge", codeChallenge)
		qParams.Set("code_challenge_method", "S256")
		if scopes := strings.TrimSpace(row.OauthScopes); scopes != "" {
			qParams.Set("scope", scopes)
		}
		parsedAuth.RawQuery = qParams.Encode()
		authURLStr = parsedAuth.String()
		return nil
	})
	if err != nil {
		return MCPOAuthStartResult{}, err
	}

	s.publishAppAccount(wsID, serverID, userID, scope)
	return MCPOAuthStartResult{
		AuthorizeURL: authURLStr,
		State:        state,
	}, nil
}

type mcpTokenEndpointResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int64  `json:"expires_in"`
	Error        string `json:"error"`
	ErrorDesc    string `json:"error_description"`
}

func (s *MCPService) CompleteOAuthCallback(
	ctx context.Context,
	userID uuid.UUID,
	state, code, redirectURI string,
) (MCPOAuthCallbackResult, error) {
	state = strings.TrimSpace(state)
	code = strings.TrimSpace(code)
	if state == "" {
		return MCPOAuthCallbackResult{}, ErrMCPOAuthStateInvalid
	}
	if code == "" {
		return MCPOAuthCallbackResult{}, ErrValidation{Field: "code", Message: "authorization code is required"}
	}

	stateInfo, err := s.q.GetMCPOAuthState(ctx, state)
	if errors.Is(err, pgx.ErrNoRows) {
		return MCPOAuthCallbackResult{}, ErrMCPOAuthStateInvalid
	}
	if err != nil {
		return MCPOAuthCallbackResult{}, fmt.Errorf("look up OAuth state: %w", err)
	}
	if userID != stateInfo.UserID {
		return MCPOAuthCallbackResult{}, ErrMCPOAuthForbidden
	}
	// The flow is the caller's own, so a failure still names the page to return to.
	result := MCPOAuthCallbackResult{Status: "error", MCPServerID: stateInfo.McpServerID, WorkspaceSlug: stateInfo.Slug,
		AccountScope: stateInfo.AccountScope, ReturnTo: stateInfo.ReturnTo}
	var flowErr error
	var agents, notified []uuid.UUID
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		ws, app, scope := stateInfo.WorkspaceID, stateInfo.McpServerID, stateInfo.AccountScope
		if err := lockAppMember(ctx, q, ws, userID, scope); err != nil {
			return err
		}
		row, err := q.LockMCPServerForWrite(ctx, db.LockMCPServerForWriteParams{WorkspaceID: ws, ID: app})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrMCPNotFound
		}
		if err != nil {
			return err
		}
		if !row.OauthEnabled || !allowsAppScope(row.AllowedAccounts, scope) {
			return ErrMCPOAuthForbidden
		}
		consumed, err := q.ConsumeMCPOAuthState(ctx, db.ConsumeMCPOAuthStateParams{WorkspaceID: ws, State: state})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrMCPOAuthStateInvalid
		}
		if err != nil {
			return err
		}
		if !s.clock().Before(consumed.ExpiresAt) {
			flowErr = ErrMCPOAuthStateInvalid
			return nil
		}
		form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {redirectURI}, "code_verifier": {consumed.CodeVerifier}}
		token, err := requestAppToken(ctx, q, row, s.oauthOpts(), form)
		if err != nil {
			flowErr = ErrMCPOAuthExchangeFailed
			if scope == "team" {
				_, err = q.UpdateMCPOAuthTokens(ctx, db.UpdateMCPOAuthTokensParams{WorkspaceID: ws, ID: app, OauthStatus: "error", OauthLastError: flowErr.Error(), UpdatedAt: s.clock()})
				return err
			}
			return nil
		}
		err = saveAppTokens(ctx, q, row, s.oauthOpts(), token, scope, userID, consumed.AllowSharedMachines, "")
		if err != nil {
			return err
		}
		result.Status = "connected"
		// The notices that asked for this connection are answered by it.
		answered := db.ArchiveAppConnectionNoticesParams{WorkspaceID: ws, AppID: app.String(), Reasons: []string{appOmittedTeamExpired}, Now: pgconv.Timestamptz(s.clock())}
		if scope == "personal" {
			answered.Reasons, answered.UserID = []string{"missing", "expired"}, pgconv.UUIDPtr(&userID)
		}
		if notified, err = q.ArchiveAppConnectionNotices(ctx, answered); err != nil {
			return fmt.Errorf("archive app connection notices: %w", err)
		}
		if scope == "personal" {
			agents, err = touchPersonalGrants(ctx, q, ws, app, s.clock())
		}
		return err
	})
	if err != nil {
		return result, err
	}
	for i, user := range notified {
		if !slices.Contains(notified[:i], user) {
			s.publishScoped(stateInfo.WorkspaceID, Actor{}, &user, EventInboxChanged, nil)
		}
	}
	s.publishAppAccount(stateInfo.WorkspaceID, stateInfo.McpServerID, userID, stateInfo.AccountScope)
	s.reportAccessChange(stateInfo.WorkspaceID, agents)
	return result, flowErr
}
// CancelOAuth ends a flow the member declined at the provider, so the browser
// can return to the page that started it.
func (s *MCPService) CancelOAuth(ctx context.Context, userID uuid.UUID, state string) (MCPOAuthCallbackResult, error) {
	state = strings.TrimSpace(state)
	if state == "" {
		return MCPOAuthCallbackResult{}, ErrMCPOAuthStateInvalid
	}
	info, err := s.q.GetMCPOAuthState(ctx, state)
	if errors.Is(err, pgx.ErrNoRows) {
		return MCPOAuthCallbackResult{}, ErrMCPOAuthStateInvalid
	}
	if err != nil {
		return MCPOAuthCallbackResult{}, fmt.Errorf("look up OAuth state: %w", err)
	}
	if userID != info.UserID {
		return MCPOAuthCallbackResult{}, ErrMCPOAuthForbidden
	}
	result := MCPOAuthCallbackResult{Status: "denied", MCPServerID: info.McpServerID, WorkspaceSlug: info.Slug, AccountScope: info.AccountScope, ReturnTo: info.ReturnTo}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		row, err := q.LockMCPServerForWrite(ctx, db.LockMCPServerForWriteParams{WorkspaceID: info.WorkspaceID, ID: info.McpServerID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrMCPNotFound
		}
		if err != nil {
			return err
		}
		if _, err := q.ConsumeMCPOAuthState(ctx, db.ConsumeMCPOAuthStateParams{WorkspaceID: info.WorkspaceID, State: state}); errors.Is(err, pgx.ErrNoRows) {
			return ErrMCPOAuthStateInvalid
		} else if err != nil {
			return err
		}
		if info.AccountScope != "team" || row.OauthStatus != "pending" {
			return nil
		}
		// A declined flow leaves the pending mark; the status goes back to what the stored token supports.
		status := "none"
		if row.OauthAccessTokenEnc != "" {
			status = "connected"
			if row.OauthExpiresAt.Valid && !s.clock().Before(row.OauthExpiresAt.Time) {
				status = "expired"
			}
		}
		_, err = q.UpdateMCPOAuthTokens(ctx, db.UpdateMCPOAuthTokensParams{WorkspaceID: row.WorkspaceID, ID: row.ID, OauthStatus: status,
			OauthAccessTokenEnc: row.OauthAccessTokenEnc, OauthRefreshTokenEnc: row.OauthRefreshTokenEnc, OauthExpiresAt: row.OauthExpiresAt, UpdatedAt: s.clock()})
		return err
	})
	if err != nil {
		return result, err
	}
	s.publishAppAccount(info.WorkspaceID, info.McpServerID, userID, info.AccountScope)
	return result, nil
}

func (s *MCPService) publishAppAccount(ws, app, user uuid.UUID, scope string) {
	var recipient *uuid.UUID
	if scope == "personal" {
		recipient = &user
	}
	s.publishScoped(ws, Actor{ActorMember, user}, recipient, EventMCPChanged, app)
}

func requestAppToken(ctx context.Context, q *db.Queries, row db.McpServer, opts mcpOAuthRuntimeOpts, form url.Values) (mcpTokenEndpointResponse, error) {
	endpoint, err := validateMCPOAuthURL("oauth_token_url", row.OauthTokenUrl, opts.allowLoopbackHTTP(), opts.allowPrivateURLs)
	if err != nil {
		return mcpTokenEndpointResponse{}, err
	}
	form.Set("client_id", row.OauthClientID)
	form.Set("resource", row.Url)
	if row.OauthClientSecretEnc != "" {
		key, err := storedMCPKey(ctx, q, row.WorkspaceID, row.SecretKeyVersion, opts.jwtSecret)
		if err != nil {
			return mcpTokenEndpointResponse{}, err
		}
		plain, err := key.Decrypt(row.OauthClientSecretEnc)
		if err != nil {
			return mcpTokenEndpointResponse{}, err
		}
		form.Set("client_secret", plain)
	}
	return exchangeMCPOAuthToken(ctx, opts.client(), endpoint, form)
}

func saveAppTokens(ctx context.Context, q *db.Queries, row db.McpServer, opts mcpOAuthRuntimeOpts, token mcpTokenEndpointResponse, scope string, user uuid.UUID, shared bool, refreshEnc string) error {
	key, err := storedMCPKey(ctx, q, row.WorkspaceID, row.SecretKeyVersion, opts.jwtSecret)
	if err != nil {
		return err
	}
	access, err := key.Encrypt(token.AccessToken)
	if err != nil {
		return err
	}
	if token.RefreshToken != "" {
		refreshEnc, err = key.Encrypt(token.RefreshToken)
		if err != nil {
			return err
		}
	}
	now := opts.now()
	var expires pgtype.Timestamptz
	if token.ExpiresIn > 0 {
		expires = pgconv.Timestamptz(now.Add(time.Duration(token.ExpiresIn) * time.Second))
	}
	if scope == "personal" {
		return q.SavePersonalAppConnection(ctx, db.SavePersonalAppConnectionParams{WorkspaceID: row.WorkspaceID, McpServerID: row.ID, UserID: user, AllowSharedMachines: shared, SecretKeyVersion: row.SecretKeyVersion, AccessTokenEnc: access, RefreshTokenEnc: refreshEnc, ExpiresAt: expires})
	}
	_, err = q.UpdateMCPOAuthTokens(ctx, db.UpdateMCPOAuthTokensParams{WorkspaceID: row.WorkspaceID, ID: row.ID, OauthStatus: "connected", OauthAccessTokenEnc: access, OauthRefreshTokenEnc: refreshEnc, OauthExpiresAt: expires, UpdatedAt: now})
	return err
}

func (s *MCPService) DisconnectOAuth(ctx context.Context, wsID, serverID uuid.UUID) (WorkspaceMCPServer, error) {
	var view WorkspaceMCPServer
	var agents []uuid.UUID
	err := s.writeWorkspaceServer(ctx, wsID, serverID, func(q *db.Queries, row db.McpServer) error {
		if err := q.DeleteAppOAuthStates(ctx, db.DeleteAppOAuthStatesParams{AccountScope: "team",
			WorkspaceID: wsID,
			McpServerID: serverID,
		}); err != nil {
			return err
		}
		updated, err := q.UpdateMCPOAuthTokens(ctx, db.UpdateMCPOAuthTokensParams{
			WorkspaceID:          wsID,
			ID:                   serverID,
			OauthStatus:          "none",
			OauthAccessTokenEnc:  "",
			OauthRefreshTokenEnc: "",
			OauthExpiresAt:       pgtype.Timestamptz{},
			OauthLastError:       "",
			UpdatedAt:            s.clock(),
		})
		if err != nil {
			return err
		}
		cfg, err := workspaceMCPConfig(updated)
		if err != nil {
			return err
		}
		count, err := q.CountMCPAssignments(ctx, db.CountMCPAssignmentsParams{
			WorkspaceID: wsID,
			McpServerID: serverID,
		})
		if err != nil {
			return err
		}
		view = workspaceMCPView(updated, cfg, count)
		agents, err = grantedAgents(ctx, q, wsID, serverID, "team")
		return err
	})
	if err == nil {
		s.reportAccessChange(wsID, agents)
	}
	return view, err
}

func exchangeMCPOAuthToken(ctx context.Context, client *http.Client, tokenURL string, form url.Values) (mcpTokenEndpointResponse, error) {
	reqCtx, cancel := context.WithTimeout(ctx, mcpOAuthHTTPTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return mcpTokenEndpointResponse{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return mcpTokenEndpointResponse{}, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return mcpTokenEndpointResponse{}, err
	}
	var parsed mcpTokenEndpointResponse
	_ = json.Unmarshal(raw, &parsed)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return mcpTokenEndpointResponse{}, fmt.Errorf("token endpoint status %d", resp.StatusCode)
	}
	if strings.TrimSpace(parsed.AccessToken) == "" {
		return mcpTokenEndpointResponse{}, errors.New("token endpoint returned empty access_token")
	}
	return parsed, nil
}

func refreshMCPOAuthTokenUnderLock(ctx context.Context, pool *pgxpool.Pool, q *db.Queries, ws, app uuid.UUID, opts mcpOAuthRuntimeOpts) (string, error) {
	return refreshAppToken(ctx, pool, q, ws, app, "team", uuid.Nil, uuid.Nil, opts)
}

// Lock the app before reading the current token. Providers can rotate refresh tokens on each exchange.
// A failed exchange is recorded so the Apps page asks for reconnection; a later
// successful refresh or reconnection clears it.
func refreshAppToken(ctx context.Context, pool *pgxpool.Pool, base *db.Queries, ws, app uuid.UUID, scope string, user, owner uuid.UUID, opts mcpOAuthRuntimeOpts) (string, error) {
	var fresh string
	var failed bool
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		q := base.WithTx(tx)
		if scope == "personal" {
			if err := lockAppMember(ctx, q, ws, user, scope); err != nil {
				if errors.Is(err, ErrMCPOAuthForbidden) {
					return nil
				}
				return err
			}
		}
		row, err := q.LockMCPServerForWrite(ctx, db.LockMCPServerForWriteParams{WorkspaceID: ws, ID: app})
		if err != nil {
			return err
		}
		if !row.OauthEnabled || !allowsAppScope(row.AllowedAccounts, scope) {
			return nil
		}
		access, refresh, expires, version := row.OauthAccessTokenEnc, row.OauthRefreshTokenEnc, row.OauthExpiresAt, row.SecretKeyVersion
		shared := false
		if scope == "personal" {
			conn, err := q.GetPersonalAppConnection(ctx, db.GetPersonalAppConnectionParams{WorkspaceID: ws, McpServerID: app, UserID: user})
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			shared = conn.AllowSharedMachines
			if !shared && user != owner {
				return nil
			}
			access, refresh, expires, version = conn.AccessTokenEnc, conn.RefreshTokenEnc, conn.ExpiresAt, conn.SecretKeyVersion
		}
		if access == "" {
			return nil
		}
		key, err := storedMCPKey(ctx, q, ws, version, opts.jwtSecret)
		if err != nil {
			return err
		}
		if !expires.Valid || opts.now().Add(mcpOAuthRefreshGrace).Before(expires.Time) {
			fresh, err = key.Decrypt(access)
			return err
		}
		if refresh == "" {
			return nil
		}
		plain, err := key.Decrypt(refresh)
		if err != nil {
			return err
		}
		resp, err := requestAppToken(ctx, q, row, opts, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {plain}})
		if err != nil {
			failed = true
			if scope == "personal" {
				return q.MarkPersonalAppRefreshFailed(ctx, db.MarkPersonalAppRefreshFailedParams{WorkspaceID: ws, McpServerID: app, UserID: user})
			}
			_, err = q.UpdateMCPOAuthTokens(ctx, db.UpdateMCPOAuthTokensParams{WorkspaceID: ws, ID: app, OauthStatus: "expired",
				OauthAccessTokenEnc: access, OauthRefreshTokenEnc: refresh, OauthExpiresAt: expires,
				OauthLastError: "token refresh failed", UpdatedAt: opts.now()})
			return err
		}
		if err := saveAppTokens(ctx, q, row, opts, resp, scope, user, shared, refresh); err != nil {
			return err
		}
		fresh = resp.AccessToken
		return nil
	})
	if err == nil && failed {
		return "", ErrMCPOAuthExchangeFailed
	}
	return fresh, err
}
