package handler_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/service"
	"baton/server/pkg/protocol"
)

func propertyRequest(t *testing.T, f projectFixture, method, suffix, input string) (*http.Response, string) {
	t.Helper()
	return workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, method, "/api/issue-properties"+suffix, input)
}

func createProperty(t *testing.T, f projectFixture, input string) (string, map[string]json.RawMessage) {
	t.Helper()
	resp, body := propertyRequest(t, f, http.MethodPost, "", input)
	fields := projectFields(t, resp, body, http.StatusCreated)
	return fieldID(t, fields["id"]), fields
}

func propertyList(t *testing.T, resp *http.Response, body string) []map[string]json.RawMessage {
	t.Helper()
	var out struct {
		IssueProperties []map[string]json.RawMessage `json:"issue_properties"`
	}
	if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &out) != nil || out.IssueProperties == nil {
		t.Fatalf("issue property list = %d %s", resp.StatusCode, body)
	}
	return out.IssueProperties
}

func listProperties(t *testing.T, f projectFixture) []map[string]json.RawMessage {
	t.Helper()
	resp, body := propertyRequest(t, f, http.MethodGet, "", "")
	return propertyList(t, resp, body)
}

// propertySummary lists name, plus " (archived)" for archived rows, in response order.
func propertySummary(t *testing.T, rows []map[string]json.RawMessage) []string {
	t.Helper()
	out := make([]string, 0, len(rows))
	for _, row := range rows {
		var name string
		if err := json.Unmarshal(row["name"], &name); err != nil {
			t.Fatal(err)
		}
		if string(row["archived_at"]) != "null" {
			name += " (archived)"
		}
		out = append(out, name)
	}
	return out
}

func propertyValues(t *testing.T, fields map[string]json.RawMessage) map[string]json.RawMessage {
	t.Helper()
	var values map[string]json.RawMessage
	if err := json.Unmarshal(fields["property_values"], &values); err != nil || values == nil {
		t.Fatalf("property_values = %s (%v)", fields["property_values"], err)
	}
	return values
}

