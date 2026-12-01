// Package sessionmig relocates agent CLI session transcripts between working
// directories. A resumed Baton run may execute in a fresh worktree while the
// provider CLI only discovers sessions for the current directory, so the
// helpers here copy a transcript into the location the CLI will look at and
// retarget the recorded working directory to the new one.
package sessionmig

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	dirMode  os.FileMode = 0o700
	fileMode os.FileMode = 0o600

	// maxHeaderBytes bounds how much of a transcript is read to parse the
	// first JSONL header line, matching the providers' own discovery limits.
	maxHeaderBytes = 1 << 20

	// maxScanDepth is the deepest directory nesting searched below a session
	// storage root (root/<cwd-dir>/<session>.jsonl).
	maxScanDepth = 2
)

// EnsureClaudeSession makes the Claude Code session sessionID visible for
// workDir. Claude Code keeps transcripts at
// <config>/projects/<encoded-cwd>/<session-id>.jsonl, where every character
// outside [A-Za-z0-9] of the project path becomes "-", and only resumes
// sessions stored under the current project directory.
//
// When the transcript is missing from that directory it is copied from the
// most recently modified project directory that has it. The boolean reports
// whether a copy was created; an empty or unsafe input, or an already present
// transcript, reports false with no error.
func EnsureClaudeSession(claudeConfigDir, sessionID, workDir string) (bool, error) {
	if !validSessionID(sessionID) || strings.TrimSpace(workDir) == "" {
		return false, nil
	}
	configDir, err := claudeDir(claudeConfigDir)
	if err != nil {
		return false, err
	}
	absWorkDir, err := resolveDir(workDir)
	if err != nil {
		return false, fmt.Errorf("resolve session work directory: %w", err)
	}
	unlock := lockSession("claude\x00" + configDir + "\x00" + sessionID)
	defer unlock()

	targetDir := filepath.Join(configDir, "projects", encodeClaudeProjectDir(absWorkDir))
	targetPath := filepath.Join(targetDir, sessionID+".jsonl")
	switch info, err := os.Lstat(targetPath); {
	case err == nil:
		if !info.Mode().IsRegular() {
			return false, fmt.Errorf("claude session path is not a regular file: %s", targetPath)
		}
		return false, nil
	case !errors.Is(err, os.ErrNotExist):
		return false, fmt.Errorf("inspect claude session: %w", err)
	}

	source, found, err := newestClaudeSession(filepath.Join(configDir, "projects"), sessionID)
	if err != nil || !found {
		return false, err
	}
	if err := os.MkdirAll(targetDir, dirMode); err != nil {
		return false, fmt.Errorf("create claude project directory: %w", err)
	}
	if err := copyFileAtomic(source, targetPath); err != nil {
		return false, err
	}
	return true, nil
}

// EnsurePiSession makes the Pi session sessionID usable from workDir. Pi
// stores transcripts under <agent-dir>/sessions/--<encoded-cwd>--/<file>.jsonl
// and filters discovery by the header's recorded "cwd", so a session created
// in another worktree is invisible after the working directory moves.
//
// piAgentDir may be a Pi agent directory (its sessions/ child is then used) or
// a session directory passed to `--session-dir`, which stores files flat. The
// returned path is the transcript the caller should open, the boolean reports
// whether a new copy was written (or the header retargeted), and the error is
// non-nil only for filesystem failures. Unsafe input reports "", false, nil.
func EnsurePiSession(piAgentDir, sessionID, workDir string) (string, bool, error) {
	return ensurePiFamilySession("pi", piAgentDir, sessionID, workDir, piDir)
}

// EnsureOMPSession makes the Oh-My-Pi (omp) session sessionID usable from
// workDir, sharing Pi's session store layout and header cwd retargeting.
func EnsureOMPSession(ompAgentDir, sessionID, workDir string) (string, bool, error) {
	return ensurePiFamilySession("omp", ompAgentDir, sessionID, workDir, ompDir)
}

