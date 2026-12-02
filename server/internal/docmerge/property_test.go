package docmerge

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestDisjointReplacements(t *testing.T) {
	wrong, conflicts, total := 0, 0, 0
	for mask := range 243 {
		base := make([]string, 5)
		n := mask
		for i := range base {
			base[i] = string("abc"[n%3])
			n /= 3
		}
		for a := range base {
			for b := range base {
				if a == b {
					continue
				}
				left, right := slices.Clone(base), slices.Clone(base)
				left[a], right[b] = "Local", "Remote"
				result, ok := Merge(strings.Join(base, "\n\n"), strings.Join(left, "\n\n"), strings.Join(right, "\n\n"))
				left[b] = "Remote"
				total++
				if !ok {
					conflicts++
				} else if result != strings.Join(left, "\n\n") {
					wrong++
				}
			}
		}
	}
	t.Logf("total=%d wrong=%d conflicts=%d", total, wrong, conflicts)
	if wrong > 0 {
		t.Fail()
	}
}

func TestRepeatedDocumentBudget(t *testing.T) {
	for _, n := range []int{4000, 8000, 95324} {
		middle := "\n\n" + strings.Repeat("- [ ] Confirmed\n\n---\n\n", n)
		start := time.Now()
		result, ok := Merge("Alpha"+middle+"Omega", "A"+middle+"Omega", "Alpha"+middle+"Z")
		elapsed := time.Since(start)
		t.Logf("bytes=%d elapsed=%v", len(middle)+10, elapsed)
		if !ok || result != "A"+middle+"Z" || elapsed > 3*time.Second {
			t.FailNow()
		}
	}
}
func TestUnmatchedWindowBudget(t *testing.T) {
	base, left, right := make([]string, 4200), make([]string, 4200), make([]string, 4200)
	for i := range base {
		base[i] = strconv.Itoa(i)
		left[i], right[i] = base[i], base[i]
		if i%2 == 0 {
			left[i] = "left"
		} else {
			right[i] = "right"
		}
	}
	if _, ok := Merge(strings.Join(base, "\n\n"), strings.Join(left, "\n\n"), strings.Join(right, "\n\n")); ok {
		t.Fatal("accepted over-budget window")
	}
}
