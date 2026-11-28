package agent

import (
	"regexp"
	"strings"

	"baton/server/pkg/protocol"
)

var mcpEnvName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// DecodeMCPLiteral follows Pi's MCP template escaping. It reports false for
// values that reference an environment variable ("$NAME", "${NAME}") or a
// command ("!cmd"), whose text is not the credential itself.
func DecodeMCPLiteral(value string) (string, bool) {
	if value == "" || strings.HasPrefix(value, "!") {
		return "", false
	}
	prefix, rest, dollar := strings.Cut(value, "$")
	if !dollar {
		return value, true
	}
	var decoded strings.Builder
	// A failed closing-brace search also rules out any later closing brace.
	hasClosingBrace := true
	for dollar {
		decoded.WriteString(prefix)
		switch {
		case strings.HasPrefix(rest, "$") || strings.HasPrefix(rest, "!"):
			decoded.WriteByte(rest[0])
			rest = rest[1:]
		case hasClosingBrace && strings.HasPrefix(rest, "{"):
			end := strings.IndexByte(rest, '}')
			hasClosingBrace = end >= 0
			if hasClosingBrace {
				if mcpEnvName.MatchString(rest[1:end]) {
					return "", false
				}
				decoded.WriteByte('$')
				decoded.WriteString(rest[:end+1])
				rest = rest[end+1:]
				break
			}
			decoded.WriteByte('$')
		default:
			if rest != "" && mcpEnvName.MatchString(rest[:1]) {
				return "", false
			}
			decoded.WriteByte('$')
		}
		prefix, rest, dollar = strings.Cut(rest, "$")
	}
	decoded.WriteString(prefix)
	return decoded.String(), true
}

// MCPValueSecrets lists every spelling of one MCP environment or header value
// the run redactor must cover: the value as written, its decoded template
// literal, and, for an Authorization header, the bare credential after the
// scheme. header is empty for environment values. templated reports that the
// engine expands Pi-style templates, so a value that only references an
// environment variable or command holds no credential of its own.
func MCPValueSecrets(header, value string, templated bool) []string {
	if value == "" {
		return nil
	}
	decoded, literal := DecodeMCPLiteral(value)
	if templated && !literal {
		return nil
	}
	spellings := []string{value}
	if literal && decoded != value {
		spellings = append(spellings, decoded)
	}
	secrets := spellings
	if strings.EqualFold(header, "Authorization") {
		for _, spelling := range spellings {
			if _, credential, found := strings.Cut(strings.TrimSpace(spelling), " "); found {
				if credential = strings.TrimSpace(credential); credential != "" {
					secrets = append(secrets, credential)
				}
			}
		}
	}
	return secrets
}

// MCPSecrets lists the header and environment values of managed MCP servers,
// every spelling included, for the run redactor. Values are treated as
// literal, which covers engines that do not expand templates.
func MCPSecrets(servers ...[]protocol.MCPServerConfig) []string {
	var secrets []string
	for _, layer := range servers {
		for _, server := range layer {
			for _, value := range server.Env {
				secrets = append(secrets, MCPValueSecrets("", value, false)...)
			}
			for key, value := range server.Headers {
				secrets = append(secrets, MCPValueSecrets(key, value, false)...)
			}
		}
	}
	return secrets
}
