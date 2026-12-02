package docmerge

import (
	"cmp"
	"github.com/pmezard/go-difflib/difflib"
	"slices"
	"strings"
)

type edit struct {
	start, end int
	blocks     []string
}

type blockSequence struct {
	keys  []string
	parts []string
}

func sequence(markdown string) blockSequence {
	blocks := Blocks(markdown)
	seq := blockSequence{keys: make([]string, 0, len(blocks)), parts: make([]string, 0, 2*len(blocks))}
	for _, block := range blocks {
		key := strings.TrimRight(block, "\r\n")
		seq.keys = append(seq.keys, key)
		seq.parts = append(seq.parts, key, block[len(key):])
	}
	return seq
}
func edits(base, side blockSequence) []edit {
	var out []edit
	for _, op := range difflib.NewMatcherWithJunk(base.keys, side.keys, false, nil).GetOpCodes() {
		if op.I2-op.I1 == op.J2-op.J1 {
			// Separate changes to the block from changes to the following separator.
			// In particular, appending a paragraph must coexist with editing the last one.
			for i, j := 2*op.I1, 2*op.J1; i < 2*op.I2; i, j = i+1, j+1 {
				if base.parts[i] != side.parts[j] {
					out = append(out, edit{i, i + 1, side.parts[j : j+1]})
				}
			}
		} else {
			out = append(out, edit{2 * op.I1, 2 * op.I2, side.parts[2*op.J1 : 2*op.J2]})
		}
	}
	return out
}
func Merge(base, current, submitted string) (string, bool) {
	if base == current || current == submitted {
		return submitted, true
	}
	if base == submitted {
		return current, true
	}
	original := sequence(base)
	blocks := original.parts
	changes := append(edits(original, sequence(current)), edits(original, sequence(submitted))...)
	slices.SortFunc(changes, func(a, b edit) int { return cmp.Or(cmp.Compare(a.start, b.start), cmp.Compare(a.end, b.end)) })
	var b strings.Builder
	cursor := 0
	for i, e := range changes {
		if i > 0 && e.start == changes[i-1].start && e.end == changes[i-1].end {
			if slices.Equal(e.blocks, changes[i-1].blocks) {
				continue
			}
			return "", false
		}
		if e.start < cursor {
			return "", false
		}
		for _, block := range blocks[cursor:e.start] {
			b.WriteString(block)
		}
		for _, block := range e.blocks {
			b.WriteString(block)
		}
		cursor = e.end
	}
	for _, block := range blocks[cursor:] {
		b.WriteString(block)
	}
	return b.String(), true
}
