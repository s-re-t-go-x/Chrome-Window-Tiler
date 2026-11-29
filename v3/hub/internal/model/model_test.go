package model

import (
	"regexp"
	"testing"
)

func TestNormalizeZoneRulePrunesIrrelevantFields(t *testing.T) {
	// freeform forces monitorArea(display, "full") and clears all other strategy/anchor branches
	ff := NormalizeZoneRule(ZoneRule{
		Name: "  自定义散窗  ",
		Anchor: ZoneAnchor{
			Type:        "fixedRect",
			MonitorArea: &MonitorAreaAnchor{Display: DisplayRefForIndex(2), AreaPreset: "leftHalf"},
			FixedRect:   &Rect{Left: 100, Top: 100, Width: 800, Height: 600},
		},
		Strategy: ZoneStrategy{
			Type:    "freeform",
			Tile:    &TileStrategy{Gap: 12, WrapMode: "screenLeft", Width: 640, Height: 480},
			Grid:    &GridStrategy{Cols: 4, Rows: 3, Gap: 8},
			Cascade: &CascadeStrategy{OffsetX: 30, OffsetY: 40},
		},
	})
	if ff.Name != "自定义散窗" {
		t.Fatalf("expected trimmed name, got %q", ff.Name)
	}
	if ff.Anchor.Type != "monitorArea" || ff.Anchor.MonitorArea == nil || ff.Anchor.MonitorArea.Display.FallbackIndex != 2 ||
		ff.Anchor.MonitorArea.AreaPreset != "full" || ff.Anchor.FixedRect != nil {
		t.Fatalf("unexpected freeform anchor normalization: %+v", ff.Anchor)
	}
	if ff.Strategy.Type != "freeform" || ff.Strategy.Tile != nil || ff.Strategy.Grid != nil || ff.Strategy.Cascade != nil {
		t.Fatalf("expected all extra strategy branches nil for freeform, got %+v", ff.Strategy)
	}

	// fixedRect + stack clears monitorArea branch and strategy params, and quantizes fixedRect to 8px
	st := NormalizeZoneRule(ZoneRule{
		Anchor: ZoneAnchor{
			Type:        "fixedRect",
			MonitorArea: &MonitorAreaAnchor{Display: DisplayRefForIndex(1), AreaPreset: "rightHalf"},
			FixedRect:   &Rect{Left: 49, Top: 62, Width: 702, Height: 503},
		},
		Strategy: ZoneStrategy{
			Type:    "stack",
			Grid:    &GridStrategy{Cols: 5, Rows: 5, Gap: 10},
			Cascade: &CascadeStrategy{OffsetX: 20, OffsetY: 20},
		},
	})
	if st.Anchor.MonitorArea != nil || st.Anchor.FixedRect == nil {
		t.Fatalf("expected fixedRect anchor cleanup, got %+v", st.Anchor)
	}
	wantQ := Rect{Left: 48, Top: 64, Width: 704, Height: 504}
	if *st.Anchor.FixedRect != wantQ {
		t.Fatalf("expected 8px quantized fixedRect %+v, got %+v", wantQ, *st.Anchor.FixedRect)
	}
	if st.Strategy.Type != "stack" || st.Strategy.Grid != nil || st.Strategy.Tile != nil || st.Strategy.Cascade != nil {
		t.Fatalf("expected stack strategy cleanup, got %+v", st.Strategy)
	}

	// fixedRect + tile clears monitorArea Tile.Width/Height and keeps BreakByProfile/MaxPerRow
	ft := NormalizeZoneRule(ZoneRule{
		Anchor: ZoneAnchor{
			Type:      "fixedRect",
			FixedRect: &Rect{Left: -7, Top: 0, Width: 654, Height: 520},
		},
		Strategy: ZoneStrategy{
			Type: "tile",
			Tile: &TileStrategy{
				Gap:            8,
				WrapMode:       "screenLeft",
				Width:          700,
				Height:         500,
				MaxPerRow:      4,
				BreakByProfile: true,
			},
			Grid: &GridStrategy{Cols: 3, Rows: 2},
		},
	})
	if ft.Strategy.Tile == nil || ft.Strategy.Tile.Width != 0 || ft.Strategy.Tile.Height != 0 || ft.Strategy.Grid != nil {
		t.Fatalf("expected fixedRect+tile to zero monitorArea/grid fields, got %+v", ft.Strategy)
	}
	if ft.Strategy.Tile.MaxPerRow != 4 || !ft.Strategy.Tile.BreakByProfile {
		t.Fatalf("expected MaxPerRow=4 and BreakByProfile=true preserved, got %+v", ft.Strategy.Tile)
	}
}

