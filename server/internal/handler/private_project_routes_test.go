package handler_test

import (
	"net/http"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

// GET routes that do not read workspace data, or cannot be called with an ID.
var routesWithoutPrivateData = map[string]string{
	"/health":                                       "server status",
	"/panic":                                        "development route",
	"/api/cli/version":                              "CLI distribution",
	"/api/cli/install.sh":                           "CLI distribution",
	"/api/cli/install.ps1":                          "CLI distribution",
	"/api/cli/binary":                               "CLI distribution",
	"/api/invites/{token}":                          "invite lookup by its secret token",
	"/api/auth/providers":                           "sign-in",
	"/api/auth/oauth/{provider}/start":              "sign-in",
	"/api/auth/oauth/{provider}/callback":           "sign-in",
	"/api/mcp/oauth/callback":                       "personal app sign-in",
	"/api/im/inbound/{provider}/{token}":            "messaging platform callback authenticated by its token",
	"/api/daemon/setup/context":                     "daemon setup token",
	"/api/collab":                                   "WebSocket upgrade",
	"/api/realtime":                                 "WebSocket upgrade",
	"/api/daemon/ws":                                "WebSocket upgrade",
	"/api/agents/{id}/weixin/qr/{sessionId}":        "starts a login with an external messaging service",
	"/api/docs/{id}/recovered-drafts/{epoch}":       "needs a draft epoch; the draft list route is covered",
	"/api/issues/{issue}/environments/{envId}/logs": "needs an environment ID; the environment list route is covered",
}

// Query strings that point a list or summary route at the private project.
var privateRouteQueries = map[string]string{
	"/api/runs/compare":            "left={run}&right={run}",
	"/api/dashboard/summary":       "project_id={project}",
	"/api/issues":                  "project_id={project}",
	"/api/issues/aggregate":        "project_id={project}&group_by=status",
	"/api/docs":                    "project_id={project}",
	"/api/search":                  "q=Marker",
	"/api/runs":                    "agent_id={agent}",
	"/api/plugins/{id}/data/{key}": "project_id={project}",
}

var routeParam = regexp.MustCompile(`\{([a-zA-Z_]+)\}`)

// privateRoutePath fills each path parameter that names a project, issue, run,
// document, squad, agent, attachment or member with the private record, and any
// other parameter with an ID that does not exist.
func privateRoutePath(p privateProjectFixture, pattern string) string {
	values := map[string]string{"{project}": p.project, "{issue}": p.issue, "{run}": p.run, "{agent}": p.agent}
	path := routeParam.ReplaceAllStringFunc(pattern, func(param string) string {
		owner := pattern[:strings.Index(pattern, param)]
		switch {
		case param == "{issue}":
			return p.issue
		case param == "{user_id}":
			return p.insiderID.String()
		case param == "{run_id}":
			return p.run
		case param != "{id}":
			return uuid.NewString()
		case strings.HasSuffix(owner, "/api/projects/"):
			return p.project
		case strings.HasSuffix(owner, "/api/runs/"):
			return p.run
		case strings.HasSuffix(owner, "/api/docs/"):
			return p.doc
		case strings.HasSuffix(owner, "/api/squads/"):
			return p.squad
		case strings.HasSuffix(owner, "/api/agents/"):
			return p.agent
		case strings.HasSuffix(owner, "/api/attachments/"):
			return p.attachment
		}
		return uuid.NewString()
	})
	if query, ok := privateRouteQueries[pattern]; ok {
		for key, value := range values {
			query = strings.ReplaceAll(query, key, value)
		}
		path += "?" + query
	}
	return path
}

// withoutEcho drops the IDs the caller sent: a not-found message may repeat them.
func withoutEcho(path, body string) string {
	for _, id := range uuidPattern.FindAllString(path, -1) {
		body = strings.ReplaceAll(body, id, "")
	}
	return body
}

var uuidPattern = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

// A member outside a private project, and a run whose chain that member started,
// get no trace of the project from any GET route.
func TestGETRoutesHidePrivateProjectFromOutsiders(t *testing.T) {
	p := newPrivateProjectFixture(t)
	token := p.chainedOutsiderRun(t)
	routes, ok := p.server.Routes.(chi.Routes)
	if !ok {
		t.Fatal("test server router does not list its routes")
	}
	var patterns []string
	if err := chi.Walk(routes, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if _, skip := routesWithoutPrivateData[route]; method == http.MethodGet && !skip {
			patterns = append(patterns, route)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	sort.Strings(patterns)
	if len(patterns) < 100 {
		t.Fatalf("found only %d GET routes", len(patterns))
	}
	for _, pattern := range patterns {
		path := privateRoutePath(p, pattern)
		_, body := collaborationRequest(t, p.outsider, http.MethodGet, path, "")
		assertNoPrivateData(t, p, "member "+path, withoutEcho(path, body))
		_, body = p.bearer(t, token, http.MethodGet, path, "")
		assertNoPrivateData(t, p, "chained run "+path, withoutEcho(path, body))
	}
}
