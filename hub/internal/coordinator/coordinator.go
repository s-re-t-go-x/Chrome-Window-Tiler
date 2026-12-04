package coordinator

import (
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"chrome-window-tiler-hub/internal/model"
)

const (
	cascadeStepPx    = 28
	zoneEquivTolPx   = model.ZoneEquivTolPx // 8
	sizeClusterTolPx = 12
	rowGroupTolPx    = 16
	inferMatchTolPx  = 16
)

var DefaultWorkArea = model.Rect{Left: 0, Top: 0, Width: 1920, Height: 1040}

type ZOrderTarget struct {
	ProfileUID string
	CarrierID  string
}

type PlanResult struct {
	ZoneProjections       []model.ZoneProjection
	UnassignedUnits       []model.WindowUnit
	RectsByProfile        map[string]map[string]model.LayoutRect // [profileUid][carrierKey] -> LayoutRect
	PlannedRectByUnit     map[string]model.LayoutRect            // [unitID] -> current planned LayoutRect
	ZOrderByZone          map[string][]ZOrderTarget              // back-to-front focus list for cascade/stack
	PreviewTilesByDisplay map[string][]model.PreviewTile
	MergeSuggestions      []model.MergeSuggestion
	TotalAligned          int
	OverflowCount         int
}

func labelForURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err == nil && u.Host != "" {
		return u.Host
	}
	return raw
}

func FindDisplayForBounds(bounds model.Rect, displays []model.DisplayInfo) (int, model.Rect) {
	if len(displays) == 0 {
		return 0, DefaultWorkArea
	}

	bWidth := max(1, bounds.Width)
	bHeight := max(1, bounds.Height)
	cx := bounds.Left + bWidth/2
	cy := bounds.Top + bHeight/2

	for idx, d := range displays {
		area := d.Bounds
		if area.Width <= 0 || area.Height <= 0 {
			area = d.WorkArea
		}
		if cx >= area.Left && cx < area.Left+area.Width && cy >= area.Top && cy < area.Top+area.Height {
			wa := d.WorkArea
			if wa.Width <= 0 || wa.Height <= 0 {
				wa = area
			}
			return idx, wa
		}
	}

	bestIdx := -1
	bestArea := -1
	for idx, d := range displays {
		area := d.Bounds
		if area.Width <= 0 || area.Height <= 0 {
			area = d.WorkArea
		}
		ix := max(0, min(bounds.Left+bWidth, area.Left+area.Width)-max(bounds.Left, area.Left))
		iy := max(0, min(bounds.Top+bHeight, area.Top+area.Height)-max(bounds.Top, area.Top))
		if intersect := ix * iy; intersect > bestArea {
			bestArea = intersect
			bestIdx = idx
		}
	}

	if bestIdx >= 0 && bestArea > 0 {
		wa := displays[bestIdx].WorkArea
		if wa.Width <= 0 || wa.Height <= 0 {
			wa = displays[bestIdx].Bounds
		}
		return bestIdx, wa
	}

	for idx, d := range displays {
		if d.Primary {
			return idx, d.WorkArea
		}
	}
	return 0, displays[0].WorkArea
}

func displayWorkArea(d model.DisplayInfo) model.Rect {
	if d.WorkArea.Width >= 200 && d.WorkArea.Height >= 150 {
		return d.WorkArea
	}
	if d.Bounds.Width >= 200 && d.Bounds.Height >= 150 {
		return d.Bounds
	}
	return DefaultWorkArea
}

func ResolveDisplayByIndex(displays []model.DisplayInfo, displayIndex int) (int, model.Rect) {
	if len(displays) == 0 {
		return 0, DefaultWorkArea
	}
	if displayIndex >= 0 && displayIndex < len(displays) {
		return displayIndex, displayWorkArea(displays[displayIndex])
	}
	for idx, d := range displays {
		if d.Primary {
			return idx, displayWorkArea(d)
		}
	}
	return 0, displayWorkArea(displays[0])
}

func stripDisplaySizeSuffix(label string) string {
	s := strings.TrimSpace(label)
	idx := strings.LastIndex(s, " (")
	if idx <= 0 || !strings.HasSuffix(s, ")") {
		return s
	}
	inner := s[idx+2 : len(s)-1]
	sep := strings.IndexAny(inner, "×x")
	if sep <= 0 {
		return s
	}
	sepLen := 1
	if strings.HasPrefix(inner[sep:], "×") {
		sepLen = len("×")
	}
	w, err1 := strconv.Atoi(inner[:sep])
	h, err2 := strconv.Atoi(inner[sep+sepLen:])
	if err1 == nil && err2 == nil && w > 0 && h > 0 {
		return strings.TrimSpace(s[:idx])
	}
	return s
}

