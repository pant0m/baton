// Command split emits Go's source blocks for the editor differential test.
package main

import (
	"baton/server/internal/docmerge"
	"encoding/json"
	"os"
)

func main() {
	var inputs []string
	if err := json.NewDecoder(os.Stdin).Decode(&inputs); err != nil {
		panic(err)
	}
	out := make([][]string, len(inputs))
	for i, s := range inputs {
		out[i] = append([]string{}, docmerge.Blocks(s)...)
	}
	if err := json.NewEncoder(os.Stdout).Encode(out); err != nil {
		panic(err)
	}
}
