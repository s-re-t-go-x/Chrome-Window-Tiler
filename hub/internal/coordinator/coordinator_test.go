package coordinator

import (
	"fmt"
	"testing"

	"chrome-window-tiler-hub/internal/model"
)

func TestDuckTypedZoneAggregationAndDeterminism(t *testing.T) {
	displays := []model.DisplayInfo{
		{
			ID:       1,
			Label:    "主屏",
			Primary:  true,
			Bounds:   model.Rect{Left: 0, Top: 0, Width: 1920, Height: 1080},
			WorkArea: model.Rect{Left: 0, Top: 0, Width: 1920, Height: 1040},
		},
	}

	ruleAt := func(left int, name string) *model.ZoneRule {
		return &model.ZoneRule{
			Name: name,
			Anchor: model.ZoneAnchor{
				Type:      "fixedRect",
				FixedRect: model.Rect{Left: left, Top: 0, Width: 654, Height: 520},
			},
			Strategy: model.ZoneStrategy{Type: "tile", Gap: 0, WrapMode: "anchor"},
		}
	}

	// Non-transitive tolerance test: 0 / 8 / 16px across different connection orders.
	// Canonical sort always puts left=0 first (bucket 1 absorbs 0 and 8), then 16 starts bucket 2.
	makeProfiles := func(connectedOrder []int64) []model.LiveProfile {
		return []model.LiveProfile{
			{
				UID:         "p3",
				Alias:       "号3",
				Color:       "#7c3aed",
				ConnectedAt: connectedOrder[2],
				Workspace: model.Workspace{
					Version:        2,
					ActivePresetID: "pr3",
					Presets: []model.Preset{{
						ID:               "pr3",
						IndependentSlots: []model.Slot{{ID: "s3", Name: "C", URL: "https://c.com", Selected: model.BoolPtr(true)}},
					}},
				},
				HubMeta: model.HubMeta{
					Placements: map[string]model.CarrierPlacement{
						"ind-s3": {Zone: ruleAt(16, ""), ZoneOrder: 0},
					},
				},
			},
			{
				UID:         "p2",
				Alias:       "号2",
				Color:       "#0f8a5f",
				ConnectedAt: connectedOrder[1],
				Workspace: model.Workspace{
					Version:        2,
					ActivePresetID: "pr2",
					Presets: []model.Preset{{
						ID:               "pr2",
						IndependentSlots: []model.Slot{{ID: "s2", Name: "B", URL: "https://b.com", Selected: model.BoolPtr(true)}},
					}},
				},
				HubMeta: model.HubMeta{
					Placements: map[string]model.CarrierPlacement{
						"ind-s2": {Zone: ruleAt(8, "第一排"), ZoneOrder: 0},
					},
				},
			},
			{
				UID:         "p1",
				Alias:       "号1",
				Color:       "#2457d6",
				ConnectedAt: connectedOrder[0],
				Workspace: model.Workspace{
					Version:        2,
					ActivePresetID: "pr1",
					Presets: []model.Preset{{
						ID:               "pr1",
						IndependentSlots: []model.Slot{{ID: "s1", Name: "A", URL: "https://a.com", Selected: model.BoolPtr(true)}},
					}},
				},
				HubMeta: model.HubMeta{
					Placements: map[string]model.CarrierPlacement{
						"ind-s1": {Zone: ruleAt(0, ""), ZoneOrder: 0},
					},
				},
			},
		}
	}

	projA, _ := ProjectWindowUnits(makeProfiles([]int64{100, 200, 300}), nil, displays)
	projB, _ := ProjectWindowUnits(makeProfiles([]int64{999, 10, 50}), nil, displays)

	if len(projA) != 2 || len(projB) != 2 {
		t.Fatalf("expected 2 zones in both orderings, got %d and %d", len(projA), len(projB))
	}
	if projA[0].Zone.ID != projB[0].Zone.ID || projA[1].Zone.ID != projB[1].Zone.ID {
		t.Fatalf("zoneKeys must be deterministic regardless of ConnectedAt: %s/%s vs %s/%s",
			projA[0].Zone.ID, projA[1].Zone.ID, projB[0].Zone.ID, projB[1].Zone.ID)
	}
	if len(projA[0].Units) != 2 || projA[0].Units[0].ProfileUID != "p1" || projA[0].Units[1].ProfileUID != "p2" {
		t.Fatalf("expected p1 then p2 in bucket 0 sorted by ProfileUID, got %+v", projA[0].Units)
	}
	if projA[0].Zone.Name != "第一排" {
		t.Fatalf("expected bucket 0 to adopt non-empty name '第一排', got %q", projA[0].Zone.Name)
	}
	if len(projA[1].Units) != 1 || projA[1].Units[0].ProfileUID != "p3" {
		t.Fatalf("expected p3 in bucket 1, got %+v", projA[1].Units)
	}
}