func TestIssuePropertyDefinitionLifecycle(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	if rows := listProperties(t, f); len(rows) != 0 {
		t.Fatalf("initial properties = %v", rows)
	}
	conn := openRealtime(t, f)
	severity, fields := createProperty(t, f, `{"name":"  Severity ","kind":"select","options":[" Low ","High"],"description":" How bad it is "}`)
	expectRealtime(t, conn, f.ws, service.EventIssuePropertyChanged)
	for key, want := range map[string]string{
		"name": `"Severity"`, "kind": `"select"`, "options": `["Low","High"]`, "description": `"How bad it is"`,
		"position": `0`, "archived_at": `null`,
	} {
		issueField(t, fields, key, want)
	}

	options := make([]string, 201)
	for i := range options {
		options[i] = fmt.Sprintf("%q", fmt.Sprintf("option %d", i))
	}
	for _, tc := range []struct{ field, input string }{
		{"name", `{"kind":"text"}`},
		{"kind", `{"name":"A"}`},
		{"kind", `{"name":"A","kind":"rating"}`},
		{"name", `{"name":" ","kind":"text"}`},
		{"name", `{"name":"` + strings.Repeat("n", 33) + `","kind":"text"}`},
		{"description", `{"name":"A","kind":"text","description":"` + strings.Repeat("d", 501) + `"}`},
		{"options", `{"name":"A","kind":"text","options":["x"]}`},
		{"options", `{"name":"A","kind":"select"}`},
		{"options", `{"name":"A","kind":"multi_select","options":["x"," X "]}`},
		{"options", `{"name":"A","kind":"select","options":[" "]}`},
		{"options", `{"name":"A","kind":"select","options":[` + strings.Join(options, ",") + `]}`},
		{"options", `{"name":"A","kind":"select","options":"x"}`},
		{"extra", `{"name":"A","kind":"text","extra":true}`},
	} {
		resp, body := propertyRequest(t, f, http.MethodPost, "", tc.input)
		assertStatusError(t, resp, body, http.StatusBadRequest, "validation", tc.field)
	}
	resp, body := propertyRequest(t, f, http.MethodPost, "", `{"name":"SEVERITY","kind":"text"}`)
	assertStatusError(t, resp, body, http.StatusConflict, "issue_property_name_taken", "")

	estimate, _ := createProperty(t, f, `{"name":"Estimate","kind":"number"}`)
	resp, body = propertyRequest(t, f, http.MethodPatch, "/"+severity, `{"name":"Impact","kind":"select","options":["Low","Medium","High"]}`)
	updated := projectFields(t, resp, body, http.StatusOK)
	issueField(t, updated, "name", `"Impact"`)
	issueField(t, updated, "options", `["Low","Medium","High"]`)
	issueField(t, updated, "description", `"How bad it is"`)
	for _, tc := range []struct{ path, input, field string }{
		{"/" + severity, `{"kind":"text"}`, "kind"},
		{"/" + estimate, `{"options":["x"]}`, "options"},
		{"/" + severity, `{"options":[]}`, "options"},
		{"/" + severity, `{"name":""}`, "name"},
	} {
		resp, body = propertyRequest(t, f, http.MethodPatch, tc.path, tc.input)
		assertStatusError(t, resp, body, http.StatusBadRequest, "validation", tc.field)
	}
	for _, path := range []string{"/" + uuid.NewString(), "/not-a-uuid", "/" + uuid.Nil.String()} {
		resp, body = propertyRequest(t, f, http.MethodPatch, path, `{"name":"X"}`)
		assertStatusError(t, resp, body, http.StatusNotFound, "not_found", "")
	}
	resp, body = propertyRequest(t, f, http.MethodPatch, "/"+estimate, `{"name":"impact"}`)
	assertStatusError(t, resp, body, http.StatusConflict, "issue_property_name_taken", "")

	for _, ids := range []string{
		fmt.Sprintf(`[%q]`, estimate),
		fmt.Sprintf(`[%q,%q,%q]`, estimate, severity, estimate),
		fmt.Sprintf(`[%q,%q]`, estimate, uuid.NewString()),
	} {
		resp, body = propertyRequest(t, f, http.MethodPost, "/reorder", `{"ids":`+ids+`}`)
		assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "ids")
	}
	resp, body = propertyRequest(t, f, http.MethodPost, "/reorder", fmt.Sprintf(`{"ids":[%q,%q]}`, estimate, severity))
	if got := propertySummary(t, propertyList(t, resp, body)); strings.Join(got, ",") != "Estimate,Impact" {
		t.Fatalf("reordered = %v", got)
	}

	resp, body = propertyRequest(t, f, http.MethodPost, "/"+severity+"/archive", "")
	archived := projectFields(t, resp, body, http.StatusOK)
	if string(archived["archived_at"]) == "null" {
		t.Fatalf("archive response = %s", body)
	}
	resp, body = propertyRequest(t, f, http.MethodPost, "/"+severity+"/archive", "")
	issueField(t, projectFields(t, resp, body, http.StatusOK), "archived_at", string(archived["archived_at"]))
	createProperty(t, f, `{"name":"impact","kind":"text"}`)
	if got := propertySummary(t, listProperties(t, f)); strings.Join(got, ",") != "Estimate,impact,Impact (archived)" {
		t.Fatalf("properties after archive = %v", got)
	}
	resp, body = propertyRequest(t, f, http.MethodPost, "/"+severity+"/restore", "")
	assertStatusError(t, resp, body, http.StatusConflict, "issue_property_name_taken", "")
	resp, body = propertyRequest(t, f, http.MethodPatch, "/"+severity, `{"name":"Impact (old)"}`)
	projectFields(t, resp, body, http.StatusOK)
	resp, body = propertyRequest(t, f, http.MethodPost, "/"+severity+"/restore", "")
	restored := projectFields(t, resp, body, http.StatusOK)
	issueField(t, restored, "archived_at", "null")
	issueField(t, restored, "position", "2")
	if got := propertySummary(t, listProperties(t, f)); strings.Join(got, ",") != "Estimate,impact,Impact (old)" {
		t.Fatalf("properties after restore = %v", got)
	}
}

func TestIssuePropertyActiveLimit(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	var first string
	for i := range service.MaxActiveIssueProperties {
		id, _ := createProperty(t, f, fmt.Sprintf(`{"name":"Field %d","kind":"text"}`, i))
		if i == 0 {
			first = id
		}
	}
	resp, body := propertyRequest(t, f, http.MethodPost, "", `{"name":"One too many","kind":"text"}`)
	assertStatusError(t, resp, body, http.StatusConflict, "issue_property_limit", "")
	resp, body = propertyRequest(t, f, http.MethodPost, "/"+first+"/archive", "")
	projectFields(t, resp, body, http.StatusOK)
	createProperty(t, f, `{"name":"One too many","kind":"text"}`)
	resp, body = propertyRequest(t, f, http.MethodPost, "/"+first+"/restore", "")
	assertStatusError(t, resp, body, http.StatusConflict, "issue_property_limit", "")
}

