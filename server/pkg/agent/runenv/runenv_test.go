package runenv

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestWriteAtomicRoundTripsSortedLines(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "run.env")
	err := WriteAtomic(path, map[string]string{
		"BATON_RUN_TOKEN":   "bat_run_fresh",
		"BATON_RUN_ID":      "run-2",
		"BATON_WORKSPACE_ID": "ws-1",
	})
	if err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := "BATON_RUN_ID=run-2\nBATON_RUN_TOKEN=bat_run_fresh\nBATON_WORKSPACE_ID=ws-1\n"
	if string(data) != want {
		t.Fatalf("content = %q, want %q", data, want)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("mode = %o, want 0600", info.Mode().Perm())
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Fatalf("temporary file was left behind: %v", entries)
	}
}

func TestWriteAtomicReplacesExistingFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "run.env")
	if err := os.WriteFile(path, []byte("OLD=value\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := WriteAtomic(path, map[string]string{"BATON_RUN_TOKEN": "new"}); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if string(data) != "BATON_RUN_TOKEN=new\n" {
		t.Fatalf("content = %q", data)
	}
}

func TestWriteAtomicRejectsBadInput(t *testing.T) {
	for name, vars := range map[string]map[string]string{
		"newline key":   {"BAD\nKEY": "v"},
		"nul key":       {"BAD\x00KEY": "v"},
		"newline value": {"KEY": "a\nb"},
		"nul value":     {"KEY": "a\x00b"},
		"empty key":     {"": "v"},
		"equals key":    {"A=B": "v"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "run.env")
			if err := WriteAtomic(path, vars); err == nil {
				t.Fatal("WriteAtomic accepted invalid input")
			}
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatal("WriteAtomic left an output file behind")
			}
			if entries, _ := os.ReadDir(dir); len(entries) != 0 {
				t.Fatalf("WriteAtomic left temporary files: %v", entries)
			}
		})
	}
}

func TestReadFileParsesLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "run.env")
	content := "BATON_RUN_TOKEN=first\n\nBATON_RUN_ID=run-1\r\nBATON_RUN_TOKEN=second\n"
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	vars, err := ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"BATON_RUN_TOKEN": "second", "BATON_RUN_ID": "run-1"}
	if len(vars) != len(want) {
		t.Fatalf("vars = %v", vars)
	}
	for key, value := range want {
		if vars[key] != value {
			t.Fatalf("%s = %q, want %q", key, vars[key], value)
		}
	}
}

func TestReadFileRejectsMalformedLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "run.env")
	if err := os.WriteFile(path, []byte("NOT_A_PAIR\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadFile(path); err == nil {
		t.Fatal("ReadFile accepted a malformed line")
	}
	if _, err := ReadFile(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("ReadFile accepted a missing file")
	}
}

func TestRoundTripPreservesValuesWithEquals(t *testing.T) {
	path := filepath.Join(t.TempDir(), "run.env")
	vars := map[string]string{"BATON_API_URL": "http://127.0.0.1:8080/?a=b"}
	if err := WriteAtomic(path, vars); err != nil {
		t.Fatal(err)
	}
	got, err := ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal([]string{got["BATON_API_URL"]}, []string{vars["BATON_API_URL"]}) {
		t.Fatalf("value = %q", got["BATON_API_URL"])
	}
	if strings.Contains(got["BATON_API_URL"], "\n") {
		t.Fatal("value gained a newline")
	}
}
