package docmerge

import (
	"slices"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

func genUniqueBlocks(t *rapid.T) []string {
	n := rapid.IntRange(1, 8).Draw(t, "blockCount")
	pool := []string{
		"# Title",
		"Paragraph alpha",
		"Paragraph beta",
		"- item one\n- item two",
		"> quote block",
		"```go\nfmt.Println(1)\n```",
		"| a | b |\n| - | - |\n| 1 | 2 |",
		"---",
		"Footer note",
		"Section delta",
	}
	blocks := make([]string, n)
	for i := range n {
		base := rapid.SampledFrom(pool).Draw(t, "blk")
		// Tag with index so blocks are distinguishable unless intentionally duplicated.
		if rapid.Bool().Draw(t, "uniqueTag") {
			blocks[i] = base + " [" + string(rune('A'+i)) + "]"
		} else {
			blocks[i] = base
		}
	}
	return blocks
}

func mutateBlocks(t *rapid.T, base []string, label string) []string {
	out := slices.Clone(base)
	edits := rapid.IntRange(0, 3).Draw(t, label+"_edits")
	for range edits {
		op := rapid.IntRange(0, 2).Draw(t, label+"_op")
		switch op {
		case 0: // replace
			if len(out) > 0 {
				idx := rapid.IntRange(0, len(out)-1).Draw(t, label+"_idx")
				out[idx] = label + "_edit_" + rapid.StringMatching(`[a-z0-9]{2,6}`).Draw(t, label+"_txt")
			}
		case 1: // insert
			idx := rapid.IntRange(0, len(out)).Draw(t, label+"_ins")
			val := label + "_new_" + rapid.StringMatching(`[a-z0-9]{2,6}`).Draw(t, label+"_insTxt")
			out = slices.Insert(out, idx, val)
		case 2: // delete
			if len(out) > 1 {
				idx := rapid.IntRange(0, len(out)-1).Draw(t, label+"_del")
				out = slices.Delete(out, idx, idx+1)
			}
		}
	}
	return out
}

func TestPBTDocMergeAlgebraicLaws(t *testing.T) {
	t.Parallel()
	rapid.Check(t, func(t *rapid.T) {
		baseBlocks := genUniqueBlocks(t)
		leftBlocks := mutateBlocks(t, baseBlocks, "left")
		rightBlocks := mutateBlocks(t, baseBlocks, "right")

		base := strings.Join(baseBlocks, "\n\n")
		left := strings.Join(leftBlocks, "\n\n")
		right := strings.Join(rightBlocks, "\n\n")

		// 1. Block partitioning is strictly lossless.
		for _, s := range []string{base, left, right} {
			if got := strings.Join(Blocks(s), ""); got != s {
				t.Fatalf("Blocks lost bytes: got=%q want=%q", got, s)
			}
		}

		// 2. Identity laws: unchanged side yields the other side cleanly.
		if got, ok := Merge(base, base, right); !ok || got != right {
			t.Fatalf("Merge(base, base, right) = (%q, %v), want (%q, true)", got, ok, right)
		}
		if got, ok := Merge(base, left, base); !ok || got != left {
			t.Fatalf("Merge(base, left, base) = (%q, %v), want (%q, true)", got, ok, left)
		}

		// 3. Convergence / agreement law: identical edits merge cleanly to themselves.
		if got, ok := Merge(base, left, left); !ok || got != left {
			t.Fatalf("Merge(base, left, left) = (%q, %v), want (%q, true)", got, ok, left)
		}

		// 4. Symmetry / commutativity of clean merges.
		lr, okLR := Merge(base, left, right)
		rl, okRL := Merge(base, right, left)
		if okLR != okRL {
			t.Fatalf("Merge asymmetry in conflict detection: LR=%v RL=%v\nbase=%q\nleft=%q\nright=%q", okLR, okRL, base, left, right)
		}
		if okLR && lr != rl {
			t.Fatalf("Merge not commutative on clean merge:\nLR=%q\nRL=%q\nbase=%q\nleft=%q\nright=%q", lr, rl, base, left, right)
		}
	})
}

func TestPBTDocMergeDisjointUniqueBlocksAlwaysSucceed(t *testing.T) {
	t.Parallel()
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(3, 8).Draw(t, "n")
		base := make([]string, n)
		for i := range n {
			base[i] = "UniqueBlock_" + string(rune('0'+i)) + "_body"
		}
		a := rapid.IntRange(0, n-1).Draw(t, "a")
		b := rapid.IntRange(0, n-1).Draw(t, "b")
		if a == b {
			b = (a + 1) % n
		}
		left := slices.Clone(base)
		right := slices.Clone(base)
		left[a] = "LeftEdited_" + string(rune('0'+a))
		right[b] = "RightEdited_" + string(rune('0'+b))

		want := slices.Clone(base)
		want[a] = left[a]
		want[b] = right[b]

		got, ok := Merge(strings.Join(base, "\n\n"), strings.Join(left, "\n\n"), strings.Join(right, "\n\n"))
		dist := a - b
		if dist < 0 {
			dist = -dist
		}
		if dist >= 2 {
			if !ok || got != strings.Join(want, "\n\n") {
				t.Fatalf("non-adjacent disjoint block merge failed (a=%d,b=%d): ok=%v got=%q want=%q", a, b, ok, got, strings.Join(want, "\n\n"))
			}
		} else if ok && got != strings.Join(want, "\n\n") {
			t.Fatalf("adjacent disjoint block merge corrupted output (a=%d,b=%d): got=%q want=%q", a, b, got, strings.Join(want, "\n\n"))
		}
	})
}