func ensurePiFamilySession(label, agentDirOverride, sessionID, workDir string, resolveAgentDir func(string) (string, error)) (string, bool, error) {
	if !validSessionID(sessionID) || strings.TrimSpace(workDir) == "" {
		return "", false, nil
	}
	agentDir, err := resolveAgentDir(agentDirOverride)
	if err != nil {
		return "", false, err
	}
	absWorkDir, err := resolveDir(workDir)
	if err != nil {
		return "", false, fmt.Errorf("resolve session work directory: %w", err)
	}
	store := piStoreFor(agentDir)
	unlock := lockSession(label + "\x00" + store.root + "\x00" + sessionID)
	defer unlock()

	source, found, err := store.find(sessionID)
	if err != nil || !found {
		return "", false, err
	}
	targetDir := store.targetDir(absWorkDir)
	targetPath := filepath.Join(targetDir, filepath.Base(source))
	if targetPath != source {
		switch info, err := os.Lstat(targetPath); {
		case err == nil:
			// A transcript already lives in the target directory: keep it, it
			// is the one later turns have been appending to.
			if !info.Mode().IsRegular() {
				return "", false, fmt.Errorf("%s session path is not a regular file: %s", label, targetPath)
			}
			return targetPath, false, nil
		case !errors.Is(err, os.ErrNotExist):
			return "", false, fmt.Errorf("inspect %s session: %w", label, err)
		}
	}
	headerCwd, err := readPiSessionCwd(source)
	if err != nil {
		return "", false, err
	}
	if targetPath == source && sameDir(headerCwd, absWorkDir) {
		return source, false, nil
	}
	if err := os.MkdirAll(targetDir, dirMode); err != nil {
		return "", false, fmt.Errorf("create %s session directory: %w", label, err)
	}
	if err := writePiSession(source, targetPath, absWorkDir); err != nil {
		return "", false, err
	}
	return targetPath, true, nil
}

