package coordinator

import (
	"fmt"
	"testing"

	"chrome-window-tiler-hub/internal/model"
)

func makeV3Carrier(id, name string, selected bool, url string, meta *model.HubCarrierMeta) model.Carrier {
	c := model.Carrier{
		ID:       id,
		Name:     name,
		Selected: selected,
		Tabs:     []model.TabSlot{{ID: "tab-" + id, Name: name, URL: url}},
	}
	if meta != nil {
		c.SetHubMeta(meta)
	}
	return c
}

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
		fr := model.Rect{Left: left, Top: 0, Width: 640, Height: 520}
		return &model.ZoneRule{
			Name:     name,
			Anchor:   model.ZoneAnchor{Type: "fixedRect", FixedRect: &fr},
			Strategy: model.ZoneStrategy{Type: "tile", Tile: &model.TileStrategy{Gap: 0, WrapMode: "anchor"}},
		}
	}

	makeProfiles := func(connectedOrder []int64) []model.LiveProfile {
		return []model.LiveProfile{
			{
				UID:         "p3",
				Alias:       "号3",
				Color:       "#7c3aed",
				ConnectedAt: connectedOrder[2],
				Workspace: model.Workspace{
					Version:        3,
					ActivePresetID: "pr3",
					Presets: []model.Preset{{
						ID:       "pr3",
						Carriers: []model.Carrier{makeV3Carrier("c3", "C", true, "https://c.com", &model.HubCarrierMeta{Rule: ruleAt(16, ""), Rank: model.RankForIndex(0)})},
					}},
				},
			},
			{
				UID:         "p2",
				Alias:       "号2",
				Color:       "#0f8a5f",
				ConnectedAt: connectedOrder[1],
				Workspace: model.Workspace{
					Version:        3,
					ActivePresetID: "pr2",
					Presets: []model.Preset{{
						ID:       "pr2",
						Carriers: []model.Carrier{makeV3Carrier("c2", "B", true, "https://b.com", &model.HubCarrierMeta{Rule: ruleAt(3, ""), Rank: model.RankForIndex(0)})},
					}},
				},
			},
			{
				UID:         "p1",
				Alias:       "号1",
				Color:       "#2457d6",
				ConnectedAt: connectedOrder[0],
				Workspace: model.Workspace{
					Version:        3,
					ActivePresetID: "pr1",
					Presets: []model.Preset{{
						ID:       "pr1",
						Carriers: []model.Carrier{makeV3Carrier("c1", "A", true, "https://a.com", &model.HubCarrierMeta{Rule: ruleAt(0, ""), Rank: model.RankForIndex(0)})},
					}},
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
	if len(projA[1].Units) != 1 || projA[1].Units[0].ProfileUID != "p3" {
		t.Fatalf("expected p3 in bucket 1, got %+v", projA[1].Units)
	}
}

func TestDefaultRuleInheritanceUnselectedPreservationAndDraftZones(t *testing.T) {
	displays := []model.DisplayInfo{
		{
			ID:       1,
			Label:    "主屏",
			Primary:  true,
			Bounds:   model.Rect{Left: 0, Top: 0, Width: 1920, Height: 1080},
			WorkArea: model.Rect{Left: 0, Top: 0, Width: 1920, Height: 1040},
		},
	}

	locked := model.Rect{Left: 96, Top: 80, Width: 600, Height: 480}
	ffRect := model.Rect{Left: 33, Top: 44, Width: 500, Height: 400}
	savedFFZone := model.ZoneRule{
		Anchor:   model.ZoneAnchor{Type: "monitorArea", MonitorArea: &model.MonitorAreaAnchor{Display: model.DisplayRefForIndex(0), AreaPreset: "full"}},
		Strategy: model.ZoneStrategy{Type: "freeform"},
	}

	profiles := []model.LiveProfile{
		{
			UID:   "p1",
			Alias: "号1",
			Workspace: model.Workspace{
				Version:        3,
				ActivePresetID: "pr1",
				Presets: []model.Preset{{
					ID: "pr1",
					DefaultRule: model.ZoneRule{
						Anchor:   model.ZoneAnchor{Type: "fixedRect", FixedRect: &locked},
						Strategy: model.ZoneStrategy{Type: "tile", Tile: &model.TileStrategy{Gap: 6, WrapMode: "screenLeft"}},
					},
					Carriers: []model.Carrier{
						makeV3Carrier("c1", "继承窗口", true, "https://a.com", nil),
						makeV3Carrier("c2", "暂不排版", false, "https://b.com", &model.HubCarrierMeta{Rule: &savedFFZone, Rank: model.RankForIndex(1), FreeformRect: &ffRect}),
					},
				}},
			},
		},
		{
			UID:    "p2",
			Alias:  "已暂停",
			Paused: true,
			Workspace: model.Workspace{
				Version:        3,
				ActivePresetID: "pr2",
				Presets: []model.Preset{{
					ID:       "pr2",
					Carriers: []model.Carrier{makeV3Carrier("cp", "暂停", true, "https://p.com", nil)},
				}},
			},
		},
	}

	draft := model.DefaultZone("draft-1", "草稿区")
	projs, unassigned := ProjectWindowUnits(profiles, []model.LayoutZone{draft}, displays)

	if len(projs) != 2 {
		t.Fatalf("expected 1 active projection + 1 draft projection, got %d", len(projs))
	}
	if projs[0].Zone.Anchor.Type != "fixedRect" || projs[0].Zone.Anchor.FixedRect == nil ||
		*projs[0].Zone.Anchor.FixedRect != locked || projs[0].Zone.Strategy.Tile == nil ||
		projs[0].Zone.Strategy.Tile.WrapMode != "screenLeft" {
		t.Fatalf("expected DefaultRule inheritance, got %+v", projs[0].Zone)
	}
	if projs[0].Units[0].HasRuleOverride {
		t.Fatalf("expected unit using Preset.DefaultRule to have HasRuleOverride=false")
	}
	if projs[1].Zone.ID != "draft-1" || len(projs[1].Units) != 0 {
		t.Fatalf("expected draft-1 at end with 0 units, got %+v", projs[1])
	}
	if len(unassigned) != 1 || unassigned[0].CarrierID != "c2" || unassigned[0].FreeformRect == nil || *unassigned[0].FreeformRect != ffRect {
		t.Fatalf("expected unselected unit to retain FreeformRect in projection, got %+v", unassigned)
	}
}

func TestUnifiedCarriersPreserveMixedOrderAcrossProfiles(t *testing.T) {
	displays := []model.DisplayInfo{
		{
			ID:       1,
			Label:    "主屏",
			Primary:  true,
			Bounds:   model.Rect{Left: 0, Top: 0, Width: 1920, Height: 1080},
			WorkArea: model.Rect{Left: 0, Top: 0, Width: 1920, Height: 1040},
		},
	}

	sharedDefault := model.ZoneRule{
		Anchor:   model.ZoneAnchor{Type: "followActive"},
		Strategy: model.ZoneStrategy{Type: "tile", Tile: &model.TileStrategy{Gap: 4, WrapMode: "screenLeft"}},
	}

	profiles := []model.LiveProfile{
		{
			UID:   "p1",
			Alias: "号1",
			Workspace: model.Workspace{
				Version:        3,
				ActivePresetID: "pr1",
				Presets: []model.Preset{{
					ID:          "pr1",
					DefaultRule: sharedDefault,
					Carriers: []model.Carrier{
						{ID: "g1", Name: "组1", Selected: true, Tabs: []model.TabSlot{{ID: "t1", URL: "https://g.com"}, {ID: "t2", URL: "https://g2.com"}}},
						makeV3Carrier("z_ind", "独立1", true, "https://a.com", nil),
						makeV3Carrier("a_ind", "独立2", true, "https://b.com", nil),
					},
				}},
			},
		},
		{
			UID:   "p2",
			Alias: "号2",
			Workspace: model.Workspace{
				Version:        3,
				ActivePresetID: "pr2",
				Presets: []model.Preset{{
					ID:          "pr2",
					DefaultRule: sharedDefault,
					Carriers: []model.Carrier{
						makeV3Carrier("i1", "独立A", true, "https://a.com", nil),
						{ID: "g2", Name: "组2", Selected: true, Tabs: []model.TabSlot{{ID: "t3", URL: "https://g2.com"}}},
					},
				}},
			},
		},
	}

	projs, _ := ProjectWindowUnits(profiles, nil, displays)
	if len(projs) != 1 {
		t.Fatalf("expected 1 inherited followActive+tile zone, got %d", len(projs))
	}
	want := []string{"p1::g1", "p1::z_ind", "p1::a_ind", "p2::i1", "p2::g2"}
	if len(projs[0].Units) != len(want) {
		t.Fatalf("expected %d units, got %d", len(want), len(projs[0].Units))
	}
	for i, w := range want {
		if projs[0].Units[i].ID != w {
			t.Fatalf("unit[%d] = %s, want %s", i, projs[0].Units[i].ID, w)
		}
	}
}

func TestGridDenseOrderPacksOnlineUnitsFromRowOne(t *testing.T) {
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
		Anchor:   model.ZoneAnchor{Type: "monitorArea", MonitorArea: &model.MonitorAreaAnchor{Display: model.DisplayRefForIndex(0), AreaPreset: "full"}},
		Strategy: model.ZoneStrategy{Type: "grid", Grid: &model.GridStrategy{Cols: 3, Rows: 2, Gap: 0}},
	}

	profiles := []model.LiveProfile{
		{
			UID:   "p2",
			Alias: "号2",
			Workspace: model.Workspace{
				Version:        3,
				ActivePresetID: "pr2",
				Presets: []model.Preset{{
					ID:          "pr2",
					DefaultRule: gridRule,
					Carriers: []model.Carrier{
						makeV3Carrier("r2c0", "R2C0", true, "https://a.com", &model.HubCarrierMeta{Rule: &gridRule, Rank: model.RankForIndex(3)}),
						makeV3Carrier("r2c1", "R2C1", true, "https://b.com", &model.HubCarrierMeta{Rule: &gridRule, Rank: model.RankForIndex(4)}),
					},
				}},
			},
		},
	}

	plan := PlanZones(model.DefaultHubSettings(), profiles, nil, displays, "")
	rMap := plan.RectsByProfile["p2"]
	if rMap["r2c0"].Top != 0 || rMap["r2c0"].Left != -7 {
		t.Fatalf("expected r2c0 in row 1 col 0 (Top=0, Left=-7), got %+v", rMap["r2c0"])
	}
	if rMap["r2c1"].Top != 0 || rMap["r2c1"].Left != 633 {
		t.Fatalf("expected r2c1 in row 1 col 1 (Top=0, Left=633), got %+v", rMap["r2c1"])
	}
	if plan.ZoneProjections[0].Units[0].TargetRect != rMap["r2c0"] {
		t.Fatalf("Layout IR mismatch: unit.TargetRect=%+v vs rMap=%+v", plan.ZoneProjections[0].Units[0].TargetRect, rMap["r2c0"])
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
		Anchor:   model.ZoneAnchor{Type: "monitorArea", MonitorArea: &model.MonitorAreaAnchor{Display: model.DisplayRefForIndex(0), AreaPreset: "full"}},
		Strategy: model.ZoneStrategy{Type: "freeform"},
	}

	rA := model.Rect{Left: -7, Top: 0, Width: 700, Height: 500}
	rC := model.Rect{Left: 1800, Top: 850, Width: 760, Height: 550}

	p := model.LiveProfile{
		UID:   "p1",
		Alias: "号1",
		Workspace: model.Workspace{
			Version:        3,
			ActivePresetID: "pr1",
			Presets: []model.Preset{{
				ID: "pr1",
				Carriers: []model.Carrier{
					makeV3Carrier("a", "A", true, "https://a.com", &model.HubCarrierMeta{Rule: &ffDisplay0, Rank: model.RankForIndex(0), FreeformRect: &rA}),
					makeV3Carrier("b", "B", false, "https://b.com", &model.HubCarrierMeta{Rule: &ffDisplay0, Rank: model.RankForIndex(1), FreeformRect: &model.Rect{Left: 500, Top: 200, Width: 600, Height: 400}}),
					makeV3Carrier("c", "C", true, "https://c.com", &model.HubCarrierMeta{Rule: &ffDisplay0, Rank: model.RankForIndex(2), FreeformRect: &rC}),
					makeV3Carrier("d", "D-new", true, "https://d.com", &model.HubCarrierMeta{Rule: &ffDisplay0, Rank: model.RankForIndex(3), FreeformRect: nil}),
				},
			}},
		},
	}

	plan := PlanZones(model.DefaultHubSettings(), []model.LiveProfile{p}, nil, displays, "")
	rMap := plan.RectsByProfile["p1"]
	if rMap["a"].Rect != rA || rMap["a"].Overflowed {
		t.Fatalf("expected a exact restore %+v without extra 7px offset, got %+v", rA, rMap["a"])
	}
	if rMap["c"].Rect != rC || rMap["c"].Overflowed {
		t.Fatalf("expected c exact restore %+v, got %+v", rC, rMap["c"])
	}
	if !rMap["d"].Overflowed {
		t.Fatalf("expected nil-FreeformRect unit d to cascade with Overflowed=true, got %+v", rMap["d"])
	}

	ffDisplay1 := model.ZoneRule{
		Anchor:   model.ZoneAnchor{Type: "monitorArea", MonitorArea: &model.MonitorAreaAnchor{Display: model.DisplayRefForIndex(1), AreaPreset: "full"}},
		Strategy: model.ZoneStrategy{Type: "freeform"},
	}
	p.Workspace.Presets[0].Carriers[2].SetHubMeta(&model.HubCarrierMeta{Rule: &ffDisplay1, Rank: model.RankForIndex(0), FreeformRect: &rC})
	p.Workspace.Presets[0].Carriers[0].SetHubMeta(&model.HubCarrierMeta{Rule: &ffDisplay1, Rank: model.RankForIndex(1), FreeformRect: &rA})
	p.Workspace.Presets[0].Carriers[3].SetHubMeta(&model.HubCarrierMeta{Rule: &ffDisplay1, Rank: model.RankForIndex(2), FreeformRect: nil})

	plan2 := PlanZones(model.DefaultHubSettings(), []model.LiveProfile{p}, nil, displays, "")
	rc2 := plan2.RectsByProfile["p1"]["c"]
	if rc2.Left+rc2.Width > 2560+1280+7 || rc2.Top+rc2.Height > 680+7 {
		t.Fatalf("expected c clamped within smaller monitor bounds, got %+v", rc2)
	}
	ra2 := plan2.RectsByProfile["p1"]["a"]
	if ra2.Left != 2560-7 || ra2.Top != 0 || ra2.Width != 700 || ra2.Height != 500 {
		t.Fatalf("expected a translated to display 1 relative pos, got %+v", ra2)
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
		Anchor:   model.ZoneAnchor{Type: "monitorArea", MonitorArea: &model.MonitorAreaAnchor{Display: model.DisplayRefForIndex(0), AreaPreset: "leftHalf"}},
		Strategy: model.ZoneStrategy{Type: "grid", Grid: &model.GridStrategy{Cols: 1, Rows: 2, Gap: 0}},
	}
	z2 := model.ZoneRule{
		Name:     "副屏阶梯叠放",
		Anchor:   model.ZoneAnchor{Type: "monitorArea", MonitorArea: &model.MonitorAreaAnchor{Display: model.DisplayRefForIndex(1), AreaPreset: "full"}},
		Strategy: model.ZoneStrategy{Type: "cascade", Cascade: &model.CascadeStrategy{OffsetX: 30, OffsetY: 30}},
	}
	z3Rect := model.Rect{Left: 1000, Top: 96, Width: 600, Height: 504}
	z3 := model.ZoneRule{
		Name:     "固定同位叠放",
		Anchor:   model.ZoneAnchor{Type: "fixedRect", FixedRect: &z3Rect},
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
				Version:        3,
				ActivePresetID: "pr1",
				Presets: []model.Preset{{
					ID: "pr1",
					Carriers: []model.Carrier{
						makeV3Carrier("a", "主屏1", true, "https://a.com", &model.HubCarrierMeta{Rule: &z1, Rank: model.RankForIndex(0)}),
						makeV3Carrier("b", "副屏1", true, "https://b.com", &model.HubCarrierMeta{Rule: &z2, Rank: model.RankForIndex(0)}),
						makeV3Carrier("c", "副屏2", true, "https://c.com", &model.HubCarrierMeta{Rule: &z2, Rank: model.RankForIndex(1)}),
						makeV3Carrier("d", "叠放1", true, "https://d.com", &model.HubCarrierMeta{Rule: &z3, Rank: model.RankForIndex(0)}),
						makeV3Carrier("e", "叠放2", true, "https://e.com", &model.HubCarrierMeta{Rule: &z3, Rank: model.RankForIndex(1)}),
					},
				}},
			},
		},
	}

	plan := PlanZones(settings, profiles, nil, displays, "")
	if plan.TotalAligned != 5 {
		t.Fatalf("expected 5 aligned windows, got %d", plan.TotalAligned)
	}

	rMap := plan.RectsByProfile["p1"]
	if rMap["a"].Width != 960 || rMap["a"].Height != 520 || rMap["a"].Left != 0 {
		t.Fatalf("unexpected z1 rect: %+v", rMap["a"])
	}
	if rMap["b"].Left != -1920 || rMap["c"].Left != -1890 || rMap["c"].Top != 30 {
		t.Fatalf("unexpected z2 cascade rects: b=%+v c=%+v", rMap["b"], rMap["c"])
	}
	if rMap["d"] != rMap["e"] || rMap["d"].Left != 1000 {
		t.Fatalf("unexpected z3 stack rects: d=%+v e=%+v", rMap["d"], rMap["e"])
	}
	z3Key := model.DeriveZoneKey(z3)
	zOrder := plan.ZOrderByZone[z3Key]
	if len(zOrder) != 2 || zOrder[0].CarrierID != "e" || zOrder[1].CarrierID != "d" {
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
			Type:        "monitorArea",
			MonitorArea: &model.MonitorAreaAnchor{Display: model.DisplayRefForIndex(0), AreaPreset: "full"},
		},
		Strategy: model.ZoneStrategy{
			Type: "tile",
			Tile: &model.TileStrategy{
				Gap:      0,
				WrapMode: "anchor",
				Width:    640,
				Height:   448,
			},
		},
	}
	units := make([]model.WindowUnit, 12)
	rects, _, _, _ := ResolveZoneRects(zone, units, displays, true, nil)
	if len(rects) != 12 {
		t.Fatalf("expected 12 rects, got %d", len(rects))
	}
	for i, r := range rects {
		if r.Overflowed {
			t.Fatalf("rect %d should not overflow with 640x448 on 2560x1368: %+v", i, r)
		}
		if r.Width != 640 || r.Height != 448 {
			t.Fatalf("expected 640x448, got %+v", r)
		}
	}
}