// claimRunWhere claims queued runs on rt until match accepts one, finishing the others.
func claimRunWhere(t *testing.T, f runAuthFixture, rt service.Runtime, match func(protocol.RunExecutionBundle) bool) protocol.RunExecutionBundle {
	t.Helper()
	for range 12 {
		resp, body := daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/claim", protocol.ClaimRequest{RuntimeID: rt.ID, Generation: rt.Generation})
		var bundle protocol.RunExecutionBundle
		if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &bundle) != nil || bundle.RunToken == "" {
			t.Fatalf("claim run = %d %s", resp.StatusCode, body)
		}
		if match(bundle) {
			return bundle
		}
		finishRun(t, f, rt, bundle)
	}
	t.Fatal("did not claim the expected run")
	return protocol.RunExecutionBundle{}
}

func finishRun(t *testing.T, f runAuthFixture, rt service.Runtime, bundle protocol.RunExecutionBundle) {
	t.Helper()
	daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/"+bundle.Run.ID.String()+"/finish", protocol.FinishRunRequest{
		RuntimeID: rt.ID, Generation: rt.Generation, Outcome: "completed", FinalText: "done",
	})
}

// claimChatRun sends a chat message to agentID as user and claims the run it queues on rt.
func claimChatRun(t *testing.T, f runAuthFixture, user projectFixture, rt service.Runtime, agentID string) protocol.RunExecutionBundle {
	t.Helper()
	chat := collaborationFields(t, user, http.MethodPost, "/api/chats", fmt.Sprintf(`{"agent_id":%q}`, agentID), http.StatusCreated)
	chatID := fieldID(t, nestedFields(t, chat["chat"])["id"])
	message := collaborationFields(t, user, http.MethodPost, "/api/chats/"+chatID+"/messages", `{"body":"Please help"}`, http.StatusCreated)
	runID := fieldID(t, nestedFields(t, message["run"])["id"])
	return claimRunWhere(t, f, rt, func(bundle protocol.RunExecutionBundle) bool { return bundle.Run.ID.String() == runID })
}