// claudeDir resolves the Claude Code configuration directory.
func claudeDir(override string) (string, error) {
	if dir := strings.TrimSpace(override); dir != "" {
		return filepath.Clean(dir), nil
	}
	if dir := strings.TrimSpace(os.Getenv("CLAUDE_CONFIG_DIR")); dir != "" {
		return filepath.Clean(dir), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(home, ".claude"), nil
}

// piDir resolves the Pi agent directory.
func piDir(override string) (string, error) {
	if dir := strings.TrimSpace(override); dir != "" {
		return filepath.Clean(dir), nil
	}
	if dir := strings.TrimSpace(os.Getenv("PI_CODING_AGENT_DIR")); dir != "" {
		return filepath.Clean(dir), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(home, ".pi", "agent"), nil
}

// ompDir resolves the Oh-My-Pi agent directory.
func ompDir(override string) (string, error) {
	if dir := strings.TrimSpace(override); dir != "" {
		return filepath.Clean(dir), nil
	}
	if dir := strings.TrimSpace(os.Getenv("OMP_CODING_AGENT_DIR")); dir != "" {
		return filepath.Clean(dir), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(home, ".omp", "agent"), nil
}

// resolveDir returns the absolute, symlink-resolved form of dir so transcripts
// are keyed by the same path the provider CLI records.
func resolveDir(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		// A worktree may not exist yet; the absolute path is still the best key.
		return abs, nil
	}
	return resolved, nil
}

// validSessionID rejects identifiers that could escape the session directory.
func validSessionID(id string) bool {
	if id == "" || id == "." || id == ".." {
		return false
	}
	if strings.ContainsAny(id, `/\`) {
		return false
	}
	for _, r := range id {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

// encodeClaudeProjectDir mirrors Claude Code's project directory naming: every
// character that is not an ASCII letter or digit becomes "-".
func encodeClaudeProjectDir(dir string) string {
	var b strings.Builder
	b.Grow(len(dir))
	for _, r := range dir {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	return b.String()
}

// encodePiCwd mirrors Pi's directory naming: drop one leading separator, then
// replace every separator and drive colon with "-".
func encodePiCwd(dir string) string {
	name := strings.TrimRight(dir, `/\`)
	if len(name) > 0 && (name[0] == '/' || name[0] == '\\') {
		name = name[1:]
	}
	var b strings.Builder
	b.Grow(len(name))
	for _, r := range name {
		switch r {
		case '/', '\\', ':':
			b.WriteByte('-')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// newestClaudeSession returns the most recently modified
// <projects>/<project>/<sessionID>.jsonl transcript.
func newestClaudeSession(projectsDir, sessionID string) (string, bool, error) {
	entries, err := os.ReadDir(projectsDir)
	if errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("scan claude projects: %w", err)
	}
	var newest string
	var newestMod time.Time
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		path := filepath.Join(projectsDir, entry.Name(), sessionID+".jsonl")
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		if newest == "" || info.ModTime().After(newestMod) {
			newest, newestMod = path, info.ModTime()
		}
	}
	return newest, newest != "", nil
}

// copyFileAtomic copies source to target through a private temporary file so a
// concurrent reader never observes a partial transcript.
func copyFileAtomic(source, target string) error {
	src, err := os.Open(source)
	if err != nil {
		return fmt.Errorf("open session transcript: %w", err)
	}
	defer src.Close()
	return writeAtomic(target, func(temp *os.File) error {
		if _, err := io.Copy(temp, src); err != nil {
			return fmt.Errorf("copy session transcript: %w", err)
		}
		return nil
	})
}

// writeAtomic creates target from scratch: a 0600 temporary file in the target
// directory is filled by write, flushed, and renamed into place.
func writeAtomic(target string, write func(*os.File) error) error {
	dir := filepath.Dir(target)
	temp, err := os.CreateTemp(dir, ".baton-session-*")
	if err != nil {
		return fmt.Errorf("create session temp file: %w", err)
	}
	tempPath := temp.Name()
	committed := false
	defer func() {
		if !committed {
			temp.Close()
			_ = os.Remove(tempPath)
		}
	}()
	if err := temp.Chmod(fileMode); err != nil {
		return fmt.Errorf("set session file mode: %w", err)
	}
	if err := write(temp); err != nil {
		return err
	}
	if err := temp.Sync(); err != nil {
		return fmt.Errorf("sync session file: %w", err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("close session file: %w", err)
	}
	if err := os.Rename(tempPath, target); err != nil {
		return fmt.Errorf("publish session file: %w", err)
	}
	committed = true
	return nil
}

// piStore describes where Pi keeps transcripts for one storage root.
type piStore struct {
	// root holds either per-cwd subdirectories (nested) or the files themselves.
	root string
	// nested reports the default <agent-dir>/sessions layout.
	nested bool
}

// piStoreFor selects the storage layout of an agent or session directory.
func piStoreFor(agentDir string) piStore {
	sessions := filepath.Join(agentDir, "sessions")
	if info, err := os.Stat(sessions); err == nil && info.IsDir() {
		return piStore{root: sessions, nested: true}
	}
	return piStore{root: agentDir}
}

// targetDir returns the directory a transcript for workDir belongs in.
func (s piStore) targetDir(workDir string) string {
	if !s.nested {
		return s.root
	}
	return filepath.Join(s.root, "--"+encodePiCwd(workDir)+"--")
}

// find returns the most recently modified transcript for sessionID below root.
func (s piStore) find(sessionID string) (string, bool, error) {
	if info, err := os.Stat(s.root); err != nil || !info.IsDir() {
		return "", false, nil
	}
	newest, found, err := scanPiSessions(s.root, 0, sessionID)
	if err != nil || !found {
		return "", false, err
	}
	return newest.path, true, nil
}

type piSessionFile struct {
	path string
	mod  time.Time
}

// scanPiSessions walks dir up to maxScanDepth levels looking for a transcript
// whose file name or header carries sessionID.
func scanPiSessions(dir string, depth int, sessionID string) (piSessionFile, bool, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return piSessionFile{}, false, nil
	}
	if err != nil {
		return piSessionFile{}, false, fmt.Errorf("scan pi sessions: %w", err)
	}
	var newest piSessionFile
	var found bool
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name())
		if entry.IsDir() {
			if depth+1 >= maxScanDepth {
				continue
			}
			inner, ok, err := scanPiSessions(path, depth+1, sessionID)
			if err != nil {
				return piSessionFile{}, false, err
			}
			if ok && (!found || inner.mod.After(newest.mod)) {
				newest, found = inner, true
			}
			continue
		}
		if !strings.HasSuffix(entry.Name(), ".jsonl") {
			continue
		}
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		if !isPiSessionName(entry.Name(), sessionID) && !piSessionHasID(path, sessionID) {
			continue
		}
		if !piSessionValidHeader(path, sessionID, isPiSessionName(entry.Name(), sessionID)) {
			continue
		}
		if !found || info.ModTime().After(newest.mod) {
			newest, found = piSessionFile{path: path, mod: info.ModTime()}, true
		}
	}
	return newest, found, nil
}

// isPiSessionName reports whether a transcript file name carries sessionID.
func isPiSessionName(name, sessionID string) bool {
	if !strings.HasSuffix(name, ".jsonl") {
		return false
	}
	stem := strings.TrimSuffix(name, ".jsonl")
	return stem == sessionID || strings.HasSuffix(stem, "_"+sessionID)
}

// piSessionHasID reports whether the transcript header names sessionID, which
// covers transcripts stored under a name that omits the ID.
func piSessionHasID(path, sessionID string) bool {
	header, err := readPiHeader(path)
	return err == nil && header.Type == "session" && header.ID == sessionID
}

// piSessionValidHeader verifies that path starts with a JSON object header that
// can be retargeted safely, and when Type or ID is present that it does not
// belong to a non-session record or another session ID.
func piSessionValidHeader(path, sessionID string, matchedByName bool) bool {
	header, err := readPiHeader(path)
	if err != nil {
		return false
	}
	if !matchedByName {
		return header.Type == "session" && header.ID == sessionID
	}
	if header.Type != "" && header.Type != "session" {
		return false
	}
	if header.ID != "" && header.ID != sessionID {
		return false
	}
	return true
}

// piHeader is the first JSONL line of a Pi transcript.
type piHeader struct {
	Type string `json:"type"`
	ID   string `json:"id"`
	Cwd  string `json:"cwd"`
}

// readPiHeader parses the header line of a Pi transcript.
func readPiHeader(source string) (piHeader, error) {
	file, err := os.Open(source)
	if err != nil {
		return piHeader{}, fmt.Errorf("open pi session: %w", err)
	}
	defer file.Close()
	reader := bufio.NewReader(io.LimitReader(file, maxHeaderBytes))
	line, err := reader.ReadBytes('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return piHeader{}, fmt.Errorf("read pi session header: %w", err)
	}
	var header piHeader
	if err := json.Unmarshal(bytes.TrimSpace(line), &header); err != nil {
		return piHeader{}, fmt.Errorf("parse pi session header: %w", err)
	}
	return header, nil
}

// readPiSessionCwd returns the working directory recorded in the header.
func readPiSessionCwd(source string) (string, error) {
	header, err := readPiHeader(source)
	if err != nil {
		return "", err
	}
	return header.Cwd, nil
}

// writePiSession writes source to target with only the header's "cwd" field
// retargeted to cwd; every other byte of the transcript is copied unchanged.
func writePiSession(source, target, cwd string) error {
	src, err := os.Open(source)
	if err != nil {
		return fmt.Errorf("open pi session: %w", err)
	}
	defer src.Close()
	return writeAtomic(target, func(temp *os.File) error {
		reader := bufio.NewReaderSize(src, 64<<10)
		header, err := reader.ReadBytes('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return fmt.Errorf("read pi session header: %w", err)
		}
		rewritten, err := rewritePiSessionContent(header, cwd)
		if err != nil {
			return err
		}
		if _, err := temp.Write(rewritten); err != nil {
			return fmt.Errorf("write pi session: %w", err)
		}
		if _, err := io.Copy(temp, reader); err != nil {
			return fmt.Errorf("copy pi session: %w", err)
		}
		return nil
	})
}

// rewritePiSessionContent retargets the header line of an in-memory transcript.
func rewritePiSessionContent(data []byte, cwd string) ([]byte, error) {
	header, rest := data, []byte(nil)
	if newline := bytes.IndexByte(data, '\n'); newline >= 0 {
		header, rest = data[:newline], data[newline:]
	}
	rewritten, err := rewritePiSessionHeader(header, cwd)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, len(rewritten)+len(rest))
	out = append(out, rewritten...)
	return append(out, rest...), nil
}

// rewritePiSessionHeader returns line with its top-level JSON "cwd" value
// replaced by cwd. Field order, spacing, escaping, and every other field are
// kept byte for byte; a missing "cwd" field is inserted before the final brace.
func rewritePiSessionHeader(line []byte, cwd string) ([]byte, error) {
	encoded, err := json.Marshal(cwd)
	if err != nil {
		return nil, fmt.Errorf("encode pi session cwd: %w", err)
	}
	decoder := json.NewDecoder(bytes.NewReader(line))
	token, err := decoder.Token()
	if err != nil {
		return nil, fmt.Errorf("parse pi session header: %w", err)
	}
	if delim, ok := token.(json.Delim); !ok || delim != '{' {
		return nil, errors.New("pi session header is not a JSON object")
	}
	valueStart, valueEnd := -1, -1
	for decoder.More() {
		keyToken, err := decoder.Token()
		if err != nil {
			return nil, fmt.Errorf("parse pi session header: %w", err)
		}
		key, _ := keyToken.(string)
		start := jsonValueOffset(line, int(decoder.InputOffset()))
		var raw json.RawMessage
		if err := decoder.Decode(&raw); err != nil {
			return nil, fmt.Errorf("parse pi session header: %w", err)
		}
		if key == "cwd" && valueStart < 0 {
			valueStart, valueEnd = start, int(decoder.InputOffset())
		}
	}
	if valueStart >= 0 {
		out := make([]byte, 0, len(line)+len(encoded))
		out = append(out, line[:valueStart]...)
		out = append(out, encoded...)
		return append(out, line[valueEnd:]...), nil
	}
	close := bytes.LastIndexByte(line, '}')
	if close < 0 {
		return nil, errors.New("pi session header is not a JSON object")
	}
	out := make([]byte, 0, len(line)+len(encoded)+8)
	out = append(out, line[:close]...)
	if trimmed := bytes.TrimSpace(line[:close]); len(trimmed) > 0 && trimmed[len(trimmed)-1] != '{' {
		out = append(out, ',')
	}
	out = append(out, `"cwd":`...)
	out = append(out, encoded...)
	return append(out, line[close:]...), nil
}

// jsonValueOffset returns the index of the value following the ':' that comes
// after the given offset.
func jsonValueOffset(line []byte, after int) int {
	i := after
	for i < len(line) && isJSONSpace(line[i]) {
		i++
	}
	if i < len(line) && line[i] == ':' {
		i++
	}
	for i < len(line) && isJSONSpace(line[i]) {
		i++
	}
	return i
}

func isJSONSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\r' || b == '\n'
}

// sameDir reports whether two recorded directories point at the same place.
func sameDir(recorded, want string) bool {
	if recorded == "" || want == "" {
		return false
	}
	if filepath.Clean(recorded) == filepath.Clean(want) {
		return true
	}
	resolvedRecorded, err := resolveDir(recorded)
	if err != nil {
		return false
	}
	resolvedWant, err := resolveDir(want)
	if err != nil {
		return false
	}
	return resolvedRecorded == resolvedWant
}

// sessionLocks serializes migration per storage root and session so
// concurrent ensures never interleave their temporary files.
var sessionLocks sync.Map

// lockSession takes the migration lock for key and returns its release.
func lockSession(key string) func() {
	value, _ := sessionLocks.LoadOrStore(key, &sync.Mutex{})
	mu := value.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}