func TestInheritanceUnselectedPreservationAndDraftZones(t *testing.T) {
	displays := []model.DisplayInfo{
		{
			ID:       1,
			Label:    "主屏",
			Primary:  true,
			Bounds:   model.Rect{Left: 0, Top: 0, Width: 1920, Height: 1080},
			WorkArea: model.Rect{Left: 0, Top: 0, Width: 1920, Height: 1040},
		},
	}

	locked := model.Rect{Left: 100, Top: 80, Width: 600, Height: 480}
	ffRect := model.Rect{Left: 33, Top: 44, Width: 500, Height: 400}
	savedFFZone := model.ZoneRule{
		Anchor:   model.ZoneAnchor{Type: "monitorArea", DisplayIndex: 0},
		Strategy: model.ZoneStrategy{Type: "freeform"},
	}

	profiles := []model.LiveProfile{
		{
			UID:   "p1",
			Alias: "号1",
			Workspace: model.Workspace{
				Version:        2,
				ActivePresetID: "pr1",
				Options:        model.LayoutOptions{Gap: 6, WrapMode: "screenLeft"},
				Presets: []model.Preset{{
					ID:                 "pr1",
					AnchorMode:         "lockedBounds",
					LockedAnchorBounds: &locked,
					IndependentSlots: []model.Slot{
						{ID: "s1", Name: "继承窗口", URL: "https://a.com", Selected: model.BoolPtr(true)},
						{ID: "s2", Name: "暂不排版", URL: "https://b.com", Selected: model.BoolPtr(false)},
					},
				}},
			},
			HubMeta: model.HubMeta{
				Placements: map[string]model.CarrierPlacement{
					"ind-s2": {Zone: &savedFFZone, ZoneOrder: 1, FreeformRect: &ffRect},
				},
			},
		},
		{
			UID:    "p2",
			Alias:  "已暂停",
			Paused: true,
			Workspace: model.Workspace{
				Version:        2,
				ActivePresetID: "pr2",
				Presets: []model.Preset{{
					ID:               "pr2",
					IndependentSlots: []model.Slot{{ID: "sp", Name: "暂停", URL: "https://p.com", Selected: model.BoolPtr(true)}},
				}},
			},
		},
	}

	draft := model.DefaultZone("draft-1", "草稿区")
	projs, unassigned := ProjectWindowUnits(profiles, []model.LayoutZone{draft}, displays)

	if len(projs) != 2 {
		t.Fatalf("expected 1 active projection + 1 draft projection, got %d", len(projs))
	}
	if projs[0].Zone.Anchor.Type != "fixedRect" || projs[0].Zone.Anchor.FixedRect != locked || projs[0].Zone.Strategy.WrapMode != "screenLeft" {
		t.Fatalf("expected lockedBounds inheritance, got %+v", projs[0].Zone)
	}
	if projs[1].Zone.ID != "draft-1" || len(projs[1].Units) != 0 {
		t.Fatalf("expected draft-1 at end with 0 units, got %+v", projs[1])
	}
	if len(unassigned) != 1 || unassigned[0].CarrierKey != "ind-s2" || unassigned[0].FreeformRect == nil || *unassigned[0].FreeformRect != ffRect {
		t.Fatalf("expected unselected unit to retain FreeformRect in projection, got %+v", unassigned)
	}
}

