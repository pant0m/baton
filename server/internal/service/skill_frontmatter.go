package service

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

var skillMetadataKey = regexp.MustCompile(`^[a-zA-Z0-9_.-]+$`)

// skillFrontmatter retains the body and other metadata when catalogue fields change.
// It reads the top-level block mapping used by skill manifests.
type skillFrontmatter struct {
	name, description                 string
	other, body                       string
	nameIsString, descriptionIsString bool
}

func parseSkillFrontmatter(content string) (skillFrontmatter, error) {
	invalid := ErrValidation{Field: "content", Message: "invalid SKILL.md frontmatter"}
	first, rest, _ := strings.Cut(strings.TrimPrefix(content, "\ufeff"), "\n")
	if strings.TrimSuffix(first, "\r") != "---" {
		return skillFrontmatter{body: content}, nil
	}

	var header []string
	closed := false
	for rest != "" {
		line, next, _ := strings.Cut(rest, "\n")
		rest = next
		line = strings.TrimSuffix(line, "\r")
		if line == "---" {
			closed = true
			break
		}
		if strings.ContainsFunc(line, func(r rune) bool {
			return unicode.IsControl(r) && r != '\t' || r == '\u2028' || r == '\u2029'
		}) {
			return skillFrontmatter{}, invalid
		}
		header = append(header, line)
	}
	if !closed {
		return skillFrontmatter{}, invalid
	}

	meta := skillFrontmatter{body: rest}
	var other strings.Builder
	seen := make(map[string]bool)
	for start := 0; start < len(header); {
		line := header[start]
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			other.WriteString(line + "\n")
			start++
			continue
		}
		key, value, found := strings.Cut(line, ":")
		if !found || !skillMetadataKey.MatchString(key) || seen[key] || (value != "" && value[0] != ' ' && value[0] != '\t') {
			return skillFrontmatter{}, invalid
		}
		seen[key] = true
		end := start + 1
		for end < len(header) && (strings.HasPrefix(header[end], " ") || strings.TrimSpace(header[end]) == "") {
			end++
		}
		switch key {
		case "name", "description":
			text, ok := skillMetadataText(strings.TrimSpace(value), header[start+1:end])
			if !ok {
				return skillFrontmatter{}, invalid
			}
			if key == "name" {
				meta.name = text
				meta.nameIsString = explicitSkillString(value)
			} else {
				meta.description = text
				meta.descriptionIsString = explicitSkillString(value)
			}
		default:
			if !validExtraSkillMetadata(strings.TrimSpace(value), header[start+1:end]) {
				return skillFrontmatter{}, invalid
			}
			for _, metadataLine := range header[start:end] {
				other.WriteString(metadataLine + "\n")
			}
		}
		start = end
	}
	meta.other = other.String()
	return meta, nil
}

// Leave matching string fields in place, including literal and folded scalars.
func explicitSkillString(value string) bool {
	value = strings.TrimSpace(value)
	if value == "" {
		return false
	}
	if strings.ContainsRune(`'"|>`, rune(value[0])) {
		return true
	}
	first, _, _ := strings.Cut(value, " #")
	switch strings.ToLower(first) {
	case "true", "false", "yes", "no", "on", "off", "null", "y", "n":
		return false
	}
	return (value[0] >= 'a' && value[0] <= 'z') || (value[0] >= 'A' && value[0] <= 'Z')
}

func validExtraSkillMetadata(value string, continuation []string) bool {
	if value != "" && (value[0] == '[' || value[0] == '{') {
		return json.Valid([]byte(strings.Join(append([]string{value}, continuation...), "\n")))
	}
	if value != "" && !strings.HasPrefix(value, "#") {
		_, ok := skillMetadataText(value, continuation)
		return ok && !strings.HasPrefix(value, "- ") && !strings.HasPrefix(value, "? ")
	}
	// Skill manifests conventionally use a flat string map for metadata, or
	// a sequence of scalars for additional lists.
	var indent int
	var sequence bool
	keys := make(map[string]bool)
	for _, line := range continuation {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		spaces := len(line) - len(strings.TrimLeft(line, " "))
		item, isItem := strings.CutPrefix(trimmed, "- ")
		if indent == 0 {
			indent, sequence = spaces, isItem
		}
		if spaces == 0 || spaces != indent || isItem != sequence {
			return false
		}
		if !isItem {
			key, scalar, ok := strings.Cut(trimmed, ":")
			if !ok || !skillMetadataKey.MatchString(key) || keys[key] || (scalar != "" && scalar[0] != ' ') {
				return false
			}
			keys[key] = true
			item = strings.TrimSpace(scalar)
		}
		if _, ok := skillMetadataText(item, nil); !ok {
			return false
		}
	}
	return true
}