func TestIssuePropertyDefinitionsAreForSignedInOwnersAndAdmins(t *testing.T) {
	t.Parallel()
	f := runAuthFixture{issueFixture: newIssueFixture(t)}
	f.pat = createAccessToken(t, f.server, f.client, f.csrf, tokenPayload).Token
	rt := registerTestDaemon(t, f.projectFixture, f.pat, testDaemonRegistration())
	admin, _ := f.member(t, f.ws, "property-admin@example.com", "admin")
	member, _ := f.member(t, f.ws, "property-member@example.com", "member")
	id, _ := createProperty(t, admin, `{"name":"Team","kind":"text"}`)
	if rows := listProperties(t, member); len(rows) != 1 {
		t.Fatalf("member list = %v", rows)
	}

	resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, "", http.MethodGet, "/api/agents", "")
	var agents struct {
		Agents []service.AgentResponse `json:"agents"`
	}
	if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &agents) != nil {
		t.Fatalf("GET /api/agents = %d %s", resp.StatusCode, body)
	}
	var chiefID string
	for _, agent := range agents.Agents {
		if agent.IsChiefOfStaff {
			chiefID = agent.ID.String()
		}
	}
	if chiefID == "" {
		t.Fatalf("no Chief of Staff in %s", body)
	}
	worker := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"Property worker","runtime_id":%q}`, rt.ID))
	ownPath, own := f.create(t, fmt.Sprintf(`{"title":"Worker issue","assignee":{"type":"agent","id":%q}}`, worker))
	issueRun := claimRunWhere(t, f, rt, func(bundle protocol.RunExecutionBundle) bool {
		return bundle.Issue.ID.String() == fieldID(t, own["id"])
	})
	chief := claimChatRun(t, f, f.projectFixture, rt, chiefID)
	resp, body = f.bearer(t, issueRun.RunToken, http.MethodGet, "/api/issue-properties", "")
	if rows := propertyList(t, resp, body); len(rows) != 1 {
		t.Fatalf("run token list = %v", rows)
	}

	for _, write := range []struct{ method, suffix, body string }{
		{http.MethodPost, "", `{"name":"Other","kind":"text"}`},
		{http.MethodPatch, "/" + id, `{"name":"Renamed"}`},
		{http.MethodPost, "/reorder", fmt.Sprintf(`{"ids":[%q]}`, id)},
		{http.MethodPost, "/" + id + "/archive", ""},
		{http.MethodPost, "/" + id + "/restore", ""},
	} {
		resp, body := propertyRequest(t, member, write.method, write.suffix, write.body)
		assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")
		for _, token := range []string{issueRun.RunToken, chief.RunToken} {
			resp, body = f.bearer(t, token, write.method, "/api/issue-properties"+write.suffix, write.body)
			assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")
		}
	}
	if got := propertySummary(t, listProperties(t, f.projectFixture)); strings.Join(got, ",") != "Team" {
		t.Fatalf("properties after rejected writes = %v", got)
	}

	// Values: a run writes its own issue, the Chief of Staff any visible issue, an ordinary chat run none.
	otherPath, _ := f.create(t, `{"title":"Not the run's issue"}`)
	valuePath := func(issuePath string) string { return "/api/issues" + issuePath + "/properties/" + id }
	resp, body = f.bearer(t, issueRun.RunToken, http.MethodPut, valuePath(ownPath), `{"value":"Platform"}`)
	issueField(t, propertyValues(t, projectFields(t, resp, body, http.StatusOK)), id, `"Platform"`)
	resp, body = f.bearer(t, issueRun.RunToken, http.MethodPut, valuePath(otherPath), `{"value":"Platform"}`)
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")
	resp, body = f.bearer(t, chief.RunToken, http.MethodPut, valuePath(otherPath), `{"value":"Ops"}`)
	issueField(t, propertyValues(t, projectFields(t, resp, body, http.StatusOK)), id, `"Ops"`)
	finishRun(t, f, rt, chief)
	chatAgent := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"Chat worker","runtime_id":%q}`, rt.ID))
	chat := claimChatRun(t, f, f.projectFixture, rt, chatAgent)
	resp, body = f.bearer(t, chat.RunToken, http.MethodPut, valuePath(otherPath), `{"value":"Chat"}`)
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")
	resp, body = issueFixture{member}.request(t, http.MethodPut, otherPath+"/properties/"+id, `{"value":"Member"}`)
	issueField(t, propertyValues(t, projectFields(t, resp, body, http.StatusOK)), id, `"Member"`)
}