// ResolveDisplay matches a stable DisplayRef against live displays using 3-tier priority:
// 1. Primary flag -> 2. Label + logical dimensions -> 3. FallbackIndex (or primary fallback with missing=true).
func ResolveDisplay(displays []model.DisplayInfo, ref model.DisplayRef) (int, model.Rect, bool) {
	if len(displays) == 0 {
		return 0, DefaultWorkArea, false
	}
	nr := model.NormalizeDisplayRef(ref)

	// Priority 1: Primary display
	if nr.Primary {
		for idx, d := range displays {
			if d.Primary {
				return idx, displayWorkArea(d), false
			}
		}
	}

	// Priority 2: Label + logical (Width, Height) match
	if nr.Label != "" {
		nrBase := stripDisplaySizeSuffix(nr.Label)
		bestIdx, bestScore := -1, 0
		for idx, d := range displays {
			label := strings.TrimSpace(d.Label)
			if stripDisplaySizeSuffix(label) != nrBase {
				continue
			}
			wa := displayWorkArea(d)
			score := 0
			switch {
			case nr.Width == 0 || nr.Height == 0,
				wa.Width == nr.Width && wa.Height == nr.Height,
				d.Bounds.Width == nr.Width && d.Bounds.Height == nr.Height:
				score = 3
			case wa.Width == nr.Width && absInt(wa.Height-nr.Height) <= 120,
				d.Bounds.Width == nr.Width && absInt(d.Bounds.Height-nr.Height) <= 120:
				score = 1
			default:
				continue
			}
			if label == nr.Label {
				score++ // Prefer the full fingerprint's work-area suffix when bounds are identical.
			}
			if score > bestScore || (score == bestScore && idx == nr.FallbackIndex) {
				bestIdx, bestScore = idx, score
			}
		}
		if bestIdx >= 0 {
			return bestIdx, displayWorkArea(displays[bestIdx]), false
		}
		// Fingerprint had an explicit label that is no longer connected -> fallback with missing=true
		if nr.FallbackIndex >= 0 && nr.FallbackIndex < len(displays) {
			return nr.FallbackIndex, displayWorkArea(displays[nr.FallbackIndex]), true
		}
		idx, wa := ResolveDisplayByIndex(displays, -1)
		return idx, wa, true
	}

	// Priority 3: FallbackIndex
	if nr.FallbackIndex >= 0 && nr.FallbackIndex < len(displays) {
		return nr.FallbackIndex, displayWorkArea(displays[nr.FallbackIndex]), false
	}
	idx, wa := ResolveDisplayByIndex(displays, -1)
	return idx, wa, true
}

// DeriveZoneKeyForDisplays resolves live display references to a canonical index before hashing,
// so equivalent rules targeting the same physical monitor merge cleanly across display ref variants.
func DeriveZoneKeyForDisplays(rule model.ZoneRule, displays []model.DisplayInfo) string {
	nr := model.NormalizeZoneRule(rule)
	if nr.Anchor.Type == "monitorArea" && nr.Anchor.MonitorArea != nil && len(displays) > 0 {
		dispIdx, _, missing := ResolveDisplay(displays, nr.Anchor.MonitorArea.Display)
		if !missing {
			nr.Anchor.MonitorArea.Display = model.DisplayRefForIndex(dispIdx)
		}
	}
	return model.DeriveZoneKey(nr)
}

func resolveFollowAnchor(profiles []model.LiveProfile) *model.Rect {
	var best *model.LiveProfile
	for i := range profiles {
		p := &profiles[i]
		if p.Paused || p.ActiveWindowBounds == nil || !model.IsValidBounds(p.ActiveWindowBounds) {
			continue
		}
		if best == nil || p.LastFocusedAt > best.LastFocusedAt {
			best = p
		}
	}
	if best == nil {
		return nil
	}
	cp := *best.ActiveWindowBounds
	return &cp
}

type zoneBucket struct {
	key        string
	rep        model.ZoneRule
	units      []model.WindowUnit
	dispIdx    int
	visualTop  int
	visualLeft int
}

