// Command split reads and emits base64-encoded byte strings via JSON.
package main

import (
	"baton/server/internal/docmerge"
	"encoding/json"
	"os"
)

func main() {
	var inputs [][]byte
	if err := json.NewDecoder(os.Stdin).Decode(&inputs); err != nil {
		panic(err)
	}
	out := make([][][]byte, len(inputs))
	for i, s := range inputs {
		out[i] = [][]byte{}
		for _, chunk := range docmerge.Blocks(string(s)) {
			out[i] = append(out[i], []byte(chunk))
		}
	}
	if err := json.NewEncoder(os.Stdout).Encode(out); err != nil {
		panic(err)
	}
}
