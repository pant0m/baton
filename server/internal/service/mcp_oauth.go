package service

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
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

func deriveMCPOAuthKey(jwtSecret []byte) []byte {
	h := sha256.New()
	h.Write([]byte("baton-mcp-oauth-v1:"))
	if len(jwtSecret) == 0 {
		h.Write([]byte("default-dev-key"))
	} else {
		h.Write(jwtSecret)
	}
	return h.Sum(nil)
}

func EncryptMCPToken(jwtSecret []byte, plaintext string) (string, error) {
	block, err := aes.NewCipher(deriveMCPOAuthKey(jwtSecret))
	if err != nil {
		return "", fmt.Errorf("create cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("create gcm: %w", err)
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("generate nonce: %w", err)
	}
	sealed := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return base64.StdEncoding.EncodeToString(sealed), nil
}

func DecryptMCPToken(jwtSecret []byte, encoded string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", fmt.Errorf("decode base64 token: %w", err)
	}
	block, err := aes.NewCipher(deriveMCPOAuthKey(jwtSecret))
	if err != nil {
		return "", fmt.Errorf("create cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("create gcm: %w", err)
	}
	if len(raw) < gcm.NonceSize() {
		return "", errors.New("encrypted token too short")
	}
	nonce, ciphertext := raw[:gcm.NonceSize()], raw[gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", fmt.Errorf("decrypt token: %w", err)
	}
	return string(plain), nil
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

func (s *MCPService) StartOAuth(
	ctx context.Context,
	wsID, serverID, userID uuid.UUID,
	redirectURI string,
) (MCPOAuthStartResult, error) {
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

		if err := q.DeleteExpiredMCPOAuthStates(ctx, now); err != nil {
			return err
		}
		if _, err := q.InsertMCPOAuthState(ctx, db.InsertMCPOAuthStateParams{
			State:        state,
			WorkspaceID:  wsID,
			McpServerID:  serverID,
			UserID:       userID,
			CodeVerifier: codeVerifier,
			ExpiresAt:    now.Add(mcpOAuthStateTTL),
			CreatedAt:    now,
		}); err != nil {
			return fmt.Errorf("insert MCP OAuth state: %w", err)
		}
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

		parsedAuth, err := url.Parse(cleanAuthURL)
		if err != nil {
			return ErrValidation{Field: "oauth_auth_url", Message: "invalid oauth_auth_url"}
		}
		qParams := parsedAuth.Query()
		qParams.Set("response_type", "code")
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

	s.publish(wsID, Actor{Type: ActorMember, ID: userID}, EventMCPChanged, serverID)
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

	now := s.clock()
	opts := s.oauthOpts()

	var consumed db.McpOauthState
	var serverRow db.McpServer
	var wsSlug string
	var stateExpired bool

	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		lockedState, err := q.LockMCPOAuthState(ctx, state)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrMCPOAuthStateInvalid
		}
		if err != nil {
			return fmt.Errorf("lock MCP OAuth state: %w", err)
		}
		if !now.Before(lockedState.ExpiresAt) {
			_, _ = q.ConsumeMCPOAuthState(ctx, state)
			stateExpired = true
			return nil
		}
		if lockedState.UserID != userID {
			return ErrMCPOAuthForbidden
		}
		member, err := q.GetMember(ctx, db.GetMemberParams{
			WorkspaceID: lockedState.WorkspaceID,
			UserID:      userID,
		})
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && !CanAdministerWorkspace(member.Role)) {
			return ErrMCPOAuthForbidden
		}
		if err != nil {
			return fmt.Errorf("check MCP OAuth workspace member: %w", err)
		}
		consumed, err = q.ConsumeMCPOAuthState(ctx, state)
		if err != nil {
			return fmt.Errorf("consume MCP OAuth state: %w", err)
		}
		serverRow, err = q.LockMCPServerForAssignment(ctx, db.LockMCPServerForAssignmentParams{
			WorkspaceID: consumed.WorkspaceID,
			ID:          consumed.McpServerID,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrMCPNotFound
		}
		if err != nil {
			return err
		}
		ws, err := q.GetWorkspaceByID(ctx, consumed.WorkspaceID)
		if err != nil {
			return err
		}
		wsSlug = ws.Slug
		return nil
	})
	if err != nil {
		return MCPOAuthCallbackResult{}, err
	}
	if stateExpired {
		return MCPOAuthCallbackResult{}, ErrMCPOAuthStateInvalid
	}

	tokenURL, err := validateMCPOAuthURL("oauth_token_url", serverRow.OauthTokenUrl, opts.allowLoopbackHTTP(), opts.allowPrivateURLs)
	if err != nil {
		return MCPOAuthCallbackResult{}, err
	}

	clientSecret := ""
	if serverRow.OauthClientSecretEnc != "" {
		dec, decErr := DecryptMCPToken(opts.jwtSecret, serverRow.OauthClientSecretEnc)
		if decErr != nil {
			return MCPOAuthCallbackResult{}, fmt.Errorf("decrypt MCP OAuth client secret: %w", decErr)
		}
		clientSecret = dec
	}

	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", redirectURI)
	form.Set("client_id", serverRow.OauthClientID)
	form.Set("code_verifier", consumed.CodeVerifier)
	if clientSecret != "" {
		form.Set("client_secret", clientSecret)
	}

	tokResp, exchErr := exchangeMCPOAuthToken(ctx, opts.client(), tokenURL, form)
	if exchErr != nil {
		errText := truncateInboxText(exchErr.Error(), 300)
		_, _ = s.q.UpdateMCPOAuthTokens(ctx, db.UpdateMCPOAuthTokensParams{
			WorkspaceID:          consumed.WorkspaceID,
			ID:                   consumed.McpServerID,
			OauthStatus:          "error",
			OauthAccessTokenEnc:  "",
			OauthRefreshTokenEnc: "",
			OauthExpiresAt:       pgtype.Timestamptz{},
			OauthLastError:       errText,
			UpdatedAt:            s.clock(),
		})
		s.publish(consumed.WorkspaceID, Actor{Type: ActorMember, ID: userID}, EventMCPChanged, consumed.McpServerID)
		return MCPOAuthCallbackResult{}, fmt.Errorf("%w: %v", ErrMCPOAuthExchangeFailed, exchErr)
	}

	accessEnc, err := EncryptMCPToken(opts.jwtSecret, tokResp.AccessToken)
	if err != nil {
		return MCPOAuthCallbackResult{}, err
	}
	refreshEnc := ""
	if strings.TrimSpace(tokResp.RefreshToken) != "" {
		refreshEnc, err = EncryptMCPToken(opts.jwtSecret, strings.TrimSpace(tokResp.RefreshToken))
		if err != nil {
			return MCPOAuthCallbackResult{}, err
		}
	}
	var expiresAt pgtype.Timestamptz
	if tokResp.ExpiresIn > 0 {
		expiresAt = pgconv.Timestamptz(s.clock().Add(time.Duration(tokResp.ExpiresIn) * time.Second))
	}

	if _, err := s.q.UpdateMCPOAuthTokens(ctx, db.UpdateMCPOAuthTokensParams{
		WorkspaceID:          consumed.WorkspaceID,
		ID:                   consumed.McpServerID,
		OauthStatus:          "connected",
		OauthAccessTokenEnc:  accessEnc,
		OauthRefreshTokenEnc: refreshEnc,
		OauthExpiresAt:       expiresAt,
		OauthLastError:       "",
		UpdatedAt:            s.clock(),
	}); err != nil {
		return MCPOAuthCallbackResult{}, fmt.Errorf("persist MCP OAuth tokens: %w", err)
	}

	s.publish(consumed.WorkspaceID, Actor{Type: ActorMember, ID: userID}, EventMCPChanged, consumed.McpServerID)
	return MCPOAuthCallbackResult{
		Status:        "connected",
		MCPServerID:   consumed.McpServerID,
		WorkspaceSlug: wsSlug,
	}, nil
}

