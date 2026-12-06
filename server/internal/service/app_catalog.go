package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/google/uuid"
)

type AppCatalogEntry struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Icon        string `json:"icon"`
	URL         string `json:"url"`
	Auth        string `json:"auth"`
	KeyHeader   string `json:"key_header,omitempty"`
	MetadataURL string `json:"-"`
}

// AppCatalog lists remote MCP services whose endpoint is published in the
// vendor's own documentation and whose protected-resource metadata answers an
// unauthenticated request. The resource URL must equal the metadata's
// "resource" value because discovery rejects a mismatch.
func AppCatalog() []AppCatalogEntry {
	oauth := func(id, name, description, url, metadata string) AppCatalogEntry {
		return AppCatalogEntry{ID: id, Name: name, Description: description, Icon: "connector", Auth: "oauth", URL: url, MetadataURL: metadata}
	}
	return []AppCatalogEntry{
		oauth("asana", "Asana", "Tasks, projects and goals in Asana", "https://mcp.asana.com/v2/mcp", "https://mcp.asana.com/.well-known/oauth-protected-resource/v2/mcp"),
		oauth("linear", "Linear", "Issues, projects and teams in Linear", "https://mcp.linear.app/mcp", "https://mcp.linear.app/.well-known/oauth-protected-resource/mcp"),
		oauth("neon", "Neon", "Neon Postgres projects, branches and queries", "https://mcp.neon.tech/mcp", "https://mcp.neon.tech/.well-known/oauth-protected-resource/mcp"),
		oauth("notion", "Notion", "Pages and databases in Notion", "https://mcp.notion.com/mcp", "https://mcp.notion.com/.well-known/oauth-protected-resource/mcp"),
		oauth("sentry", "Sentry", "Errors, issues and performance data in Sentry", "https://mcp.sentry.dev/mcp", "https://mcp.sentry.dev/.well-known/oauth-protected-resource/mcp"),
		oauth("stripe", "Stripe", "Stripe account data and documentation", "https://mcp.stripe.com", "https://mcp.stripe.com/.well-known/oauth-protected-resource"),
		oauth("supabase", "Supabase", "Supabase projects, databases and edge functions", "https://mcp.supabase.com/mcp", "https://mcp.supabase.com/.well-known/oauth-protected-resource/mcp"),
		oauth("vercel", "Vercel", "Vercel projects, deployments and logs", "https://mcp.vercel.com/", "https://mcp.vercel.com/.well-known/oauth-protected-resource"),
	}
}

type AppInstallInput struct {
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
	AuthURL      string `json:"auth_url"`
	TokenURL     string `json:"token_url"`
	HeaderValue  string `json:"header_value"`
}

func (s *MCPService) AddCatalogApp(ctx context.Context, ws, user uuid.UUID, id, callback string, in AppInstallInput) (WorkspaceMCPServer, error) {
	for _, entry := range AppCatalog() {
		if entry.ID != id {
			continue
		}
		rows, err := s.List(ctx, ws)
		if err != nil {
			return WorkspaceMCPServer{}, err
		}
		for _, row := range rows {
			if row.CatalogID == id || normalizedMCPName(row.Name) == normalizedMCPName(entry.Name) {
				return WorkspaceMCPServer{}, ErrMCPNameConflict
			}
		}
		input, err := s.catalogMCPInput(ctx, entry, callback, in)
		if err != nil {
			return WorkspaceMCPServer{}, err
		}
		return s.create(ctx, ws, user, input, entry.ID)
	}
	return WorkspaceMCPServer{}, ErrMCPNotFound
}

func (s *MCPService) catalogMCPInput(ctx context.Context, entry AppCatalogEntry, callback string, in AppInstallInput) (MCPInput, error) {
	input := MCPInput{Name: &entry.Name, Description: &entry.Description, Transport: new("http"), URL: &entry.URL}
	switch entry.Auth {
	case "none":
	case "key":
		if entry.KeyHeader == "" {
			return MCPInput{}, errors.New("catalog key header missing")
		}
		if strings.TrimSpace(in.HeaderValue) == "" {
			return MCPInput{}, ErrValidation{Field: "header_value", Message: "enter the provider's required header value"}
		}
		input.Headers = map[string]*string{entry.KeyHeader: &in.HeaderValue}
	case "oauth":
		cred, err := s.discoverAppOAuth(ctx, entry, callback, in)
		if err != nil {
			return MCPInput{}, err
		}
		input.OAuth = &cred
		input.AllowedAccounts = new("both")
	default:
		return MCPInput{}, errors.New("unrecognized catalog authentication method")
	}
	return input, nil
}