func TestIssuePropertyValuesAreTyped(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	admin, adminID := f.member(t, f.ws, "property-values-admin@example.com", "admin")
	owner := f.userID(t)
	ids := map[string]string{}
	for name, input := range map[string]string{
		"Notes": `"text"`, "Estimate": `"number"`, "Blocked": `"checkbox"`, "Due": `"date"`, "Spec": `"url"`,
		"Reviewer": `"actor"`, "Reviewers": `"multi_actor"`,
	} {
		ids[name], _ = createProperty(t, f.projectFixture, fmt.Sprintf(`{"name":%q,"kind":%s}`, name, input))
	}
	ids["Severity"], _ = createProperty(t, f.projectFixture, `{"name":"Severity","kind":"select","options":["Low","Medium","High"]}`)
	ids["Tags"], _ = createProperty(t, f.projectFixture, `{"name":"Tags","kind":"multi_select","options":["api","ui","docs"]}`)
	helper := createAgent(t, f.projectFixture, `{"name":"Helper"}`)
	retired := createAgent(t, f.projectFixture, `{"name":"Retired"}`)
	resp, body := agentRequest(t, f.projectFixture, http.MethodPost, "/"+retired+"/archive", "")
	projectFields(t, resp, body, http.StatusOK)
	hidden := createAgent(t, admin, `{"name":"Admin's private helper","visibility":"private"}`)

	path, _ := f.create(t, `{"title":"Typed values"}`)
	put := func(name, value string) (*http.Response, string) {
		t.Helper()
		return f.request(t, http.MethodPut, path+"/properties/"+ids[name], `{"value":`+value+`}`)
	}
	member := func(id uuid.UUID) string { return fmt.Sprintf(`{"type":"member","id":%q}`, id) }
	agent := func(id string) string { return fmt.Sprintf(`{"type":"agent","id":%q}`, id) }
	for _, tc := range []struct{ name, value, want string }{
		{"Notes", `"Ship it"`, `"Ship it"`},
		{"Estimate", `3.50`, `3.5`},
		{"Blocked", `true`, `true`},
		{"Due", `"2026-12-31"`, `"2026-12-31"`},
		{"Spec", `"https://example.com/spec?x=1"`, `"https://example.com/spec?x=1"`},
		{"Severity", `"High"`, `"High"`},
		{"Tags", `["docs","api"]`, `["api","docs"]`},
		{"Reviewer", member(adminID), fmt.Sprintf(`{"id":%q,"type":"member"}`, adminID)},
		{"Reviewers", "[" + agent(helper) + "," + member(owner) + "]", fmt.Sprintf(`[{"id":%q,"type":"agent"},{"id":%q,"type":"member"}]`, helper, owner)},
	} {
		resp, body := put(tc.name, tc.value)
		values := propertyValues(t, projectFields(t, resp, body, http.StatusOK))
		var got, want any
		if json.Unmarshal(values[ids[tc.name]], &got) != nil || json.Unmarshal([]byte(tc.want), &want) != nil || fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%s = %s, want %s", tc.name, values[ids[tc.name]], tc.want)
		}
	}

	twentyOne := make([]string, 21)
	for i := range twentyOne {
		twentyOne[i] = member(uuid.New())
	}
	for _, tc := range []struct{ name, value string }{
		{"Notes", `""`}, {"Notes", `"   "`}, {"Notes", `7`}, {"Notes", `"a\u0000b"`}, {"Notes", `"` + strings.Repeat("字", 2001) + `"`},
		{"Estimate", `"3"`}, {"Estimate", `1e400`}, {"Estimate", `true`},
		{"Blocked", `"true"`}, {"Blocked", `1`},
		{"Due", `"2026-02-30"`}, {"Due", `"2026-2-1"`}, {"Due", `20261231`},
		{"Spec", `"ftp://example.com"`}, {"Spec", `"https://"`}, {"Spec", `"see docs"`}, {"Spec", `"https://example.com/` + strings.Repeat("a", 2048) + `"`},
		{"Severity", `["High"]`},
		{"Tags", `[]`}, {"Tags", `["api","api"]`},
		{"Reviewer", `{"type":"squad","id":"` + uuid.NewString() + `"}`}, {"Reviewer", `{"type":"member","id":"x"}`},
		{"Reviewer", `{"type":"member","id":"` + owner.String() + `","note":1}`}, {"Reviewer", member(uuid.New())},
		{"Reviewer", agent(retired)}, {"Reviewer", agent(hidden)},
		{"Reviewers", `[]`}, {"Reviewers", "[" + member(owner) + "," + member(owner) + "]"}, {"Reviewers", "[" + strings.Join(twentyOne, ",") + "]"},
	} {
		resp, body := put(tc.name, tc.value)
		assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "value")
	}

	// A mismatched option lists the allowed ones so an agent can correct itself.
	for name, value := range map[string]string{"Severity": `"Urgent"`, "Tags": `["api","mobile"]`} {
		resp, body := put(name, value)
		assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "value")
		want := map[string]string{"Severity": `"Low", "Medium", "High"`, "Tags": `"api", "ui", "docs"`}[name]
		var envelope struct{ Error struct{ Message string } }
		if json.Unmarshal([]byte(body), &envelope) != nil || !strings.Contains(envelope.Error.Message, want) {
			t.Errorf("%s error = %s, want the options %s", name, body, want)
		}
	}

	resp, body = f.request(t, http.MethodPut, path+"/properties/"+ids["Notes"], `{}`)
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "value")
	resp, body = f.request(t, http.MethodPut, path+"/properties/"+ids["Notes"], `{"value":"x","extra":1}`)
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "extra")
	for _, property := range []string{uuid.NewString(), "not-a-uuid"} {
		resp, body = f.request(t, http.MethodPut, path+"/properties/"+property, `{"value":"x"}`)
		assertStatusError(t, resp, body, http.StatusNotFound, "not_found", "")
	}
	resp, body = f.request(t, http.MethodPut, "/"+uuid.NewString()+"/properties/"+ids["Notes"], `{"value":"x"}`)
	assertStatusError(t, resp, body, http.StatusNotFound, "not_found", "")

	resp, body = put("Notes", "null")
	cleared := projectFields(t, resp, body, http.StatusOK)
	if _, ok := propertyValues(t, cleared)[ids["Notes"]]; ok {
		t.Fatalf("Notes after clear = %s", cleared["property_values"])
	}
	resp, body = put("Notes", "null")
	issueField(t, projectFields(t, resp, body, http.StatusOK), "updated_at", string(cleared["updated_at"]))

	// Archived definitions keep their values readable and only accept clearing.
	resp, body = propertyRequest(t, f.projectFixture, http.MethodPost, "/"+ids["Severity"]+"/archive", "")
	projectFields(t, resp, body, http.StatusOK)
	issueField(t, propertyValues(t, f.write(t, http.MethodGet, path, "", http.StatusOK)), ids["Severity"], `"High"`)
	resp, body = put("Severity", `"Low"`)
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "value")
	resp, body = put("Severity", "null")
	if _, ok := propertyValues(t, projectFields(t, resp, body, http.StatusOK))[ids["Severity"]]; ok {
		t.Fatal("archived property value was not cleared")
	}

	rows, _ := f.list(t, "")
	if len(rows) != 1 || len(propertyValues(t, rows[0])) != 7 {
		t.Fatalf("listed issue = %v", rows)
	}
}