func cloneRectPtr(r *model.Rect) *model.Rect {
	if r == nil {
		return nil
	}
	cp := *r
	return &cp
}

func anchorVisualPos(rule model.ZoneRule, displays []model.DisplayInfo) (dispIdx, top, left int) {
	switch rule.Anchor.Type {
	case "fixedRect":
		if rule.Anchor.FixedRect != nil {
			dispIdx, _ = FindDisplayForBounds(*rule.Anchor.FixedRect, displays)
			return dispIdx, rule.Anchor.FixedRect.Top, rule.Anchor.FixedRect.Left
		}
		return 0, 0, 0
	case "followActive":
		dispIdx, wa := ResolveDisplayByIndex(displays, 0)
		return dispIdx, wa.Top, wa.Left
	default: // "monitorArea"
		var ref model.DisplayRef
		preset := "full"
		if rule.Anchor.MonitorArea != nil {
			ref = rule.Anchor.MonitorArea.Display
			preset = rule.Anchor.MonitorArea.AreaPreset
		}
		dispIdx, wa, _ := ResolveDisplay(displays, ref)
		area := sliceMonitorArea(wa, preset)
		return dispIdx, area.Top, area.Left
	}
}

// CompareWindowUnits sorts by effective rank, with deterministic ties for duplicates.
func CompareWindowUnits(a, b model.WindowUnit) int {
	if a.SortRank != b.SortRank {
		return strings.Compare(a.SortRank, b.SortRank)
	}
	if a.ProfileUID != b.ProfileUID {
		return strings.Compare(a.ProfileUID, b.ProfileUID)
	}
	return strings.Compare(a.CarrierID, b.CarrierID)
}

