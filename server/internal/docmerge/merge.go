package docmerge

import (
	"slices"
	"sort"
	"strings"
)

type Anchor struct{ Base, Current, Submitted int }

func positions(chunks []string) map[string]int {
	indices := make(map[string]int, len(chunks))
	for i, chunk := range chunks {
		if _, seen := indices[chunk]; seen {
			indices[chunk] = -1
		} else {
			indices[chunk] = i
		}
	}
	return indices
}

// Anchors is a longest chain in all three coordinate orders. Among equal
// lengths, prefer the predecessor (and end) earliest in the base.
func Anchors(base, current, submitted []string) []Anchor {
	b, c, s := positions(base), positions(current), positions(submitted)
	points := make([]Anchor, 0, len(base))
	ordered := true
	for i, text := range base {
		j, okC := c[text]
		k, okS := s[text]
		if b[text] < 0 || !okC || !okS || j < 0 || k < 0 {
			continue
		}
		if n := len(points); n > 0 && (points[n-1].Current >= j || points[n-1].Submitted >= k) {
			ordered = false
		}
		points = append(points, Anchor{i, j, k})
	}
	if ordered {
		return points
	}
	// Divide in base order. Sweep current order across the split, querying
	// prefix maxima in submitted order. Reset only touched Fenwick entries.
	length, prev := make([]int, len(points)), make([]int, len(points))
	tree := make([]int, len(submitted)+1) // one-based point IDs; zero means absent
	better := func(a, b int) int {
		if a == 0 || b != 0 && (length[b-1] > length[a-1] || length[b-1] == length[a-1] && b < a) {
			return b
		}
		return a
	}
	var solve func(int, int)
	solve = func(lo, hi int) {
		if hi-lo <= 1 {
			return
		}
		mid := (lo + hi) / 2
		solve(lo, mid)
		order := make([]int, hi-lo)
		for i := range order {
			order[i] = lo + i
		}
		sort.Slice(order, func(i, j int) bool { return points[order[i]].Current < points[order[j]].Current })
		for _, i := range order {
			k := points[i].Submitted
			if i < mid {
				for j := k + 1; j < len(tree); j += j & -j {
					tree[j] = better(tree[j], i+1)
				}
			} else {
				id := prev[i]
				for j := k; j > 0; j -= j & -j {
					id = better(id, tree[j])
				}
				if id != 0 {
					prev[i] = id
					length[i] = length[id-1] + 1
				}
			}
		}
		for i := lo; i < mid; i++ {
			for j := points[i].Submitted + 1; j < len(tree); j += j & -j {
				tree[j] = 0
			}
		}
		solve(mid, hi)
	}
	solve(0, len(points))
	id := 0
	for i := range points {
		id = better(id, i+1)
	}
	var chain []Anchor
	for id != 0 {
		chain = append(chain, points[id-1])
		id = prev[id-1]
	}
	slices.Reverse(chain)
	return chain
}

func Merge(base, current, submitted string) (string, bool) {
	b, c, s := Blocks(base), Blocks(current), Blocks(submitted)
	anchors := Anchors(b, c, s)
	var pieces []string
	start := Anchor{}
	for _, end := range append(anchors, Anchor{len(b), len(c), len(s)}) {
		bg, cg, sg := b[start.Base:end.Base], c[start.Current:end.Current], s[start.Submitted:end.Submitted]
		switch {
		case slices.Equal(cg, bg):
			pieces = append(pieces, sg...)
		case slices.Equal(sg, bg), slices.Equal(cg, sg):
			pieces = append(pieces, cg...)
		default:
			return "", false
		}
		if end.Base < len(b) {
			pieces = append(pieces, b[end.Base])
		}
		start = Anchor{end.Base + 1, end.Current + 1, end.Submitted + 1}
	}
	result := strings.Join(pieces, "")
	if !slices.Equal(Blocks(result), pieces) {
		return "", false
	}
	return result, true
}