func TestIssuePropertyValuesStayWithinTheSizeCap(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	path, _ := f.create(t, `{"title":"Large values"}`)
	long := `"` + strings.Repeat("x", 2000) + `"`
	var stored, rejected int
	for i := range service.MaxActiveIssueProperties {
		id, _ := createProperty(t, f.projectFixture, fmt.Sprintf(`{"name":"Notes %d","kind":"text"}`, i))
		resp, body := f.request(t, http.MethodPut, path+"/properties/"+id, `{"value":`+long+`}`)
		if resp.StatusCode == http.StatusOK {
			stored++
			continue
		}
		assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "value")
		rejected++
	}
	var size int
	if err := f.server.Pool.QueryRow(t.Context(), `SELECT octet_length(property_values::text) FROM issues WHERE workspace_id = $1`, f.ws).Scan(&size); err != nil {
		t.Fatal(err)
	}
	if stored == 0 || rejected == 0 || size > service.MaxIssuePropertyValuesBytes {
		t.Fatalf("stored %d, rejected %d, size %d bytes", stored, rejected, size)
	}
}

func TestIssuePropertyConcurrentWritesKeepEveryKey(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	alpha, _ := createProperty(t, f.projectFixture, `{"name":"Alpha","kind":"text"}`)
	beta, _ := createProperty(t, f.projectFixture, `{"name":"Beta","kind":"number"}`)
	path, _ := f.create(t, `{"title":"Two writers"}`)
	for round := range 8 {
		writes := map[string]string{alpha: fmt.Sprintf(`"alpha %d"`, round), beta: fmt.Sprint(round)}
		var wg sync.WaitGroup
		for id, value := range writes {
			wg.Go(func() {
				resp, body := f.request(t, http.MethodPut, path+"/properties/"+id, `{"value":`+value+`}`)
				if resp.StatusCode != http.StatusOK {
					t.Errorf("round %d write %s = %d %s", round, id, resp.StatusCode, body)
				}
			})
		}
		wg.Wait()
		values := propertyValues(t, f.write(t, http.MethodGet, path, "", http.StatusOK))
		for id, want := range writes {
			if string(values[id]) != want {
				t.Fatalf("round %d: %s = %s, want %s (values %v)", round, id, values[id], want, values)
			}
		}
	}
}

func TestIssuePropertyValueChangesReachOpenClients(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	id, _ := createProperty(t, f.projectFixture, `{"name":"Severity","kind":"select","options":["Low","High"]}`)
	path, issue := f.create(t, `{"title":"Live"}`)
	conn := openRealtime(t, f.projectFixture)
	f.write(t, http.MethodPut, path+"/properties/"+id, `{"value":"Low"}`, http.StatusOK)
	event := expectRealtime(t, conn, f.ws, service.EventIssueUpdated)[0]
	payload := nestedFields(t, event.Payload)
	issueField(t, payload, "id", string(issue["id"]))
	issueField(t, propertyValues(t, payload), id, `"Low"`)
}
