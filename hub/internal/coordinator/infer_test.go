package coordinator

import (
	"fmt"
	"testing"

	"chrome-window-tiler-hub/internal/model"
)

func buildTestProfileFromSlots(uid string, slotIDs []string) model.LiveProfile {
	carriers := make([]model.Carrier, len(slotIDs))
	for i, id := range slotIDs {
		carriers[i] = model.Carrier{
			ID:       "ind-" + id,
			Name:     id,
			Selected: true,
			Tabs:     []model.TabSlot{{ID: id, Name: id, URL: "https://example.com/" + id}},
		}
	}
	return model.LiveProfile{
		UID:   uid,
		Alias: uid,
		Workspace: model.Workspace{
			Version:        3,
			ActivePresetID: "pr1",
			Presets: []model.Preset{{
				ID:          "pr1",
				DefaultRule: model.DefaultPresetRule(),
				Carriers:    carriers,
			}},
		},
		HubMeta: model.HubMeta{},
	}
}

func applyHubPatchToProfile(p *model.LiveProfile, patch map[string]model.HubCarrierMeta) {
	for i := range p.Workspace.Presets[0].Carriers {
		c := &p.Workspace.Presets[0].Carriers[i]
		if hm, ok := patch[c.ID]; ok {
			c.SetHubMeta(&hm)
		}
	}
}

