package service

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"baton/server/internal/workspacekey"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/protocol"
	"github.com/google/uuid"
)

var (
	mcpName      = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	mcpHeaderKey = regexp.MustCompile("^[!#$%&'*+.^_`|~0-9A-Za-z-]+$")
)

type MCPOAuthConfigInput struct {
	Enabled      *bool   `json:"enabled"`
	ClientID     *string `json:"client_id"`
	ClientSecret *string `json:"client_secret"`
	AuthURL      *string `json:"auth_url"`
	TokenURL     *string `json:"token_url"`
	Scopes       *string `json:"scopes"`
}

type MCPInput struct {
	AllowedAccounts   *string              `json:"allowed_accounts"`
	Name              *string              `json:"name"`
	Transport         *string              `json:"transport"`
	Description       *string              `json:"description"`
	Command           *string              `json:"command"`
	Args              []string             `json:"args"`
	Env               map[string]*string   `json:"env"`
	Cwd               *string              `json:"cwd"`
	URL               *string              `json:"url"`
	Headers           map[string]*string   `json:"headers"`
	OAuth             *MCPOAuthConfigInput `json:"oauth"`
	OAuthEnabled      *bool                `json:"oauth_enabled"`
	OAuthClientID     *string              `json:"oauth_client_id"`
	OAuthClientSecret *string              `json:"oauth_client_secret"`
	OAuthAuthURL      *string              `json:"oauth_auth_url"`
	OAuthTokenURL     *string              `json:"oauth_token_url"`
	OAuthScopes       *string              `json:"oauth_scopes"`
}

type PrivateMCPInput struct {
	MCPInput
	Enabled *bool `json:"enabled"`
}

func normalizedMCPName(name string) string {
	return strings.ReplaceAll(strings.ToLower(name), "-", "_")
}

func applyMCPInput(config *protocol.MCPServerConfig, in MCPInput) error {
	if in.Transport != nil && *in.Transport != config.Transport {
		config.Transport = *in.Transport
		config.Command, config.Args, config.Env, config.Cwd = "", nil, nil, ""
		config.URL, config.Headers = "", nil
	}
	for _, field := range []struct{ dst, src *string }{
		{&config.Name, in.Name}, {&config.Description, in.Description},
		{&config.Command, in.Command}, {&config.Cwd, in.Cwd}, {&config.URL, in.URL},
	} {
		if field.src != nil {
			*field.dst = *field.src
		}
	}
	if in.Args != nil {
		config.Args = in.Args
	}
	var err error
	config.Env, err = mergeMCPValues(config.Env, in.Env, "env", agentEnvKey, 64, "\x00")
	if err != nil {
		return err
	}
	config.Headers, err = mergeMCPValues(config.Headers, in.Headers, "headers", mcpHeaderKey, 32, "\r\n\x00")
	if err != nil {
		return err
	}

	if !mcpName.MatchString(config.Name) {
		return ErrValidation{Field: "name", Message: "name must be 1 to 64 ASCII letters, digits, underscores or hyphens"}
	}
	if strings.ContainsRune(config.Description, 0) {
		return ErrValidation{Field: "description", Message: "description must contain no null characters"}
	}
	switch config.Transport {
	case "stdio":
		if config.URL != "" || len(config.Headers) != 0 {
			return ErrValidation{Field: "transport", Message: "stdio does not support url or headers"}
		}
		if config.Command == "" || len(config.Command) > 512 || strings.ContainsAny(config.Command, "\x00\r\n") {
			return ErrValidation{Field: "command", Message: "command must be 1 to 512 bytes and contain no null characters or line breaks"}
		}
		if len(config.Cwd) > 1024 || strings.ContainsAny(config.Cwd, "\x00\r\n") {
			return ErrValidation{Field: "cwd", Message: "cwd must be at most 1024 bytes and contain no null characters or line breaks"}
		}
		if len(config.Args) > 64 {
			return ErrValidation{Field: "args", Message: "at most 64 arguments are allowed"}
		}
		for _, arg := range config.Args {
			if len(arg) > 1024 || strings.ContainsRune(arg, 0) {
				return ErrValidation{Field: "args", Message: "arguments must be at most 1024 bytes and contain no null characters"}
			}
		}
	case "http", "sse":
		if config.Command != "" || len(config.Args) != 0 || len(config.Env) != 0 || config.Cwd != "" {
			return ErrValidation{Field: "transport", Message: "http and sse do not support command, args, cwd or env"}
		}
		if len(config.URL) > 2000 || strings.ContainsFunc(config.URL, func(r rune) bool {
			return unicode.IsSpace(r) || unicode.IsControl(r)
		}) {
			return invalidMCPURL()
		}
		parsed, err := url.Parse(config.URL)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Hostname() == "" {
			return invalidMCPURL()
		}
	default:
		return ErrValidation{Field: "transport", Message: "transport must be stdio, http or sse"}
	}
	return nil
}

