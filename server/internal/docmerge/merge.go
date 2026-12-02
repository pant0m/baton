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

func edits(base, side []string) []edit {
	var out []edit
	for _, op := range difflib.NewMatcherWithJunk(base, side, false, nil).GetOpCodes() {
		if op.Tag != 'e' {
			out = append(out, edit{op.I1, op.I2, side[op.J1:op.J2]})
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
	blocks := Blocks(base)
	changes := append(edits(blocks, Blocks(current)), edits(blocks, Blocks(submitted))...)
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