func TestInferProfileLayoutRoundTrips(t *testing.T) {
	displays := []model.DisplayInfo{
		{
			ID:       1,
			Label:    "主屏",
			Primary:  true,
			Bounds:   model.Rect{Left: 0, Top: 0, Width: 1920, Height: 1080},
			WorkArea: model.Rect{Left: 0, Top: 0, Width: 1920, Height: 1040},
		},
		{
			ID:       2,
			Label:    "左副屏",
			Primary:  false,
			Bounds:   model.Rect{Left: -1920, Top: 0, Width: 1920, Height: 1080},
			WorkArea: model.Rect{Left: -1920, Top: 0, Width: 1920, Height: 1040},
		},
	}

	cases := []struct {
		name      string
		rule      model.ZoneRule
		count     int
		border    bool
		expectTyp string
	}{
		{
			name:      "grid_full_3x2_border_true",
			rule:      model.ZoneRule{Anchor: model.ZoneAnchor{Type: "monitorArea", MonitorArea: &model.MonitorAreaAnchor{Display: model.DisplayRefForIndex(0), AreaPreset: "full"}}, Strategy: model.ZoneStrategy{Type: "grid", Grid: &model.GridStrategy{Cols: 3, Rows: 2, Gap: 0}}},
			count:     6,
			border:    true,
			expectTyp: "grid",
		},
		{
			name:      "grid_leftHalf_1x2_border_false",
			rule:      model.ZoneRule{Anchor: model.ZoneAnchor{Type: "monitorArea", MonitorArea: &model.MonitorAreaAnchor{Display: model.DisplayRefForIndex(1), AreaPreset: "leftHalf"}}, Strategy: model.ZoneStrategy{Type: "grid", Grid: &model.GridStrategy{Cols: 1, Rows: 2, Gap: 10}}},
			count:     2,
			border:    false,
			expectTyp: "grid",
		},
		{
			name:      "tile_anchor_border_true",
			rule:      model.ZoneRule{Anchor: model.ZoneAnchor{Type: "fixedRect", FixedRect: &model.Rect{Left: 96, Top: 40, Width: 520, Height: 424}}, Strategy: model.ZoneStrategy{Type: "tile", Tile: &model.TileStrategy{Gap: 0, WrapMode: "anchor"}}},
			count:     5,
			border:    true,
			expectTyp: "tile",
		},
		{
			name:      "tile_screenLeft_neg_display_border_false",
			rule:      model.ZoneRule{Anchor: model.ZoneAnchor{Type: "fixedRect", FixedRect: &model.Rect{Left: -1696, Top: 40, Width: 560, Height: 424}}, Strategy: model.ZoneStrategy{Type: "tile", Tile: &model.TileStrategy{Gap: 12, WrapMode: "screenLeft"}}},
			count:     4,
			border:    false,
			expectTyp: "tile",
		},
		{
			name:      "cascade_default_28",
			rule:      model.ZoneRule{Anchor: model.ZoneAnchor{Type: "fixedRect", FixedRect: &model.Rect{Left: 120, Top: 80, Width: 704, Height: 520}}, Strategy: model.ZoneStrategy{Type: "cascade", Cascade: &model.CascadeStrategy{OffsetX: 28, OffsetY: 28}}},
			count:     4,
			border:    true,
			expectTyp: "cascade",
		},
		{
			name:      "cascade_custom_45_35",
			rule:      model.ZoneRule{Anchor: model.ZoneAnchor{Type: "fixedRect", FixedRect: &model.Rect{Left: -1800, Top: 64, Width: 680, Height: 504}}, Strategy: model.ZoneStrategy{Type: "cascade", Cascade: &model.CascadeStrategy{OffsetX: 45, OffsetY: 35}}},
			count:     4,
			border:    false,
			expectTyp: "cascade",
		},
		{
			name:      "stack_fixed",
			rule:      model.ZoneRule{Anchor: model.ZoneAnchor{Type: "fixedRect", FixedRect: &model.Rect{Left: 200, Top: 120, Width: 648, Height: 504}}, Strategy: model.ZoneStrategy{Type: "stack"}},
			count:     3,
			border:    true,
			expectTyp: "stack",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			slotIDs := make([]string, tc.count)
			for i := 0; i < tc.count; i++ {
				slotIDs[i] = fmt.Sprintf("s%d", i+1)
			}
			prof := buildTestProfileFromSlots("p1", slotIDs)
			for i := range slotIDs {
				r := tc.rule
				prof.Workspace.Presets[0].Carriers[i].SetHubMeta(&model.HubCarrierMeta{Rule: &r, Rank: model.RankForIndex(i)})
			}

			settings := model.HubSettings{Version: 3, Global: model.GlobalDesktopSettings{WinBorderComp: tc.border}}
			origPlan := PlanZones(settings, []model.LiveProfile{prof}, nil, displays, "")

			carriers := make([]CapturedCarrier, tc.count)
			for i, id := range slotIDs {
				ck := "ind-" + id
				r := origPlan.RectsByProfile["p1"][ck].Rect
				carriers[i] = CapturedCarrier{
					CarrierID:   ck,
					Selected:    true,
					Bound:       true,
					WindowState: "normal",
					WindowID:    100 + i,
					Bounds:      &r,
				}
			}

			freshProf := buildTestProfileFromSlots("p1", slotIDs)
			res := InferProfileLayout(freshProf, CaptureBoundsPayload{ActivePresetID: "pr1", Carriers: carriers}, displays, tc.border, nil)
			if !res.Changed || res.CapturedWindows != tc.count || res.ZoneCount != 1 {
				t.Fatalf("unexpected infer summary: %+v", res)
			}
			firstPl := res.PlacementsPatch["ind-s1"]
			if firstPl.Rule == nil || firstPl.Rule.Strategy.Type != tc.expectTyp {
				t.Fatalf("expected strategy %s, got %+v", tc.expectTyp, firstPl.Rule)
			}

			applyHubPatchToProfile(&freshProf, res.PlacementsPatch)
			replayed := PlanZones(settings, []model.LiveProfile{freshProf}, nil, displays, "")
			for _, id := range slotIDs {
				ck := "ind-" + id
				origR := origPlan.RectsByProfile["p1"][ck].Rect
				newR := replayed.RectsByProfile["p1"][ck].Rect
				if !rectsWithinTol(origR, newR, inferMatchTolPx) {
					t.Fatalf("round-trip mismatch for %s: orig=%+v replayed=%+v", ck, origR, newR)
				}
			}
		})
	}
}