type mcpOAuthFields struct {
	Enabled         bool
	ClientID        string
	ClientSecretEnc string
	AuthURL         string
	TokenURL        string
	Scopes          string
	Status          string
	AccessTokenEnc  string
	RefreshTokenEnc string
	ExpiresAt       pgtype.Timestamptz
	LastError       string
}

func applyMCPOAuthInput(transport string, cur mcpOAuthFields, in MCPInput, opts mcpOAuthRuntimeOpts, key workspacekey.Key) (mcpOAuthFields, error) {
	if in.OAuth != nil {
		if in.OAuthEnabled == nil {
			in.OAuthEnabled = in.OAuth.Enabled
		}
		if in.OAuthClientID == nil {
			in.OAuthClientID = in.OAuth.ClientID
		}
		if in.OAuthClientSecret == nil {
			in.OAuthClientSecret = in.OAuth.ClientSecret
		}
		if in.OAuthAuthURL == nil {
			in.OAuthAuthURL = in.OAuth.AuthURL
		}
		if in.OAuthTokenURL == nil {
			in.OAuthTokenURL = in.OAuth.TokenURL
		}
		if in.OAuthScopes == nil {
			in.OAuthScopes = in.OAuth.Scopes
		}
	}
	out := cur
	if out.Status == "" {
		out.Status = "none"
	}
	if transport == "stdio" {
		if in.OAuthEnabled != nil && *in.OAuthEnabled {
			return out, ErrValidation{Field: "oauth_enabled", Message: "OAuth is only supported for http and sse MCP servers"}
		}
		return mcpOAuthFields{Status: "none"}, nil
	}

	if in.OAuthEnabled != nil {
		out.Enabled = *in.OAuthEnabled
	}
	if in.OAuthClientID != nil {
		cid := strings.TrimSpace(*in.OAuthClientID)
		if len(cid) > 512 || strings.ContainsFunc(cid, unicode.IsControl) {
			return out, ErrValidation{Field: "oauth_client_id", Message: "oauth_client_id must be at most 512 bytes without control characters"}
		}
		out.ClientID = cid
	}
	if in.OAuthClientSecret != nil {
		sec := strings.TrimSpace(*in.OAuthClientSecret)
		if len(sec) > 4096 || strings.ContainsRune(sec, 0) {
			return out, ErrValidation{Field: "oauth_client_secret", Message: "oauth_client_secret must be at most 4096 bytes without NUL"}
		}
		if sec == "" {
			out.ClientSecretEnc = ""
		} else {
			enc, err := key.Encrypt(sec)
			if err != nil {
				return out, err
			}
			out.ClientSecretEnc = enc
		}
	}
	if in.OAuthScopes != nil {
		sc := strings.TrimSpace(*in.OAuthScopes)
		if len(sc) > 1024 || strings.ContainsFunc(sc, unicode.IsControl) {
			return out, ErrValidation{Field: "oauth_scopes", Message: "oauth_scopes must be at most 1024 bytes without control characters"}
		}
		out.Scopes = sc
	}
	if in.OAuthAuthURL != nil {
		raw := strings.TrimSpace(*in.OAuthAuthURL)
		if raw == "" {
			out.AuthURL = ""
		} else {
			validated, err := validateMCPOAuthURL("oauth_auth_url", raw, opts.allowLoopbackHTTP(), opts.allowPrivateURLs)
			if err != nil {
				return out, err
			}
			out.AuthURL = validated
		}
	}
	if in.OAuthTokenURL != nil {
		raw := strings.TrimSpace(*in.OAuthTokenURL)
		if raw == "" {
			out.TokenURL = ""
		} else {
			validated, err := validateMCPOAuthURL("oauth_token_url", raw, opts.allowLoopbackHTTP(), opts.allowPrivateURLs)
			if err != nil {
				return out, err
			}
			out.TokenURL = validated
		}
	}

	if out.Enabled {
		if out.ClientID == "" {
			return out, ErrValidation{Field: "oauth_client_id", Message: "oauth_client_id is required when OAuth is enabled"}
		}
		validatedAuth, err := validateMCPOAuthURL("oauth_auth_url", out.AuthURL, opts.allowLoopbackHTTP(), opts.allowPrivateURLs)
		if err != nil {
			return out, err
		}
		out.AuthURL = validatedAuth
		validatedToken, err := validateMCPOAuthURL("oauth_token_url", out.TokenURL, opts.allowLoopbackHTTP(), opts.allowPrivateURLs)
		if err != nil {
			return out, err
		}
		out.TokenURL = validatedToken
	} else {
		out.Status = "none"
		out.AccessTokenEnc = ""
		out.RefreshTokenEnc = ""
		out.ExpiresAt = pgtype.Timestamptz{}
		out.LastError = ""
	}
	return out, nil
}