func TestFollowActiveInheritanceAndOrderPriority(t *testing.T) {
	displays := []model.DisplayInfo{
		{
			ID:       1,
			Label:    "主屏",
			Primary:  true,
			Bounds:   model.Rect{Left: 0, Top: 0, Width: 1920, Height: 1080},
			WorkArea: model.Rect{Left: 0, Top: 0, Width: 1920, Height: 1040},
		},
	}

	profiles := []model.LiveProfile{
		{
			UID:   "p-grp-first",
			Alias: "号1",
			Workspace: model.Workspace{
				Version:        2,
				ActivePresetID: "pr1",
				Options:        model.LayoutOptions{Gap: 4, WrapMode: "screenLeft", OrderPriority: "groupsFirst"},
				Presets: []model.Preset{{
					ID:         "pr1",
					AnchorMode: "followActive",
					IndependentSlots: []model.Slot{
						{ID: "z_ind", Name: "独立1", URL: "https://a.com", Selected: model.BoolPtr(true)},
						{ID: "a_ind", Name: "独立2", URL: "https://b.com", Selected: model.BoolPtr(true)},
					},
					Groups: []model.Group{
						{ID: "g1", Name: "组1", Selected: true, Slots: []model.Slot{{ID: "gs1", URL: "https://g.com"}}},
					},
				}},
			},
		},
		{
			UID:   "p-ind-first",
			Alias: "号2",
			Workspace: model.Workspace{
				Version:        2,
				ActivePresetID: "pr2",
				Options:        model.LayoutOptions{Gap: 4, WrapMode: "screenLeft", OrderPriority: "independentFirst"},
				Presets: []model.Preset{{
					ID:         "pr2",
					AnchorMode: "followActive",
					IndependentSlots: []model.Slot{
						{ID: "i1", Name: "独立A", URL: "https://a.com", Selected: model.BoolPtr(true)},
					},
					Groups: []model.Group{
						{ID: "g2", Name: "组2", Selected: true, Slots: []model.Slot{{ID: "gs2", URL: "https://g2.com"}}},
					},
				}},
			},
		},
	}

	projs, _ := ProjectWindowUnits(profiles, nil, displays)
	if len(projs) != 1 {
		t.Fatalf("expected 1 inherited followActive+tile zone, got %d", len(projs))
	}
	z := projs[0].Zone
	if z.Anchor.Type != "followActive" || z.Strategy.Type != "tile" || z.Strategy.Gap != 4 || z.Strategy.WrapMode != "screenLeft" {
		t.Fatalf("expected followActive + tile(gap=4, screenLeft), got %+v", z)
	}

	// p-grp-first (grp-g1, ind-z_ind, ind-a_ind) followed by p-ind-first (ind-i1, grp-g2) without interleaving
	want := []string{
		"p-grp-first::grp-g1",
		"p-grp-first::ind-z_ind",
		"p-grp-first::ind-a_ind",
		"p-ind-first::ind-i1",
		"p-ind-first::grp-g2",
	}
	if len(projs[0].Units) != len(want) {
		t.Fatalf("expected %d units, got %d", len(want), len(projs[0].Units))
	}
	for i, w := range want {
		if projs[0].Units[i].ID != w {
			t.Fatalf("unit[%d] = %s, want %s", i, projs[0].Units[i].ID, w)
		}
	}
}

