package model

import (
	"fmt"
	"strings"
)

// Base62 alphabet strictly ordered by ASCII value ('0' < '9' < 'A' < 'Z' < 'a' < 'z')
// so standard Go string comparison (<) matches lexicographic rank order.
const rankAlphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

const (
	rankBase = len(rankAlphabet) // 62
	rankMid  = rankBase / 2      // 31 -> 'V'
)

// InheritedRank gives a carrier without an explicit rank a stable slot near the end
// of the rank space. The slot follows Profile UID and preset declaration order.
func InheritedRank(profileUID string, presetIndex int) string {
	var b strings.Builder
	b.WriteString("zz")
	for i := 0; i < len(profileUID); i++ {
		c := profileUID[i]
		b.WriteByte(rankAlphabet[1+(c>>4)])
		b.WriteByte(rankAlphabet[1+(c&15)])
	}
	fmt.Fprintf(&b, "0%020dV", presetIndex)
	return b.String()
}

func rankDigit(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'A' && c <= 'Z':
		return 10 + int(c-'A')
	case c >= 'a' && c <= 'z':
		return 36 + int(c-'a')
	default:
		return -1
	}
}

// IsValidRank reports whether s is a non-empty Base62 fractional rank that does not end with '0'.
func IsValidRank(s string) bool {
	if len(s) == 0 || s[len(s)-1] == rankAlphabet[0] {
		return false
	}
	for i := 0; i < len(s); i++ {
		if rankDigit(s[i]) < 0 {
			return false
		}
	}
	return true
}

// RankBefore returns a valid rank strictly less than next.
func RankBefore(next string) string {
	if !IsValidRank(next) {
		return string(rankAlphabet[rankMid])
	}
	var b strings.Builder
	for i := 0; i < len(next); i++ {
		d := rankDigit(next[i])
		if d == 0 {
			b.WriteByte(rankAlphabet[0])
			continue
		}
		if d > 1 {
			b.WriteByte(rankAlphabet[d/2])
			return b.String()
		}
		// d == 1: emit '0' then midpoint 'V' so result < next and never ends in '0'
		b.WriteByte(rankAlphabet[0])
		b.WriteByte(rankAlphabet[rankMid])
		return b.String()
	}
	return string(rankAlphabet[0]) + string(rankAlphabet[rankMid])
}

// RankAfter returns a valid rank strictly greater than prev while keeping keys short.
func RankAfter(prev string) string {
	if !IsValidRank(prev) {
		return string(rankAlphabet[rankMid])
	}
	var b strings.Builder
	for i := 0; i < len(prev); i++ {
		d := rankDigit(prev[i])
		if d < rankBase-1 {
			mid := (d + rankBase) / 2
			b.WriteByte(rankAlphabet[mid])
			return b.String()
		}
		b.WriteByte(rankAlphabet[rankBase-1])
	}
	b.WriteByte(rankAlphabet[rankMid])
	return b.String()
}

// RankBetween returns a valid Base62 rank strictly between prev and next.
// If prev is empty, returns RankBefore(next); if next is empty, returns RankAfter(prev);
// if both are empty, returns the midpoint "V".
func RankBetween(prev, next string) string {
	prevOK := IsValidRank(prev)
	nextOK := IsValidRank(next)

	switch {
	case !prevOK && !nextOK:
		return string(rankAlphabet[rankMid])
	case !prevOK:
		return RankBefore(next)
	case !nextOK:
		return RankAfter(prev)
	}

	if prev >= next {
		return RankAfter(prev)
	}

	var out strings.Builder
	for i := 0; ; i++ {
		a := 0
		if i < len(prev) {
			a = rankDigit(prev[i])
		}
		b := rankBase
		if i < len(next) {
			b = rankDigit(next[i])
		}

		if a == b {
			out.WriteByte(rankAlphabet[a])
			continue
		}
		if b-a > 1 {
			mid := (a + b) / 2
			out.WriteByte(rankAlphabet[mid])
			return out.String()
		}

		// b - a == 1: emit a (strictly less than next[i]), then beat prev[i+1:]
		out.WriteByte(rankAlphabet[a])
		for j := i + 1; ; j++ {
			aj := 0
			if j < len(prev) {
				aj = rankDigit(prev[j])
			}
			if aj < rankBase-1 {
				mid := (aj + rankBase) / 2
				out.WriteByte(rankAlphabet[mid])
				return out.String()
			}
			out.WriteByte(rankAlphabet[rankBase-1])
		}
	}
}

// InitialRanks generates n strictly increasing, evenly spaced Base62 ranks.
func InitialRanks(n int) []string {
	if n <= 0 {
		return nil
	}
	out := make([]string, n)
	if n <= 50 {
		// Spread cleanly across single-character digits [6..56] when small
		step := float64(50) / float64(n+1)
		prev := ""
		for i := 0; i < n; i++ {
			idx := 6 + int(float64(i+1)*step)
			if idx < 1 {
				idx = 1
			}
			if idx >= rankBase {
				idx = rankBase - 1
			}
			cand := string(rankAlphabet[idx])
			if prev != "" && cand <= prev {
				cand = RankAfter(prev)
			}
			out[i] = cand
			prev = cand
		}
		return out
	}

	// Recursive midpoint subdivision for larger lists
	var fill func(lo, hi int, left, right string)
	fill = func(lo, hi int, left, right string) {
		if lo > hi {
			return
		}
		mid := (lo + hi) / 2
		r := RankBetween(left, right)
		out[mid] = r
		fill(lo, mid-1, left, r)
		fill(mid+1, hi, r, right)
	}
	fill(0, n-1, "", "")
	return out
}

// RankForIndex maps a non-negative integer index to a deterministic, count-independent,
// strictly increasing Base62 fractional rank (e.g. for desktop layout capture across profiles).
func RankForIndex(idx int) string {
	if idx < 0 {
		idx = 0
	}
	const span = rankBase - 1 // 61 non-zero digits ('1'..'z')
	if idx < span*span {
		hi := idx/span + 1
		lo := idx%span + 1
		return string([]byte{rankAlphabet[hi], rankAlphabet[lo]})
	}
	// Fallback for very large indices: prefix 'z' + recursive base-61 encoding
	return "z" + RankForIndex(idx-span*span)
}
