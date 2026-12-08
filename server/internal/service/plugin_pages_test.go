package service_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"baton/server/internal/service"
)

func TestPluginPageManifestInstallation(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	s := service.NewPluginService(f.pool, f.q, statusClock)
	manifest := func(block string) string {
		return fmt.Sprintf(`{"version":1,"pages":[{"id":"summary","mount":"workspace","title":"Summary","rows":[[%s]]}]}`, block)
	}
	files := func(raw string) []service.PluginFileInput {
		return []service.PluginFileInput{{RelPath: "baton-ui.json", Content: raw}}
	}
	for _, tc := range []struct{ raw, field string }{
		{`{"version":2,"pages":[]}`, "version"},
		{manifest(`{"type":"text"}`), "markdown"},
		{`{"VERSION":1,"pages":[]}`, "VERSION"},
		{manifest(`{"type":"text","markdown":"Text","title":null}`), "title"},
		{manifest(`{"type":"text","markdown":"Text","href":"/issues"}`), "href"},
		{manifest(`{"type":"number","title":"Count","source":{"kind":"issue_stats","key":"report"}}`), "key"},
		{manifest(`{"type":5}`), "type"},
		{manifest(`{"type":"Future Block"}`), "type"},
		{manifest(`["future"]`), "rows[0][0]"},
		{manifest(`{"type":"number","title":"Count","source":{"kind":"future_source"}}`), "kind"},
		{manifest(`{"type":"number","title":{"fr":"Total"},"source":{"kind":"issue_stats"}}`), "title"},
		{manifest(`{"type":"number","title":{},"source":{"kind":"issue_stats"}}`), "title"},
		{manifest(`{"type":"table","title":"Rows","source":{"kind":"issues"},"columns":[{"key":"id"}]}`), "columns"},
		{manifest(`{"type":"table","title":"Rows","source":{"kind":"plugin_data","key":"rows"},"columns":[{"key":"a"},{"key":"a"}]}`), "columns[1].key"},
		{manifest(`{"type":"table","title":"Rows","source":{"kind":"plugin_data","key":"rows"},"columns":[{"key":"a","width":2}]}`), "columns[0].width"},
		{manifest(`{"type":"bar","title":"Rows","source":{"kind":"plugin_data","key":"rows"},"columns":[{"key":"a"}]}`), "columns"},
		{manifest(`{"type":"link","title":"Link","href":"data:text/plain,text"}`), "href"},
		{manifest(`{"type":"number","title":"Count","source":{"kind":"issue_stats","filters":{"invalid":true}}}`), "filters.invalid"},
		{manifest(strings.Repeat(`{"type":"text","markdown":"Text"},`, 3) + `{"type":"text","markdown":"Text"}`), "rows[0]"},
		{strings.Repeat(" ", (64<<10)+1), "baton-ui.json"},
	} {
		_, err := s.Create(t.Context(), f.ws, f.owner, service.CreatePluginInput{Name: "invalid-pages", Files: files(tc.raw)})
		var validation service.ErrValidation
		if !errors.As(err, &validation) || !strings.HasPrefix(validation.Field, "baton-ui.json") || !strings.HasSuffix(validation.Field, tc.field) {
			t.Errorf("expected field ending %s, got %v", tc.field, err)
		}
	}
	detail, err := s.InstallTemplate(t.Context(), f.ws, f.owner, "issue-insights", nil, true)
	if err != nil {
		t.Fatal(err)
	}
	var manifestView struct{ Pages []struct{ Mount string } }
	if err := json.Unmarshal(detail.UI, &manifestView); err != nil || len(manifestView.Pages) != 2 {
		t.Fatalf("template pages: %s, %v", detail.UI, err)
	}
	if _, err := s.Update(t.Context(), f.ws, detail.ID, service.UpdatePluginInput{ReplaceFiles: true, Files: files(manifest(`{"type":"text"}`)), ConfirmPages: true}); err == nil {
		t.Fatal("file replacement accepted an invalid page")
	}
}