func skillMetadataText(value string, continuation []string) (string, bool) {
	if len(value) != 0 && (value[0] == '|' || value[0] == '>') {
		style, _, _ := strings.Cut(value, " #")
		if len(style) > 2 || (len(style) == 2 && style[1] != '+' && style[1] != '-') {
			return "", false
		}
		lines := make([]string, 0, len(continuation))
		indent := 0
		for _, line := range continuation {
			trimmed := strings.TrimLeft(line, " ")
			if trimmed == "" {
				lines = append(lines, "")
				continue
			}
			if indent == 0 {
				indent = len(line) - len(trimmed)
			}
			if len(line)-len(trimmed) < indent {
				return "", false
			}
			lines = append(lines, line[indent:])
		}
		var text strings.Builder
		for i, line := range lines {
			if i > 0 {
				prev := lines[i-1]
				switch {
				case value[0] == '|' || line == "" || strings.HasPrefix(line, " ") || strings.HasPrefix(prev, " "):
					text.WriteByte('\n')
				case prev != "":
					text.WriteByte(' ')
				}
			}
			text.WriteString(line)
		}
		return strings.TrimSpace(text.String()), true
	}
	if value != "" && (value[0] == '\'' || value[0] == '"') {
		for i := 1; i < len(value); i++ {
			if value[0] == '"' && value[i] == '\\' {
				i++
				continue
			}
			if value[i] != value[0] {
				continue
			}
			if value[0] == '\'' && i+1 < len(value) && value[i+1] == '\'' {
				i++
				continue
			}
			for _, line := range continuation {
				line = strings.TrimSpace(line)
				if line != "" && !strings.HasPrefix(line, "#") {
					return "", false
				}
			}
			suffix := strings.TrimSpace(value[i+1:])
			if suffix != "" && !strings.HasPrefix(suffix, "#") {
				return "", false
			}
			if value[0] == '\'' {
				return strings.ReplaceAll(value[1:i], "''", "'"), true
			}
			var text string
			err := json.Unmarshal([]byte(value[:i+1]), &text)
			return text, err == nil
		}
		return "", false
	}
	parts := append([]string{value}, continuation...)
	var text []string
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" || strings.HasPrefix(part, "#") {
			continue
		}
		part, _, _ = strings.Cut(part, " #")
		if strings.ContainsAny(part[:1], "[{&*!@%`") || strings.Contains(part, ": ") || strings.HasSuffix(part, ":") {
			return "", false
		}
		text = append(text, part)
	}
	return strings.Join(text, " "), true
}

// EnsureSkillFrontmatter keeps the catalogue name and description in sync with SKILL.md.
func EnsureSkillFrontmatter(name, description, content string) (string, error) {
	if len(name) > 64 || !skillNamePattern.MatchString(name) {
		return "", ErrValidation{Field: "name", Message: "name must be 1 to 64 lowercase letters or digits separated by single hyphens"}
	}
	if !utf8.ValidString(description) || strings.TrimSpace(description) == "" ||
		utf8.RuneCountInString(description) > 1024 || strings.ContainsRune(description, 0) {
		return "", ErrValidation{Field: "description", Message: "description must be 1 to 1024 UTF-8 characters without NUL bytes"}
	}
	if err := skillText("content", content); err != nil {
		return "", err
	}
	meta, err := parseSkillFrontmatter(content)
	if err != nil {
		return "", err
	}
	if meta.nameIsString && meta.descriptionIsString && meta.name == name && meta.description == description {
		return content, nil
	}
	// JSON string literals are YAML double-quoted scalars. Escape the other
	// YAML control characters and line breaks before writing the header.
	content = "---\nname: " + skillYAMLString(name) + "\ndescription: " + skillYAMLString(description) + "\n" + meta.other + "---\n" + meta.body
	if err := skillText("content", content); err != nil {
		return "", err
	}
	return content, nil
}

func skillYAMLString(value string) string {
	quoted, _ := json.Marshal(value)
	var out strings.Builder
	for _, r := range string(quoted) {
		switch {
		case r == '\u0085' || r == '\u2028' || r == '\u2029' || unicode.IsControl(r):
			// Marshal already escapes ASCII controls except DEL.
			fmt.Fprintf(&out, "\\u%04x", r)
		default:
			out.WriteRune(r)
		}
	}
	return out.String()
}
