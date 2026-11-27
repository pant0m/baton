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
			decoder.Decode(&extra) != io.EOF || !validSkillYAMLAliases(doc.Content[0]) || !uniqueSkillYAMLKeys(doc.Content[0]) {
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
	skillYAMLInt     = regexp.MustCompile(`^[+-]?[0-9]+$`)
	skillYAMLFloat   = regexp.MustCompile(`^[+-]?((\.[0-9]+|[0-9]+(\.[0-9]*)?)[eE][+-]?[0-9]+|\.[0-9]+|[0-9]+\.[0-9]*)$`)
	skillYAMLBaseInt = regexp.MustCompile(`^(0o[0-7]+|0x[0-9a-fA-F]+)$`)
)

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

	var tag string
	if node.Style&yaml.TaggedStyle != 0 {
		tag = node.ShortTag()
		switch tag {
		case "!!str":
			return value, true
		case "!!null", "!!bool", "!!int", "!!float":
		default:
			return nil, false
		}
	} else if node.Style != 0 {
		return value, true
	}
	// Resolve plain and explicitly tagged scalars with YAML 1.2 Core rules.
	switch value {
	case "", "~", "null", "Null", "NULL":
		if tag == "" || tag == "!!null" {
			return nil, true
		}
	case "true", "True", "TRUE":
		if tag == "" || tag == "!!bool" {
			return true, true
		}
	case "false", "False", "FALSE":
		if tag == "" || tag == "!!bool" {
			return false, true
		}
	case ".nan", ".NaN", ".NAN":
		if tag == "" || tag == "!!float" {
			return math.NaN(), true
		}
	case ".inf", ".Inf", ".INF", "+.inf", "+.Inf", "+.INF":
		if tag == "" || tag == "!!float" {
			return math.Inf(1), true
		}
	case "-.inf", "-.Inf", "-.INF":
		if tag == "" || tag == "!!float" {
			return math.Inf(-1), true
		}
	}
	if ((tag == "" || tag == "!!float") && skillYAMLFloat.MatchString(value)) ||
		((tag == "" || tag == "!!int") && skillYAMLInt.MatchString(value)) {
		number, _ := strconv.ParseFloat(value, 64)
		return number, true
	}
	if (tag == "" || tag == "!!int") && skillYAMLBaseInt.MatchString(value) {
		number, _ := new(big.Int).SetString(value, 0)
		canonical, _ := number.Float64()
		return canonical, true
	}
	// Pi treats a supported tag with an unmatched spelling as a string.
	return value, true
}

func validSkillYAMLAliases(root *yaml.Node) bool {
	const maxAliasCount = 100
	type anchorUsage struct{ count, weight int }
	anchors := map[*yaml.Node]*anchorUsage{}

	var weight func(*yaml.Node) int
	weight = func(node *yaml.Node) int {
		switch node.Kind {
		case yaml.AliasNode:
			if anchor := anchors[node.Alias]; anchor != nil {
				return anchor.count * anchor.weight
			}
			return 0
		case yaml.MappingNode, yaml.SequenceNode:
			largest := 0
			for _, child := range node.Content {
				largest = max(largest, weight(child))
			}
			return largest
		default:
			return 1
		}
	}

	var visit func(*yaml.Node) bool
	visit = func(node *yaml.Node) bool {
		if node.Anchor != "" {
			anchors[node] = &anchorUsage{count: 1}
		}
		if node.Kind == yaml.AliasNode {
			anchor := anchors[node.Alias]
			if anchor == nil {
				return false
			}
			anchor.count++
			if anchor.weight == 0 {
				anchor.weight = weight(node.Alias)
			}
			return anchor.count*anchor.weight <= maxAliasCount
		}
		for _, child := range node.Content {
			if !visit(child) {
				return false
			}
		}
		return true
	}
	return visit(root)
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

func skillYAMLField(mapping *yaml.Node, key string) *yaml.Node {
	for i := 0; i < len(mapping.Content); i += 2 {
		if canonical, _ := skillYAMLScalar(mapping.Content[i]); canonical == key {
			return mapping.Content[i+1]
		}
	}
	node := &yaml.Node{}
	mapping.Content = append(mapping.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, node)
	return node
}

func setSkillYAMLString(node *yaml.Node, value string) {
	node.Kind, node.Tag, node.Style, node.Value = yaml.ScalarNode, "!!str", yaml.DoubleQuotedStyle, value
	node.Alias = nil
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
	nameNode := skillYAMLField(meta.mapping, "name")
	descriptionNode := skillYAMLField(meta.mapping, "description")
	// Detach a catalogue alias before its anchor changes underneath it.
	if meta.name != name || nameNode.Kind == 0 || (nameNode.Alias == descriptionNode && meta.description != description) {
		setSkillYAMLString(nameNode, name)
	}
	if meta.description != description || descriptionNode.Kind == 0 || (descriptionNode.Alias == nameNode && meta.name != name) {
		setSkillYAMLString(descriptionNode, description)
	}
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
