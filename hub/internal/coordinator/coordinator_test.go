package coordinator

import (
	"testing"

	"chrome-window-tiler-hub/internal/model"
)

func TestProjectWindowUnitsFollowsExtensionSelectionAndZoneStickers(t *testing.T) {
	settings := model.DefaultHubSettings()
	z2 := model.DefaultZone("zone-2", "副屏叠放")
	settings.Zones = append(settings.Zones, z2)

	profiles := []model.LiveProfile{
		{
			UID:         "p1",
			Alias:       "号1",
			Color:       "#2457d6",
			ConnectedAt: 100,
			Workspace: model.Workspace{
				Version:        2,
				ActivePresetID: "pr1",
				Presets: []model.Preset{{
					ID: "pr1",
					IndependentSlots: []model.Slot{
						{ID: "s1", Name: "群A", URL: "https://a.com", Selected: model.BoolPtr(true)},
						{ID: "s2", Name: "群B", URL: "https://b.com", Selected: model.BoolPtr(true)},
						{ID: "s3", Name: "隐藏页", URL: "https://c.com", Selected: model.BoolPtr(false)},
					},
					Groups: []model.Group{
						{
							ID:       "g1",
							Name:     "组1",
							Selected: true,
							Slots:    []model.Slot{{ID: "gs1", Name: "页1", URL: "https://d.com"}},
						},
					},
				}},
			},
			HubMeta: model.HubMeta{
				Placements: map[string]model.CarrierPlacement{
					"ind-s2": {ZoneID: "zone-2", ZoneOrder: 0},
					"grp-g1": {ZoneID: "zone-deleted", ZoneOrder: 0}, // deleted zone -> falls back to zone-1
				},
			},
		},
		{
			UID:         "p2-paused",
			Alias:       "已暂停",
			Paused:      true,
			ConnectedAt: 200,
			Workspace: model.Workspace{
				Version:        2,
				ActivePresetID: "pr2",
				Presets: []model.Preset{{
					ID:               "pr2",
					IndependentSlots: []model.Slot{{ID: "sp1", Name: "暂停页", URL: "https://p.com", Selected: model.BoolPtr(true)}},
				}},
			},
		},
	}

	projections, unassigned := ProjectWindowUnits(settings, profiles)
	if len(projections) != 2 {
		t.Fatalf("expected 2 zone projections, got %d", len(projections))
	}
	if len(projections[0].Units) != 2 {
		t.Fatalf("expected zone-1 to receive s1 + deleted-zone fallback grp-g1, got %d", len(projections[0].Units))
	}
	if len(projections[1].Units) != 1 || projections[1].Units[0].CarrierKey != "ind-s2" {
		t.Fatalf("expected zone-2 to receive ind-s2, got %+v", projections[1].Units)
	}
	if len(unassigned) != 1 || unassigned[0].CarrierKey != "ind-s3" {
		t.Fatalf("expected ind-s3 in unassigned, got %+v", unassigned)
	}
}

func TestPlanZonesMultiMonitorStrategiesAndSingleProfileSplit(t *testing.T) {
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

	z1 := model.LayoutZone{
		ID:   "z1",
		Name: "主屏左半网格",
		Anchor: model.ZoneAnchor{
			Type:         "monitorArea",
			DisplayIndex: 0,
			AreaPreset:   "leftHalf",
		},
		Strategy: model.ZoneStrategy{
			Type: "grid",
			Cols: 1,
			Rows: 2,
			Gap:  0,
		},
	}
	z2 := model.LayoutZone{
		ID:   "z2",
		Name: "副屏阶梯叠放",
		Anchor: model.ZoneAnchor{
			Type:         "monitorArea",
			DisplayIndex: 1,
			AreaPreset:   "full",
		},
		Strategy: model.ZoneStrategy{
			Type:    "cascade",
			OffsetX: 30,
			OffsetY: 30,
		},
	}
	z3 := model.LayoutZone{
		ID:   "z3",
		Name: "固定同位叠放",
		Anchor: model.ZoneAnchor{
			Type:      "fixedRect",
			FixedRect: model.Rect{Left: 1000, Top: 100, Width: 600, Height: 500},
		},
		Strategy: model.ZoneStrategy{Type: "stack"},
	}

	settings := model.HubSettings{
		Version: 2,
		Global:  model.GlobalDesktopSettings{WinBorderComp: false},
		Zones:   []model.LayoutZone{z1, z2, z3},
	}

	profiles := []model.LiveProfile{
		{
			UID:         "p1",
			Alias:       "号1",
			Color:       "#2457d6",
			ConnectedAt: 10,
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
					"ind-a": {ZoneID: "z1", ZoneOrder: 0},
					"ind-b": {ZoneID: "z2", ZoneOrder: 0},
					"ind-c": {ZoneID: "z2", ZoneOrder: 1},
					"ind-d": {ZoneID: "z3", ZoneOrder: 0},
					"ind-e": {ZoneID: "z3", ZoneOrder: 1},
				},
			},
		},
	}

	plan := PlanZones(settings, profiles, displays, "")
	if plan.TotalAligned != 5 {
		t.Fatalf("expected 5 aligned windows, got %d", plan.TotalAligned)
	}

	rMap := plan.RectsByProfile["p1"]
	// z1 leftHalf 960x1040 1x2 grid -> 960x520 @ (0,0)
	if rMap["ind-a"].Width != 960 || rMap["ind-a"].Height != 520 || rMap["ind-a"].Left != 0 {
		t.Fatalf("unexpected z1 rect: %+v", rMap["ind-a"])
	}
	// z2 negative-coord left monitor cascade -> ind-b at (-1920,0), ind-c at (-1890,30)
	if rMap["ind-b"].Left != -1920 || rMap["ind-c"].Left != -1890 || rMap["ind-c"].Top != 30 {
		t.Fatalf("unexpected z2 cascade rects: b=%+v c=%+v", rMap["ind-b"], rMap["ind-c"])
	}
	// z3 stack -> exact same rect, plus back-to-front Z-order [ind-e, ind-d]
	if rMap["ind-d"] != rMap["ind-e"] || rMap["ind-d"].Left != 1000 {
		t.Fatalf("unexpected z3 stack rects: d=%+v e=%+v", rMap["ind-d"], rMap["ind-e"])
	}
	zOrder := plan.ZOrderByZone["z3"]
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

	rects, _, _ := ResolveZoneRects(zone, 12, displays, true, nil)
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
