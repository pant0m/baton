package docmerge

import (
	"cmp"
	"slices"
	"strings"
)

type edit struct {
	start, end int
	blocks     []string
}

// Certify each distinct adjacent pair using the canonical parser. For large
// bodies, cap parsing work and preserve only proven single-line boundaries.
func mergeBlocks(source string) ([]string, bool) {
	const budget = 65536
	if len(source) < budget {
		return Blocks(source), true
	}
	lines := strings.Split(source, "\n\n")
	checked := map[string]bool{}
	remaining := budget
	for i, line := range lines {
		if line == "" || strings.ContainsAny(line, "\r\n") || strings.HasPrefix(line, "\uFEFF") {
			return nil, false
		}
		if i == 0 {
			continue
		}
		previous := lines[i-1]
		pair := previous + "\n\n" + line
		if checked[pair] {
			continue
		}
		remaining -= len(pair)
		if len(checked) == 256 || remaining < 0 {
			return nil, false
		}
		blocks := Blocks(pair)
		if len(blocks) != 2 || blocks[0] != previous+"\n\n" {
			return nil, false
		}
		checked[pair] = true
	}
	for i := 0; i+1 < len(lines); i++ {
		lines[i] += "\n\n"
	}
	return lines, true
}
func sequence(blocks []string) []string {
	parts := make([]string, 0, 2*len(blocks))
	for _, block := range blocks {
		key := strings.TrimRight(block, "\r\n")
		parts = append(parts, key, block[len(key):])
	}
	return parts
}

func edits(base, side []string) ([]edit, bool) {
	var out []edit
	compare := func(i, j int) {
		for k := range 2 {
			if base[i+k] != side[j+k] {
				out = append(out, edit{i + k, i + k + 1, side[j+k : j+k+1]})
			}
		}
	}
	start, end, right := 0, len(base), len(side)
	for start < end && start < right && base[start] == side[start] {
		compare(start, start)
		start += 2
	}
	for start < end && start < right && base[end-2] == side[right-2] {
		end -= 2
		right -= 2
		compare(end, right)
	}
	if max(end, right)-start > 8192 {
		return nil, false
	}
	removed := map[string]bool{}
	for i := start; i < end; i += 2 {
		if end != right || base[i] != side[i] {
			removed[base[i]] = true
		}
	}
	for j := start; j < right; j += 2 {
		if (end != right || base[j] != side[j]) && removed[side[j]] {
			return nil, false
		}
	}
	if end == right {
		for i := start; i < end; i += 2 {
			compare(i, i)
		}
	} else {
		for _, parts := range [][]string{base[start:end], side[start:right]} {
			for i := 0; i < len(parts); i += 2 {
				if (start > 0 && parts[i] == base[start-2]) || (end < len(base) && parts[i] == base[end]) {
					return nil, false
				}
			}
		}
		out = append(out, edit{start, end, side[start:right]})
	}
	return out, true
}
func Merge(base, current, submitted string) (string, bool) {
	if base == current || current == submitted {
		return submitted, true
	}
	if base == submitted {
		return current, true
	}
	base, bom := strings.CutPrefix(base, "\uFEFF")
	current, currentBom := strings.CutPrefix(current, "\uFEFF")
	submitted, submittedBom := strings.CutPrefix(submitted, "\uFEFF")
	if bom == currentBom {
		bom = submittedBom
	} else {
		bom = currentBom
	}
	baseBlocks, ok := mergeBlocks(base)
	if !ok {
		return "", false
	}
	leftBlocks, ok := mergeBlocks(current)
	if !ok {
		return "", false
	}
	rightBlocks, ok := mergeBlocks(submitted)
	if !ok {
		return "", false
	}
	blocks := sequence(baseBlocks)
	left, ok := edits(blocks, sequence(leftBlocks))
	if !ok {
		return "", false
	}
	right, ok := edits(blocks, sequence(rightBlocks))
	if !ok {
		return "", false
	}
	changes := append(left, right...)
	slices.SortFunc(changes, func(a, b edit) int { return cmp.Or(cmp.Compare(a.start, b.start), cmp.Compare(a.end, b.end)) })
	var b strings.Builder
	if bom {
		b.WriteString("\uFEFF")
	}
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