func TestZoneRulesEquivalentTransitivityAndQuantization(t *testing.T) {
	// Quantization: 0 and 3 both snap to 0 -> equivalent; 8 snaps to 8 -> distinct
	r0 := ZoneRule{
		Anchor:   ZoneAnchor{Type: "fixedRect", FixedRect: &Rect{Left: 0, Top: 0, Width: 640, Height: 520}},
		Strategy: ZoneStrategy{Type: "tile", Tile: &TileStrategy{Gap: 0, WrapMode: "anchor"}},
	}
	r3 := ZoneRule{
		Anchor:   ZoneAnchor{Type: "fixedRect", FixedRect: &Rect{Left: 3, Top: -3, Width: 642, Height: 518}},
		Strategy: ZoneStrategy{Type: "tile", Tile: &TileStrategy{Gap: 0, WrapMode: "anchor"}},
	}
	r9 := ZoneRule{
		Anchor:   ZoneAnchor{Type: "fixedRect", FixedRect: &Rect{Left: 9, Top: 0, Width: 640, Height: 520}},
		Strategy: ZoneStrategy{Type: "tile", Tile: &TileStrategy{Gap: 0, WrapMode: "anchor"}},
	}
	if !ZoneRulesEquivalent(r0, r3) || DeriveZoneKey(r0) != DeriveZoneKey(r3) {
		t.Fatalf("expected rules quantized to same 8px bucket to be equivalent with identical key")
	}
	if ZoneRulesEquivalent(r0, r9) || DeriveZoneKey(r0) == DeriveZoneKey(r9) {
		t.Fatalf("expected rules in different 8px buckets not to be equivalent")
	}

	// Strict naming: empty name does NOT merge with explicit name (preserves transitivity)
	unnamed := ZoneRule{
		Name:     "",
		Anchor:   ZoneAnchor{Type: "monitorArea", MonitorArea: &MonitorAreaAnchor{Display: DisplayRefForIndex(0), AreaPreset: "full"}},
		Strategy: ZoneStrategy{Type: "grid", Grid: &GridStrategy{Cols: 3, Rows: 2}},
	}
	namedA := unnamed
	namedA.Name = "A组"
	namedB := unnamed
	namedB.Name = "B组"

	if ZoneRulesEquivalent(unnamed, namedA) {
		t.Fatalf("expected unnamed zone NOT to collapse into named zone (strict equivalence)")
	}
	if ZoneRulesEquivalent(namedA, namedB) {
		t.Fatalf("expected differently named zones NOT to be equivalent")
	}
	if DeriveZoneKey(namedA) == DeriveZoneKey(namedB) || DeriveZoneKey(unnamed) == DeriveZoneKey(namedA) {
		t.Fatalf("expected distinct zoneKeys for unnamed, A组, B组")
	}

	re := regexp.MustCompile(`^dz-[0-9a-f]{16}$`)
	if key := DeriveZoneKey(namedA); !re.MatchString(key) {
		t.Fatalf("expected dz-<16 hex> key format, got %q", key)
	}
}

func TestDefaultDisplayNameForRule(t *testing.T) {
	if got := DefaultDisplayNameForRule(DefaultDraftZoneRule()); got != "屏1 网格 3×2" {
		t.Fatalf("unexpected default display name: %q", got)
	}
	ff := ZoneRule{
		Anchor:   ZoneAnchor{Type: "monitorArea", MonitorArea: &MonitorAreaAnchor{Display: DisplayRefForIndex(1)}},
		Strategy: ZoneStrategy{Type: "freeform"},
	}
	if got := DefaultDisplayNameForRule(ff); got != "屏2 自由坐标" {
		t.Fatalf("unexpected freeform display name: %q", got)
	}
	named := DefaultDraftZoneRule()
	named.Name = "主力区"
	if got := DefaultDisplayNameForRule(named); got != "主力区" {
		t.Fatalf("expected explicit name to take precedence, got %q", got)
	}
}

func TestClonePresetWithNewIDs(t *testing.T) {
	locked := Rect{Left: 16, Top: 24, Width: 640, Height: 480}
	hubRule := DefaultDraftZoneRule()
	c1 := Carrier{
		ID:       "car-1",
		Name:     "A",
		Selected: true,
		Tabs:     []TabSlot{{ID: "t1", Name: "A", URL: "https://a.com"}},
	}
	c1.SetHubMeta(&HubCarrierMeta{Rule: &hubRule, Rank: RankForIndex(0)})

	src := Preset{
		ID:   "preset-orig",
		Name: "主力方案",
		DefaultRule: ZoneRule{
			Anchor:   ZoneAnchor{Type: "fixedRect", FixedRect: &locked},
			Strategy: ZoneStrategy{Type: "tile", Tile: &TileStrategy{Gap: 0, WrapMode: "anchor"}},
		},
		Carriers: []Carrier{
			c1,
			{
				ID:       "car-2",
				Name:     "组1",
				Selected: false,
				Tabs:     []TabSlot{{ID: "t2", Name: "T1", URL: "https://t1.com"}},
			},
		},
	}

	existing := map[string]bool{"主力方案": true, "主力方案 (副本)": true}
	cloned := ClonePresetWithNewIDs(src, existing)

	if cloned.Name != "主力方案 (副本 2)" {
		t.Fatalf("expected deduplicated name '主力方案 (副本 2)', got %q", cloned.Name)
	}
	if cloned.ID == src.ID || cloned.Carriers[0].ID == "car-1" || cloned.Carriers[0].Tabs[0].ID == "t1" {
		t.Fatalf("expected all cloned IDs to be regenerated")
	}
	if cloned.DefaultRule.Anchor.Type != "fixedRect" || cloned.DefaultRule.Anchor.FixedRect == nil || *cloned.DefaultRule.Anchor.FixedRect != locked {
		t.Fatalf("expected DefaultRule deep-copied, got %+v", cloned.DefaultRule)
	}
	if cloned.Carriers[1].Selected {
		t.Fatalf("expected carrier 2 selected=false preserved")
	}
	if _, hasHub := cloned.Carriers[0].GetHubMeta(); hasHub {
		t.Fatalf("expected hub ext stripped on preset clone")
	}
}
