package service

import (
	"bytes"
	"io"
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
			key, value := meta.mapping.Content[i], meta.mapping.Content[i+1]
			switch key.Value {
			case "name", "description":
				if key.ShortTag() != "!!str" || value.Kind != yaml.ScalarNode || value.ShortTag() != "!!str" {
					return skillFrontmatter{}, invalid
				}
				if key.Value == "name" {
					meta.name = value.Value
				} else {
					meta.description = value.Value
				}
			}
		}
		return meta, nil
	}
	return skillFrontmatter{}, invalid
}

func uniqueSkillYAMLKeys(node *yaml.Node) bool {
	if node.Kind == yaml.MappingNode {
		seen := make(map[string]bool, len(node.Content)/2)
		for i := 0; i < len(node.Content); i += 2 {
			key := node.Content[i]
			if key.Kind != yaml.ScalarNode || seen[key.Value] {
				return false
			}
			seen[key.Value] = true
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
		if mapping.Content[i].Value == key {
			node := mapping.Content[i+1]
			if node.Value != value {
				node.Style, node.Value = yaml.DoubleQuotedStyle, value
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
