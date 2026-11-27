package service

import (
	"bytes"
	"io"
	"math"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

type skillFrontmatter struct {
	name, description string
	mapping           *yaml.Node
	body              string
}

func parseSkillFrontmatter(content string) (skillFrontmatter, error) {
	invalid := ErrValidation{Field: "content", Message: "invalid SKILL.md frontmatter"}
	first, rest, _ := strings.Cut(strings.TrimPrefix(content, "\ufeff"), "\n")
	if strings.TrimSuffix(first, "\r") != "---" {
		return skillFrontmatter{body: content}, nil
	}

	for remaining := rest; remaining != ""; {
		line, body, _ := strings.Cut(remaining, "\n")
		if strings.TrimSuffix(line, "\r") != "---" {
			remaining = body
			continue
		}
		decoder := yaml.NewDecoder(strings.NewReader(rest[:len(rest)-len(remaining)]))
		var doc, extra yaml.Node
		if decoder.Decode(&doc) != nil || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode ||
			decoder.Decode(&extra) != io.EOF || !uniqueSkillYAMLKeys(doc.Content[0]) {
			return skillFrontmatter{}, invalid
		}
		meta := skillFrontmatter{mapping: doc.Content[0], body: body}
		for i := 0; i < len(meta.mapping.Content); i += 2 {
			key, _ := skillYAMLScalar(meta.mapping.Content[i])
			switch key {
			case "name", "description":
				scalar, _ := skillYAMLScalar(meta.mapping.Content[i+1])
				value, ok := scalar.(string)
				if !ok {
					return skillFrontmatter{}, invalid
				}
				if key == "name" {
					meta.name = value
				} else {
					meta.description = value
				}
			}
		}
		return meta, nil
	}
	return skillFrontmatter{}, invalid
}

var (
	skillYAMLDecimal = regexp.MustCompile(`^[+-]?([0-9]+(\.[0-9]*)?|\.[0-9]+)([eE][+-]?[0-9]+)?$`)
	skillYAMLBaseInt = regexp.MustCompile(`^(0o[0-7]+|0x[0-9a-fA-F]+)$`)
)

type skillYAMLNaN struct{}

func skillYAMLScalar(node *yaml.Node) (any, bool) {
	// Alias nodes reference earlier anchors. Bound traversal independently of the parser.
	for depth := 0; node != nil && node.Kind == yaml.AliasNode; depth++ {
		if depth == 100 {
			return nil, false
		}
		node = node.Alias
	}
	if node == nil || node.Kind != yaml.ScalarNode {
		return nil, false
	}
	value := node.Value
	if node.Style&yaml.TaggedStyle != 0 {
		switch node.ShortTag() {
		case "!!str":
			return value, true
		case "!!null", "!!bool", "!!int", "!!float":
			var canonical any
			if node.Decode(&canonical) != nil {
				return nil, false
			}
			switch v := canonical.(type) {
			case int:
				return float64(v), true
			case int64:
				return float64(v), true
			case uint64:
				return float64(v), true
			case float64:
				if math.IsNaN(v) {
					return skillYAMLNaN{}, true
				}
				return v, true
			case nil, bool:
				return v, true
			}
		}
		return nil, false
	}
	if node.Style != 0 {
		return value, true
	}
	// YAML 1.2 core treats timestamps and YAML 1.1-only numeric spellings as strings.
	switch value {
	case "", "~", "null", "Null", "NULL":
		return nil, true
	case "true", "True", "TRUE":
		return true, true
	case "false", "False", "FALSE":
		return false, true
	case ".nan", ".NaN", ".NAN":
		return skillYAMLNaN{}, true
	case ".inf", ".Inf", ".INF", "+.inf", "+.Inf", "+.INF":
		return math.Inf(1), true
	case "-.inf", "-.Inf", "-.INF":
		return math.Inf(-1), true
	}
	if skillYAMLDecimal.MatchString(value) {
		number, _ := strconv.ParseFloat(value, 64)
		return number, true
	}
	if skillYAMLBaseInt.MatchString(value) {
		number, ok := new(big.Int).SetString(value, 0)
		if ok {
			canonical, _ := number.Float64()
			return canonical, true
		}
	}
	return value, true
}

func uniqueSkillYAMLKeys(node *yaml.Node) bool {
	if node.Kind == yaml.MappingNode {
		seen := make(map[any]bool, len(node.Content)/2)
		for i := 0; i < len(node.Content); i += 2 {
			key, ok := skillYAMLScalar(node.Content[i])
			if !ok || seen[key] {
				return false
			}
			seen[key] = true
		}
	}
	for _, child := range node.Content {
		if !uniqueSkillYAMLKeys(child) {
			return false
		}
	}
	return true
}

func setSkillYAMLField(mapping *yaml.Node, key, value string) {
	for i := 0; i < len(mapping.Content); i += 2 {
		if canonical, _ := skillYAMLScalar(mapping.Content[i]); canonical == key {
			node := mapping.Content[i+1]
			if canonical, _ := skillYAMLScalar(node); canonical != value {
				node.Kind, node.Tag, node.Style, node.Value = yaml.ScalarNode, "!!str", yaml.DoubleQuotedStyle, value
				node.Alias = nil
			}
			return
		}
	}
	mapping.Content = append(mapping.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Style: yaml.DoubleQuotedStyle, Value: value},
	)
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
	if meta.name == name && meta.description == description {
		return content, nil
	}
	if meta.mapping == nil {
		meta.mapping = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	}
	setSkillYAMLField(meta.mapping, "name", name)
	setSkillYAMLField(meta.mapping, "description", description)
	var header bytes.Buffer
	encoder := yaml.NewEncoder(&header)
	encoder.SetIndent(2)
	invalid := ErrValidation{Field: "content", Message: "invalid SKILL.md frontmatter"}
	if err := encoder.Encode(meta.mapping); err != nil {
		return "", invalid
	}
	content = "---\n" + header.String() + "---\n" + meta.body
	if err := skillText("content", content); err != nil {
		return "", err
	}
	rewritten, err := parseSkillFrontmatter(content)
	if err != nil || rewritten.name != name || rewritten.description != description {
		return "", invalid
	}
	return content, nil
}
