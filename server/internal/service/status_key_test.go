package service_test

import (
	"slices"
	"strings"
	"testing"

	"baton/server/internal/service"
)

func TestDeriveStatusKey(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		taken []string
		want  string
	}{
		{name: "QA Review", want: "qa_review"},
		{name: "  Ready!! ", want: "ready"},
		{name: "测试", want: ""},
		{name: "QA Review", taken: []string{"qa_review"}, want: "qa_review_2"},
		{name: "QA Review", taken: []string{"qa_review", "qa_review_2"}, want: "qa_review_3"},
		{name: strings.Repeat("a", 40), want: strings.Repeat("a", 32)},
		{name: strings.Repeat("a", 31) + " " + strings.Repeat("b", 8), want: strings.Repeat("a", 31)},
	} {
		got := service.DeriveStatusKey(tc.name, func(key string) bool { return slices.Contains(tc.taken, key) })
		if got != tc.want {
			t.Errorf("DeriveStatusKey(%q, taken=%v) = %q, want %q", tc.name, tc.taken, got, tc.want)
		}
	}
}
