package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"unicode"

	"github.com/spf13/cobra"
	"golang.org/x/text/width"
)

type tableRow interface {
	cells() []string
}

func addOutputFlag(cmd *cobra.Command) {
	output := cmd.PersistentFlags().String("output", "table", "Output format: table or json")
	cmd.PersistentPreRunE = func(*cobra.Command, []string) error {
		if *output != "table" && *output != "json" {
			return errors.New("--output must be table or json")
		}
		return nil
	}
}

func jsonOutput(cmd *cobra.Command) bool {
	return cmd.Flag("output").Value.String() == "json"
}

func printResource[T any](cmd *cobra.Command, client *Client, payload json.RawMessage, printRows func([]T) error) error {
	if len(payload) == 0 || payload[0] != '{' {
		return errors.New("expected a JSON object from the API")
	}
	if jsonOutput(cmd) {
		return printJSON(cmd, client, payload)
	}
	var row T
	if err := json.Unmarshal(payload, &row); err != nil {
		return errors.New("invalid resource fields in the API response")
	}
	return printRows([]T{row})
}

func printCollection[T any](cmd *cobra.Command, client *Client, payload json.RawMessage, printRows func([]T) error) error {
	if len(payload) == 0 || payload[0] != '[' {
		return errors.New("expected a JSON array from the API")
	}
	if jsonOutput(cmd) {
		return printJSON(cmd, client, payload)
	}
	var rows []T
	if err := json.Unmarshal(payload, &rows); err != nil {
		return errors.New("invalid resource fields in the API response")
	}
	return printRows(rows)
}

func printJSON(cmd *cobra.Command, client *Client, payload json.RawMessage) error {
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.UseNumber()
	var redacted bytes.Buffer
	last := 0
	for {
		start := int(decoder.InputOffset())
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return errors.New("invalid JSON response from the API")
		}
		value, ok := token.(string)
		if !ok {
			continue
		}
		end := int(decoder.InputOffset())
		// A string followed by a colon is an object key.
		if rest := bytes.TrimLeft(payload[end:], " \t\r\n"); len(rest) > 0 && rest[0] == ':' {
			continue
		}
		if replacement := client.redact(value); replacement != value {
			start += bytes.IndexByte(payload[start:end], '"')
			encoded, _ := json.Marshal(replacement)
			redacted.Write(payload[last:start])
			redacted.Write(encoded)
			last = end
		}
	}
	if last != 0 {
		redacted.Write(payload[last:])
		payload = redacted.Bytes()
	}
	out := cmd.OutOrStdout()
	if wrapped, ok := out.(redactingWriter); ok {
		out = wrapped.Writer
	}
	_, err := fmt.Fprintln(out, string(payload))
	return err
}

var terminalEscape = regexp.MustCompile(
	`(?:\x1b\[|\x{009b})[0-?]*[ -/]*[@-~]|` +
		`(?:\x1b\]|\x{009d})[^\x07\x1b\x{009c}]*(?:\x07|\x1b\\|\x{009c})|` +
		`(?:\x1b[PX^_]|[\x{0090}\x{0098}\x{009e}\x{009f}])[^\x1b\x{009c}]*(?:\x1b\\|\x{009c})|` +
		`\x1b[ -/]*[0-~]`)

func terminalText(value string) string {
	return stripTerminalControls(terminalEscape.ReplaceAllString(value, ""))
}

func stripTerminalControls(value string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case '\u061c', '\u200e', '\u200f', '\u2028', '\u2029',
			'\u202a', '\u202b', '\u202c', '\u202d', '\u202e',
			'\u2066', '\u2067', '\u2068', '\u2069':
			return -1
		}
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, value)
}

var cellWhitespace = strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ", "\t", " ")

func tableText(value string) string {
	value = terminalEscape.ReplaceAllString(value, "")
	return tokenPattern.ReplaceAllString(stripTerminalControls(cellWhitespace.Replace(value)), "[redacted]")
}

func displayWidth(value string) int {
	cells := 0
	for _, r := range value {
		if unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf) {
			continue
		}
		switch width.LookupRune(r).Kind() {
		case width.EastAsianWide, width.EastAsianFullwidth:
			cells += 2
		default:
			cells++
		}
	}
	return cells
}

func tablePrinter[T tableRow](cmd *cobra.Command, columns []string) func([]T) error {
	return func(rows []T) error {
		return printTable(cmd, columns, rows, func(row T) []string { return row.cells() })
	}
}

func printTable[T any](cmd *cobra.Command, columns []string, rows []T, cells func(T) []string) error {
	lines := make([][]string, 1, len(rows)+1)
	lines[0] = columns
	for _, row := range rows {
		line := cells(row)
		for i, cell := range line {
			line[i] = tableText(cell)
		}
		lines = append(lines, line)
	}

	widths := make([]int, len(columns)-1)
	for _, line := range lines {
		for i := range widths {
			widths[i] = max(widths[i], displayWidth(line[i]))
		}
	}
	var output strings.Builder
	for _, line := range lines {
		for i, cell := range line {
			output.WriteString(cell)
			if i < len(widths) {
				output.WriteString(strings.Repeat(" ", widths[i]-displayWidth(cell)+2))
			}
		}
		output.WriteByte('\n')
	}
	_, err := io.WriteString(cmd.OutOrStdout(), output.String())
	return err
}

type statusRow struct {
	Key, Name, Category string
}

func (row statusRow) cells() []string { return []string{row.Key, row.Name, row.Category} }

type projectRow struct {
	ID, Status, Name string
}

func (row projectRow) cells() []string { return []string{row.ID, row.Status, row.Name} }

func collectionCommand[T tableRow](name, collection string, columns []string, deps Deps) *cobra.Command {
	command := &cobra.Command{Use: name, Short: "Manage " + collection}
	addOutputFlag(command)
	command.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List workspace " + collection,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var result map[string]json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodGet, "/api/"+collection, nil, &result); err != nil {
				return err
			}
			return printCollection(cmd, client, result[collection], tablePrinter[T](cmd, columns))
		},
	})
	return command
}