// TestDocMergeCrossLanguageParityVectors mirrors the deterministic test matrix in
// packages/editor/pbt_merge.test.ts so Go docmerge.Merge and TS editor.merge stay aligned.
func TestDocMergeCrossLanguageParityVectors(t *testing.T) {
	t.Parallel()
	vectors := []struct {
		name      string
		base      string
		current   string
		submitted string
		wantOK    bool
		want      string
	}{
		{
			name:      "disjoint_paragraphs",
			base:      "# Spec\n\nAlpha\n\nBeta\n\nGamma",
			current:   "# Spec\n\nAlpha edited\n\nBeta\n\nGamma",
			submitted: "# Spec\n\nAlpha\n\nBeta\n\nGamma edited",
			wantOK:    true,
			want:      "# Spec\n\nAlpha edited\n\nBeta\n\nGamma edited",
		},
		{
			name:      "convergent_same_edit",
			base:      "A\n\nB\n\nC",
			current:   "A\n\nB2\n\nC",
			submitted: "A\n\nB2\n\nC",
			wantOK:    true,
			want:      "A\n\nB2\n\nC",
		},
		{
			name:      "divergent_same_block_conflicts",
			base:      "A\n\nB\n\nC",
			current:   "A\n\nLeft\n\nC",
			submitted: "A\n\nRight\n\nC",
			wantOK:    false,
		},
		{
			name:      "insert_at_distinct_seams",
			base:      "One\n\nTwo\n\nThree",
			current:   "Intro\n\nOne\n\nTwo\n\nThree",
			submitted: "One\n\nTwo\n\nThree\n\nOutro",
			wantOK:    true,
			want:      "Intro\n\nOne\n\nTwo\n\nThree\n\nOutro",
		},
		{
			name:      "code_fence_and_table_disjoint",
			base:      "```go\nvar x = 1\n```\n\n| k | v |\n| - | - |\n| a | 1 |\n\nEnd",
			current:   "```go\nvar x = 2\n```\n\n| k | v |\n| - | - |\n| a | 1 |\n\nEnd",
			submitted: "```go\nvar x = 1\n```\n\n| k | v |\n| - | - |\n| a | 1 |\n\nEnd updated",
			wantOK:    true,
			want:      "```go\nvar x = 2\n```\n\n| k | v |\n| - | - |\n| a | 1 |\n\nEnd updated",
		},
	}
	for _, v := range vectors {
		got, ok := Merge(v.base, v.current, v.submitted)
		if ok != v.wantOK || (v.wantOK && got != v.want) {
			t.Errorf("%s: got (%q, %v), want (%q, %v)", v.name, got, ok, v.want, v.wantOK)
		}
	}
}
