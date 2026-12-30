// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"math"
	"slices"
	"testing"
)

func TestSlicePage(t *testing.T) {
	items := []int{10, 20, 30, 40, 50}

	tests := []struct {
		name     string
		offset   int
		limit    int
		expected []int
	}{
		{
			name:     "normal first page",
			offset:   0,
			limit:    2,
			expected: []int{10, 20},
		},
		{
			name:     "normal middle page",
			offset:   2,
			limit:    2,
			expected: []int{30, 40},
		},
		{
			name:     "limit exceeds remaining items",
			offset:   3,
			limit:    10,
			expected: []int{40, 50},
		},
		{
			name:     "limit zero returns all from offset",
			offset:   1,
			limit:    0,
			expected: []int{20, 30, 40, 50},
		},
		{
			name:     "limit negative returns all from offset",
			offset:   2,
			limit:    -1,
			expected: []int{30, 40, 50},
		},
		{
			name:     "offset negative clamped to zero",
			offset:   -5,
			limit:    2,
			expected: []int{10, 20},
		},
		{
			name:     "offset equal to len",
			offset:   5,
			limit:    2,
			expected: []int{},
		},
		{
			name:     "offset greater than len",
			offset:   10,
			limit:    2,
			expected: []int{},
		},
		{
			name:     "overflow offset plus MaxInt",
			offset:   1,
			limit:    math.MaxInt,
			expected: []int{20, 30, 40, 50},
		},
		{
			name:     "overflow large offset plus large limit",
			offset:   2,
			limit:    math.MaxInt - 1,
			expected: []int{30, 40, 50},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			result := slicePage(items, tc.offset, tc.limit)
			if !slices.Equal(result, tc.expected) {
				t.Errorf("slicePage(items, %d, %d) = %v, want %v", tc.offset, tc.limit, result, tc.expected)
			}
		})
	}
}

func TestSlicePageEmptySlice(t *testing.T) {
	var items []int
	res := slicePage(items, 0, 10)
	if len(res) != 0 {
		t.Errorf("expected empty result, got %v", res)
	}

	res = slicePage(items, 1, math.MaxInt)
	if len(res) != 0 {
		t.Errorf("expected empty result on overflow with empty slice, got %v", res)
	}
}

func TestSummarizeDiffStat(t *testing.T) {
	raw := "internal/engine/combine.go | 30 ++--\ninternal/engine/engine.go | 29 +++-\n 28 files changed, 1331 insertions(+), 123 deletions(-)"
	got := summarizeDiffStat(raw)
	want := "28 files changed, 1331 insertions(+), 123 deletions(-)"
	if got != want {
		t.Fatalf("summarizeDiffStat(multiline) = %q, want %q", got, want)
	}

	single := "internal/engine/combine.go | 30 ++-- 28 files changed, 1331 insertions(+), 123 deletions(-)"
	gotSingle := summarizeDiffStat(single)
	if gotSingle != want {
		t.Fatalf("summarizeDiffStat(singleline) = %q, want %q", gotSingle, want)
	}
}