func TestGridDenseOrderNeverWrapsBackwardOnSparseOrDuplicateRanks(t *testing.T) {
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
		Anchor:   model.ZoneAnchor{Type: "monitorArea", MonitorArea: &model.MonitorAreaAnchor{Display: model.DisplayRefForIndex(0), AreaPreset: "full"}},
		Strategy: model.ZoneStrategy{Type: "grid", Grid: &model.GridStrategy{Cols: 4, Rows: 5, Gap: 0}},
	}

	carriers := make([]model.Carrier, 20)
	for i := 0; i < 20; i++ {
		id := fmt.Sprintf("u%02d", i)
		r := gridRule
		carriers[i] = makeV3Carrier(id, id, true, "https://example.com/"+id, &model.HubCarrierMeta{Rule: &r, Rank: model.RankForIndex(4 + i)})
	}
	prof := model.LiveProfile{
		UID:   "p1",
		Alias: "号1",
		Workspace: model.Workspace{
			Version:        3,
			ActivePresetID: "pr1",
			Presets:        []model.Preset{{ID: "pr1", DefaultRule: gridRule, Carriers: carriers}},
		},
	}

	plan := PlanZones(model.DefaultHubSettings(), []model.LiveProfile{prof}, nil, displays, "")
	want := ComputeGridPositions(displays[0].WorkArea, 4, 5, 20, 0, true)
	units := plan.ZoneProjections[0].Units
	if len(units) != 20 {
		t.Fatalf("expected 20 units, got %d", len(units))
	}
	for i, u := range units {
		if u.TargetRect != want[i] {
			t.Fatalf("unit[%d] TargetRect=%+v, want sequential %+v", i, u.TargetRect, want[i])
		}
	}
}
