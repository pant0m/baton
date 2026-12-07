package cli

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// Text given to every engine may name a baton tool only if the tool server really offers it. Engines
// differ in which tools they expose, so shared text should prefer the command line.
func TestSharedPromptsNameRealTools(t *testing.T) {
	real := map[string]bool{}
	for _, tool := range batonMCPTools() {
		real[tool.Name] = true
	}
	sources := []string{
		"../daemon/prompt.go",
		"../service/run_claim.go",
		"../service/chief_role.md",
		"../../pkg/protocol/squad_brief.go",
	}
	skills, err := filepath.Glob("../service/builtin_skills/*/*.md")
	if err != nil {
		t.Fatal(err)
	}
	sources = append(sources, skills...)
	name := regexp.MustCompile(`\bbaton_[a-z]+(?:_[a-z]+)+\b`)
	for _, file := range sources {
		text, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		seen := map[string]bool{}
		for _, m := range name.FindAllString(string(text), -1) {
			if !real[m] && !seen[m] {
				seen[m] = true
				t.Errorf("%s names the tool %q, which the tool server does not offer", file, m)
			}
		}
	}
}