func TestInferDesktopLayoutsValidatesCombinedGrid(t *testing.T) {
	area := model.Rect{Width: 1920, Height: 1040}
	displays := []model.DisplayInfo{{Label: "主屏", Primary: true, Bounds: area, WorkArea: area}}
	grid := model.ZoneRule{
		Anchor: model.ZoneAnchor{Type: "monitorArea", MonitorArea: &model.MonitorAreaAnchor{
			Display: displayRefAt(displays, 0), AreaPreset: "full",
		}},
		Strategy: model.ZoneStrategy{Type: "grid", Grid: &model.GridStrategy{Cols: 3, Rows: 2}},
	}
	settings := model.DefaultHubSettings()
	cells := ComputeGridPositions(area, 3, 2, 6, 0, settings.Global.WinBorderComp)
	for _, tc := range []struct {
		name          string
		winBorderComp bool
		rows          [][]int
		strategy      string
	}{
		{"full grid across profiles", true, [][]int{{0, 1, 2}, {3, 4, 5}}, "grid"},
		{"overlapping local matches", true, [][]int{{0}, {0}}, "freeform"},
		{"only the second row is online", true, [][]int{{3, 4, 5}}, "freeform"},
		{"second row without border comp infers tile", false, [][]int{{3, 4, 5}}, "tile"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			curSettings := settings
			curSettings.Global.WinBorderComp = tc.winBorderComp
			curCells := ComputeGridPositions(area, 3, 2, 6, 0, curSettings.Global.WinBorderComp)
			var profiles []model.LiveProfile
			captures := make(map[string]CaptureBoundsPayload)
			for i, slots := range tc.rows {
				uid := fmt.Sprintf("p%d", i+1)
				slotIDs := make([]string, len(slots))
				capture := CaptureBoundsPayload{ActivePresetID: "pr1"}
				for j, slot := range slots {
					id := fmt.Sprintf("t%d", j)
					slotIDs[j] = id
					capture.Carriers = append(capture.Carriers, CapturedCarrier{
						CarrierID: "ind-" + id, Selected: true, Bound: true,
						WindowState: "normal", Bounds: &curCells[slot].Rect,
					})
				}
				profiles = append(profiles, buildTestProfileFromSlots(uid, slotIDs))
				captures[uid] = capture
			}
			inferred := InferDesktopLayouts(curSettings, profiles, displays, captures, []model.ZoneRule{grid})
			for i := range profiles {
				p := &profiles[i]
				applyHubPatchToProfile(p, inferred[p.UID].PlacementsPatch)
			}
			replayed := PlanZones(curSettings, profiles, nil, displays, "")
			if len(replayed.ZoneProjections) != 1 || replayed.ZoneProjections[0].Zone.Strategy.Type != tc.strategy {
				t.Fatalf("want a combined %s zone, got %+v", tc.strategy, replayed.ZoneProjections)
			}
			for uid, capture := range captures {
				for _, c := range capture.Carriers {
					if got := replayed.RectsByProfile[uid][c.CarrierID].Rect; !rectsWithinTol(got, *c.Bounds, inferMatchTolPx) {
						t.Errorf("%s / %s: replayed %+v, captured %+v", uid, c.CarrierID, got, *c.Bounds)
					}
				}
			}
		})
	}
	_ = cells

	// Ensure unsampled (unopened/minimized) selected carriers do not remain orphaned in a stale grid zone on fallback.
	t.Run("unsampled carrier moves to fallback freeform zone", func(t *testing.T) {
		p1 := buildTestProfileFromSlots("p1", []string{"open", "unopened"})
		p2 := buildTestProfileFromSlots("p2", []string{"clash"})
		captures := map[string]CaptureBoundsPayload{
			"p1": {
				ActivePresetID: "pr1",
				Carriers: []CapturedCarrier{
					{CarrierID: "ind-open", Selected: true, Bound: true, WindowState: "normal", Bounds: &cells[0].Rect},
					{CarrierID: "ind-unopened", Selected: true, Bound: false, WindowState: ""},
				},
			},
			"p2": {
				ActivePresetID: "pr1",
				Carriers: []CapturedCarrier{
					{CarrierID: "ind-clash", Selected: true, Bound: true, WindowState: "normal", Bounds: &cells[0].Rect},
				},
			},
		}
		inferred := InferDesktopLayouts(settings, []model.LiveProfile{p1, p2}, displays, captures, []model.ZoneRule{grid})
		applyHubPatchToProfile(&p1, inferred["p1"].PlacementsPatch)
		applyHubPatchToProfile(&p2, inferred["p2"].PlacementsPatch)
		replayed := PlanZones(settings, []model.LiveProfile{p1, p2}, nil, displays, "")
		if len(replayed.ZoneProjections) != 1 || replayed.ZoneProjections[0].Zone.Strategy.Type != "freeform" {
			t.Fatalf("expected all carriers (including unsampled) in 1 freeform zone, got %+v", replayed.ZoneProjections)
		}
	})
}