func invalidMCPURL() ErrValidation {
	return ErrValidation{Field: "url", Message: "url must be an HTTP or HTTPS URL of at most 2000 bytes with no whitespace or control characters"}
}

func mergeMCPValues(values map[string]string, patch map[string]*string, field string, keyPattern *regexp.Regexp, limit int, forbidden string) (map[string]string, error) {
	if values == nil {
		values = make(map[string]string)
	}
	var headerKeys map[string]bool
	if field == "headers" {
		headerKeys = make(map[string]bool, len(patch))
	}
	for key, value := range patch {
		if !keyPattern.MatchString(key) {
			return nil, ErrValidation{Field: field, Message: "invalid key"}
		}
		if headerKeys != nil {
			normalized := strings.ToLower(key)
			if headerKeys[normalized] {
				return nil, ErrValidation{Field: field, Message: "duplicate HTTP header name"}
			}
			headerKeys[normalized] = true
			for existing := range values {
				if strings.EqualFold(key, existing) {
					delete(values, existing)
				}
			}
		}
		if value == nil {
			delete(values, key)
		} else {
			if len(*value) > 8192 || strings.ContainsAny(*value, forbidden) {
				return nil, ErrValidation{Field: field, Message: "values must be at most 8192 bytes and contain no forbidden characters"}
			}
			values[key] = *value
		}
	}
	if len(values) > limit {
		return nil, ErrValidation{Field: field, Message: "too many keys"}
	}
	return values, nil
}

func encodeMCPFields(config protocol.MCPServerConfig, key workspacekey.Key) (args, env, headers []byte, err error) {
	config.Env = maps.Clone(config.Env)
	config.Headers = maps.Clone(config.Headers)
	if err = transformMCPConfig(&config, key.Encrypt); err != nil {
		return
	}

	if config.Args == nil {
		config.Args = []string{}
	}
	args, _ = json.Marshal(config.Args)
	env, _ = json.Marshal(config.Env)
	headers, _ = json.Marshal(config.Headers)
	return
}

func decodeMCPFields(config protocol.MCPServerConfig, args, env, headers []byte) (protocol.MCPServerConfig, error) {
	if json.Unmarshal(args, &config.Args) != nil || json.Unmarshal(env, &config.Env) != nil || json.Unmarshal(headers, &config.Headers) != nil {
		return protocol.MCPServerConfig{}, errors.New("decode stored MCP configuration")
	}
	return config, nil
}

func workspaceMCPConfig(row db.McpServer) (protocol.MCPServerConfig, error) {
	return decodeMCPFields(protocol.MCPServerConfig{
		Name: row.Name, Transport: row.Transport, Description: row.Description,
		Command: row.Command, Cwd: row.Cwd, URL: row.Url,
	}, row.Args, row.Env, row.Headers)
}

