package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"text/tabwriter"
	"unicode"

	"github.com/spf13/cobra"
)

type tableRow interface {
	cells() []string
}

func jsonOutput(cmd *cobra.Command) bool {
	return cmd.Flag("output").Value.String() == "json"
}

func printResource[T tableRow](cmd *cobra.Command, payload json.RawMessage, columns []string) error {
	if len(payload) == 0 || payload[0] != '{' {
		return errors.New("expected a JSON object from the API")
	}
	if jsonOutput(cmd) {
		return printJSON(cmd, payload)
	}
	var row T
	if err := json.Unmarshal(payload, &row); err != nil {
		return errors.New("invalid resource fields in the API response")
	}
	return printTable(cmd, columns, []T{row})
}

func printCollection[T tableRow](cmd *cobra.Command, payload json.RawMessage, columns []string) error {
	if len(payload) == 0 || payload[0] != '[' {
		return errors.New("expected a JSON array from the API")
	}
	if jsonOutput(cmd) {
		return printJSON(cmd, payload)
	}
	var rows []T
	if err := json.Unmarshal(payload, &rows); err != nil {
		return errors.New("invalid resource fields in the API response")
	}
	return printTable(cmd, columns, rows)
}

var jsonString = regexp.MustCompile(`"(?:[^"\\]|\\.)*"`)

func printJSON(cmd *cobra.Command, payload json.RawMessage) error {
	// The output writer redacts literal tokens. Check escaped JSON strings too.
	if bytes.Contains(payload, []byte(`\u`)) {
		payload = jsonString.ReplaceAllFunc(payload, func(raw []byte) []byte {
			if !bytes.Contains(raw, []byte(`\u`)) {
				return raw
			}
			var value string
			if json.Unmarshal(raw, &value) != nil || !tokenPattern.MatchString(value) {
				return raw
			}
			redacted, _ := json.Marshal(tokenPattern.ReplaceAllString(value, "[redacted]"))
			return redacted
		})
	}
	_, err := fmt.Fprintln(cmd.OutOrStdout(), string(payload))
	return err
}

var terminalEscape = regexp.MustCompile(
	`(?:\x1b\[|\x{009b})[0-?]*[ -/]*[@-~]|` +
		`(?:\x1b\]|\x{009d})[^\x07\x1b\x{009c}]*(?:\x07|\x1b\\|\x{009c})|` +
		`(?:\x1b[PX^_]|[\x{0090}\x{0098}\x{009e}\x{009f}])[^\x1b\x{009c}]*(?:\x1b\\|\x{009c})|` +
		`\x1b[ -/]*[0-~]`)

func terminalText(value string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, terminalEscape.ReplaceAllString(value, ""))
}

func printTable[T tableRow](cmd *cobra.Command, columns []string, rows []T) error {
	w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
	if _, err := fmt.Fprintln(w, strings.Join(columns, "\t")); err != nil {
		return err
	}
	for _, row := range rows {
		cells := row.cells()
		for i, cell := range cells {
			cells[i] = tokenPattern.ReplaceAllString(terminalText(cell), "[redacted]")
		}
		if _, err := fmt.Fprintln(w, strings.Join(cells, "\t")); err != nil {
			return err
		}
	}
	return w.Flush()
}

type statusRow struct {
	Key, Name, Category string
}

func (row statusRow) cells() []string { return []string{row.Key, row.Name, row.Category} }

type projectRow struct {
	ID, Status, Name string
}

func (row projectRow) cells() []string { return []string{row.ID, row.Status, row.Name} }

func collectionCommand[T tableRow](name, collection string, columns []string) *cobra.Command {
	command := &cobra.Command{Use: name, Short: "Manage " + collection}
	command.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List workspace " + collection,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := workspaceClient()
			if err != nil {
				return err
			}
			var result map[string]json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodGet, "/api/"+collection, nil, &result); err != nil {
				return err
			}
			return printCollection[T](cmd, result[collection], columns)
		},
	})
	return command
}
