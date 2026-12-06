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
		{manifest(`{"type":"script"}`), "type"},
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
	detail, err := s.InstallTemplate(t.Context(), f.ws, f.owner, "issue-insights", nil)
	if err != nil {
		t.Fatal(err)
	}
	var manifestView struct{ Pages []struct{ Mount string } }
	if err := json.Unmarshal(detail.UI, &manifestView); err != nil || len(manifestView.Pages) != 2 {
		t.Fatalf("template pages: %s, %v", detail.UI, err)
	}
	if _, err := s.Update(t.Context(), f.ws, detail.ID, service.UpdatePluginInput{ReplaceFiles: true, Files: files(manifest(`{"type":"unknown"}`))}); err == nil {
		t.Fatal("file replacement accepted an invalid page")
	}
}