func TestGridFixedCellZoneOrderKeepsRowTwoWhenProfileOneOffline(t *testing.T) {
	displays := []model.DisplayInfo{
		{
			ID:       1,
			Label:    "主屏",
			Primary:  true,
			Bounds:   model.Rect{Left: 0, Top: 0, Width: 1920, Height: 1080},
			WorkArea: model.Rect{Left: 0, Top: 0, Width: 1920, Height: 1040},
		},
	}

	gridRule := model.ZoneRule{
		Anchor:   model.ZoneAnchor{Type: "monitorArea", DisplayIndex: 0, AreaPreset: "full"},
		Strategy: model.ZoneStrategy{Type: "grid", Cols: 3, Rows: 2, Gap: 0},
	}

	// Only profile 2 is online, occupying row 2 (cells 3 and 4)
	profiles := []model.LiveProfile{
		{
			UID:   "p2",
			Alias: "号2",
			Workspace: model.Workspace{
				Version:        2,
				ActivePresetID: "pr2",
				Presets: []model.Preset{{
					ID: "pr2",
					IndependentSlots: []model.Slot{
						{ID: "r2c0", Name: "R2C0", URL: "https://a.com", Selected: model.BoolPtr(true)},
						{ID: "r2c1", Name: "R2C1", URL: "https://b.com", Selected: model.BoolPtr(true)},
					},
				}},
			},
			HubMeta: model.HubMeta{
				Placements: map[string]model.CarrierPlacement{
					"ind-r2c0": {Zone: &gridRule, ZoneOrder: 3},
					"ind-r2c1": {Zone: &gridRule, ZoneOrder: 4},
				},
			},
		},
	}

	plan := PlanZones(model.DefaultHubSettings(), profiles, nil, displays, "")
	rMap := plan.RectsByProfile["p2"]
	// 1920x1040 3x2 with winBorderComp=true -> cell height=513+7=520, row 2 top = 520
	if rMap["ind-r2c0"].Top != 520 || rMap["ind-r2c0"].Left != -7 {
		t.Fatalf("expected ind-r2c0 to stay in row 2 col 0 (Top=520, Left=-7), got %+v", rMap["ind-r2c0"])
	}
	if rMap["ind-r2c1"].Top != 520 || rMap["ind-r2c1"].Left != 633 {
		t.Fatalf("expected ind-r2c1 to stay in row 2 col 1 (Top=520, Left=633), got %+v", rMap["ind-r2c1"])
	}
}