func TestInferDesktopLayoutsKeepsHealthyGridOnSecondDisplay(t *testing.T) {
	settings := model.DefaultHubSettings()
	displays := []model.DisplayInfo{
		{Label: "Main", Primary: true, WorkArea: model.Rect{Width: 1920, Height: 1040}},
		{Label: "Second", WorkArea: model.Rect{Left: 1920, Width: 1920, Height: 1040}},
	}
	var rules []model.ZoneRule
	var cells [][]model.LayoutRect
	for i, d := range displays {
		displays[i].Bounds = d.WorkArea
		rules = append(rules, model.ZoneRule{
			Anchor: model.ZoneAnchor{Type: "monitorArea", MonitorArea: &model.MonitorAreaAnchor{
				Display: displayRefAt(displays, i), AreaPreset: "full",
			}},
			Strategy: model.ZoneStrategy{Type: "grid", Grid: &model.GridStrategy{Cols: 3, Rows: 2}},
		})
		cells = append(cells, ComputeGridPositions(d.WorkArea, 3, 2, 6, 0, settings.Global.WinBorderComp))
	}
	var profiles []model.LiveProfile
	captures := make(map[string]CaptureBoundsPayload)
	for row, uid := range []string{"A", "B"} {
		profiles = append(profiles, buildTestProfileFromSlots(uid, []string{"main", "0", "1", "2"}))
		capture := CaptureBoundsPayload{ActivePresetID: "pr1"}
		for _, c := range profiles[row].Workspace.Presets[0].Carriers {
			idx := len(capture.Carriers)
			bounds := cells[0][0].Rect
			if idx > 0 {
				bounds = cells[1][row*3+idx-1].Rect
			}
			capture.Carriers = append(capture.Carriers, CapturedCarrier{
				CarrierID: c.ID, Selected: true, Bound: true, WindowState: "normal", Bounds: &bounds,
			})
		}
		captures[uid] = capture
	}
	results := InferDesktopLayouts(settings, profiles, displays, captures, rules)
	for i := range profiles {
		applyHubPatchToProfile(&profiles[i], results[profiles[i].UID].PlacementsPatch)
	}
	plan := PlanZones(settings, profiles, nil, displays, "")
	secondGridWindows := 0
	for _, zone := range plan.ZoneProjections {
		if zone.DisplayIndex == 1 && zone.Zone.Strategy.Type == "grid" {
			secondGridWindows = len(zone.Units)
		}
	}
	if secondGridWindows != 6 {
		t.Errorf("second display should keep its six-window grid, got %d windows", secondGridWindows)
	}
	for uid, capture := range captures {
		for _, c := range capture.Carriers {
			placed := plan.RectsByProfile[uid][c.CarrierID]
			if placed.Overflowed || !rectsWithinTol(placed.Rect, *c.Bounds, inferMatchTolPx) {
				t.Errorf("%s/%s replayed %+v, captured %+v", uid, c.CarrierID, placed, *c.Bounds)
			}
		}
	}
}