func TestPluginPagesAcceptFutureBlocksAndLocalizedText(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	s := service.NewPluginService(f.pool, f.q, statusClock)
	raw := `{"version":1,"pages":[{"id":"report","mount":"workspace","title":{"zh-CN":"报告","en":"Report"},"rows":[[
		{"type":"gauge","title":"Next","needle":{"max":10}},
		{"type":"text","markdown":{"en":"Notes"}},
		{"type":"table","title":{"zh-CN":"结果"},"source":{"kind":"plugin_data","key":"rows"},
		 "columns":[{"key":"zeta","label":{"zh-CN":"末","en":"Last"}},{"key":"alpha"}]}
	]]}]}`
	preview, err := s.PreviewUI(t.Context(), f.ws, service.PluginUIPreviewInput{Content: raw})
	if err != nil {
		t.Fatal(err)
	}
	if !preview.PagesChanged || len(preview.Warnings) != 1 || preview.Warnings[0] != (service.PluginPageWarning{
		Field: "baton-ui.json.pages[0].rows[0][0]", Code: "unsupported_block", Value: "gauge",
	}) {
		t.Fatalf("preview: %+v", preview)
	}
	detail, err := s.Create(t.Context(), f.ws, f.owner, service.CreatePluginInput{Name: "future-pages", ConfirmPages: true,
		Files: []service.PluginFileInput{{RelPath: "baton-ui.json", Content: raw}}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(detail.UI), `"gauge"`) || !strings.Contains(string(detail.UI), `"needle"`) {
		t.Fatalf("future block was not kept: %s", detail.UI)
	}
}

func TestPluginPageSyntaxErrorsPointAtLineAndColumn(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	s := service.NewPluginService(f.pool, f.q, statusClock)
	_, err := s.PreviewUI(t.Context(), f.ws, service.PluginUIPreviewInput{Content: "{\n  \"version\": 1,\n  \"pages\": [,]\n}"})
	var validation service.ErrValidation
	if !errors.As(err, &validation) || validation.Field != "baton-ui.json" || !strings.Contains(validation.Message, "line 3, column 13") {
		t.Fatalf("syntax error: %v", err)
	}
}

func TestPluginPagePreviewWarnsAboutMissingStatusesAndProperties(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	s := service.NewPluginService(f.pool, f.q, statusClock)
	f.createRunIssue(t, "todo")
	property := "8d3f2b9e-6a41-4c55-9b0e-2f7a1c3d4e5f"
	raw := fmt.Sprintf(`{"version":1,"pages":[{"id":"report","mount":"workspace","title":"Report","rows":[[
		{"type":"number","title":"Open","source":{"kind":"issue_stats","filters":{"status_keys":["todo","retired"],"property_values":{%q:"x"}}}},
		{"type":"bar","title":"By field","source":{"kind":"issue_stats","group_by":"property:%s"}}
	]]}]}`, property, property)
	preview, err := s.PreviewUI(t.Context(), f.ws, service.PluginUIPreviewInput{Content: raw})
	if err != nil {
		t.Fatal(err)
	}
	want := []service.PluginPageWarning{
		{Field: "baton-ui.json.pages[0].rows[0][0].source.filters.status_keys", Code: "unknown_status", Value: "retired"},
		{Field: "baton-ui.json.pages[0].rows[0][0].source.filters.property_values", Code: "unknown_property", Value: property},
		{Field: "baton-ui.json.pages[0].rows[0][1].source.group_by", Code: "unknown_property", Value: property},
	}
	if fmt.Sprint(preview.Warnings) != fmt.Sprint(want) {
		t.Fatalf("warnings: %+v", preview.Warnings)
	}
}

func TestPluginPageChangesRequireConfirmationOnEveryPath(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	s := service.NewPluginService(f.pool, f.q, statusClock)
	pages := func(title string) []service.PluginFileInput {
		return []service.PluginFileInput{{RelPath: "baton-ui.json", Content: fmt.Sprintf(`{"version":1,"pages":[{"id":"report","mount":"workspace","title":%q,"rows":[[{"type":"text","markdown":"Hi"}]]}]}`, title)}}
	}
	confirmation := func(err error) bool {
		var validation service.ErrValidation
		return errors.As(err, &validation) && validation.Field == "confirm_pages"
	}
	if _, err := s.InstallTemplate(t.Context(), f.ws, f.owner, "issue-insights", nil, false); !confirmation(err) {
		t.Fatalf("template install: %v", err)
	}
	if _, err := s.Create(t.Context(), f.ws, f.owner, service.CreatePluginInput{Name: "paged", Files: pages("One")}); !confirmation(err) {
		t.Fatalf("import: %v", err)
	}
	plugin, err := s.Create(t.Context(), f.ws, f.owner, service.CreatePluginInput{Name: "paged", Files: append(pages("One"),
		service.PluginFileInput{RelPath: "skills/paged/SKILL.md", Content: "---\nname: paged\ndescription: Paged\n---\n"}), ConfirmPages: true})
	if err != nil {
		t.Fatal(err)
	}
	if list, err := s.List(t.Context(), f.ws); err != nil || len(list) != 1 || list[0].SkillCount != 1 || plugin.SkillCount != 1 {
		t.Fatalf("skill count: %+v %v", list, err)
	}
	if _, err := s.Update(t.Context(), f.ws, plugin.ID, service.UpdatePluginInput{ReplaceFiles: true, Files: pages("Two")}); !confirmation(err) {
		t.Fatalf("file replacement: %v", err)
	}
	if _, err := s.Update(t.Context(), f.ws, plugin.ID, service.UpdatePluginInput{ReplaceFiles: true, Files: append(pages("One"),
		service.PluginFileInput{RelPath: "skills/paged/SKILL.md", Content: "---\nname: paged\ndescription: Paged\n---\n"})}); err != nil {
		t.Fatalf("unchanged pages needed confirmation: %v", err)
	}
	owner := service.WithViewer(t.Context(), f.owner, service.RoleOwner)
	if err := s.PutData(owner, f.ws, plugin.ID, "kept", service.PluginDataInput{Value: json.RawMessage(`{"value":1}`)}); err != nil {
		t.Fatal(err)
	}
	content := pages("Three")[0].Content
	if _, err := s.ReplaceUI(t.Context(), f.ws, plugin.ID, service.ReplacePluginUIInput{Content: content}); !confirmation(err) {
		t.Fatalf("page replacement: %v", err)
	}
	replaced, err := s.ReplaceUI(t.Context(), f.ws, plugin.ID, service.ReplacePluginUIInput{Content: content, ConfirmPages: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(replaced.UI), "Three") || len(replaced.Files) != 2 {
		t.Fatalf("replacement: %s %+v", replaced.UI, replaced.Files)
	}
	if value, err := s.GetData(owner, f.ws, plugin.ID, "kept", nil); err != nil || string(value) != `{"value":1}` {
		t.Fatalf("data after replacement: %s %v", value, err)
	}
}

func TestBuiltinTemplatesCarryBothUILanguages(t *testing.T) {
	t.Parallel()
	var walk func(path string, value any)
	walk = func(path string, value any) {
		switch v := value.(type) {
		case map[string]any:
			for key, child := range v {
				if key == "title" || key == "markdown" || key == "label" {
					text, ok := child.(map[string]any)
					if !ok || text["zh-CN"] == nil || text["en"] == nil {
						t.Errorf("%s.%s is not in both languages: %v", path, key, child)
					}
					// English UI text spells the status the way the rest of the app does.
					if en, _ := text["en"].(string); strings.Contains(strings.ToLower(en), "cancelled") {
						t.Errorf("%s.%s says %q", path, key, en)
					}
					continue
				}
				walk(path+"."+key, child)
			}
		case []any:
			for i, child := range v {
				walk(fmt.Sprintf("%s[%d]", path, i), child)
			}
		}
	}
	for _, tpl := range service.BuiltinPluginTemplates() {
		if tpl.Localized["zh-CN"].Name == "" || tpl.Localized["en"].Description == "" {
			t.Errorf("%s has no localized name and description", tpl.TemplateKey)
		}
		if tpl.UI != nil {
			var ui any
			if err := json.Unmarshal(tpl.UI, &ui); err != nil {
				t.Fatal(err)
			}
			walk(tpl.TemplateKey, ui)
		}
	}
}