func (s *MCPService) DisconnectOAuth(ctx context.Context, wsID, serverID uuid.UUID) (WorkspaceMCPServer, error) {
	var view WorkspaceMCPServer
	err := s.writeWorkspaceServer(ctx, wsID, serverID, func(q *db.Queries, row db.McpServer) error {
		if err := q.DeleteMCPOAuthStatesByServer(ctx, db.DeleteMCPOAuthStatesByServerParams{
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
		return nil
	})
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
		if parsed.ErrorDesc != "" {
			return mcpTokenEndpointResponse{}, fmt.Errorf("token endpoint status %d: %s", resp.StatusCode, parsed.ErrorDesc)
		}
		if parsed.Error != "" {
			return mcpTokenEndpointResponse{}, fmt.Errorf("token endpoint status %d: %s", resp.StatusCode, parsed.Error)
		}
		return mcpTokenEndpointResponse{}, fmt.Errorf("token endpoint status %d", resp.StatusCode)
	}
	if strings.TrimSpace(parsed.AccessToken) == "" {
		return mcpTokenEndpointResponse{}, errors.New("token endpoint returned empty access_token")
	}
	return parsed, nil
}

func refreshMCPOAuthTokenUnderLock(
	ctx context.Context,
	pool *pgxpool.Pool,
	baseQ *db.Queries,
	wsID, serverID uuid.UUID,
	opts mcpOAuthRuntimeOpts,
) (string, error) {
	var freshToken string
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		q := baseQ.WithTx(tx)
		locked, err := q.LockMCPServerForWrite(ctx, db.LockMCPServerForWriteParams{
			WorkspaceID: wsID,
			ID:          serverID,
		})
		if err != nil {
			return err
		}
		now := opts.now()
		if !locked.OauthEnabled || locked.OauthAccessTokenEnc == "" {
			return nil
		}
		// Another concurrent run may have already refreshed the token while we waited on the row lock.
		if !locked.OauthExpiresAt.Valid || now.Add(mcpOAuthRefreshGrace).Before(locked.OauthExpiresAt.Time) {
			dec, decErr := DecryptMCPToken(opts.jwtSecret, locked.OauthAccessTokenEnc)
			if decErr != nil {
				return decErr
			}
			freshToken = dec
			return nil
		}
		if locked.OauthRefreshTokenEnc == "" {
			return errors.New("MCP OAuth access token expired and no refresh_token is available")
		}
		refreshToken, err := DecryptMCPToken(opts.jwtSecret, locked.OauthRefreshTokenEnc)
		if err != nil {
			return err
		}
		clientSecret := ""
		if locked.OauthClientSecretEnc != "" {
			clientSecret, err = DecryptMCPToken(opts.jwtSecret, locked.OauthClientSecretEnc)
			if err != nil {
				return err
			}
		}
		tokenURL, err := validateMCPOAuthURL("oauth_token_url", locked.OauthTokenUrl, opts.allowLoopbackHTTP(), opts.allowPrivateURLs)
		if err != nil {
			return err
		}
		form := url.Values{}
		form.Set("grant_type", "refresh_token")
		form.Set("refresh_token", refreshToken)
		form.Set("client_id", locked.OauthClientID)
		if clientSecret != "" {
			form.Set("client_secret", clientSecret)
		}
		tokResp, err := exchangeMCPOAuthToken(ctx, opts.client(), tokenURL, form)
		if err != nil {
			_, _ = q.UpdateMCPOAuthTokens(ctx, db.UpdateMCPOAuthTokensParams{
				WorkspaceID:          wsID,
				ID:                   serverID,
				OauthStatus:          "expired",
				OauthAccessTokenEnc:  locked.OauthAccessTokenEnc,
				OauthRefreshTokenEnc: locked.OauthRefreshTokenEnc,
				OauthExpiresAt:       locked.OauthExpiresAt,
				OauthLastError:       truncateInboxText(err.Error(), 300),
				UpdatedAt:            now,
			})
			return err
		}
		newAccessEnc, err := EncryptMCPToken(opts.jwtSecret, tokResp.AccessToken)
		if err != nil {
			return err
		}
		newRefreshEnc := locked.OauthRefreshTokenEnc
		if strings.TrimSpace(tokResp.RefreshToken) != "" {
			newRefreshEnc, err = EncryptMCPToken(opts.jwtSecret, strings.TrimSpace(tokResp.RefreshToken))
			if err != nil {
				return err
			}
		}
		var expiresAt pgtype.Timestamptz
		if tokResp.ExpiresIn > 0 {
			expiresAt = pgconv.Timestamptz(now.Add(time.Duration(tokResp.ExpiresIn) * time.Second))
		}
		if _, err := q.UpdateMCPOAuthTokens(ctx, db.UpdateMCPOAuthTokensParams{
			WorkspaceID:          wsID,
			ID:                   serverID,
			OauthStatus:          "connected",
			OauthAccessTokenEnc:  newAccessEnc,
			OauthRefreshTokenEnc: newRefreshEnc,
			OauthExpiresAt:       expiresAt,
			OauthLastError:       "",
			UpdatedAt:            now,
		}); err != nil {
			return err
		}
		freshToken = tokResp.AccessToken
		return nil
	})
	return freshToken, err
}
