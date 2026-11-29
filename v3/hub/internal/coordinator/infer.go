package coordinator

import (
	"math"
	"sort"

	"chrome-window-tiler-hub/internal/model"
)

type CapturedCarrier struct {
	CarrierID  string      `json:"carrierId"`
	Selected    bool        `json:"selected"`
	Bound       bool        `json:"bound"`
	WindowState string      `json:"windowState"`
	WindowID    int         `json:"windowId"`
	Bounds      *model.Rect `json:"bounds,omitempty"`
}

type CaptureBoundsPayload struct {
	ActivePresetID     string            `json:"activePresetId"`
	Carriers           []CapturedCarrier `json:"carriers"`
	UnboundWindowCount int               `json:"unboundWindowCount"`
}

type InferProfileResult struct {
	Changed            bool
	PlacementsPatch    map[string]model.HubCarrierMeta
	CapturedWindows    int
	ZoneCount          int
	UnboundWindowCount int
}

type sampledCarrier struct {
	CarrierID    string
	Bounds        model.Rect
	NormalizedMax bool
}

type inferredZone struct {
	Rule model.ZoneRule
	Keys []string
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func borderOffsets(winBorderComp bool) (edgeTolX, edgeTolY, compX, compY int) {
	if winBorderComp {
		return 7, 7, 14, 7
	}
	return 0, 0, 0, 0
}

func fullWorkAreaRect(wa model.Rect, winBorderComp bool) model.Rect {
	edgeTolX, _, compX, compY := borderOffsets(winBorderComp)
	return model.Rect{
		Left:   wa.Left - edgeTolX,
		Top:    wa.Top,
		Width:  max(200, wa.Width) + compX,
		Height: max(150, wa.Height) + compY,
	}
}

func rectsWithinTol(a, b model.Rect, tol int) bool {
	return absInt(a.Left-b.Left) <= tol &&
		absInt(a.Top-b.Top) <= tol &&
		absInt(a.Width-b.Width) <= tol &&
		absInt(a.Height-b.Height) <= tol
}

func rectL1Dist(a, b model.Rect) int {
	return absInt(a.Left-b.Left) + absInt(a.Top-b.Top) + absInt(a.Width-b.Width) + absInt(a.Height-b.Height)
}

func sortVisualReadingOrder(items []sampledCarrier) []sampledCarrier {
	if len(items) <= 1 {
		out := make([]sampledCarrier, len(items))
		copy(out, items)
		return out
	}

	tmp := make([]sampledCarrier, len(items))
	copy(tmp, items)
	sort.SliceStable(tmp, func(i, j int) bool {
		if tmp[i].Bounds.Top != tmp[j].Bounds.Top {
			return tmp[i].Bounds.Top < tmp[j].Bounds.Top
		}
		if tmp[i].Bounds.Left != tmp[j].Bounds.Left {
			return tmp[i].Bounds.Left < tmp[j].Bounds.Left
		}
		return tmp[i].CarrierID < tmp[j].CarrierID
	})

	out := make([]sampledCarrier, 0, len(tmp))
	rowStart := 0
	for rowStart < len(tmp) {
		rowTop := tmp[rowStart].Bounds.Top
		rowEnd := rowStart + 1
		for rowEnd < len(tmp) && tmp[rowEnd].Bounds.Top-rowTop <= rowGroupTolPx {
			rowEnd++
		}
		row := make([]sampledCarrier, rowEnd-rowStart)
		copy(row, tmp[rowStart:rowEnd])
		sort.SliceStable(row, func(i, j int) bool {
			if row[i].Bounds.Left != row[j].Bounds.Left {
				return row[i].Bounds.Left < row[j].Bounds.Left
			}
			if row[i].Bounds.Top != row[j].Bounds.Top {
				return row[i].Bounds.Top < row[j].Bounds.Top
			}
			return row[i].CarrierID < row[j].CarrierID
		})
		out = append(out, row...)
		rowStart = rowEnd
	}
	return out
}

func clusterBySize(ordered []sampledCarrier) [][]sampledCarrier {
	type sizeBucket struct {
		repW  int
		repH  int
		items []sampledCarrier
	}
	buckets := make([]sizeBucket, 0)
	for _, item := range ordered {
		hit := -1
		for i := range buckets {
			if absInt(buckets[i].repW-item.Bounds.Width) <= sizeClusterTolPx &&
				absInt(buckets[i].repH-item.Bounds.Height) <= sizeClusterTolPx {
				hit = i
				break
			}
		}
		if hit >= 0 {
			buckets[hit].items = append(buckets[hit].items, item)
		} else {
			buckets = append(buckets, sizeBucket{
				repW:  item.Bounds.Width,
				repH:  item.Bounds.Height,
				items: []sampledCarrier{item},
			})
		}
	}
	out := make([][]sampledCarrier, len(buckets))
	for i := range buckets {
		out[i] = buckets[i].items
	}
	return out
}

// matchWindowsToRects finds a one-to-one matching from each actual window to a distinct predicted rect
// within inferMatchTolPx on all 4 components, preferring minimum L1 distance edges.
func matchWindowsToRects(actual []sampledCarrier, predicted []model.Rect) ([]int, bool) {
	m := len(actual)
	k := len(predicted)
	if m == 0 {
		return nil, true
	}
	if k < m {
		return nil, false
	}

	type edge struct {
		idx  int
		dist int
	}
	adj := make([][]edge, m)
	for i := 0; i < m; i++ {
		for j := 0; j < k; j++ {
			if rectsWithinTol(actual[i].Bounds, predicted[j], inferMatchTolPx) {
				adj[i] = append(adj[i], edge{idx: j, dist: rectL1Dist(actual[i].Bounds, predicted[j])})
			}
		}
		if len(adj[i]) == 0 {
			return nil, false
		}
		sort.SliceStable(adj[i], func(a, b int) bool {
			if adj[i][a].dist != adj[i][b].dist {
				return adj[i][a].dist < adj[i][b].dist
			}
			return adj[i][a].idx < adj[i][b].idx
		})
	}

	matchPred := make([]int, k)
	for i := range matchPred {
		matchPred[i] = -1
	}

	var dfs func(u int, seen []bool) bool
	dfs = func(u int, seen []bool) bool {
		for _, e := range adj[u] {
			v := e.idx
			if seen[v] {
				continue
			}
			seen[v] = true
			if matchPred[v] == -1 || dfs(matchPred[v], seen) {
				matchPred[v] = u
				return true
			}
		}
		return false
	}

	for u := 0; u < m; u++ {
		seen := make([]bool, k)
		if !dfs(u, seen) {
			return nil, false
		}
	}

	assigned := make([]int, m)
	for v, u := range matchPred {
		if u >= 0 {
			assigned[u] = v
		}
	}
	return assigned, true
}

func layoutRectsToRects(in []model.LayoutRect) []model.Rect {
	out := make([]model.Rect, len(in))
	for i, lr := range in {
		out[i] = lr.Rect
	}
	return out
}

func anchorMatchesDisplay(a model.ZoneAnchor, dispIdx int, displays []model.DisplayInfo) bool {
	if a.Type == "monitorArea" && a.MonitorArea != nil {
		d, _, _ := ResolveDisplay(displays, a.MonitorArea.Display)
		return d == dispIdx
	}
	if a.Type == "fixedRect" && a.FixedRect != nil {
		d, _ := FindDisplayForBounds(*a.FixedRect, displays)
		return d == dispIdx
	}
	return false
}

func displayRefAt(displays []model.DisplayInfo, dispIdx int) model.DisplayRef {
	if dispIdx >= 0 && dispIdx < len(displays) {
		return model.DisplayRefFromInfo(displays[dispIdx], dispIdx)
	}
	return model.DisplayRefForIndex(dispIdx)
}

func verifyRuleAgainstBucket(rule model.ZoneRule, bucket []sampledCarrier, dispIdx int, displays []model.DisplayInfo, winBorderComp bool) ([]int, bool) {
	nr := model.NormalizeZoneRule(rule)
	if nr.Strategy.Type == "freeform" || nr.Anchor.Type == "followActive" {
		return nil, false
	}
	if !anchorMatchesDisplay(nr.Anchor, dispIdx, displays) {
		return nil, false
	}

	lz := model.LayoutZone{
		Anchor:   nr.Anchor,
		Strategy: nr.Strategy,
	}

	if nr.Strategy.Type == "grid" && nr.Strategy.Grid != nil {
		capacity := nr.Strategy.Grid.Cols * nr.Strategy.Grid.Rows
		if capacity < len(bucket) {
			return nil, false
		}
		allCellsUnits := make([]model.WindowUnit, capacity)
		rects, _, _, _ := ResolveZoneRects(lz, allCellsUnits, displays, winBorderComp, nil)
		return matchWindowsToRects(bucket, layoutRectsToRects(rects))
	}

	units := make([]model.WindowUnit, len(bucket))
	rects, _, _, _ := ResolveZoneRects(lz, units, displays, winBorderComp, nil)
	if nr.Strategy.Type == "cascade" {
		for _, r := range rects {
			if r.Overflowed {
				return nil, false
			}
		}
	}
	return matchWindowsToRects(bucket, layoutRectsToRects(rects))
}

func dedupRules(rules []model.ZoneRule) []model.ZoneRule {
	seen := make(map[string]bool, len(rules))
	out := make([]model.ZoneRule, 0, len(rules))
	for _, r := range rules {
		nr := model.NormalizeZoneRule(r)
		if nr.Strategy.Type == "freeform" || nr.Anchor.Type == "followActive" {
			continue
		}
		k := model.CanonicalZoneRuleString(nr)
		if !seen[k] {
			seen[k] = true
			out = append(out, nr)
		}
	}
	return out
}

func priorCandidatesForDisplay(profile model.LiveProfile, dispIdx int, displays []model.DisplayInfo, existingOnlineRules []model.ZoneRule) []model.ZoneRule {
	own := make([]model.ZoneRule, 0)
	preset := model.ActivePreset(profile.Workspace)
	for _, c := range preset.Carriers {
		hm, ok := c.GetHubMeta()
		if !ok || hm.Rule == nil {
			continue
		}
		nr := model.NormalizeZoneRule(*hm.Rule)
		if nr.Strategy.Type == "freeform" || nr.Anchor.Type == "followActive" {
			continue
		}
		if !anchorMatchesDisplay(nr.Anchor, dispIdx, displays) {
			continue
		}
		own = append(own, nr)
	}
	sort.SliceStable(own, func(i, j int) bool {
		return model.CompareZoneRules(own[i], own[j]) < 0
	})

	online := make([]model.ZoneRule, 0)
	for _, r := range existingOnlineRules {
		nr := model.NormalizeZoneRule(r)
		if nr.Strategy.Type == "grid" && nr.Anchor.Type == "monitorArea" && anchorMatchesDisplay(nr.Anchor, dispIdx, displays) {
			online = append(online, nr)
		}
	}

	combined := append(own, online...)
	return dedupRules(combined)
}

func allMatchFullWorkArea(bucket []sampledCarrier, wa model.Rect, winBorderComp bool) bool {
	target := fullWorkAreaRect(wa, winBorderComp)
	for _, c := range bucket {
		if !c.NormalizedMax && !rectsWithinTol(c.Bounds, target, inferMatchTolPx) {
			return false
		}
	}
	return len(bucket) > 0
}

func estimateGridGapList(ordered []sampledCarrier, visW, visH int) []int {
	estGap := 0
	found := false

	// Check same-row horizontal neighbor
	for i := 0; i < len(ordered)-1; i++ {
		a, b := ordered[i].Bounds, ordered[i+1].Bounds
		if absInt(a.Top-b.Top) <= rowGroupTolPx && b.Left > a.Left {
			estGap = (b.Left - a.Left) - visW
			found = true
			break
		}
	}
	// Fallback to same-column vertical neighbor
	if !found {
		for i := 0; i < len(ordered) && !found; i++ {
			for j := i + 1; j < len(ordered); j++ {
				a, b := ordered[i].Bounds, ordered[j].Bounds
				if absInt(a.Left-b.Left) <= rowGroupTolPx && b.Top > a.Top {
					estGap = (b.Top - a.Top) - visH
					found = true
					break
				}
			}
		}
	}

	estGap = clampInt(estGap, -20, 60)
	if absInt(estGap) <= 4 {
		estGap = 0
	}
	if estGap == 0 {
		return []int{0}
	}
	return []int{0, estGap}
}

func estimateTileGapList(ordered []sampledCarrier, compX, compY int) []int {
	if len(ordered) < 2 {
		return []int{0}
	}
	first := ordered[0].Bounds
	estGap := 0
	found := false

	// Nearest right neighbor on the same row
	bestDx := math.MaxInt32
	for i := 1; i < len(ordered); i++ {
		b := ordered[i].Bounds
		if absInt(b.Top-first.Top) <= rowGroupTolPx && b.Left > first.Left {
			dx := b.Left - first.Left
			if dx < bestDx {
				bestDx = dx
				estGap = dx - first.Width + compX
				found = true
			}
		}
	}
	// Fallback: nearest below neighbor in the same column
	if !found {
		bestDy := math.MaxInt32
		for i := 1; i < len(ordered); i++ {
			b := ordered[i].Bounds
			if absInt(b.Left-first.Left) <= rowGroupTolPx && b.Top > first.Top {
				dy := b.Top - first.Top
				if dy < bestDy {
					bestDy = dy
					estGap = dy - first.Height + compY
					found = true
				}
			}
		}
	}

	estGap = clampInt(estGap, -20, 60)
	if absInt(estGap) <= 4 {
		estGap = 0
	}
	if estGap == 0 {
		return []int{0}
	}
	return []int{0, estGap}
}

func tryInferBucketRule(
	bucket []sampledCarrier,
	dispIdx int,
	wa model.Rect,
	displays []model.DisplayInfo,
	winBorderComp bool,
	priorCands []model.ZoneRule,
) (model.ZoneRule, []int, bool) {
	// Step 3.0: Prior rules first (for m >= 1)
	for _, cand := range priorCands {
		if orders, ok := verifyRuleAgainstBucket(cand, bucket, dispIdx, displays, winBorderComp); ok {
			return cand, orders, true
		}
	}

	m := len(bucket)
	if m < 2 {
		return model.ZoneRule{}, nil, false
	}

	// Step 3.1: Stack
	if allMatchFullWorkArea(bucket, wa, winBorderComp) {
		cand := model.NormalizeZoneRule(model.ZoneRule{
			Anchor:   model.ZoneAnchor{Type: "monitorArea", MonitorArea: &model.MonitorAreaAnchor{Display: displayRefAt(displays, dispIdx), AreaPreset: "full"}},
			Strategy: model.ZoneStrategy{Type: "stack"},
		})
		if orders, ok := verifyRuleAgainstBucket(cand, bucket, dispIdx, displays, winBorderComp); ok {
			return cand, orders, true
		}
	}
	b0 := bucket[0].Bounds
	stackCand := model.NormalizeZoneRule(model.ZoneRule{
		Anchor:   model.ZoneAnchor{Type: "fixedRect", FixedRect: &b0},
		Strategy: model.ZoneStrategy{Type: "stack"},
	})
	if orders, ok := verifyRuleAgainstBucket(stackCand, bucket, dispIdx, displays, winBorderComp); ok {
		return stackCand, orders, true
	}

	// Step 3.2: Cascade
	diagSorted := make([]sampledCarrier, m)
	copy(diagSorted, bucket)
	sort.SliceStable(diagSorted, func(i, j int) bool {
		si := diagSorted[i].Bounds.Left + diagSorted[i].Bounds.Top
		sj := diagSorted[j].Bounds.Left + diagSorted[j].Bounds.Top
		if si != sj {
			return si < sj
		}
		return diagSorted[i].CarrierID < diagSorted[j].CarrierID
	})
	avgDx := float64(diagSorted[m-1].Bounds.Left-diagSorted[0].Bounds.Left) / float64(m-1)
	avgDy := float64(diagSorted[m-1].Bounds.Top-diagSorted[0].Bounds.Top) / float64(m-1)
	if avgDx >= 8 && avgDx <= 120 && avgDy >= 8 && avgDy <= 120 {
		type offsetPair struct{ x, y int }
		stepCands := []offsetPair{{cascadeStepPx, cascadeStepPx}}
		estX := clampInt(int(math.Round(avgDx)), 8, 120)
		estY := clampInt(int(math.Round(avgDy)), 8, 120)
		if estX != cascadeStepPx || estY != cascadeStepPx {
			stepCands = append(stepCands, offsetPair{estX, estY})
		}
		for _, sc := range stepCands {
			d0 := diagSorted[0].Bounds
			cand := model.NormalizeZoneRule(model.ZoneRule{
				Anchor:   model.ZoneAnchor{Type: "fixedRect", FixedRect: &d0},
				Strategy: model.ZoneStrategy{Type: "cascade", Cascade: &model.CascadeStrategy{OffsetX: sc.x, OffsetY: sc.y}},
			})
			if _, ok := verifyRuleAgainstBucket(cand, diagSorted, dispIdx, displays, winBorderComp); ok {
				// Recompute orders mapped back to original bucket order
				orders, ok2 := verifyRuleAgainstBucket(cand, bucket, dispIdx, displays, winBorderComp)
				if ok2 {
					return cand, orders, true
				}
			}
		}
	}

	_, _, compX, compY := borderOffsets(winBorderComp)

	// Step 3.3: Grid (supports partial row/column occupancy)
	sumW, sumH := 0, 0
	for _, c := range bucket {
		sumW += c.Bounds.Width
		sumH += c.Bounds.Height
	}
	avgW := sumW / m
	avgH := sumH / m
	visW := max(40, avgW-compX)
	visH := max(40, avgH-compY)
	gridGaps := estimateGridGapList(bucket, visW, visH)

	isDensePrefix := func(orders []int) bool {
		if len(orders) == 0 {
			return false
		}
		seen := make([]bool, len(orders))
		for _, o := range orders {
			if o < 0 || o >= len(orders) || seen[o] {
				return false
			}
			seen[o] = true
		}
		return true
	}

	var fallbackRule model.ZoneRule
	var fallbackOrders []int
	hasFallback := false

	for _, preset := range []string{"full", "leftHalf", "rightHalf"} {
		area := sliceMonitorArea(wa, preset)
		for _, gap := range gridGaps {
			denomW := max(40, visW+gap)
			denomH := max(40, visH+gap)
			cols := clampInt(int(math.Round(float64(area.Width+gap)/float64(denomW))), 1, 12)
			rows := clampInt(int(math.Round(float64(area.Height+gap)/float64(denomH))), 1, 12)
			if cols*rows < m || cols*rows < 2 {
				continue
			}
			cand := model.NormalizeZoneRule(model.ZoneRule{
				Anchor:   model.ZoneAnchor{Type: "monitorArea", MonitorArea: &model.MonitorAreaAnchor{Display: displayRefAt(displays, dispIdx), AreaPreset: preset}},
				Strategy: model.ZoneStrategy{Type: "grid", Grid: &model.GridStrategy{Cols: cols, Rows: rows, Gap: gap}},
			})
			if orders, ok := verifyRuleAgainstBucket(cand, bucket, dispIdx, displays, winBorderComp); ok {
				if isDensePrefix(orders) {
					return cand, orders, true
				}
				if !hasFallback {
					fallbackRule = cand
					fallbackOrders = orders
					hasFallback = true
				}
			}
		}
	}
	if hasFallback {
		return fallbackRule, fallbackOrders, true
	}

	// Step 3.4: Tile (fixedRect + tile)
	tileGaps := estimateTileGapList(bucket, compX, compY)
	for _, gap := range tileGaps {
		for _, wrapMode := range []string{"anchor", "screenLeft"} {
			tb0 := bucket[0].Bounds
			cand := model.NormalizeZoneRule(model.ZoneRule{
				Anchor:   model.ZoneAnchor{Type: "fixedRect", FixedRect: &tb0},
				Strategy: model.ZoneStrategy{Type: "tile", Tile: &model.TileStrategy{Gap: gap, WrapMode: wrapMode}},
			})
			if orders, ok := verifyRuleAgainstBucket(cand, bucket, dispIdx, displays, winBorderComp); ok {
				return cand, orders, true
			}
		}
	}

	return model.ZoneRule{}, nil, false
}

// InferProfileLayout infers duck-typed ZoneRules and CarrierPlacements from a profile's live desktop bounds.
func InferProfileLayout(
	profile model.LiveProfile,
	captured CaptureBoundsPayload,
	displays []model.DisplayInfo,
	winBorderComp bool,
	existingOnlineRules []model.ZoneRule,
) InferProfileResult {
	if len(displays) == 0 {
		displays = []model.DisplayInfo{{
			ID:       0,
			Label:    "主显示器",
			Bounds:   model.Rect{Left: 0, Top: 0, Width: 1920, Height: 1080},
			WorkArea: DefaultWorkArea,
			Primary:  true,
		}}
	}

	byDisplay := make(map[int][]sampledCarrier)
	unsampledSelected := make([]string, 0)
	totalSampled := 0

	for _, c := range captured.Carriers {
		if !c.Selected {
			continue
		}
		if !c.Bound || c.WindowState == "minimized" || c.WindowState == "fullscreen" || c.Bounds == nil || !model.IsValidBounds(c.Bounds) {
			unsampledSelected = append(unsampledSelected, c.CarrierID)
			continue
		}

		dispIdx, wa := FindDisplayForBounds(*c.Bounds, displays)
		bounds := *c.Bounds
		normalizedMax := false
		if c.WindowState == "maximized" {
			bounds = fullWorkAreaRect(wa, winBorderComp)
			normalizedMax = true
		}
		byDisplay[dispIdx] = append(byDisplay[dispIdx], sampledCarrier{
			CarrierID:    c.CarrierID,
			Bounds:        bounds,
			NormalizedMax: normalizedMax,
		})
		totalSampled++
	}

	if totalSampled == 0 {
		return InferProfileResult{
			Changed:            false,
			UnboundWindowCount: captured.UnboundWindowCount,
		}
	}

	dispIndices := make([]int, 0, len(byDisplay))
	for d := range byDisplay {
		dispIndices = append(dispIndices, d)
	}
	sort.Ints(dispIndices)

	patch := make(map[string]model.HubCarrierMeta, totalSampled+len(unsampledSelected))
	zones := make([]inferredZone, 0)

	for _, dispIdx := range dispIndices {
		_, wa := ResolveDisplayByIndex(displays, dispIdx)
		ordered := sortVisualReadingOrder(byDisplay[dispIdx])
		sizeBuckets := clusterBySize(ordered)
		priorCands := priorCandidatesForDisplay(profile, dispIdx, displays, existingOnlineRules)

		scatter := make([]sampledCarrier, 0)
		for _, bucket := range sizeBuckets {
			rule, orders, ok := tryInferBucketRule(bucket, dispIdx, wa, displays, winBorderComp, priorCands)
			if !ok {
				scatter = append(scatter, bucket...)
				continue
			}

			rCopy := rule
			keys := make([]string, len(bucket))
			for i, c := range bucket {
				keys[i] = c.CarrierID
				patch[c.CarrierID] = model.HubCarrierMeta{
					Rule: &rCopy,
					Rank: model.RankForIndex(orders[i]),
				}
			}
			zones = append(zones, inferredZone{Rule: rCopy, Keys: keys})
		}

		if len(scatter) == 0 {
			continue
		}
		scatter = sortVisualReadingOrder(scatter)

		if len(scatter) == 1 {
			c := scatter[0]
			var rule model.ZoneRule
			if c.NormalizedMax || rectsWithinTol(c.Bounds, fullWorkAreaRect(wa, winBorderComp), inferMatchTolPx) {
				rule = model.NormalizeZoneRule(model.ZoneRule{
					Anchor:   model.ZoneAnchor{Type: "monitorArea", MonitorArea: &model.MonitorAreaAnchor{Display: displayRefAt(displays, dispIdx), AreaPreset: "full"}},
					Strategy: model.ZoneStrategy{Type: "stack"},
				})
			} else {
				cb := c.Bounds
				rule = model.NormalizeZoneRule(model.ZoneRule{
					Anchor:   model.ZoneAnchor{Type: "fixedRect", FixedRect: &cb},
					Strategy: model.ZoneStrategy{Type: "tile", Tile: &model.TileStrategy{Gap: 0, WrapMode: "anchor"}},
				})
			}
			patch[c.CarrierID] = model.HubCarrierMeta{
				Rule: &rule,
				Rank: model.RankForIndex(0),
			}
			zones = append(zones, inferredZone{Rule: rule, Keys: []string{c.CarrierID}})
			continue
		}

		ffRule := model.NormalizeZoneRule(model.ZoneRule{
			Anchor:   model.ZoneAnchor{Type: "monitorArea", MonitorArea: &model.MonitorAreaAnchor{Display: displayRefAt(displays, dispIdx), AreaPreset: "full"}},
			Strategy: model.ZoneStrategy{Type: "freeform"},
		})
		keys := make([]string, len(scatter))
		for i, c := range scatter {
			keys[i] = c.CarrierID
			rel := model.Rect{
				Left:   c.Bounds.Left - wa.Left,
				Top:    c.Bounds.Top - wa.Top,
				Width:  c.Bounds.Width,
				Height: c.Bounds.Height,
			}
			patch[c.CarrierID] = model.HubCarrierMeta{
				Rule:         &ffRule,
				Rank:         model.RankForIndex(i),
				FreeformRect: &rel,
			}
		}
		zones = append(zones, inferredZone{Rule: ffRule, Keys: keys})
	}

	// Step 5: Unsampled selected carriers (unopened / minimized / fullscreen)
	if len(zones) == 1 && len(unsampledSelected) > 0 {
		only := zones[0]
		maxRank := ""
		for _, k := range only.Keys {
			if pl, ok := patch[k]; ok && model.IsValidRank(pl.Rank) && (maxRank == "" || pl.Rank > maxRank) {
				maxRank = pl.Rank
			}
		}
		rCopy := only.Rule
		curRank := maxRank
		for _, ck := range unsampledSelected {
			curRank = model.RankAfter(curRank)
			patch[ck] = model.HubCarrierMeta{
				Rule: &rCopy,
				Rank: curRank,
			}
		}
	}

	return InferProfileResult{
		Changed:            true,
		PlacementsPatch:    patch,
		CapturedWindows:    totalSampled,
		ZoneCount:          len(zones),
		UnboundWindowCount: captured.UnboundWindowCount,
	}
}