func ProjectWindowUnits(profiles []model.LiveProfile, draftZones []model.LayoutZone, displays []model.DisplayInfo) ([]model.ZoneProjection, []model.WindowUnit) {
	if len(displays) == 0 {
		displays = []model.DisplayInfo{{
			ID:       0,
			Label:    "主显示器",
			Bounds:   model.Rect{Left: 0, Top: 0, Width: 1920, Height: 1080},
			WorkArea: DefaultWorkArea,
			Primary:  true,
		}}
	}

	// O(N) strict hash bucketing keyed directly by CanonicalZoneKey (no transitivity hacks or -2 suffixes needed).
	bucketMap := make(map[string]*zoneBucket)
	unassigned := make([]model.WindowUnit, 0)

	for _, p := range profiles {
		if p.Paused {
			continue
		}
		preset := model.ActivePreset(p.Workspace)
		defaultRule := preset.DefaultRule
		if defaultRule.Anchor.Type == "" && defaultRule.Strategy.Type == "" {
			defaultRule = model.DefaultPresetRule()
		} else {
			defaultRule = model.NormalizeZoneRule(defaultRule)
		}

		tabSet := make(map[int]bool, len(p.LiveTabIDs))
		for _, id := range p.LiveTabIDs {
			tabSet[id] = true
		}

		for idx, c := range preset.Carriers {
			if len(c.Tabs) == 0 {
				continue
			}
			bound := false
			firstTabID := 0
			for _, tab := range c.Tabs {
				if b, ok := p.Bindings[tab.ID]; ok && b.TabID > 0 && tabSet[b.TabID] {
					bound = true
					if firstTabID == 0 {
						firstTabID = b.TabID
					}
				}
			}

			title := strings.TrimSpace(c.Name)
			if title == "" {
				if len(c.Tabs) == 1 {
					title = strings.TrimSpace(c.Tabs[0].Name)
					if title == "" {
						title = labelForURL(c.Tabs[0].URL)
					}
				}
				if title == "" {
					title = fmt.Sprintf("窗口 %d", idx+1)
				}
			}
			var sub string
			if len(c.Tabs) == 1 {
				sub = strings.TrimSpace(c.Tabs[0].URL)
				if sub == "" {
					sub = "空白页"
				}
			} else {
				names := make([]string, 0, len(c.Tabs))
				for _, tab := range c.Tabs {
					if n := strings.TrimSpace(tab.Name); n != "" {
						names = append(names, n)
					}
				}
				sub = strings.Join(names, " · ")
			}

			unit := model.WindowUnit{
				ID:           p.UID + "::" + c.ID,
				ProfileUID:   p.UID,
				ProfileAlias: p.Alias,
				ProfileColor: p.Color,
				CarrierID:    c.ID,
				Title:        title,
				Sub:          sub,
				TabCount:     len(c.Tabs),
				Bound:        bound,
				FirstTabID:   firstTabID,
				Selected:     c.Selected,
			}

			hm, hasHM := c.GetHubMeta()
			if hasHM && hm.FreeformRect != nil && model.IsValidBounds(hm.FreeformRect) {
				unit.FreeformRect = cloneRectPtr(hm.FreeformRect)
			}

			if !c.Selected {
				unit.ZoneID = "none"
				unassigned = append(unassigned, unit)
				continue
			}

			rule := defaultRule
			rank := ""
			if hasHM {
				if hm.Rule != nil {
					rule = model.NormalizeZoneRule(*hm.Rule)
					unit.HasRuleOverride = true
				}
				if model.IsValidRank(hm.Rank) {
					rank = hm.Rank
				}
			}
			if rule.Strategy.Type != "freeform" {
				unit.FreeformRect = nil
			}
			zoneKey := DeriveZoneKeyForDisplays(rule, displays)
			unit.ZoneID = zoneKey
			unit.Rank = rank
			unit.SortRank = rank
			if unit.SortRank == "" {
				unit.SortRank = model.InheritedRank(p.UID, idx)
			}

			b, exists := bucketMap[zoneKey]
			if !exists {
				repRule := rule
				if repRule.Anchor.Type == "monitorArea" && repRule.Anchor.MonitorArea != nil {
					if dispIdx, _, missing := ResolveDisplay(displays, repRule.Anchor.MonitorArea.Display); !missing && dispIdx >= 0 && dispIdx < len(displays) {
						repRule.Anchor.MonitorArea.Display = model.DisplayRefFromInfo(displays[dispIdx], dispIdx)
					}
				}
				b = &zoneBucket{
					key:   zoneKey,
					rep:   repRule,
					units: make([]model.WindowUnit, 0, 4),
				}
				bucketMap[zoneKey] = b
			}
			b.units = append(b.units, unit)
		}
	}

	buckets := make([]*zoneBucket, 0, len(bucketMap))
	for _, b := range bucketMap {
		b.dispIdx, b.visualTop, b.visualLeft = anchorVisualPos(b.rep, displays)
		buckets = append(buckets, b)
	}

	// Deterministic visual bucket sort
	sort.SliceStable(buckets, func(i, j int) bool {
		if buckets[i].dispIdx != buckets[j].dispIdx {
			return buckets[i].dispIdx < buckets[j].dispIdx
		}
		if buckets[i].visualTop != buckets[j].visualTop {
			return buckets[i].visualTop < buckets[j].visualTop
		}
		if buckets[i].visualLeft != buckets[j].visualLeft {
			return buckets[i].visualLeft < buckets[j].visualLeft
		}
		if buckets[i].rep.Name != buckets[j].rep.Name {
			return buckets[i].rep.Name < buckets[j].rep.Name
		}
		return model.CanonicalZoneRuleString(buckets[i].rep) < model.CanonicalZoneRuleString(buckets[j].rep)
	})

	projections := make([]model.ZoneProjection, 0, len(buckets)+len(draftZones))
	for _, b := range buckets {
		sort.SliceStable(b.units, func(i, j int) bool {
			return CompareWindowUnits(b.units[i], b.units[j]) < 0
		})
		projections = append(projections, model.ZoneProjection{
			Zone: model.LayoutZone{
				ID:          b.key,
				Name:        b.rep.Name,
				DisplayName: model.DefaultDisplayNameForRule(b.rep),
				Anchor:      b.rep.Anchor,
				Strategy:    b.rep.Strategy,
			},
			Units: b.units,
		})
	}

	for _, dz := range draftZones {
		nr := model.NormalizeZoneRule(dz.Rule())
		projections = append(projections, model.ZoneProjection{
			Zone: model.LayoutZone{
				ID:          dz.ID,
				Name:        nr.Name,
				DisplayName: model.DefaultDisplayNameForRule(nr),
				Anchor:      nr.Anchor,
				Strategy:    nr.Strategy,
			},
			Units: []model.WindowUnit{},
		})
	}

	sort.SliceStable(unassigned, func(i, j int) bool {
		if unassigned[i].ProfileUID != unassigned[j].ProfileUID {
			return unassigned[i].ProfileUID < unassigned[j].ProfileUID
		}
		return unassigned[i].CarrierID < unassigned[j].CarrierID
	})

	return projections, unassigned
}

