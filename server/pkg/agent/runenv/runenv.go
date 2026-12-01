// Package runenv reads and atomically rewrites the per-run environment file a
// warm agent process consults for freshly rotated Baton credentials. A long
// lived CLI child keeps its original process environment, so the run token is
// refreshed through this file instead of a respawn.
package runenv

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// WriteAtomic renders vars as sorted KEY=VALUE lines and replaces path in one
// rename. The temporary file lives beside path with mode 0600, so a reader
// never observes a partially written file and another local user cannot read
// credentials while they are staged. Keys and values containing a newline or a
// NUL byte are rejected because they would corrupt the line framing.
func WriteAtomic(path string, vars map[string]string) error {
	keys := make([]string, 0, len(vars))
	for key := range vars {
		if err := validateKey(key); err != nil {
			return err
		}
		if strings.ContainsAny(vars[key], "\n\x00") {
			return fmt.Errorf("runenv: value for %q contains a newline or NUL byte", key)
		}
		keys = append(keys, key)
	}
	slices.Sort(keys)

	var content strings.Builder
	for _, key := range keys {
		content.WriteString(key)
		content.WriteByte('=')
		content.WriteString(vars[key])
		content.WriteByte('\n')
	}

	dir := filepath.Dir(path)
	file, err := os.CreateTemp(dir, ".run-env-*")
	if err != nil {
		return fmt.Errorf("runenv: create temporary file: %w", err)
	}
	tmp := file.Name()
	cleanup := func() { _ = os.Remove(tmp) }

	if _, err := file.WriteString(content.String()); err != nil {
		_ = file.Close()
		cleanup()
		return fmt.Errorf("runenv: write temporary file: %w", err)
	}
	if err := file.Chmod(0600); err != nil {
		_ = file.Close()
		cleanup()
		return fmt.Errorf("runenv: set temporary file mode: %w", err)
	}
	if err := file.Close(); err != nil {
		cleanup()
		return fmt.Errorf("runenv: close temporary file: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		cleanup()
		return fmt.Errorf("runenv: replace file: %w", err)
	}
	return nil
}

// ReadFile parses KEY=VALUE lines from path. Blank lines are ignored and a
// later duplicate key wins. A line without "=" is rejected rather than silently
// dropped, so a corrupted rotation is visible to its caller.
func ReadFile(path string) (map[string]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	vars := make(map[string]string)
	for number, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSuffix(line, "\r")
		if line == "" {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			return nil, fmt.Errorf("runenv: line %d is not KEY=VALUE", number+1)
		}
		if err := validateKey(key); err != nil {
			return nil, fmt.Errorf("runenv: line %d: %w", number+1, err)
		}
		vars[key] = value
	}
	return vars, nil
}

func validateKey(key string) error {
	if key == "" {
		return fmt.Errorf("runenv: empty variable name")
	}
	if strings.ContainsAny(key, "=\n\x00") {
		return fmt.Errorf("runenv: variable name %q contains an invalid character", key)
	}
	return nil
}

// File manages a per-process run.env credential overlay file used by warm
// session pools across turns.
type File struct {
	path string
}

// New creates a File handle targeting path and atomically initializes it with vars.
func New(path string, vars map[string]string) (*File, error) {
	f := &File{path: path}
	if err := f.Rotate(vars); err != nil {
		return nil, err
	}
	return f, nil
}

// Path returns the filesystem path of the run environment file.
func (f *File) Path() string { return f.path }

// Rotate atomically replaces the run environment file with vars at mode 0600.
func (f *File) Rotate(vars map[string]string) error {
	return WriteAtomic(f.path, vars)
}

// Clear scrubs active run credentials from the file while a warm process is
// parked idle between turns so background tools fail closed.
func (f *File) Clear() error {
	return WriteAtomic(f.path, map[string]string{"BATON_RUN_TOKEN": ""})
}
