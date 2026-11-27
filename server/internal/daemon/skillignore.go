package daemon

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"
)

type skillIgnoreRule struct {
	scope         string
	pattern       *regexp.Regexp
	directoryOnly bool
	negated       bool
}

func loadSkillIgnoreRules(ctx context.Context, root *os.Root, dir string, rules []skillIgnoreRule) ([]skillIgnoreRule, error) {
	for _, name := range []string{".gitignore", ".ignore", ".fdignore"} {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		rel := path.Join(dir, name)
		info, err := root.Lstat(rel)
		if errors.Is(err, fs.ErrNotExist) || (err == nil && !info.Mode().IsRegular()) {
			continue
		}
		if err != nil {
			return nil, err
		}
		data, err := readSkillFile(root, rel, 1<<20)
		if err != nil {
			return nil, err
		}
		for line := range strings.SplitSeq(strings.TrimPrefix(data, "\ufeff"), "\n") {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			line = strings.TrimSuffix(line, "\r")
			for strings.HasSuffix(line, " ") && !strings.HasSuffix(line, "\\ ") {
				line = strings.TrimSuffix(line, " ")
			}
			if line == "" || strings.HasPrefix(strings.TrimSpace(line), "#") {
				continue
			}
			pattern, negated := strings.CutPrefix(line, "!")
			pattern, anchored := strings.CutPrefix(pattern, "/")
			pattern, dirOnly := strings.CutSuffix(pattern, "/")
			if pattern == "" {
				continue
			}
			// Pi prefixes nested rules with the path of the directory declaring them.
			expression, err := compileSkillIgnoreGlob(pattern, anchored || dir != "." || strings.Contains(pattern, "/"))
			if err != nil {
				return nil, fmt.Errorf("compile skill ignore rule in %s: %w", rel, err)
			}
			rules = append(rules, skillIgnoreRule{scope: dir, pattern: expression, directoryOnly: dirOnly, negated: negated})
		}
	}
	return rules, nil
}

func compileSkillIgnoreGlob(pattern string, anchored bool) (*regexp.Regexp, error) {
	var re strings.Builder
	re.WriteString("(?is)^")
	if !anchored {
		re.WriteString("(?:.*/)?")
	}
	parts := strings.Split(pattern, "/")
	for i, part := range parts {
		if part == "**" && i+1 < len(parts) {
			re.WriteString("(?:[^/]+/)*")
			continue
		}
		if part == "**" && i > 0 {
			re.WriteString(".*")
		} else {
			for part != "" {
				char, size := utf8.DecodeRuneInString(part)
				part = part[size:]
				switch char {
				case '*':
					re.WriteString("[^/]*")
					part = strings.TrimLeft(part, "*")
				case '?':
					re.WriteString("[^/]")
				default:
					if char == '\\' && part != "" {
						char, size = utf8.DecodeRuneInString(part)
						part = part[size:]
					}
					re.WriteString(regexp.QuoteMeta(string(char)))
				}
			}
		}
		if i+1 < len(parts) {
			re.WriteByte('/')
		}
	}
	re.WriteByte('$')
	return regexp.Compile(re.String())
}

func ignoredSkillPath(rules []skillIgnoreRule, rel string, directory bool) bool {
	ignored := false
	for _, rule := range rules {
		if rule.directoryOnly && !directory {
			continue
		}
		candidate := rel
		if rule.scope != "." {
			var ok bool
			candidate, ok = strings.CutPrefix(rel, rule.scope+"/")
			if !ok {
				continue
			}
		}
		if rule.pattern.MatchString(candidate) {
			ignored = !rule.negated
		}
	}
	return ignored
}