func ComputeGridPositions(bounds model.Rect, cols, rows, count, gap int, winBorderComp bool) []model.LayoutRect {
	if count <= 0 {
		return nil
	}
	if cols < 1 {
		cols = 1
	}
	if rows < 1 {
		rows = 1
	}

	waWidth := max(200, bounds.Width)
	waHeight := max(150, bounds.Height)

	compX, compY := 0, 0
	edgeTolX, edgeTolY := 0, 0
	if winBorderComp {
		compX, compY = 14, 7
		edgeTolX, edgeTolY = 7, 7
	}

	totalVisW := waWidth - gap*(cols-1)
	totalVisH := waHeight - gap*(rows-1)
	minVisW := max(180, 200-compX)
	minVisH := max(140, 150-compY)
	visW := max(minVisW, totalVisW/cols)
	visH := max(minVisH, totalVisH/rows)

	cellW := visW + compX
	cellH := visH + compY

	startX := bounds.Left - edgeTolX
	startY := bounds.Top
	rightLimit := bounds.Left + waWidth + edgeTolX
	bottomLimit := bounds.Top + waHeight + edgeTolY

	// The minimum window size can make fewer cells fit than the requested grid.
	cols = min(cols, 1+(waWidth-visW)/max(1, visW+gap))
	rows = min(rows, 1+(waHeight-visH)/max(1, visH+gap))
	capacity := cols * rows
	results := make([]model.LayoutRect, 0, count)

	for i := 0; i < count; i++ {
		if i < capacity {
			col := i % cols
			row := i / cols
			left := startX + col*(visW+gap)
			top := startY + row*(visH+gap)
			results = append(results, model.LayoutRect{
				Rect: model.Rect{
					Left:   left,
					Top:    top,
					Width:  cellW,
					Height: cellH,
				},
				Overflowed: false,
			})
			continue
		}

		cascadeIdx := i - capacity + 1
		availX := max(0, rightLimit-cellW-startX)
		availY := max(0, bottomLimit-cellH-startY)
		fitSteps := max(1, min(availX, availY)/cascadeStepPx)
		stepIdx := ((cascadeIdx - 1) % fitSteps) + 1
		offset := cascadeStepPx * stepIdx
		left := min(rightLimit-cellW, max(startX, startX+offset))
		top := min(bottomLimit-cellH, max(startY, startY+offset))
		results = append(results, model.LayoutRect{
			Rect: model.Rect{
				Left:   left,
				Top:    top,
				Width:  cellW,
				Height: cellH,
			},
			Overflowed: true,
		})
	}

	return results
}

func ComputeAlignedPositions(anchorBounds model.Rect, count int, workArea model.Rect, gap int, winBorderComp bool, wrapMode string) []model.LayoutRect {
	if count <= 0 {
		return nil
	}
	dummy := make([]model.WindowUnit, count)
	return ComputeAlignedPositionsForUnits(anchorBounds, dummy, workArea, gap, winBorderComp, wrapMode, 0, false)
}

func ComputeCascadePositions(startRect model.Rect, count int, boundsArea model.Rect, offsetX, offsetY int, winBorderComp bool) []model.LayoutRect {
	if count <= 0 {
		return nil
	}
	if offsetX <= 0 {
		offsetX = cascadeStepPx
	}
	if offsetY <= 0 {
		offsetY = cascadeStepPx
	}

	edgeTolX, edgeTolY := 0, 0
	if winBorderComp {
		edgeTolX, edgeTolY = 7, 7
	}

	start := model.NormalizeRect(startRect)
	rightLimit := boundsArea.Left + max(200, boundsArea.Width) + edgeTolX
	bottomLimit := boundsArea.Top + max(150, boundsArea.Height) + edgeTolY

	availX := max(0, rightLimit-start.Width-start.Left)
	availY := max(0, bottomLimit-start.Height-start.Top)
	maxStepsX := availX / offsetX
	maxStepsY := availY / offsetY
	fitSteps := min(maxStepsX, maxStepsY) + 1
	if fitSteps < 1 {
		fitSteps = 1
	}

	results := make([]model.LayoutRect, 0, count)
	for i := 0; i < count; i++ {
		step := i % fitSteps
		overflowed := i >= fitSteps
		left := min(rightLimit-start.Width, start.Left+step*offsetX)
		top := min(bottomLimit-start.Height, start.Top+step*offsetY)
		results = append(results, model.LayoutRect{
			Rect: model.Rect{
				Left:   left,
				Top:    top,
				Width:  start.Width,
				Height: start.Height,
			},
			Overflowed: overflowed,
		})
	}
	return results
}