func TestInferSparseGridReplaysCapturedGeometry(t *testing.T) {
	area := model.Rect{Left: 0, Top: 0, Width: 1920, Height: 1040}
	displays := []model.DisplayInfo{{Label: "主屏", Primary: true, Bounds: area, WorkArea: area}}
	grid := model.ZoneRule{
		Anchor: model.ZoneAnchor{Type: "monitorArea", MonitorArea: &model.MonitorAreaAnchor{
			Display: displayRefAt(displays, 0), AreaPreset: "full",
		}},
		Strategy: model.ZoneStrategy{Type: "grid", Grid: &model.GridStrategy{Cols: 3, Rows: 2}},
	}
	cells := ComputeGridPositions(area, 3, 2, 6, 0, true)
	for _, tc := range []struct {
		name  string
		slots []int
	}{
		{"second row only", []int{3, 4, 5}},
		{"holes between cells", []int{0, 2, 4}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			slotIDs := []string{"d", "e", "f"}
			p := buildTestProfileFromSlots("p2", slotIDs)
			captured := CaptureBoundsPayload{ActivePresetID: "pr1"}
			for i, slot := range tc.slots {
				captured.Carriers = append(captured.Carriers, CapturedCarrier{
					CarrierID: "ind-" + slotIDs[i], Selected: true, Bound: true,
					WindowState: "normal", Bounds: &cells[slot].Rect,
				})
			}
			inferred := InferProfileLayout(p, captured, displays, true, []model.ZoneRule{grid})
			applyHubPatchToProfile(&p, inferred.PlacementsPatch)
			plan := PlanZones(model.DefaultHubSettings(), []model.LiveProfile{p}, nil, displays, "")
			for _, c := range captured.Carriers {
				if got := plan.RectsByProfile[p.UID][c.CarrierID].Rect; !rectsWithinTol(got, *c.Bounds, inferMatchTolPx) {
					t.Errorf("%s: replayed %+v, captured %+v", c.CarrierID, got, *c.Bounds)
				}
			}
		})
	}
}

