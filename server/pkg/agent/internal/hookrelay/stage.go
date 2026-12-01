package hookrelay

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// StageHookConfig atomically writes a temporary hooks JSON file (e.g.
// `.cursor/hooks.json` or `.agents/hooks.json`) in workDir unless an unmanaged
// hooks file already exists there. When staged, it also hides the file (and its
// parent directory if newly created) from Git via GIT_CONFIG_* core.excludesFile.
//
// If an unmanaged user hooks file already exists, staged=false and err=nil so
// callers gracefully run without hook steering rather than overwriting user config.
func StageHookConfig(
	workDir string,
	relDir string,
	fileName string,
	content []byte,
	managedMarker string,
	baseEnv map[string]string,
) (staged bool, cleanup func(), extraEnv map[string]string, err error) {
	noop := func() {}
	if strings.TrimSpace(workDir) == "" {
		return false, noop, nil, nil
	}

	root := filepath.Clean(workDir)
	dirPath := filepath.Join(root, filepath.FromSlash(relDir))
	hooksPath := filepath.Join(dirPath, fileName)

	if info, statErr := os.Stat(dirPath); statErr == nil && !info.IsDir() {
		return false, noop, nil, nil
	}
	if existing, readErr := os.ReadFile(hooksPath); readErr == nil {
		if managedMarker == "" || !bytes.Contains(existing, []byte(managedMarker)) {
			// User already owns this hooks file; do not overwrite it.
			return false, noop, nil, nil
		}
	} else if !errors.Is(readErr, os.ErrNotExist) {
		return false, noop, nil, fmt.Errorf("inspect %s: %w", hooksPath, readErr)
	}

	createdDir := !isDir(dirPath)
	if err := os.MkdirAll(dirPath, 0o700); err != nil {
		return false, noop, nil, fmt.Errorf("create %s: %w", dirPath, err)
	}

	if err := writeAtomicPrivate(hooksPath, content); err != nil {
		if createdDir {
			removeDirIfEmpty(dirPath)
		}
		return false, noop, nil, err
	}

	relSlash := strings.TrimPrefix(filepath.ToSlash(relDir), "/")
	var patterns []string
	if createdDir {
		patterns = append(patterns, relSlash+"/")
	}
	patterns = append(patterns, relSlash+"/"+fileName)

	excludesPath, exErr := writeExcludesFile(patterns)
	if exErr != nil {
		_ = os.Remove(hooksPath)
		if createdDir {
			removeDirIfEmpty(dirPath)
		}
		return false, noop, nil, exErr
	}

	var once sync.Once
	cleanupFn := func() {
		once.Do(func() {
			if cur, rerr := os.ReadFile(hooksPath); rerr == nil && bytes.Equal(cur, content) {
				_ = os.Remove(hooksPath)
			}
			if createdDir {
				removeDirIfEmpty(dirPath)
			}
			_ = os.Remove(excludesPath)
		})
	}
	return true, cleanupFn, GitExcludesEnv(baseEnv, excludesPath), nil
}

func writeAtomicPrivate(path string, content []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".baton-hooks-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	_, werr := tmp.Write(content)
	if cerr := errors.Join(werr, tmp.Chmod(0o600), tmp.Sync(), tmp.Close()); cerr != nil {
		_ = os.Remove(tmpPath)
		return cerr
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

func writeExcludesFile(patterns []string) (string, error) {
	tmp, err := os.CreateTemp("", "baton-hook-excludes-*")
	if err != nil {
		return "", err
	}
	path := tmp.Name()
	body := strings.Join(patterns, "\n") + "\n"
	_, werr := tmp.WriteString(body)
	if cerr := errors.Join(werr, tmp.Chmod(0o600), tmp.Close()); cerr != nil {
		_ = os.Remove(path)
		return "", cerr
	}
	return path, nil
}

// GitExcludesEnv appends a core.excludesFile entry onto GIT_CONFIG_* without
// clobbering any prior GIT_CONFIG_* entries in baseEnv or os.Environ().
func GitExcludesEnv(baseEnv map[string]string, excludesPath string) map[string]string {
	idx := nextGitConfigSlot(baseEnv)
	return map[string]string{
		"GIT_CONFIG_COUNT":                       strconv.Itoa(idx + 1),
		fmt.Sprintf("GIT_CONFIG_KEY_%d", idx):    "core.excludesFile",
		fmt.Sprintf("GIT_CONFIG_VALUE_%d", idx):  excludesPath,
	}
}

func nextGitConfigSlot(baseEnv map[string]string) int {
	index := 0
	for _, src := range []func(string) (string, bool){
		func(k string) (string, bool) { v, ok := baseEnv[k]; return v, ok },
		os.LookupEnv,
	} {
		if val, ok := src("GIT_CONFIG_COUNT"); ok {
			if n, err := strconv.Atoi(strings.TrimSpace(val)); err == nil && n > 0 {
				index = n
			}
			break
		}
	}
	for _, src := range []func(string) (string, bool){
		func(k string) (string, bool) { v, ok := baseEnv[k]; return v, ok },
		os.LookupEnv,
	} {
		for n := 0; ; n++ {
			if _, ok := src(fmt.Sprintf("GIT_CONFIG_KEY_%d", n)); !ok {
				break
			}
			if n >= index {
				index = n + 1
			}
		}
	}
	return index
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func removeDirIfEmpty(dir string) {
	entries, err := os.ReadDir(dir)
	if err == nil && len(entries) == 0 {
		_ = os.Remove(dir)
	}
}
