package docmerge

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestMarkdownFixtures(t *testing.T) {
	var cases struct {
		Chunks [][]json.RawMessage
		Merge  [][]*string
	}
	raw, err := os.ReadFile("testdata/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases.Chunks {
		var input string
		var want []string
		if err = json.Unmarshal(c[0], &input); err != nil {
			t.Fatal(err)
		}
		if err = json.Unmarshal(c[1], &want); err != nil {
			t.Fatal(err)
		}
		got := Blocks(input)
		if !slices.Equal(got, want) || strings.Join(got, "") != input {
			t.Errorf("blocks(%q) = %q, want %q", input, got, want)
		}
	}
	for _, c := range cases.Merge {
		got, ok := Merge(*c[0], *c[1], *c[2])
		if ok != (c[3] != nil) || ok && got != *c[3] {
			t.Errorf("merge(%q,%q,%q) = %q, %v", *c[0], *c[1], *c[2], got, ok)
		}
	}
}