func ComputeStackPositions(startRect model.Rect, count int) []model.LayoutRect {
	if count <= 0 {
		return nil
	}
	r := model.NormalizeRect(startRect)
	out := make([]model.LayoutRect, count)
	for i := range out {
		out[i] = model.LayoutRect{Rect: r, Overflowed: false}
	}
	return out
}

func clampInt(val, lo, hi int) int {
	if val < lo {
		return lo
	}
	if val > hi {
		return hi
	}
	return val
}

func clampRectToWorkArea(absRect, workArea model.Rect, winBorderComp bool) model.Rect {
	edgeTolX, edgeTolY, compX, compY := 0, 0, 0, 0
	if winBorderComp {
		edgeTolX, edgeTolY, compX, compY = 7, 7, 14, 7
	}
	waW := max(200, workArea.Width)
	waH := max(150, workArea.Height)
	w := min(max(200, absRect.Width), waW+compX)
	h := min(max(150, absRect.Height), waH+compY)
	minL := workArea.Left - edgeTolX
	maxL := max(minL, workArea.Left+waW+edgeTolX-w)
	minT := workArea.Top
	maxT := max(minT, workArea.Top+waH+edgeTolY-h)
	return model.Rect{
		Left:   clampInt(absRect.Left, minL, maxL),
		Top:    clampInt(absRect.Top, minT, maxT),
		Width:  w,
		Height: h,
	}
}

// SnapshotFreeformRect converts an absolute planned Rect to a relative FreeformRect against targetWorkArea.
func SnapshotFreeformRect(absRect, targetWorkArea model.Rect, winBorderComp bool) model.Rect {
	clamped := clampRectToWorkArea(absRect, targetWorkArea, winBorderComp)
	return model.Rect{
		Left:   clamped.Left - targetWorkArea.Left,
		Top:    clamped.Top - targetWorkArea.Top,
		Width:  clamped.Width,
		Height: clamped.Height,
	}
}

// ComputeFreeformPositions restores per-window FreeformRect offsets without adding winBorderComp shifts,
// clamping safely against target workArea and cascading nil-FreeformRect windows.
func ComputeFreeformPositions(workArea model.Rect, units []model.WindowUnit, winBorderComp bool) []model.LayoutRect {
	if len(units) == 0 {
		return nil
	}
	results := make([]model.LayoutRect, len(units))
	var lastValid *model.Rect
	nilIndices := make([]int, 0)

	for i, u := range units {
		if u.FreeformRect == nil {
			nilIndices = append(nilIndices, i)
			continue
		}
		r := *u.FreeformRect
		rawAbs := model.Rect{
			Left:   workArea.Left + r.Left,
			Top:    workArea.Top + r.Top,
			Width:  max(200, r.Width),
			Height: max(150, r.Height),
		}
		clamped := clampRectToWorkArea(rawAbs, workArea, winBorderComp)
		results[i] = model.LayoutRect{Rect: clamped, Overflowed: false}
		cp := clamped
		lastValid = &cp
	}

	if len(nilIndices) > 0 {
		var base model.Rect
		var startOffset int
		if lastValid != nil {
			base = *lastValid
			startOffset = 1
		} else {
			base = model.Rect{
				Left:   workArea.Left,
				Top:    workArea.Top,
				Width:  min(640, max(200, workArea.Width)),
				Height: min(520, max(150, workArea.Height)),
			}
			startOffset = 0
		}
		cascaded := ComputeCascadePositions(base, len(nilIndices)+startOffset, workArea, cascadeStepPx, cascadeStepPx, winBorderComp)
		for k, idx := range nilIndices {
			r := cascaded[k+startOffset]
			r.Overflowed = true
			results[idx] = r
		}
	}

	return results
}

func sliceMonitorArea(wa model.Rect, preset string) model.Rect {
	switch preset {
	case "leftHalf":
		w := max(200, wa.Width/2)
		return model.Rect{Left: wa.Left, Top: wa.Top, Width: w, Height: wa.Height}
	case "rightHalf":
		half := wa.Width / 2
		w := max(200, wa.Width-half)
		return model.Rect{Left: wa.Left + half, Top: wa.Top, Width: w, Height: wa.Height}
	default:
		return wa
	}
}

