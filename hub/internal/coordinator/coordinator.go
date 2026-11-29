package coordinator

import (
	"fmt"
	"math"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"chrome-window-tiler-hub/internal/model"
)

const cascadeStepPx = 28

var DefaultWorkArea = model.Rect{Left: 0, Top: 0, Width: 1920, Height: 1040}

type ZOrderTarget struct {
	ProfileUID string
	CarrierKey string
}

type PlanResult struct {
	ZoneProjections       []model.ZoneProjection
	UnassignedUnits       []model.WindowUnit
	RectsByProfile        map[string]map[string]model.Rect // [profileUid][carrierKey] -> Rect
	ZOrderByZone          map[string][]ZOrderTarget        // back-to-front focus list for cascade/stack
	PreviewTilesByDisplay map[string][]model.PreviewTile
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

func ResolveDisplayByIndex(displays []model.DisplayInfo, displayIndex int) (int, model.Rect) {
	if len(displays) == 0 {
		return 0, DefaultWorkArea
	}
	if displayIndex >= 0 && displayIndex < len(displays) {
		wa := displays[displayIndex].WorkArea
		if wa.Width >= 200 && wa.Height >= 150 {
			return displayIndex, wa
		}
		return displayIndex, displays[displayIndex].Bounds
	}
	for idx, d := range displays {
		if d.Primary && d.WorkArea.Width >= 200 && d.WorkArea.Height >= 150 {
			return idx, d.WorkArea
		}
	}
	return 0, displays[0].WorkArea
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

func ProjectWindowUnits(settings model.HubSettings, profiles []model.LiveProfile) ([]model.ZoneProjection, []model.WindowUnit) {
	validZones := make(map[string]bool, len(settings.Zones))
	buckets := make(map[string][]model.WindowUnit, len(settings.Zones))
	for _, z := range settings.Zones {
		validZones[z.ID] = true
		buckets[z.ID] = []model.WindowUnit{}
	}
	firstZoneID := ""
	if len(settings.Zones) > 0 {
		firstZoneID = settings.Zones[0].ID
	}

	sortedProfiles := make([]model.LiveProfile, len(profiles))
	copy(sortedProfiles, profiles)
	sort.SliceStable(sortedProfiles, func(i, j int) bool {
		if sortedProfiles[i].ConnectedAt != sortedProfiles[j].ConnectedAt {
			return sortedProfiles[i].ConnectedAt < sortedProfiles[j].ConnectedAt
		}
		return sortedProfiles[i].UID < sortedProfiles[j].UID
	})

	unassigned := make([]model.WindowUnit, 0)
	liveTabSetByProfile := make(map[string]map[int]bool, len(sortedProfiles))
	for _, p := range sortedProfiles {
		tabSet := make(map[int]bool, len(p.LiveTabIDs))
		for _, id := range p.LiveTabIDs {
			tabSet[id] = true
		}
		liveTabSetByProfile[p.UID] = tabSet
	}

	for _, p := range sortedProfiles {
		if p.Paused {
			continue
		}
		preset := model.ActivePreset(p.Workspace)
		tabSet := liveTabSetByProfile[p.UID]
		placements := p.HubMeta.Placements

		appendUnit := func(carrierKey, kind, title, sub string, slots []model.Slot, selected bool) {
			bound := false
			firstTabID := 0
			for _, s := range slots {
				if b, ok := p.Bindings[s.ID]; ok && b.TabID > 0 && tabSet[b.TabID] {
					bound = true
					if firstTabID == 0 {
						firstTabID = b.TabID
					}
				}
			}

			unit := model.WindowUnit{
				ID:           p.UID + "::" + carrierKey,
				ProfileUID:   p.UID,
				ProfileAlias: p.Alias,
				ProfileColor: p.Color,
				CarrierKey:   carrierKey,
				Kind:         kind,
				Title:        title,
				Sub:          sub,
				TabCount:     len(slots),
				Bound:        bound,
				FirstTabID:   firstTabID,
				Selected:     selected,
			}

			if !selected {
				unit.ZoneID = "none"
				unassigned = append(unassigned, unit)
				return
			}

			targetZoneID := firstZoneID
			order := 100000
			if pl, ok := placements[carrierKey]; ok {
				if pl.ZoneID == "none" {
					unit.ZoneID = "none"
					unit.Selected = false
					unassigned = append(unassigned, unit)
					return
				}
				if validZones[pl.ZoneID] {
					targetZoneID = pl.ZoneID
					order = pl.ZoneOrder
				}
			}
			unit.ZoneID = targetZoneID
			unit.ZoneOrder = order
			if targetZoneID != "" {
				buckets[targetZoneID] = append(buckets[targetZoneID], unit)
			} else {
				unit.ZoneID = "none"
				unassigned = append(unassigned, unit)
			}
		}

		for idx, slot := range preset.IndependentSlots {
			title := strings.TrimSpace(slot.Name)
			if title == "" {
				title = labelForURL(slot.URL)
			}
			if title == "" {
				title = fmt.Sprintf("独立窗口 %d", idx+1)
			}
			sub := strings.TrimSpace(slot.URL)
			if sub == "" {
				sub = "空白页"
			}
			appendUnit("ind-"+slot.ID, "independent", title, sub, []model.Slot{slot}, slot.IsSelected())
		}

		for _, g := range preset.Groups {
			if len(g.Slots) == 0 {
				continue
			}
			title := strings.TrimSpace(g.Name)
			if title == "" {
				title = "窗口组"
			}
			names := make([]string, 0, len(g.Slots))
			for _, gs := range g.Slots {
				if n := strings.TrimSpace(gs.Name); n != "" {
					names = append(names, n)
				}
			}
			sub := strings.Join(names, " · ")
			appendUnit("grp-"+g.ID, "group", title, sub, g.Slots, g.Selected)
		}
	}

	projections := make([]model.ZoneProjection, 0, len(settings.Zones))
	for _, z := range settings.Zones {
		list := buckets[z.ID]
		sort.SliceStable(list, func(i, j int) bool {
			if list[i].ZoneOrder != list[j].ZoneOrder {
				return list[i].ZoneOrder < list[j].ZoneOrder
			}
			return list[i].ID < list[j].ID
		})
		projections = append(projections, model.ZoneProjection{
			Zone:  z,
			Units: list,
		})
	}

	return projections, unassigned
}

func ComputeGridPositions(bounds model.Rect, cols, rows, count, gap int, winBorderComp bool) []model.Rect {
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
	visW := max(180, totalVisW/cols)
	visH := max(140, totalVisH/rows)

	cellW := visW + compX
	cellH := visH + compY

	startX := bounds.Left - edgeTolX
	startY := bounds.Top
	rightLimit := bounds.Left + waWidth + edgeTolX
	bottomLimit := bounds.Top + waHeight + edgeTolY

	capacity := cols * rows
	results := make([]model.Rect, 0, count)

	for i := 0; i < count; i++ {
		if i < capacity {
			col := i % cols
			row := i / cols
			left := startX + col*(visW+gap)
			top := startY + row*(visH+gap)
			results = append(results, model.Rect{
				Left:       left,
				Top:        top,
				Width:      cellW,
				Height:     cellH,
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
		results = append(results, model.Rect{
			Left:       left,
			Top:        top,
			Width:      cellW,
			Height:     cellH,
			Overflowed: true,
		})
	}

	return results
}

func ComputeAlignedPositions(anchorBounds model.Rect, count int, workArea model.Rect, gap int, winBorderComp bool, wrapMode string) []model.Rect {
	if count <= 0 {
		return nil
	}

	anchor := model.Rect{
		Left:   anchorBounds.Left,
		Top:    anchorBounds.Top,
		Width:  max(200, anchorBounds.Width),
		Height: max(150, anchorBounds.Height),
	}

	results := make([]model.Rect, 0, count)
	results = append(results, anchor)
	if count == 1 {
		return results
	}

	compX, compY := 0, 0
	edgeTolX, edgeTolY := 0, 0
	if winBorderComp {
		compX, compY = 14, 7
		edgeTolX, edgeTolY = 7, 7
	}

	stepX := max(40, anchor.Width+gap-compX)
	stepY := max(40, anchor.Height+gap-compY)

	waWidth := max(200, workArea.Width)
	waHeight := max(150, workArea.Height)

	rightLimit := workArea.Left + waWidth + edgeTolX
	bottomLimit := workArea.Top + waHeight + edgeTolY
	minLeft := workArea.Left - edgeTolX
	minTop := workArea.Top

	rowStartX := anchor.Left
	if wrapMode == "screenLeft" {
		rowStartX = minLeft
	}

	curLeft := anchor.Left
	curTop := anchor.Top
	inOverflow := false
	cascadeIndex := 0

	for i := 1; i < count; i++ {
		if !inOverflow {
			nextLeft := curLeft + stepX
			nextTop := curTop

			if nextLeft+anchor.Width > rightLimit {
				nextLeft = rowStartX
				nextTop = curTop + stepY
			}

			if nextTop+anchor.Height > bottomLimit {
				inOverflow = true
			} else {
				results = append(results, model.Rect{
					Left:       nextLeft,
					Top:        nextTop,
					Width:      anchor.Width,
					Height:     anchor.Height,
					Overflowed: false,
				})
				curLeft = nextLeft
				curTop = nextTop
				continue
			}
		}

		cascadeIndex++
		availXFromAnchor := max(0, rightLimit-anchor.Width-anchor.Left)
		availYFromAnchor := max(0, bottomLimit-anchor.Height-anchor.Top)
		anchorFitSteps := int(math.Floor(float64(min(availXFromAnchor, availYFromAnchor)) / float64(cascadeStepPx)))

		var left, top int
		if anchorFitSteps >= 1 {
			stepIdx := ((cascadeIndex - 1) % anchorFitSteps) + 1
			offset := cascadeStepPx * stepIdx
			left = anchor.Left + offset
			top = anchor.Top + offset
		} else {
			availXFromMin := max(0, rightLimit-anchor.Width-minLeft)
			availYFromMin := max(0, bottomLimit-anchor.Height-minTop)
			screenFitSteps := max(1, min(availXFromMin, availYFromMin)/cascadeStepPx)
			stepIdx := ((cascadeIndex - 1) % screenFitSteps) + 1
			offset := cascadeStepPx * stepIdx
			left = min(rightLimit-anchor.Width, max(minLeft, minLeft+offset))
			top = min(bottomLimit-anchor.Height, max(minTop, minTop+offset))
		}

		results = append(results, model.Rect{
			Left:       left,
			Top:        top,
			Width:      anchor.Width,
			Height:     anchor.Height,
			Overflowed: true,
		})
	}

	return results
}

func ComputeCascadePositions(startRect model.Rect, count int, boundsArea model.Rect, offsetX, offsetY int, winBorderComp bool) []model.Rect {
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

	results := make([]model.Rect, 0, count)
	for i := 0; i < count; i++ {
		step := i % fitSteps
		overflowed := i >= fitSteps
		left := min(rightLimit-start.Width, start.Left+step*offsetX)
		top := min(bottomLimit-start.Height, start.Top+step*offsetY)
		results = append(results, model.Rect{
			Left:       left,
			Top:        top,
			Width:      start.Width,
			Height:     start.Height,
			Overflowed: overflowed,
		})
	}
	return results
}

func ComputeStackPositions(startRect model.Rect, count int) []model.Rect {
	if count <= 0 {
		return nil
	}
	r := model.NormalizeRect(startRect)
	r.Overflowed = false
	out := make([]model.Rect, count)
	for i := range out {
		out[i] = r
	}
	return out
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

// ResolveZoneRects combines orthogonal ZoneAnchor × ZoneStrategy to compute window rects.
func ResolveZoneRects(zone model.LayoutZone, count int, displays []model.DisplayInfo, winBorderComp bool, followAnchor *model.Rect) (rects []model.Rect, displayIdx int, workArea model.Rect) {
	compX, compY := 0, 0
	edgeTolX := 0
	if winBorderComp {
		compX, compY = 14, 7
		edgeTolX = 7
	}

	var areaBounds model.Rect
	var startRect model.Rect

	switch zone.Anchor.Type {
	case "fixedRect":
		fixed := model.NormalizeRect(zone.Anchor.FixedRect)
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
			displayIdx, workArea = ResolveDisplayByIndex(displays, zone.Anchor.DisplayIndex)
			areaBounds = workArea
			startRect = model.Rect{
				Left:   workArea.Left - edgeTolX,
				Top:    workArea.Top,
				Width:  min(654, workArea.Width+compX),
				Height: min(520, workArea.Height+compY),
			}
		}
	default: // "monitorArea"
		displayIdx, workArea = ResolveDisplayByIndex(displays, zone.Anchor.DisplayIndex)
		areaBounds = sliceMonitorArea(workArea, zone.Anchor.AreaPreset)
		switch zone.Strategy.Type {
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
			tw := 654
			if zone.Strategy.TileWidth > 0 {
				tw = zone.Strategy.TileWidth
			}
			th := 520
			if zone.Strategy.TileHeight > 0 {
				th = zone.Strategy.TileHeight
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
		return nil, displayIdx, workArea
	}

	switch zone.Strategy.Type {
	case "grid":
		gridContainer := areaBounds
		if zone.Anchor.Type != "monitorArea" {
			// When grid is paired with fixedRect or followActive, slice inside workArea starting from startRect?
			// Actually slicing the monitor workArea or anchor area is cleaner: use startRect if >= 400x300, else workArea.
			if startRect.Width >= 400 && startRect.Height >= 300 {
				gridContainer = model.Rect{
					Left:   startRect.Left + edgeTolX,
					Top:    startRect.Top,
					Width:  max(200, startRect.Width-compX),
					Height: max(150, startRect.Height-compY),
				}
			}
		}
		rects = ComputeGridPositions(gridContainer, zone.Strategy.Cols, zone.Strategy.Rows, count, zone.Strategy.Gap, winBorderComp)
	case "cascade":
		rects = ComputeCascadePositions(startRect, count, areaBounds, zone.Strategy.OffsetX, zone.Strategy.OffsetY, winBorderComp)
	case "stack":
		rects = ComputeStackPositions(startRect, count)
	default: // "tile"
		rects = ComputeAlignedPositions(startRect, count, areaBounds, zone.Strategy.Gap, winBorderComp, zone.Strategy.WrapMode)
	}

	return rects, displayIdx, workArea
}

func PlanZones(settings model.HubSettings, profiles []model.LiveProfile, displays []model.DisplayInfo, onlyZoneID string) PlanResult {
	if len(displays) == 0 {
		displays = []model.DisplayInfo{{
			ID:       0,
			Label:    "主显示器",
			Bounds:   model.Rect{Left: 0, Top: 0, Width: 1920, Height: 1080},
			WorkArea: DefaultWorkArea,
			Primary:  true,
		}}
	}

	projections, unassigned := ProjectWindowUnits(settings, profiles)
	followAnchor := resolveFollowAnchor(profiles)

	rectsByProfile := make(map[string]map[string]model.Rect)
	zOrderByZone := make(map[string][]ZOrderTarget)
	previewByDisplay := make(map[string][]model.PreviewTile, len(displays))
	for idx := range displays {
		previewByDisplay[strconv.Itoa(idx)] = []model.PreviewTile{}
	}

	totalAligned := 0
	totalOverflow := 0

	for i := range projections {
		proj := &projections[i]
		rects, dispIdx, wa := ResolveZoneRects(proj.Zone, len(proj.Units), displays, settings.Global.WinBorderComp, followAnchor)
		proj.DisplayIndex = dispIdx
		proj.WorkArea = wa

		zoneOverflow := 0
		dispKey := strconv.Itoa(dispIdx)
		for uIdx, unit := range proj.Units {
			if uIdx >= len(rects) {
				break
			}
			r := rects[uIdx]
			if r.Overflowed {
				zoneOverflow++
			}
			previewByDisplay[dispKey] = append(previewByDisplay[dispKey], model.PreviewTile{
				ZoneID:       proj.Zone.ID,
				ZoneName:     proj.Zone.Name,
				ProfileUID:   unit.ProfileUID,
				ProfileAlias: unit.ProfileAlias,
				Color:        unit.ProfileColor,
				Label:        fmt.Sprintf("[%s] %s · %s", proj.Zone.Name, unit.ProfileAlias, unit.Title),
				ShortLabel:   fmt.Sprintf("%s·%s", truncateRunes(unit.ProfileAlias, 4), truncateRunes(unit.Title, 5)),
				Rect:         r,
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
				rectsByProfile[unit.ProfileUID] = make(map[string]model.Rect)
			}
			rectsByProfile[unit.ProfileUID][unit.CarrierKey] = r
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
					CarrierKey: proj.Units[j].CarrierKey,
				})
			}
			zOrderByZone[proj.Zone.ID] = targets
		}
	}

	return PlanResult{
		ZoneProjections:       projections,
		UnassignedUnits:       unassigned,
		RectsByProfile:        rectsByProfile,
		ZOrderByZone:          zOrderByZone,
		PreviewTilesByDisplay: previewByDisplay,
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
