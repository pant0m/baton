package daemon

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"regexp"
	"regexp/syntax"
	"strings"
	"unicode/utf8"
)

type skillIgnoreRule struct {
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
			if !negated && strings.HasPrefix(pattern, "\\!") {
				pattern = pattern[1:]
			}
			// Pi strips the slash before prefixing the declaring directory.
			pattern = strings.TrimPrefix(pattern, "/")
			if dir != "." {
				pattern = dir + "/" + pattern
			}
			if !negated {
				pattern, negated = strings.CutPrefix(pattern, "!")
			}
			pattern, anchored := strings.CutPrefix(pattern, "/")
			pattern, dirOnly := strings.CutSuffix(pattern, "/")
			if pattern == "" {
				continue
			}
			expression, err := compileSkillIgnoreGlob(pattern, anchored || strings.Contains(pattern, "/"))
			if err != nil {
				return nil, fmt.Errorf("compile skill ignore rule in %s: %w", rel, err)
			}
			if expression != nil {
				rules = append(rules, skillIgnoreRule{pattern: expression, directoryOnly: dirOnly, negated: negated})
			}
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
				case '[':
					var class string
					class, part = skillIgnoreBracket(part)
					if class == "" {
						return nil, nil
					}
					re.WriteString(class)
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

func skillIgnoreBracket(part string) (string, string) {
	var class strings.Builder
	class.WriteByte('[')
	if strings.HasPrefix(part, "!") || strings.HasPrefix(part, "^") {
		class.WriteString("^/")
		part = part[1:]
	}
	for first := true; part != ""; first = false {
		char, size := utf8.DecodeRuneInString(part)
		if char == ']' && !first {
			class.WriteByte(']')
			parsed, err := syntax.Parse(class.String(), syntax.Perl)
			if err != nil {
				break
			}
			// A positive range can contain a slash even when neither endpoint is one.
			if parsed.Op == syntax.OpCharClass {
				var ranges []rune
				for i := 0; i < len(parsed.Rune); i += 2 {
					lo, hi := parsed.Rune[i], parsed.Rune[i+1]
					if lo <= '/' && '/' <= hi {
						if lo < '/' {
							ranges = append(ranges, lo, '/'-1)
						}
						if hi > '/' {
							ranges = append(ranges, '/'+1, hi)
						}
					} else {
						ranges = append(ranges, lo, hi)
					}
				}
				parsed.Rune = ranges
			}
			return parsed.String(), part[size:]
		}
		if strings.HasPrefix(part, "[:") {
			if end := strings.Index(part, ":]"); end != -1 {
				class.WriteString(part[:end+2])
				part = part[end+2:]
				continue
			}
		}
		part = part[size:]
		escaped := char == '\\' && part != ""
		if escaped {
			char, size = utf8.DecodeRuneInString(part)
			part = part[size:]
		}
		if strings.ContainsRune(`\[]^`, char) || (escaped && char == '-') {
			class.WriteByte('\\')
		}
		class.WriteRune(char)
	}
	return "", ""
}

func ignoredSkillPath(rules []skillIgnoreRule, rel string, directory bool) bool {
	ignored := false
	for _, rule := range rules {
		if rule.directoryOnly && !directory {
			continue
		}
		if rule.pattern.MatchString(rel) {
			ignored = !rule.negated
		}
	}
	return ignored
}
