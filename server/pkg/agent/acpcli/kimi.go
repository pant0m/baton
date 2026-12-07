package acpcli

import (
	"bytes"
	"encoding/json"
	"errors"
	"regexp"
	"strings"

	"baton/server/pkg/protocol"
)

var kimiModelKey = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_./:@-]{0,199}$`)

// parseKimiModels reads the "models" object of "kimi provider list --json",
// keyed by the alias Kimi takes as its model. The "providers" object of the
// same output holds API keys and OAuth data, so it is never decoded.
func parseKimiModels(stdout []byte) (protocol.ListModelsResponse, error) {
	out := protocol.ListModelsResponse{Models: []protocol.RuntimeModel{}}
	var doc struct {
		Models json.RawMessage `json:"models"`
	}
	if err := json.Unmarshal(stdout, &doc); err != nil {
		return out, err
	}
	// Token-by-token decoding keeps the order Kimi lists its models in.
	decoder := json.NewDecoder(bytes.NewReader(doc.Models))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return out, errors.New("models is not an object")
	}
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return out, err
		}
		key, _ := token.(string)
		var entry struct {
			DisplayName string `json:"displayName"`
		}
		if err := decoder.Decode(&entry); err != nil {
			return out, err
		}
		if !kimiModelKey.MatchString(key) {
			continue
		}
		name := strings.TrimSpace(entry.DisplayName)
		if name == "" {
			name = key
		}
		out.Models = append(out.Models, protocol.RuntimeModel{ID: key, ModelID: key, Name: name})
	}
	return out, nil
}