func TestFreeformPositionsNoBorderShiftCrossMonitorClampAndOverflow(t *testing.T) {
	displays := []model.DisplayInfo{
		{
			ID:       1,
			Label:    "主屏",
			Primary:  true,
			Bounds:   model.Rect{Left: 0, Top: 0, Width: 2560, Height: 1440},
			WorkArea: model.Rect{Left: 0, Top: 0, Width: 2560, Height: 1400},
		},
		{
			ID:       2,
			Label:    "小副屏",
			Primary:  false,
			Bounds:   model.Rect{Left: 2560, Top: 0, Width: 1280, Height: 720},
			WorkArea: model.Rect{Left: 2560, Top: 0, Width: 1280, Height: 680},
		},
	}

	ffDisplay0 := model.ZoneRule{
		Anchor:   model.ZoneAnchor{Type: "monitorArea", DisplayIndex: 0, AreaPreset: "full"},
		Strategy: model.ZoneStrategy{Type: "freeform"},
	}

	rA := model.Rect{Left: -7, Top: 0, Width: 700, Height: 500}
	rC := model.Rect{Left: 1800, Top: 850, Width: 760, Height: 550}

	// Simulate unchecking B: A and C remain untouched with zero border offset added
	p := model.LiveProfile{
		UID:   "p1",
		Alias: "号1",
		Workspace: model.Workspace{
			Version:        2,
			ActivePresetID: "pr1",
			Presets: []model.Preset{{
				ID: "pr1",
				IndependentSlots: []model.Slot{
					{ID: "a", Name: "A", URL: "https://a.com", Selected: model.BoolPtr(true)},
					{ID: "b", Name: "B", URL: "https://b.com", Selected: model.BoolPtr(false)},
					{ID: "c", Name: "C", URL: "https://c.com", Selected: model.BoolPtr(true)},
					{ID: "d", Name: "D-new", URL: "https://d.com", Selected: model.BoolPtr(true)},
				},
			}},
		},
		HubMeta: model.HubMeta{
			Placements: map[string]model.CarrierPlacement{
				"ind-a":     {Zone: &ffDisplay0, ZoneOrder: 0, FreeformRect: &rA},
				"ind-b":     {Zone: &ffDisplay0, ZoneOrder: 1, FreeformRect: &model.Rect{Left: 500, Top: 200, Width: 600, Height: 400}},
				"ind-c":     {Zone: &ffDisplay0, ZoneOrder: 2, FreeformRect: &rC},
				"ind-d":     {Zone: &ffDisplay0, ZoneOrder: 3, FreeformRect: nil},
			},
		},
	}

	plan := PlanZones(model.DefaultHubSettings(), []model.LiveProfile{p}, nil, displays, "")
	rMap := plan.RectsByProfile["p1"]
	if rMap["ind-a"] != rA {
		t.Fatalf("expected ind-a exact restore %+v without extra 7px offset, got %+v", rA, rMap["ind-a"])
	}
	if rMap["ind-c"] != rC {
		t.Fatalf("expected ind-c exact restore %+v, got %+v", rC, rMap["ind-c"])
	}
	if !rMap["ind-d"].Overflowed {
		t.Fatalf("expected nil-FreeformRect unit ind-d to cascade with Overflowed=true, got %+v", rMap["ind-d"])
	}

	// Move freeform zone to smaller display 1 -> rC must be clamped safely inside 1280x680
	ffDisplay1 := ffDisplay0
	ffDisplay1.Anchor.DisplayIndex = 1
	p.HubMeta.Placements["ind-c"] = model.CarrierPlacement{Zone: &ffDisplay1, ZoneOrder: 0, FreeformRect: &rC}
	p.HubMeta.Placements["ind-a"] = model.CarrierPlacement{Zone: &ffDisplay1, ZoneOrder: 1, FreeformRect: &rA}
	p.HubMeta.Placements["ind-d"] = model.CarrierPlacement{Zone: &ffDisplay1, ZoneOrder: 2, FreeformRect: nil}

	plan2 := PlanZones(model.DefaultHubSettings(), []model.LiveProfile{p}, nil, displays, "")
	rc2 := plan2.RectsByProfile["p1"]["ind-c"]
	if rc2.Left+rc2.Width > 2560+1280+7 || rc2.Top+rc2.Height > 680+7 {
		t.Fatalf("expected ind-c clamped within smaller monitor bounds, got %+v", rc2)
	}
	ra2 := plan2.RectsByProfile["p1"]["ind-a"]
	if ra2.Left != 2560-7 || ra2.Top != 0 || ra2.Width != 700 || ra2.Height != 500 {
		t.Fatalf("expected ind-a translated to display 1 relative pos, got %+v", ra2)
	}
}

