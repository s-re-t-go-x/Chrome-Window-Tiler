package model

import "testing"

func TestFractionalIndexingInvariants(t *testing.T) {
	// 1. Empty bounds
	mid := RankBetween("", "")
	if !IsValidRank(mid) {
		t.Fatalf("expected valid midpoint rank, got %q", mid)
	}

	// 2. Repeated head insertions
	cur := mid
	for i := 0; i < 200; i++ {
		prev := RankBefore(cur)
		if !IsValidRank(prev) || prev >= cur {
			t.Fatalf("head insert %d failed: prev=%q cur=%q", i, prev, cur)
		}
		cur = prev
	}

	// 3. Repeated tail insertions
	cur = mid
	for i := 0; i < 200; i++ {
		next := RankAfter(cur)
		if !IsValidRank(next) || next <= cur {
			t.Fatalf("tail insert %d failed: cur=%q next=%q", i, cur, next)
		}
		cur = next
	}

	// 4. Repeated midpoint squeezing between adjacent characters
	left, right := "a", "b"
	for i := 0; i < 200; i++ {
		m := RankBetween(left, right)
		if !IsValidRank(m) || !(left < m && m < right) {
			t.Fatalf("squeeze %d failed: left=%q m=%q right=%q", i, left, m, right)
		}
		if i%2 == 0 {
			left = m
		} else {
			right = m
		}
	}

	// 5. Tricky adjacent prefixes ("a" vs "a1", "az" vs "b")
	for _, pair := range [][2]string{{"a", "a1"}, {"az", "b"}, {"0V", "1"}, {"a0V", "a1"}} {
		m := RankBetween(pair[0], pair[1])
		if !IsValidRank(m) || !(pair[0] < m && m < pair[1]) {
			t.Fatalf("between(%q, %q) = %q violated strict order", pair[0], pair[1], m)
		}
	}

	// 6. InitialRanks for both small and large N
	for _, n := range []int{1, 5, 20, 50, 120} {
		ranks := InitialRanks(n)
		if len(ranks) != n {
			t.Fatalf("InitialRanks(%d) len=%d", n, len(ranks))
		}
		for i, r := range ranks {
			if !IsValidRank(r) {
				t.Fatalf("InitialRanks(%d)[%d]=%q invalid", n, i, r)
			}
			if i > 0 && ranks[i-1] >= r {
				t.Fatalf("InitialRanks(%d) not strictly increasing at %d: %q >= %q", n, i, ranks[i-1], r)
			}
		}
	}
}
