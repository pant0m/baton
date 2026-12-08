package service_test

import (
	"math"
	"testing"

	"baton/server/internal/service"
)

func TestBetween(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name          string
		before, after *float64
		want          float64
		ok            bool
	}{
		{"empty", nil, nil, 0, true},
		{"top", nil, new(512.0), -512, true},
		{"bottom", new(-512.0), nil, 512, true},
		{"middle", new(0.0), new(1024.0), 512, true},
		{"equal", new(1.0), new(1.0), 0, false},
		{"too close", new(0.0), new(1e-7), 0, false},
		{"gap at threshold", new(0.0), new(1e-6), 5e-7, true},
		{"reversed", new(10.0), new(0.0), 0, false},
		{"midpoint rounds to an end", new(1e20), new(math.Nextafter(1e20, math.Inf(1))), 0, false},
		{"top rounds to same position", nil, new(-math.MaxFloat64), 0, false},
		{"bottom rounds to same position", new(math.MaxFloat64), nil, 0, false},
		{"wide range", new(-math.MaxFloat64), new(math.MaxFloat64), 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := service.Between(tc.before, tc.after)
			if ok != tc.ok || (ok && got != tc.want) {
				t.Errorf("Between = (%g, %t), want (%g, %t)", got, ok, tc.want, tc.ok)
			}
		})
	}
}