func TestPlanZonesMultiMonitorStrategies(t *testing.T) {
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
			Label:    "左侧副屏",
			Primary:  false,
			Bounds:   model.Rect{Left: -1920, Top: 0, Width: 1920, Height: 1080},
			WorkArea: model.Rect{Left: -1920, Top: 0, Width: 1920, Height: 1040},
		},
	}

	z1 := model.ZoneRule{
		Name:     "主屏左半网格",
		Anchor:   model.ZoneAnchor{Type: "monitorArea", DisplayIndex: 0, AreaPreset: "leftHalf"},
		Strategy: model.ZoneStrategy{Type: "grid", Cols: 1, Rows: 2, Gap: 0},
	}
	z2 := model.ZoneRule{
		Name:     "副屏阶梯叠放",
		Anchor:   model.ZoneAnchor{Type: "monitorArea", DisplayIndex: 1, AreaPreset: "full"},
		Strategy: model.ZoneStrategy{Type: "cascade", OffsetX: 30, OffsetY: 30},
	}
	z3 := model.ZoneRule{
		Name:     "固定同位叠放",
		Anchor:   model.ZoneAnchor{Type: "fixedRect", FixedRect: model.Rect{Left: 1000, Top: 100, Width: 600, Height: 500}},
		Strategy: model.ZoneStrategy{Type: "stack"},
	}

	settings := model.HubSettings{
		Version: 3,
		Global:  model.GlobalDesktopSettings{WinBorderComp: false},
	}

	profiles := []model.LiveProfile{
		{
			UID:   "p1",
			Alias: "号1",
			Color: "#2457d6",
			Workspace: model.Workspace{
				Version:        2,
				ActivePresetID: "pr1",
				Presets: []model.Preset{{
					ID: "pr1",
					IndependentSlots: []model.Slot{
						{ID: "a", Name: "主屏1", URL: "https://a.com", Selected: model.BoolPtr(true)},
						{ID: "b", Name: "副屏1", URL: "https://b.com", Selected: model.BoolPtr(true)},
						{ID: "c", Name: "副屏2", URL: "https://c.com", Selected: model.BoolPtr(true)},
						{ID: "d", Name: "叠放1", URL: "https://d.com", Selected: model.BoolPtr(true)},
						{ID: "e", Name: "叠放2", URL: "https://e.com", Selected: model.BoolPtr(true)},
					},
				}},
			},
			HubMeta: model.HubMeta{
				Placements: map[string]model.CarrierPlacement{
					"ind-a": {Zone: &z1, ZoneOrder: 0},
					"ind-b": {Zone: &z2, ZoneOrder: 0},
					"ind-c": {Zone: &z2, ZoneOrder: 1},
					"ind-d": {Zone: &z3, ZoneOrder: 0},
					"ind-e": {Zone: &z3, ZoneOrder: 1},
				},
			},
		},
	}

	plan := PlanZones(settings, profiles, nil, displays, "")
	if plan.TotalAligned != 5 {
		t.Fatalf("expected 5 aligned windows, got %d", plan.TotalAligned)
	}

	rMap := plan.RectsByProfile["p1"]
	if rMap["ind-a"].Width != 960 || rMap["ind-a"].Height != 520 || rMap["ind-a"].Left != 0 {
		t.Fatalf("unexpected z1 rect: %+v", rMap["ind-a"])
	}
	if rMap["ind-b"].Left != -1920 || rMap["ind-c"].Left != -1890 || rMap["ind-c"].Top != 30 {
		t.Fatalf("unexpected z2 cascade rects: b=%+v c=%+v", rMap["ind-b"], rMap["ind-c"])
	}
	if rMap["ind-d"] != rMap["ind-e"] || rMap["ind-d"].Left != 1000 {
		t.Fatalf("unexpected z3 stack rects: d=%+v e=%+v", rMap["ind-d"], rMap["ind-e"])
	}
	z3Key := model.DeriveZoneKey(z3)
	zOrder := plan.ZOrderByZone[z3Key]
	if len(zOrder) != 2 || zOrder[0].CarrierKey != "ind-e" || zOrder[1].CarrierKey != "ind-d" {
		t.Fatalf("unexpected z3 ZOrder: %+v", zOrder)
	}
	if len(plan.PreviewTilesByDisplay["0"]) != 3 || len(plan.PreviewTilesByDisplay["1"]) != 2 {
		t.Fatalf("unexpected preview split across displays: d0=%d d1=%d", len(plan.PreviewTilesByDisplay["0"]), len(plan.PreviewTilesByDisplay["1"]))
	}
}