func transformMCPConfig(config *protocol.MCPServerConfig, change workspacekey.Transform) error {
	if err := workspacekey.MapValues(config.Env, change); err != nil {
		return err
	}
	return workspacekey.MapValues(config.Headers, change)
}

func storedMCPKey(ctx context.Context, q *db.Queries, ws uuid.UUID, version int32, master []byte) (workspacekey.Key, error) {
	if version == 0 {
		return nil, nil
	}
	return workspacekey.Load(ctx, q, ws, version, master)
}

func privateMCPConfigForRun(ctx context.Context, q *db.Queries, row db.AgentPrivateMcpServer, master []byte) (protocol.MCPServerConfig, error) {
	config, err := privateMCPConfig(row)
	if err != nil {
		return config, err
	}
	key, err := storedMCPKey(ctx, q, row.WorkspaceID, row.SecretKeyVersion, master)
	if err != nil {
		return config, err
	}
	return config, transformMCPConfig(&config, key.Decrypt)
}

func workspaceMCPConfigForRun(
	ctx context.Context,
	pool *pgxpool.Pool,
	q *db.Queries,
	row db.McpServer,
	opts mcpOAuthRuntimeOpts,
) (protocol.MCPServerConfig, error) {
	config, err := workspaceMCPConfig(row)
	if err != nil {
		return protocol.MCPServerConfig{}, err
	}
	key, err := storedMCPKey(ctx, q, row.WorkspaceID, row.SecretKeyVersion, opts.jwtSecret)
	if err != nil {
		return protocol.MCPServerConfig{}, err
	}
	if err := transformMCPConfig(&config, key.Decrypt); err != nil {
		return protocol.MCPServerConfig{}, err
	}
	if !row.OauthEnabled || row.OauthAccessTokenEnc == "" {
		return config, nil
	}
	now := opts.now()
	expired := row.OauthExpiresAt.Valid && !now.Add(mcpOAuthRefreshGrace).Before(row.OauthExpiresAt.Time)
	var accessToken string
	if expired && row.OauthRefreshTokenEnc != "" && pool != nil {
		refreshed, refErr := refreshMCPOAuthTokenUnderLock(ctx, pool, q, row.WorkspaceID, row.ID, opts)
		if refErr == nil && refreshed != "" {
			accessToken = refreshed
		}
	}
	if accessToken == "" {
		dec, decErr := key.Decrypt(row.OauthAccessTokenEnc)
		if decErr != nil {
			return protocol.MCPServerConfig{}, decErr
		}
		accessToken = dec
	}
	if accessToken != "" {
		cloned := maps.Clone(config.Headers)
		if cloned == nil {
			cloned = make(map[string]string, 1)
		}
		for existing := range cloned {
			if strings.EqualFold(existing, "Authorization") {
				delete(cloned, existing)
			}
		}
		cloned["Authorization"] = "Bearer " + accessToken
		config.Headers = cloned
	}
	return config, nil
}

func privateMCPConfig(row db.AgentPrivateMcpServer) (protocol.MCPServerConfig, error) {
	return decodeMCPFields(protocol.MCPServerConfig{
		Name: row.Name, Transport: row.Transport, Description: row.Description,
		Command: row.Command, Cwd: row.Cwd, URL: row.Url,
	}, row.Args, row.Env, row.Headers)
}

type MCPMetadata struct {
	Name        string   `json:"name"`
	Transport   string   `json:"transport"`
	Description string   `json:"description"`
	EnvKeys     []string `json:"env_keys"`
	HeaderKeys  []string `json:"header_keys"`
}

func mcpMetadata(config protocol.MCPServerConfig) MCPMetadata {
	return MCPMetadata{
		Name: config.Name, Transport: config.Transport, Description: config.Description,
		EnvKeys:    append([]string{}, slices.Sorted(maps.Keys(config.Env))...),
		HeaderKeys: append([]string{}, slices.Sorted(maps.Keys(config.Headers))...),
	}
}
