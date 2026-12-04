package coordinator

import (
	"testing"

	"chrome-window-tiler-hub/internal/model"
)

func TestGridFixedRectAllowsSingleRowBandHeight(t *testing.T) {
	displays := []model.DisplayInfo{
		{
			ID:       1,
			Label:    "主屏",
			Primary:  true,
			Bounds:   model.Rect{Left: 0, Top: 0, Width: 1920, Height: 1080},
			WorkArea: model.Rect{Left: 0, Top: 0, Width: 1920, Height: 1040},
		},
	}

	// Row 2 single-row band: height=208 (< old 300px threshold) must NOT silently fall back to full workArea.
	band := model.Rect{Left: 0, Top: 208, Width: 1920, Height: 208}
	zone := model.LayoutZone{
		ID: "z-row2",
		Anchor: model.ZoneAnchor{
			Type:      "fixedRect",
			FixedRect: &band,
		},
		Strategy: model.ZoneStrategy{
			Type: "grid",
			Grid: &model.GridStrategy{Cols: 4, Rows: 1, Gap: 0},
		},
	}
	units := make([]model.WindowUnit, 4)
	rects, _, _, _ := ResolveZoneRects(zone, units, displays, false, nil)
	if len(rects) != 4 {
		t.Fatalf("expected 4 rects, got %d", len(rects))
	}
	for i, r := range rects {
		if r.Top != 208 || r.Height != 208 {
			t.Fatalf("cell %d expected Top=208 Height=208, got %+v", i, r)
		}
	}
}

func TestDenseGridOverflowUsesPhysicalCapacity(t *testing.T) {
	area := model.Rect{Left: -1920, Top: 48, Width: 1920, Height: 1040}
	for _, tc := range []struct {
		gap, cols, rows int
		border          bool
	}{
		{0, 9, 6, false}, {60, 7, 5, false}, {-20, 10, 7, false}, {0, 10, 7, true},
	} {
		rects := ComputeGridPositions(area, 12, 12, 144, tc.gap, tc.border)
		tol := 0
		if tc.border {
			tol = 7
		}
		if len(rects) != 144 || rects[tc.cols].Left != area.Left-tol || rects[tc.cols].Top != area.Top+150-tol+tc.gap {
			t.Errorf("gap %d, border %v: first slot of second row misplaced", tc.gap, tc.border)
		}
		firstOverflow := rects[tc.cols*tc.rows]
		if firstOverflow.Left != area.Left-tol+28 || firstOverflow.Top != area.Top+28 {
			t.Errorf("first overflow slot should cascade from the grid origin, got %+v", firstOverflow)
		}
		for i, r := range rects {
			if r.Width != 200 || r.Height != 150 || r.Overflowed != (i >= tc.cols*tc.rows) ||
				r.Left < area.Left-tol || r.Top < area.Top || r.Left+r.Width > area.Left+area.Width+tol || r.Top+r.Height > area.Top+area.Height+tol {
				t.Errorf("gap %d, border %v: slot %d = %+v, expected capacity %d and in-area bounds", tc.gap, tc.border, i, r, tc.cols*tc.rows)
				break
			}
		}
	}
}

func TestDisplayRefFingerprintResolutionAndMissingFallback(t *testing.T) {
	displays := []model.DisplayInfo{
		{
			ID:       10,
			Label:    "Built-in Retina",
			Primary:  true,
			Bounds:   model.Rect{Left: 0, Top: 0, Width: 1920, Height: 1080},
			WorkArea: model.Rect{Left: 0, Top: 0, Width: 1920, Height: 1040},
		},
		{
			ID:       20,
			Label:    "Dell U2723QE",
			Primary:  false,
			Bounds:   model.Rect{Left: 1920, Top: 0, Width: 2560, Height: 1440},
			WorkArea: model.Rect{Left: 1920, Top: 0, Width: 2560, Height: 1400},
		},
	}

	// Suppose external monitor shifted from FallbackIndex 2 -> index 1: fingerprint still finds it!
	refDell := model.DisplayRef{Label: "Dell U2723QE", Width: 2560, Height: 1400, FallbackIndex: 2}
	idx, wa, missing := ResolveDisplay(displays, refDell)
	if idx != 1 || wa.Width != 2560 || missing {
		t.Fatalf("expected Dell monitor matched at idx=1 without missing, got idx=%d wa=%+v missing=%v", idx, wa, missing)
	}

	// Unplugged monitor: falls back to primary with missing=true
	refGone := model.DisplayRef{Label: "LG UltraFine", Width: 3840, Height: 2160, FallbackIndex: 5}
	idx2, wa2, missing2 := ResolveDisplay(displays, refGone)
	if idx2 != 0 || wa2.Width != 1920 || !missing2 {
		t.Fatalf("expected unplugged monitor fallback to primary with missing=true, got idx=%d wa=%+v missing=%v", idx2, wa2, missing2)
	}
}

func TestDisplayExactFingerprintBeforeApproximate(t *testing.T) {
	displays := []model.DisplayInfo{
		{Label: "Primary", Primary: true, WorkArea: model.Rect{Width: 1920, Height: 1040}},
		{Label: "Dell (2560×1400)", WorkArea: model.Rect{Left: 1920, Width: 2560, Height: 1400}},
		{Label: "Dell (2560×1360)", WorkArea: model.Rect{Left: 4480, Width: 2560, Height: 1360}},
	}
	ref := model.DisplayRef{Label: "Dell (2560×1360)", Width: 2560, Height: 1360, FallbackIndex: 1}
	check := func() {
		t.Helper()
		idx, area, missing := ResolveDisplay(displays, ref)
		if idx != 2 || area.Left != 4480 || missing {
			t.Fatalf("expected second Dell display, got index %d, area %+v, missing %v", idx, area, missing)
		}
	}
	check()
	displays[1].Label = displays[2].Label
	displays[1].WorkArea.Height = 1360
	ref.FallbackIndex = 2
	check()
}