// ResolveZoneRects combines orthogonal ZoneAnchor × StrategySpec to compute LayoutRects.
func ResolveZoneRects(zone model.LayoutZone, units []model.WindowUnit, displays []model.DisplayInfo, winBorderComp bool, followAnchor *model.Rect) (rects []model.LayoutRect, displayIdx int, workArea model.Rect, displayMissing bool) {
	nr := model.NormalizeZoneRule(zone.Rule())
	count := len(units)

	if nr.Strategy.Type == "freeform" {
		var ref model.DisplayRef
		if nr.Anchor.MonitorArea != nil {
			ref = nr.Anchor.MonitorArea.Display
		}
		displayIdx, workArea, displayMissing = ResolveDisplay(displays, ref)
		if count <= 0 {
			return nil, displayIdx, workArea, displayMissing
		}
		spec := StrategyFor(nr.Strategy)
		return spec.ComputePositions(LayoutContext{
			AreaBounds:    workArea,
			AnchorType:    nr.Anchor.Type,
			WinBorderComp: winBorderComp,
		}, units), displayIdx, workArea, displayMissing
	}

	compX, compY := 0, 0
	edgeTolX := 0
	if winBorderComp {
		compX, compY = 14, 7
		edgeTolX = 7
	}

	var areaBounds model.Rect
	var startRect model.Rect

	switch nr.Anchor.Type {
	case "fixedRect":
		fixed := model.NormalizeRect(*nr.Anchor.FixedRect)
		displayIdx, workArea = FindDisplayForBounds(fixed, displays)
		areaBounds = workArea
		startRect = fixed
	case "followActive":
		if followAnchor != nil && model.IsValidBounds(followAnchor) {
			fa := model.NormalizeRect(*followAnchor)
			displayIdx, workArea = FindDisplayForBounds(fa, displays)
			areaBounds = workArea
			startRect = fa
		} else {
			displayIdx, workArea = ResolveDisplayByIndex(displays, 0)
			areaBounds = workArea
			startRect = model.Rect{
				Left:   workArea.Left - edgeTolX,
				Top:    workArea.Top,
				Width:  min(654, workArea.Width+compX),
				Height: min(520, workArea.Height+compY),
			}
		}
	default: // "monitorArea"
		ma := nr.Anchor.MonitorArea
		displayIdx, workArea, displayMissing = ResolveDisplay(displays, ma.Display)
		areaBounds = sliceMonitorArea(workArea, ma.AreaPreset)
		switch nr.Strategy.Type {
		case "stack":
			startRect = model.Rect{
				Left:   areaBounds.Left - edgeTolX,
				Top:    areaBounds.Top,
				Width:  areaBounds.Width + compX,
				Height: areaBounds.Height + compY,
			}
		case "cascade":
			w := max(360, areaBounds.Width-140)
			if w > 820 {
				w = 720
			}
			h := max(300, areaBounds.Height-140)
			if h > 820 {
				h = 720
			}
			startRect = model.Rect{
				Left:   areaBounds.Left - edgeTolX,
				Top:    areaBounds.Top,
				Width:  min(w+compX, areaBounds.Width+compX),
				Height: min(h+compY, areaBounds.Height+compY),
			}
		default: // "tile"
			tw, th := 654, 520
			if nr.Strategy.Tile != nil {
				if nr.Strategy.Tile.Width > 0 {
					tw = nr.Strategy.Tile.Width
				}
				if nr.Strategy.Tile.Height > 0 {
					th = nr.Strategy.Tile.Height
				}
			}
			startRect = model.Rect{
				Left:   areaBounds.Left - edgeTolX,
				Top:    areaBounds.Top,
				Width:  min(tw, areaBounds.Width+compX),
				Height: min(th, areaBounds.Height+compY),
			}
		}
	}

	if count <= 0 {
		return nil, displayIdx, workArea, displayMissing
	}

	spec := StrategyFor(nr.Strategy)
	rects = spec.ComputePositions(LayoutContext{
		AreaBounds:    areaBounds,
		StartRect:     startRect,
		AnchorType:    nr.Anchor.Type,
		WinBorderComp: winBorderComp,
	}, units)

	return rects, displayIdx, workArea, displayMissing
}

