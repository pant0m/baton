// Command merge is the Go side of the shared differential property test.
package main

import (
	"baton/server/internal/docmerge"
	"encoding/json"
	"os"
	"time"
)

func main() {
	var cases [][3]string
	if err := json.NewDecoder(os.Stdin).Decode(&cases); err != nil {
		panic(err)
	}
	type result struct {
		Text    *string
		Anchors []string
		Micros  int64
	}
	out := make([]result, len(cases))
	for i, c := range cases {
		start := time.Now()
		text, ok := docmerge.Merge(c[0], c[1], c[2])
		out[i].Micros = time.Since(start).Microseconds()
		base := docmerge.Blocks(c[0])
		out[i].Anchors = []string{}
		for _, a := range docmerge.Anchors(base, docmerge.Blocks(c[1]), docmerge.Blocks(c[2])) {
			out[i].Anchors = append(out[i].Anchors, base[a.Base])
		}
		if ok {
			out[i].Text = &text
		}
	}
	if err := json.NewEncoder(os.Stdout).Encode(out); err != nil {
		panic(err)
	}
}
