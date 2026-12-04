package coordinator

import (
	"fmt"
	"sort"
	"strings"

	"chrome-window-tiler-hub/internal/model"
)

const mergeSizeTolPx = 16

// SortMergeZones orders nonempty projections by their first window.
func SortMergeZones(zones []model.ZoneProjection) {
	sortReadingOrder(zones, func(z *model.ZoneProjection) (model.Rect, string) {
		return z.Units[0].TargetRect.Rect, z.Zone.ID
	})
}

// DetectMergeableZoneGroups is a pure, read-only geometric detector that finds clusters of
// same-display, same-size tile zones and recommends whether to merge with BreakByProfile.
func DetectMergeableZoneGroups(projections []model.ZoneProjection, winBorderComp bool) []model.MergeSuggestion {
	byDisplay := make(map[int][]model.ZoneProjection)
	for _, zp := range projections {
		if len(zp.Units) == 0 || strings.HasPrefix(zp.Zone.ID, "draft-") {
			continue
		}
		if zp.Zone.Strategy.Type != "tile" || zp.Zone.Strategy.Tile == nil {
			continue
		}
		// Skip zones that the user deliberately named differently from unnamed/other zones.
		if strings.TrimSpace(zp.Zone.Name) != "" {
			continue
		}
		first := zp.Units[0].TargetRect.Rect
		if first.Width < 200 || first.Height < 150 {
			continue
		}
		byDisplay[zp.DisplayIndex] = append(byDisplay[zp.DisplayIndex], zp)
	}

	dispIndices := make([]int, 0, len(byDisplay))
	for d := range byDisplay {
		dispIndices = append(dispIndices, d)
	}
	sort.Ints(dispIndices)

	compX, compY, edgeTolX := 0, 0, 0
	if winBorderComp {
		compX, compY, edgeTolX = 14, 7, 7
	}

	suggestions := make([]model.MergeSuggestion, 0)
	for _, dispIdx := range dispIndices {
		cands := byDisplay[dispIdx]
		n := len(cands)
		if n < 2 {
			continue
		}

		// Union-Find clustering by window (W, H) within mergeSizeTolPx and identical Gap.
		parent := make([]int, n)
		for i := range parent {
			parent[i] = i
		}
		var find func(int) int
		find = func(x int) int {
			if parent[x] != x {
				parent[x] = find(parent[x])
			}
			return parent[x]
		}
		union := func(a, b int) {
			ra, rb := find(a), find(b)
			if ra != rb {
				if ra < rb {
					parent[rb] = ra
				} else {
					parent[ra] = rb
				}
			}
		}

		for i := 0; i < n; i++ {
			for j := i + 1; j < n; j++ {
				a, b := cands[i].Units[0].TargetRect, cands[j].Units[0].TargetRect
				if cands[i].Zone.Strategy.Tile.Gap == cands[j].Zone.Strategy.Tile.Gap &&
					absInt(a.Width-b.Width) <= mergeSizeTolPx &&
					absInt(a.Height-b.Height) <= mergeSizeTolPx {
					union(i, j)
				}
			}
		}

		clusters := make(map[int][]model.ZoneProjection)
		for i := 0; i < n; i++ {
			root := find(i)
			clusters[root] = append(clusters[root], cands[i])
		}

		roots := make([]int, 0, len(clusters))
		for r := range clusters {
			if len(clusters[r]) >= 2 {
				roots = append(roots, r)
			}
		}
		sort.Ints(roots)

		for _, r := range roots {
			group := clusters[r]
			SortMergeZones(group)

			avgW, avgH, totalUnits := 0, 0, 0
			keys := make([]string, 0, len(group))
			names := make([]string, 0, len(group))
			for _, g := range group {
				avgW += g.Units[0].TargetRect.Width
				avgH += g.Units[0].TargetRect.Height
				totalUnits += len(g.Units)
				keys = append(keys, g.Zone.ID)
				names = append(names, g.Zone.EffectiveName())
			}
			avgW /= len(group)
			avgH /= len(group)

			// Step 3: inspect adjacent transitions A -> B to infer whether profiles intentionally broke to a new row.
			stepX := max(40, avgW+group[0].Zone.Strategy.Tile.Gap-compX)
			stepY := max(40, avgH+group[0].Zone.Strategy.Tile.Gap-compY)
			wa := group[0].WorkArea
			rightLimit := wa.Left + max(200, wa.Width) + edgeTolX

			intentionalRowBreaks := 0
			for i := 0; i < len(group)-1; i++ {
				a, b := group[i], group[i+1]
				last := a.Units[len(a.Units)-1].TargetRect
				dy := b.Units[0].TargetRect.Top - last.Top
				onNextRow := dy >= stepY-rowGroupTolPx && dy <= stepY*2+rowGroupTolPx
				roomLeftOnRowA := last.Left+stepX+avgW <= rightLimit
				if onNextRow && roomLeftOnRowA {
					intentionalRowBreaks++
				}
			}

			recBreak := intentionalRowBreaks > 0
			reason := fmt.Sprintf("发现 %d 个同尺寸平铺区（约 %d×%d），建议合并为连续平铺", len(group), avgW, avgH)
			if recBreak {
				reason = fmt.Sprintf("发现 %d 个同尺寸平铺区（约 %d×%d）且分属不同行，建议合并并开启「按账号换行」", len(group), avgW, avgH)
			}

			suggestions = append(suggestions, model.MergeSuggestion{
				ID:                        fmt.Sprintf("ms-%d-%s", dispIdx, strings.Join(keys, "+")),
				DisplayIndex:              dispIdx,
				ZoneKeys:                  keys,
				ZoneNames:                 names,
				UnitCount:                 totalUnits,
				TileWidth:                 avgW,
				TileHeight:                avgH,
				RecommendedBreakByProfile: recBreak,
				Reason:                    reason,
			})
		}
	}

	return suggestions
}