func TestInferMaximizedMinimizedSingleScatterAndFreeform(t *testing.T) {
	displays := []model.DisplayInfo{
		{
			ID:       1,
			Label:    "主屏",
			Primary:  true,
			Bounds:   model.Rect{Left: 0, Top: 0, Width: 1920, Height: 1080},
			WorkArea: model.Rect{Left: 0, Top: 0, Width: 1920, Height: 1040},
		},
	}

	// 1. Maximized window with Windows oversized (-8,-8,1936,1056) -> normalized to monitorArea(full)+stack
	pMax := buildTestProfileFromSlots("pmax", []string{"m1", "min1"})
	oldRule := model.ZoneRule{Anchor: model.ZoneAnchor{Type: "fixedRect", FixedRect: &model.Rect{Left: 8, Top: 8, Width: 504, Height: 400}}, Strategy: model.ZoneStrategy{Type: "tile", Tile: &model.TileStrategy{}}}
	applyHubPatchToProfile(&pMax, map[string]model.HubCarrierMeta{"ind-min1": {Rule: &oldRule, Rank: model.RankForIndex(0)}})

	maxBounds := model.Rect{Left: -8, Top: -8, Width: 1936, Height: 1056}
	minBounds := model.Rect{Left: -32000, Top: -32000, Width: 160, Height: 28}
	resMax := InferProfileLayout(pMax, CaptureBoundsPayload{
		ActivePresetID: "pr1",
		Carriers: []CapturedCarrier{
			{CarrierID: "ind-m1", Selected: true, Bound: true, WindowState: "maximized", Bounds: &maxBounds},
			{CarrierID: "ind-min1", Selected: true, Bound: true, WindowState: "minimized", Bounds: &minBounds},
		},
	}, displays, true, nil)

	if !resMax.Changed || resMax.CapturedWindows != 1 || resMax.ZoneCount != 1 {
		t.Fatalf("expected 1 captured maximized window and 1 zone, got %+v", resMax)
	}
	if z := resMax.PlacementsPatch["ind-m1"].Rule; z == nil || z.Anchor.Type != "monitorArea" || z.Strategy.Type != "stack" {
		t.Fatalf("expected maximized window to map to monitorArea(full)+stack, got %+v", z)
	}
	// Single inferred zone -> minimized selected carrier attaches to it
	if plMin, ok := resMax.PlacementsPatch["ind-min1"]; !ok || plMin.Rule.Strategy.Type != "stack" || !(plMin.Rank > resMax.PlacementsPatch["ind-m1"].Rank) {
		t.Fatalf("expected minimized carrier to attach to sole zone after ind-m1, got %+v", plMin)
	}

	// 2. Multi irregular scatter windows + cascade drift > 16px fallback to freeform,
	//    plus single-zone vs multi-zone retention for unopened carrier
	pMulti := buildTestProfileFromSlots("pm", []string{"f1", "f2", "t1", "t2", "unopened"})
	applyHubPatchToProfile(&pMulti, map[string]model.HubCarrierMeta{"ind-unopened": {Rule: &oldRule, Rank: model.RankForIndex(9)}})

	resMulti := InferProfileLayout(pMulti, CaptureBoundsPayload{
		ActivePresetID: "pr1",
		Carriers: []CapturedCarrier{
			{CarrierID: "ind-f1", Selected: true, Bound: true, WindowState: "normal", Bounds: &model.Rect{Left: 50, Top: 50, Width: 450, Height: 350}},
			{CarrierID: "ind-f2", Selected: true, Bound: true, WindowState: "normal", Bounds: &model.Rect{Left: 900, Top: 320, Width: 620, Height: 480}},
			{CarrierID: "ind-t1", Selected: true, Bound: true, WindowState: "normal", Bounds: &model.Rect{Left: 0, Top: 600, Width: 300, Height: 300}},
			{CarrierID: "ind-t2", Selected: true, Bound: true, WindowState: "normal", Bounds: &model.Rect{Left: 286, Top: 600, Width: 300, Height: 300}},
			{CarrierID: "ind-unopened", Selected: true, Bound: false, WindowState: ""},
		},
	}, displays, true, nil)

	if resMulti.ZoneCount != 2 {
		t.Fatalf("expected 2 zones (tile + freeform), got %d", resMulti.ZoneCount)
	}
	if _, touched := resMulti.PlacementsPatch["ind-unopened"]; touched {
		t.Fatalf("expected unopened carrier to keep existing HUB_META untouched when >= 2 zones inferred")
	}
	if plF1 := resMulti.PlacementsPatch["ind-f1"]; plF1.Rule.Strategy.Type != "freeform" || plF1.FreeformRect == nil || plF1.FreeformRect.Left != 50 {
		t.Fatalf("expected ind-f1 in freeform with relative FreeformRect, got %+v", plF1)
	}

	// 3. Prior-rule reuse + ±1px gap jitter snapping to 0
	namedGrid := model.ZoneRule{
		Name:     "专属网格",
		Anchor:   model.ZoneAnchor{Type: "monitorArea", MonitorArea: &model.MonitorAreaAnchor{Display: model.DisplayRefForIndex(0), AreaPreset: "full"}},
		Strategy: model.ZoneStrategy{Type: "grid", Grid: &model.GridStrategy{Cols: 2, Rows: 2, Gap: 0}},
	}
	cells2x2 := ComputeGridPositions(displays[0].WorkArea, 2, 2, 4, 0, true)
	pPrior := buildTestProfileFromSlots("pprior", []string{"g0", "g1"})
	// Shift by 1px to test jitter absorption + prior rule name preservation
	c0 := cells2x2[0].Rect
	c0.Left++
	c1 := cells2x2[1].Rect
	c1.Width--
	resPrior := InferProfileLayout(pPrior, CaptureBoundsPayload{
		ActivePresetID: "pr1",
		Carriers: []CapturedCarrier{
			{CarrierID: "ind-g0", Selected: true, Bound: true, WindowState: "normal", Bounds: &c0},
			{CarrierID: "ind-g1", Selected: true, Bound: true, WindowState: "normal", Bounds: &c1},
		},
	}, displays, true, []model.ZoneRule{namedGrid})
	if got := resPrior.PlacementsPatch["ind-g0"].Rule; got == nil || got.Name != "专属网格" || got.Strategy.Grid == nil || got.Strategy.Grid.Gap != 0 {
		t.Fatalf("expected prior online rule '专属网格' with gap=0 to be reused, got %+v", got)
	}
}