func PlanZones(settings model.HubSettings, profiles []model.LiveProfile, draftZones []model.LayoutZone, displays []model.DisplayInfo, onlyZoneID string) PlanResult {
	if len(displays) == 0 {
		displays = []model.DisplayInfo{{
			ID:       0,
			Label:    "主显示器",
			Bounds:   model.Rect{Left: 0, Top: 0, Width: 1920, Height: 1080},
			WorkArea: DefaultWorkArea,
			Primary:  true,
		}}
	}

	projections, unassigned := ProjectWindowUnits(profiles, draftZones, displays)
	followAnchor := resolveFollowAnchor(profiles)

	rectsByProfile := make(map[string]map[string]model.LayoutRect)
	plannedByUnit := make(map[string]model.LayoutRect)
	zOrderByZone := make(map[string][]ZOrderTarget)
	previewByDisplay := make(map[string][]model.PreviewTile, len(displays))
	for idx := range displays {
		previewByDisplay[strconv.Itoa(idx)] = []model.PreviewTile{}
	}

	totalAligned := 0
	totalOverflow := 0

	for i := range projections {
		proj := &projections[i]
		rects, dispIdx, wa, dispMissing := ResolveZoneRects(proj.Zone, proj.Units, displays, settings.Global.WinBorderComp, followAnchor)
		proj.DisplayIndex = dispIdx
		proj.DisplayMissing = dispMissing
		proj.WorkArea = wa

		zoneName := proj.Zone.EffectiveName()
		zoneOverflow := 0
		dispKey := strconv.Itoa(dispIdx)
		for uIdx := range proj.Units {
			if uIdx >= len(rects) {
				break
			}
			r := rects[uIdx]
			proj.Units[uIdx].TargetRect = r
			unit := proj.Units[uIdx]
			plannedByUnit[unit.ID] = r
			if r.Overflowed {
				zoneOverflow++
			}
			previewByDisplay[dispKey] = append(previewByDisplay[dispKey], model.PreviewTile{
				ZoneID:       proj.Zone.ID,
				ZoneName:     zoneName,
				ProfileUID:   unit.ProfileUID,
				ProfileAlias: unit.ProfileAlias,
				Color:        unit.ProfileColor,
				Label:        fmt.Sprintf("[%s] %s · %s", zoneName, unit.ProfileAlias, unit.Title),
				ShortLabel:   fmt.Sprintf("%s·%s", truncateRunes(unit.ProfileAlias, 4), truncateRunes(unit.Title, 5)),
				Rect:         r.Rect,
				Overflowed:   r.Overflowed,
			})
		}
		proj.OverflowCount = zoneOverflow

		if onlyZoneID != "" && proj.Zone.ID != onlyZoneID {
			continue
		}

		for uIdx, unit := range proj.Units {
			if uIdx >= len(rects) {
				break
			}
			r := rects[uIdx]
			if rectsByProfile[unit.ProfileUID] == nil {
				rectsByProfile[unit.ProfileUID] = make(map[string]model.LayoutRect)
			}
			rectsByProfile[unit.ProfileUID][unit.CarrierID] = r
			totalAligned++
			if r.Overflowed {
				totalOverflow++
			}
		}

		if (proj.Zone.Strategy.Type == "cascade" || proj.Zone.Strategy.Type == "stack") && len(proj.Units) > 1 {
			targets := make([]ZOrderTarget, 0, len(proj.Units))
			for j := len(proj.Units) - 1; j >= 0; j-- {
				targets = append(targets, ZOrderTarget{
					ProfileUID: proj.Units[j].ProfileUID,
					CarrierID:  proj.Units[j].CarrierID,
				})
			}
			zOrderByZone[proj.Zone.ID] = targets
		}
	}

	suggestions := DetectMergeableZoneGroups(projections, settings.Global.WinBorderComp)

	return PlanResult{
		ZoneProjections:       projections,
		UnassignedUnits:       unassigned,
		RectsByProfile:        rectsByProfile,
		PlannedRectByUnit:     plannedByUnit,
		ZOrderByZone:          zOrderByZone,
		PreviewTilesByDisplay: previewByDisplay,
		MergeSuggestions:      suggestions,
		TotalAligned:          totalAligned,
		OverflowCount:         totalOverflow,
	}
}

func truncateRunes(s string, maxLen int) string {
	runes := []rune(strings.TrimSpace(s))
	if len(runes) <= maxLen {
		return string(runes)
	}
	return string(runes[:maxLen])
}
