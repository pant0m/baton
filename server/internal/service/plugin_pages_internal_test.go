package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func pageWithBlock(block string) string {
	return fmt.Sprintf(`{"version":1,"pages":[{"id":"summary","mount":"workspace","title":"Summary","rows":[[%s]]}]}`, block)
}

func TestUnknownPageBlocksGetTypeIndependentSafetyChecks(t *testing.T) {
	t.Parallel()
	nested := `{"v":1}`
	for range 9 {
		nested = `{"v":` + nested + `}`
	}
	for _, tc := range []struct{ block, field, reason string }{
		{`{"type":"gauge","title":"G","link":{"href":" JavaScript:alert(1)"}}`, ".link.href", "unsafe_url"},
		{`{"type":"gauge","items":["ok",{"src":"data:text/html,x"}]}`, ".items[1].src", "unsafe_url"},
		{`{"type":"gauge","href":"java\tscript:alert(1)"}`, ".href", "unsafe_url"},
		{`{"type":"gauge","deep":` + nested + `}`, "", "too_deep"},
	} {
		_, err := parsePluginUI(pageWithBlock(tc.block))
		var manifest PluginManifestError
		var validation ErrValidation
		if !errors.As(err, &manifest) || manifest.Reason != tc.reason || !errors.As(err, &validation) ||
			!strings.HasPrefix(validation.Field, "baton-ui.json.pages[0].rows[0][0]") || !strings.HasSuffix(validation.Field, tc.field) {
			t.Errorf("%s: %#v", tc.block, err)
		}
	}
	m, err := parsePluginUI(pageWithBlock(`{"type":"gauge","title":"G","note":"see javascript: docs","url":"https://example.com/data:x","depth":{"a":{"b":[1]}}}`))
	if err != nil || len(m.Warnings) != 1 {
		t.Fatalf("safe future block: %+v %v", m, err)
	}
}

func TestPageManifestErrorsCarryAReasonCode(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		raw, reason string
		params      map[string]int
	}{
		{"{\n  \"version\": 1,\n  \"pages\": [,]\n}", "invalid_json", map[string]int{"line": 3, "column": 13}},
		{pageWithBlock(`{"type":"link","title":"x","href":"javascript:alert(1)"}`), "invalid_link", nil},
		{pageWithBlock(`{"type":"text","markdown":""}`), "invalid_text", map[string]int{"limit": 4000}},
		{pageWithBlock(`{"type":"text","markdown":"x","extra":1}`), "unexpected_field", nil},
		{`{"version":1,"pages":[{"id":"summary","mount":"workspace","title":"S","rows":[]}]}`, "invalid_count", map[string]int{"min": 1, "max": 12}},
		{`{"version":2,"pages":[]}`, "invalid_value", nil},
		{`[]`, "expected_object", nil},
	} {
		_, err := parsePluginUI(tc.raw)
		var manifest PluginManifestError
		if !errors.As(err, &manifest) || manifest.Reason != tc.reason || fmt.Sprint(manifest.Params) != fmt.Sprint(tc.params) {
			t.Errorf("%s: %#v", tc.raw, err)
		}
	}
}

func TestPluginDataRejectsDuplicateKeysAtAnyDepth(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{`{"value":1,"value":2}`, `[{"a":1},{"b":{"c":1,"c":2}}]`, `{"x":[{"y":{"z":1,"z":1}}]}`} {
		_, err := pluginDataValue(json.RawMessage(raw))
		var validation ErrValidation
		if !errors.As(err, &validation) || !strings.HasPrefix(validation.Field, "value") || !strings.Contains(validation.Message, "duplicate key") {
			t.Errorf("%s: %v", raw, err)
		}
	}
	if _, err := pluginDataValue(json.RawMessage(`[{"a":1},{"a":2}]`)); err != nil {
		t.Fatalf("same key in sibling rows: %v", err)
	}
}
