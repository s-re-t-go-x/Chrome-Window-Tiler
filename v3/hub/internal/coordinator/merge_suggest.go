package coordinator

import (
	"fmt"
	"sort"
	"strings"

	"chrome-window-tiler-hub/internal/model"
)

const mergeSizeTolPx = 16

// DetectMergeableZoneGroups is a pure, read-only geometric detector that finds clusters of
// same-display, same-size tile zones and recommends whether to merge with BreakByProfile.
func DetectMergeableZoneGroups(projections []model.ZoneProjection, winBorderComp bool) []model.MergeSuggestion {
	type candZone struct {
		proj      model.ZoneProjection
		w         int
		h         int
		gap       int
		firstRect model.Rect
		lastRect  model.Rect
	}

	byDisplay := make(map[int][]candZone)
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
		last := zp.Units[len(zp.Units)-1].TargetRect.Rect
		if first.Width < 200 || first.Height < 150 {
			continue
		}
		byDisplay[zp.DisplayIndex] = append(byDisplay[zp.DisplayIndex], candZone{
			proj:      zp,
			w:         first.Width,
			h:         first.Height,
			gap:       zp.Zone.Strategy.Tile.Gap,
			firstRect: first,
			lastRect:  last,
		})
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
				if cands[i].gap == cands[j].gap &&
					absInt(cands[i].w-cands[j].w) <= mergeSizeTolPx &&
					absInt(cands[i].h-cands[j].h) <= mergeSizeTolPx {
					union(i, j)
				}
			}
		}

		clusters := make(map[int][]candZone)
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
			sort.SliceStable(group, func(i, j int) bool {
				if absInt(group[i].firstRect.Top-group[j].firstRect.Top) > rowGroupTolPx {
					return group[i].firstRect.Top < group[j].firstRect.Top
				}
				if group[i].firstRect.Left != group[j].firstRect.Left {
					return group[i].firstRect.Left < group[j].firstRect.Left
				}
				return group[i].proj.Zone.ID < group[j].proj.Zone.ID
			})

			avgW, avgH, totalUnits := 0, 0, 0
			keys := make([]string, 0, len(group))
			names := make([]string, 0, len(group))
			for _, g := range group {
				avgW += g.w
				avgH += g.h
				totalUnits += len(g.proj.Units)
				keys = append(keys, g.proj.Zone.ID)
				names = append(names, g.proj.Zone.EffectiveName())
			}
			avgW /= len(group)
			avgH /= len(group)

			// Step 3: inspect adjacent transitions A -> B to infer whether profiles intentionally broke to a new row.
			stepX := max(40, avgW+group[0].gap-compX)
			stepY := max(40, avgH+group[0].gap-compY)
			wa := group[0].proj.WorkArea
			rightLimit := wa.Left + max(200, wa.Width) + edgeTolX

			intentionalRowBreaks := 0
			for i := 0; i < len(group)-1; i++ {
				a, b := group[i], group[i+1]
				dy := b.firstRect.Top - a.lastRect.Top
				onNextRow := dy >= stepY-rowGroupTolPx && dy <= stepY*2+rowGroupTolPx
				roomLeftOnRowA := a.lastRect.Left+stepX+avgW <= rightLimit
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