func TestResolveZoneRectsCustomTileSizeFitsZeroOverflow(t *testing.T) {
	displays := []model.DisplayInfo{
		{
			ID:       1,
			Label:    "主屏",
			Primary:  true,
			Bounds:   model.Rect{Left: 0, Top: 0, Width: 2560, Height: 1440},
			WorkArea: model.Rect{Left: 0, Top: 0, Width: 2560, Height: 1368},
		},
	}

	zone := model.LayoutZone{
		ID:   "z-tile",
		Name: "平铺区",
		Anchor: model.ZoneAnchor{
			Type:         "monitorArea",
			DisplayIndex: 0,
			AreaPreset:   "full",
		},
		Strategy: model.ZoneStrategy{
			Type:       "tile",
			Gap:        0,
			WrapMode:   "anchor",
			TileWidth:  640,
			TileHeight: 450,
		},
	}
	units := make([]model.WindowUnit, 12)
	rects, _, _ := ResolveZoneRects(zone, units, displays, true, nil)
	if len(rects) != 12 {
		t.Fatalf("expected 12 rects, got %d", len(rects))
	}
	for i, r := range rects {
		if r.Overflowed {
			t.Fatalf("rect %d should not overflow with 640x450 on 2560x1368: %+v", i, r)
		}
		if r.Width != 640 || r.Height != 450 {
			t.Fatalf("expected 640x450, got %+v", r)
		}
	}
}

func TestComputeGridPositionsForUnitsMonotonicAndNoBackwardWrap(t *testing.T) {
	wa := model.Rect{Left: 0, Top: 0, Width: 1920, Height: 1040}

	// Case 1: 4x5 grid (capacity=20) with units #0..#15 at ZoneOrder 4..19 and #16..#19 at ZoneOrder 20..23.
	// Must compact monotonically 0..19 instead of wrapping #16..#19 backward into Row 1 (cells 0..3).
	units20 := make([]model.WindowUnit, 20)
	for i := 0; i < 20; i++ {
		units20[i] = model.WindowUnit{ID: fmt.Sprintf("u-%d", i), ZoneOrder: 4 + i}
	}
	want20 := ComputeGridPositions(wa, 4, 5, 20, 0, true)
	got20 := ComputeGridPositionsForUnits(wa, 4, 5, units20, 0, true)
	if len(got20) != 20 {
		t.Fatalf("expected 20 rects, got %d", len(got20))
	}
	if got20[0] != want20[0] || got20[16] != want20[16] {
		t.Fatalf("expected units[0] at Row1Col0=%+v and units[16] at Row5Col0=%+v, got [0]=%+v [16]=%+v",
			want20[0], want20[16], got20[0], got20[16])
	}
	for i := range want20 {
		if got20[i] != want20[i] {
			t.Fatalf("unit[%d] rect = %+v, want sequential %+v", i, got20[i], want20[i])
		}
	}

	// Case 2: Duplicate ZoneOrder collision (0, 0, 1, 1 in 2x2 grid) -> sequential 0..3.
	unitsDup := []model.WindowUnit{
		{ID: "a", ZoneOrder: 0},
		{ID: "b", ZoneOrder: 0},
		{ID: "c", ZoneOrder: 1},
		{ID: "d", ZoneOrder: 1},
	}
	want4 := ComputeGridPositions(wa, 2, 2, 4, 0, true)
	gotDup := ComputeGridPositionsForUnits(wa, 2, 2, unitsDup, 0, true)
	for i := range want4 {
		if gotDup[i] != want4[i] {
			t.Fatalf("dup unit[%d] rect = %+v, want sequential %+v", i, gotDup[i], want4[i])
		}
	}

	// Case 3: Sparse offline hole preserved (ZoneOrder 3, 4 in 3x2) + inherited ZoneOrder 100000 -> cell 5.
	unitsSparse := []model.WindowUnit{
		{ID: "r2c0", ZoneOrder: 3},
		{ID: "r2c1", ZoneOrder: 4},
		{ID: "r2c2", ZoneOrder: 100000},
	}
	all6 := ComputeGridPositions(wa, 3, 2, 6, 0, true)
	gotSparse := ComputeGridPositionsForUnits(wa, 3, 2, unitsSparse, 0, true)
	if gotSparse[0] != all6[3] || gotSparse[1] != all6[4] || gotSparse[2] != all6[5] {
		t.Fatalf("expected sparse cells 3,4,5, got %+v vs %+v", gotSparse, all6[3:])
	}
}