func TestTileStrategyBreakByProfileAndMaxPerRow(t *testing.T) {
	wa := model.Rect{Left: 0, Top: 0, Width: 1920, Height: 1040}
	anchor := model.Rect{Left: 0, Top: 0, Width: 360, Height: 200} // 5 fit per row on 1920

	// 1. BreakByProfile: p1 has 3 windows, p2 has 2 windows -> p2 must start on Row 2 even though Row 1 has room.
	units := []model.WindowUnit{
		{ID: "p1::1", ProfileUID: "p1"},
		{ID: "p1::2", ProfileUID: "p1"},
		{ID: "p1::3", ProfileUID: "p1"},
		{ID: "p2::1", ProfileUID: "p2"},
		{ID: "p2::2", ProfileUID: "p2"},
	}
	rects := ComputeAlignedPositionsForUnits(anchor, units, wa, 0, false, "anchor", 0, true)
	if rects[2].Top != 0 {
		t.Fatalf("expected p1[2] on row 1 (Top=0), got %+v", rects[2])
	}
	if rects[3].Top != 200 || rects[3].Left != 0 {
		t.Fatalf("expected p2[0] broken to row 2 (Left=0, Top=200), got %+v", rects[3])
	}

	// 2. MaxPerRow=2: wraps every 2 windows
	rectsMax := ComputeAlignedPositionsForUnits(anchor, units[:4], wa, 0, false, "anchor", 2, false)
	if rectsMax[1].Top != 0 || rectsMax[2].Top != 200 || rectsMax[2].Left != 0 {
		t.Fatalf("expected MaxPerRow=2 to wrap index 2 to row 2, got %+v", rectsMax)
	}
}

func TestDetectMergeableZoneGroupsRecommendsBreakVsContinuous(t *testing.T) {
	displays := []model.DisplayInfo{
		{
			ID:       1,
			Label:    "主屏",
			Primary:  true,
			Bounds:   model.Rect{Left: 0, Top: 0, Width: 1920, Height: 1080},
			WorkArea: model.Rect{Left: 0, Top: 0, Width: 1920, Height: 1040},
		},
	}

	// Case A: p1 tiles 3 windows (360x200) on Row 1 (room left for 2 more), p2 starts on Row 2 (Top=200) -> recommends BreakByProfile=true
	rRow1 := model.Rect{Left: 0, Top: 0, Width: 360, Height: 200}
	rRow2 := model.Rect{Left: 0, Top: 200, Width: 360, Height: 200}
	rule1 := model.ZoneRule{
		Anchor:   model.ZoneAnchor{Type: "fixedRect", FixedRect: &rRow1},
		Strategy: model.ZoneStrategy{Type: "tile", Tile: &model.TileStrategy{Gap: 0, WrapMode: "anchor"}},
	}
	rule2 := model.ZoneRule{
		Anchor:   model.ZoneAnchor{Type: "fixedRect", FixedRect: &rRow2},
		Strategy: model.ZoneStrategy{Type: "tile", Tile: &model.TileStrategy{Gap: 0, WrapMode: "anchor"}},
	}

	p1 := buildTestProfileFromSlots("p1", []string{"a", "b", "c"})
	for i := range []string{"a", "b", "c"} {
		rc := rule1
		p1.Workspace.Presets[0].Carriers[i].SetHubMeta(&model.HubCarrierMeta{Rule: &rc, Rank: model.RankForIndex(i)})
	}
	p2 := buildTestProfileFromSlots("p2", []string{"d", "e"})
	for i := range []string{"d", "e"} {
		rc := rule2
		p2.Workspace.Presets[0].Carriers[i].SetHubMeta(&model.HubCarrierMeta{Rule: &rc, Rank: model.RankForIndex(i)})
	}

	settings := model.HubSettings{Version: 3, Global: model.GlobalDesktopSettings{WinBorderComp: false}}
	planBreak := PlanZones(settings, []model.LiveProfile{p1, p2}, nil, displays, "")
	if len(planBreak.MergeSuggestions) != 1 {
		t.Fatalf("expected 1 merge suggestion, got %d", len(planBreak.MergeSuggestions))
	}
	ms := planBreak.MergeSuggestions[0]
	if len(ms.ZoneKeys) != 2 || ms.UnitCount != 5 || !ms.RecommendedBreakByProfile {
		t.Fatalf("expected BreakByProfile=true suggestion for 2 zones / 5 units, got %+v", ms)
	}

	// Case B: p2 starts right next to p1's last window on Row 1 (Left = 3*360 = 1080) -> recommends BreakByProfile=false
	rCont := model.Rect{Left: 1080, Top: 0, Width: 360, Height: 200}
	ruleCont := model.ZoneRule{
		Anchor:   model.ZoneAnchor{Type: "fixedRect", FixedRect: &rCont},
		Strategy: model.ZoneStrategy{Type: "tile", Tile: &model.TileStrategy{Gap: 0, WrapMode: "anchor"}},
	}
	for i := range []string{"d", "e"} {
		rc := ruleCont
		p2.Workspace.Presets[0].Carriers[i].SetHubMeta(&model.HubCarrierMeta{Rule: &rc, Rank: model.RankForIndex(i)})
	}
	planCont := PlanZones(settings, []model.LiveProfile{p1, p2}, nil, displays, "")
	if len(planCont.MergeSuggestions) != 1 || planCont.MergeSuggestions[0].RecommendedBreakByProfile {
		t.Fatalf("expected continuous merge suggestion (BreakByProfile=false), got %+v", planCont.MergeSuggestions)
	}
}
