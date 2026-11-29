package model

import (
	"regexp"
	"testing"
)

func TestNormalizeZoneRulePrunesIrrelevantFields(t *testing.T) {
	// freeform forces monitorArea(DisplayIndex, "full") and clears all other strategy/anchor fields
	ff := NormalizeZoneRule(ZoneRule{
		Name: "  自定义散窗  ",
		Anchor: ZoneAnchor{
			Type:         "fixedRect",
			DisplayIndex: 2,
			AreaPreset:   "leftHalf",
			FixedRect:    Rect{Left: 100, Top: 100, Width: 800, Height: 600},
		},
		Strategy: ZoneStrategy{
			Type:       "freeform",
			Gap:        12,
			WrapMode:   "screenLeft",
			Cols:       4,
			Rows:       3,
			OffsetX:    30,
			OffsetY:    40,
			TileWidth:  640,
			TileHeight: 480,
		},
	})
	if ff.Name != "自定义散窗" {
		t.Fatalf("expected trimmed name, got %q", ff.Name)
	}
	if ff.Anchor.Type != "monitorArea" || ff.Anchor.DisplayIndex != 2 || ff.Anchor.AreaPreset != "full" || ff.Anchor.FixedRect != (Rect{}) {
		t.Fatalf("unexpected freeform anchor normalization: %+v", ff.Anchor)
	}
	if ff.Strategy != (ZoneStrategy{Type: "freeform"}) {
		t.Fatalf("expected all extra strategy fields zeroed for freeform, got %+v", ff.Strategy)
	}

	// fixedRect + stack clears monitorArea fields and strategy params
	st := NormalizeZoneRule(ZoneRule{
		Anchor: ZoneAnchor{
			Type:         "fixedRect",
			DisplayIndex: 1,
			AreaPreset:   "rightHalf",
			FixedRect:    Rect{Left: 50, Top: 60, Width: 700, Height: 500, Overflowed: true},
		},
		Strategy: ZoneStrategy{
			Type:     "stack",
			Gap:      10,
			WrapMode: "screenLeft",
			Cols:     5,
			Rows:     5,
			OffsetX:  20,
		},
	})
	if st.Anchor.DisplayIndex != 0 || st.Anchor.AreaPreset != "" || st.Anchor.FixedRect.Overflowed {
		t.Fatalf("expected fixedRect anchor cleanup, got %+v", st.Anchor)
	}
	if st.Strategy != (ZoneStrategy{Type: "stack"}) {
		t.Fatalf("expected stack strategy cleanup, got %+v", st.Strategy)
	}

	// fixedRect + tile clears TileWidth/TileHeight (only valid for monitorArea)
	ft := NormalizeZoneRule(ZoneRule{
		Anchor: ZoneAnchor{
			Type:      "fixedRect",
			FixedRect: Rect{Left: -7, Top: 0, Width: 654, Height: 520},
		},
		Strategy: ZoneStrategy{
			Type:       "tile",
			Gap:        8,
			WrapMode:   "screenLeft",
			TileWidth:  700,
			TileHeight: 500,
			Cols:       3,
		},
	})
	if ft.Strategy.TileWidth != 0 || ft.Strategy.TileHeight != 0 || ft.Strategy.Cols != 0 {
		t.Fatalf("expected fixedRect+tile to zero monitorArea/grid fields, got %+v", ft.Strategy)
	}
}

func TestZoneRulesEquivalent(t *testing.T) {
	base := ZoneRule{
		Name: "",
		Anchor: ZoneAnchor{
			Type:      "fixedRect",
			FixedRect: Rect{Left: 0, Top: 0, Width: 654, Height: 520},
		},
		Strategy: ZoneStrategy{Type: "tile", Gap: 0, WrapMode: "anchor"},
	}
	withinTol := ZoneRule{
		Name: "左侧平铺",
		Anchor: ZoneAnchor{
			Type:      "fixedRect",
			FixedRect: Rect{Left: 8, Top: -6, Width: 660, Height: 515},
		},
		Strategy: ZoneStrategy{Type: "tile", Gap: 0, WrapMode: "anchor"},
	}
	if !ZoneRulesEquivalent(base, withinTol) {
		t.Fatalf("expected rules within 8px and one empty name to be equivalent")
	}

	outOfTol := ZoneRule{
		Anchor: ZoneAnchor{
			Type:      "fixedRect",
			FixedRect: Rect{Left: 9, Top: 0, Width: 654, Height: 520},
		},
		Strategy: ZoneStrategy{Type: "tile", Gap: 0, WrapMode: "anchor"},
	}
	if ZoneRulesEquivalent(base, outOfTol) {
		t.Fatalf("expected 9px fixedRect difference not to be equivalent")
	}

	namedA := ZoneRule{
		Name:     "A组",
		Anchor:   ZoneAnchor{Type: "monitorArea", DisplayIndex: 0, AreaPreset: "full"},
		Strategy: ZoneStrategy{Type: "grid", Cols: 3, Rows: 2, Gap: 0},
	}
	namedB := ZoneRule{
		Name:     "B组",
		Anchor:   ZoneAnchor{Type: "monitorArea", DisplayIndex: 0, AreaPreset: "full"},
		Strategy: ZoneStrategy{Type: "grid", Cols: 3, Rows: 2, Gap: 0},
	}
	if ZoneRulesEquivalent(namedA, namedB) {
		t.Fatalf("expected explicitly named zones with different names not to be equivalent")
	}
	if DeriveZoneKey(namedA) == DeriveZoneKey(namedB) {
		t.Fatalf("expected different zoneKeys for differently named zones")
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
		Anchor:   ZoneAnchor{Type: "monitorArea", DisplayIndex: 1},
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