func (s *MCPService) discoverAppOAuth(ctx context.Context, entry AppCatalogEntry, callback string, in AppInstallInput) (MCPOAuthConfigInput, error) {
	cfg := MCPOAuthConfigInput{Enabled: new(true), ClientID: &in.ClientID, ClientSecret: &in.ClientSecret}
	if in.AuthURL != "" || in.TokenURL != "" {
		cfg.AuthURL = &in.AuthURL
		cfg.TokenURL = &in.TokenURL
		return cfg, nil
	}
	ctx, cancel := context.WithTimeout(ctx, mcpOAuthHTTPTimeout)
	defer cancel()
	opts := s.oauthOpts()
	var resource struct {
		Resource string   `json:"resource"`
		Issuers  []string `json:"authorization_servers"`
		Scopes   []string `json:"scopes_supported"`
	}
	if err := discoveryJSON(ctx, opts, entry.MetadataURL, nil, &resource); err != nil || resource.Resource != entry.URL || len(resource.Issuers) == 0 {
		return cfg, ErrValidation{Field: "auth_url", Message: "enter the provider's OAuth endpoints and client ID"}
	}
	issuer, err := url.Parse(resource.Issuers[0])
	if err != nil || issuer.Host == "" || issuer.RawQuery != "" || issuer.Fragment != "" {
		return cfg, ErrValidation{Field: "auth_url", Message: "invalid authorization server issuer"}
	}
	discovery := *issuer
	discovery.Path = "/.well-known/oauth-authorization-server" + strings.TrimRight(issuer.Path, "/")
	discovery.RawPath = ""
	var meta struct {
		Issuer       string   `json:"issuer"`
		Auth         string   `json:"authorization_endpoint"`
		Token        string   `json:"token_endpoint"`
		Registration string   `json:"registration_endpoint"`
		Methods      []string `json:"token_endpoint_auth_methods_supported"`
		PKCE         []string `json:"code_challenge_methods_supported"`
	}
	if err := discoveryJSON(ctx, opts, discovery.String(), nil, &meta); err != nil || meta.Issuer != issuer.String() || !slices.Contains(meta.PKCE, "S256") {
		return cfg, ErrValidation{Field: "auth_url", Message: "enter the provider's OAuth endpoints and client ID"}
	}
	cfg.AuthURL = &meta.Auth
	cfg.TokenURL = &meta.Token
	cfg.Scopes = new(strings.Join(resource.Scopes, " "))
	if in.ClientID != "" {
		return cfg, nil
	}
	if meta.Registration == "" {
		return cfg, ErrValidation{Field: "client_id", Message: "register a client with the provider and enter its client ID"}
	}
	method := "none"
	if !slices.Contains(meta.Methods, method) {
		method = "client_secret_post"
		if !slices.Contains(meta.Methods, method) {
			return cfg, ErrValidation{Field: "client_id", Message: "enter a registered client ID"}
		}
	}
	var registration struct {
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
	}
	payload := map[string]any{"client_name": "Baton", "redirect_uris": []string{callback}, "grant_types": []string{"authorization_code", "refresh_token"}, "response_types": []string{"code"}, "token_endpoint_auth_method": method}
	if err := discoveryJSON(ctx, opts, meta.Registration, payload, &registration); err != nil || registration.ClientID == "" || method != "none" && registration.ClientSecret == "" {
		return cfg, ErrValidation{Field: "client_id", Message: "automatic registration failed; enter a registered client ID"}
	}
	cfg.ClientID = &registration.ClientID
	cfg.ClientSecret = &registration.ClientSecret
	return cfg, nil
}

func discoveryJSON(ctx context.Context, opts mcpOAuthRuntimeOpts, endpoint string, payload any, dst any) error {
	clean, err := validateMCPOAuthURL("url", endpoint, opts.allowLoopbackHTTP(), opts.allowPrivateURLs)
	if err != nil {
		return err
	}
	var body io.Reader
	method := http.MethodGet
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		method = http.MethodPost
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, clean, body)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := opts.client().Do(req)
	if err != nil {
		return errors.New("OAuth discovery request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("OAuth discovery HTTP %d", resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(dst)
}
