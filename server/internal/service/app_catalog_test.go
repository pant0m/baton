package service

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

func TestAppCatalogDiscoveryAndRegistration(t *testing.T) {
	t.Parallel()
	var origin string
	callback := "https://baton.example.test/api/mcp/oauth/callback"
	var registered atomic.Bool
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/oauth-protected-resource/mcp":
			json.NewEncoder(w).Encode(map[string]any{"resource": origin + "/mcp", "authorization_servers": []string{origin}, "scopes_supported": []string{"read"}})
		case "/.well-known/oauth-authorization-server":
			json.NewEncoder(w).Encode(map[string]any{"issuer": origin, "authorization_endpoint": origin + "/authorize", "token_endpoint": origin + "/token", "registration_endpoint": origin + "/register", "code_challenge_methods_supported": []string{"S256"}, "token_endpoint_auth_methods_supported": []string{"none"}})
		case "/register":
			var body struct {
				RedirectURIs []string `json:"redirect_uris"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.RedirectURIs) != 1 || body.RedirectURIs[0] != callback {
				t.Error("wrong registration redirect")
			}
			registered.Store(true)
			w.WriteHeader(http.StatusCreated)
			json.NewEncoder(w).Encode(map[string]string{"client_id": "public-client"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer provider.Close()
	origin = provider.URL
	m := NewMCPService(nil, nil, nil)
	m.SetOAuthConfig(nil, "test", false, provider.Client())
	cfg, err := m.discoverAppOAuth(t.Context(), AppCatalogEntry{URL: origin + "/mcp", MetadataURL: origin + "/.well-known/oauth-protected-resource/mcp"}, callback, AppInstallInput{})
	if err != nil || !registered.Load() || cfg.ClientID == nil || *cfg.ClientID != "public-client" || *cfg.Scopes != "read" {
		t.Fatalf("discovery: %v", err)
	}
}

func TestCatalogManualClientAndKeyHeader(t *testing.T) {
	t.Parallel()
	s := NewMCPService(nil, nil, nil)
	entry := AppCatalogEntry{URL: "https://remote.example.test/mcp", Auth: "oauth"}
	manual := AppInstallInput{ClientID: "manual", AuthURL: "https://accounts.example.test/authorize", TokenURL: "https://accounts.example.test/token"}
	in, err := s.catalogMCPInput(t.Context(), entry, "https://baton.example.test/callback", manual)
	if err != nil || in.OAuth == nil || *in.OAuth.ClientID != "manual" {
		t.Fatalf("manual OAuth registration: %v", err)
	}
	entry.Auth, entry.KeyHeader = "key", "X-API-Key"
	if _, err := s.catalogMCPInput(t.Context(), entry, "", AppInstallInput{}); err == nil {
		t.Fatal("missing required key accepted")
	}
	in, err = s.catalogMCPInput(t.Context(), entry, "", AppInstallInput{HeaderValue: "test-value"})
	if err != nil || in.Headers["X-API-Key"] == nil || *in.Headers["X-API-Key"] != "test-value" {
		t.Fatalf("catalog key header: %v", err)
	}
}

func TestAppCatalogEntriesAreRemoteOAuthServices(t *testing.T) {
	t.Parallel()
	seen := map[string]bool{}
	for _, entry := range AppCatalog() {
		if entry.ID == "" || seen[entry.ID] || entry.Name == "" || entry.Description == "" {
			t.Fatalf("incomplete or duplicate catalog entry %+v", entry)
		}
		seen[entry.ID] = true
		resource, err := url.Parse(entry.URL)
		if err != nil || resource.Scheme != "https" {
			t.Fatalf("%s: catalog URL must use https: %q", entry.ID, entry.URL)
		}
		metadata, err := url.Parse(entry.MetadataURL)
		if entry.Auth != "oauth" || err != nil || metadata.Scheme != "https" || metadata.Host != resource.Host ||
			!strings.HasPrefix(metadata.Path, "/.well-known/oauth-protected-resource") {
			t.Fatalf("%s: protected-resource metadata must live on the resource host: %q", entry.ID, entry.MetadataURL)
		}
	}
}
