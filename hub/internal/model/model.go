package model

import (
	"fmt"
	"strings"
	"time"
)

type Rect struct {
	Left       int  `json:"left"`
	Top        int  `json:"top"`
	Width      int  `json:"width"`
	Height     int  `json:"height"`
	Overflowed bool `json:"overflowed,omitempty"`
}

type DisplayInfo struct {
	ID       int64  `json:"id"`
	Label    string `json:"label"`
	Bounds   Rect   `json:"bounds"`
	WorkArea Rect   `json:"workArea"`
	Primary  bool   `json:"primary"`
}

type Slot struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	URL      string `json:"url"`
	Selected *bool  `json:"selected,omitempty"`
}

func (s Slot) IsSelected() bool {
	return s.Selected == nil || *s.Selected
}

type Group struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Selected bool   `json:"selected"`
	Slots    []Slot `json:"slots"`
}

type Preset struct {
	ID                 string  `json:"id"`
	Name               string  `json:"name"`
	AnchorMode         string  `json:"anchorMode"`
	LockedAnchorBounds *Rect   `json:"lockedAnchorBounds"`
	IndependentSlots   []Slot  `json:"independentSlots"`
	Groups             []Group `json:"groups"`
}

type URLTemplate struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Pattern string `json:"pattern"`
	Note    string `json:"note"`
}

type LayoutOptions struct {
	Gap                int    `json:"gap"`
	WrapMode           string `json:"wrapMode"`
	OrderPriority      string `json:"orderPriority"`
	WinBorderComp      bool   `json:"winBorderComp"`
	ReuseBlankAnchor   bool   `json:"reuseBlankAnchor"`
	MinimizeUnselected bool   `json:"minimizeUnselected"`
}

type Workspace struct {
	Version        int           `json:"version"`
	Presets        []Preset      `json:"presets"`
	ActivePresetID string        `json:"activePresetId"`
	URLTemplates   []URLTemplate `json:"urlTemplates"`
	Options        LayoutOptions `json:"options"`
}

type SlotBinding struct {
	TabID          int    `json:"tabId"`
	LastAppliedURL string `json:"lastAppliedUrl"`
}

// ---------------- Multi-Zone & Zero-Cache Hub Models ----------------

type GlobalDesktopSettings struct {
	WinBorderComp      bool `json:"winBorderComp"`
	MinimizeUnselected bool `json:"minimizeUnselected"`
}

type ZoneAnchor struct {
	Type         string `json:"type"`         // "monitorArea" | "fixedRect" | "followActive"
	DisplayIndex int    `json:"displayIndex"` // target display index for monitorArea
	AreaPreset   string `json:"areaPreset"`   // "full" | "leftHalf" | "rightHalf"
	FixedRect    Rect   `json:"fixedRect"`    // used when Type == "fixedRect"
}

type ZoneStrategy struct {
	Type       string `json:"type"`                 // "tile" | "grid" | "cascade" | "stack"
	Gap        int    `json:"gap"`                  // px gap for tile/grid
	WrapMode   string `json:"wrapMode"`             // "anchor" | "screenLeft" for tile
	Cols       int    `json:"cols"`                 // grid cols
	Rows       int    `json:"rows"`                 // grid rows
	OffsetX    int    `json:"offsetX"`              // cascade dx
	OffsetY    int    `json:"offsetY"`              // cascade dy
	TileWidth  int    `json:"tileWidth,omitempty"`  // optional custom window width for tile
	TileHeight int    `json:"tileHeight,omitempty"` // optional custom window height for tile
}

type LayoutZone struct {
	ID       string       `json:"id"`
	Name     string       `json:"name"`
	Anchor   ZoneAnchor   `json:"anchor"`
	Strategy ZoneStrategy `json:"strategy"`
}

type HubSettings struct {
	Version int                   `json:"version"`
	Global  GlobalDesktopSettings `json:"global"`
	Zones   []LayoutZone          `json:"zones"`
}

// CarrierPlacement is opaque zone placement metadata stored inside each extension's HUB_META.
type CarrierPlacement struct {
	ZoneID    string `json:"zoneId"`
	ZoneOrder int    `json:"zoneOrder"`
}

type HubMeta struct {
	Alias      string                      `json:"alias"`
	Placements map[string]CarrierPlacement `json:"placements"`
}

// LiveProfile exists ONLY in memory while the browser extension SSE stream is connected.
type LiveProfile struct {
	UID                string                 `json:"uid"`
	Alias              string                 `json:"alias"`
	Color              string                 `json:"color"`
	Paused             bool                   `json:"paused"`
	ConnectedAt        int64                  `json:"connectedAt"`
	LastFocusedAt      int64                  `json:"lastFocusedAt"`
	Workspace          Workspace              `json:"workspace"`
	Bindings           map[string]SlotBinding `json:"bindings"`
	HubMeta            HubMeta                `json:"hubMeta"`
	LiveTabIDs         []int                  `json:"liveTabIds"`
	WindowCount        int                    `json:"windowCount"`
	ActiveWindowBounds *Rect                  `json:"activeWindowBounds,omitempty"`
}

// WindowUnit unifies independent slots and multi-tab groups as schedulable windows.
type WindowUnit struct {
	ID           string `json:"id"` // profileUid + "::" + carrierKey
	ProfileUID   string `json:"profileUid"`
	ProfileAlias string `json:"profileAlias"`
	ProfileColor string `json:"profileColor"`
	CarrierKey   string `json:"carrierKey"`
	Kind         string `json:"kind"` // "independent" | "group"
	Title        string `json:"title"`
	Sub          string `json:"sub"`
	TabCount     int    `json:"tabCount"`
	Bound        bool   `json:"bound"`
	FirstTabID   int    `json:"firstTabId"`
	Selected     bool   `json:"selected"`
	ZoneID       string `json:"zoneId"` // "none" when unassigned
	ZoneOrder    int    `json:"zoneOrder"`
}

type ZoneProjection struct {
	Zone          LayoutZone   `json:"zone"`
	Units         []WindowUnit `json:"units"`
	DisplayIndex  int          `json:"displayIndex"`
	WorkArea      Rect         `json:"workArea"`
	OverflowCount int          `json:"overflowCount"`
}

type PreviewTile struct {
	ZoneID       string `json:"zoneId"`
	ZoneName     string `json:"zoneName"`
	ProfileUID   string `json:"profileUid"`
	ProfileAlias string `json:"profileAlias"`
	Color        string `json:"color"`
	Label        string `json:"label"`
	ShortLabel   string `json:"shortLabel"`
	Rect         Rect   `json:"rect"`
	Overflowed   bool   `json:"overflowed"`
}

type HubStateView struct {
	Settings              HubSettings              `json:"settings"`
	Profiles              []LiveProfile            `json:"profiles"`
	ZoneProjections       []ZoneProjection         `json:"zoneProjections"`
	UnassignedUnits       []WindowUnit             `json:"unassignedUnits"`
	Displays              []DisplayInfo            `json:"displays"`
	DisplaySource         string                   `json:"displaySource"`
	PreviewTilesByDisplay map[string][]PreviewTile `json:"previewTilesByDisplay"`
}

type ToastPayload struct {
	Text    string `json:"text"`
	IsError bool   `json:"isError"`
}

type GlobalActionResult struct {
	OK            bool     `json:"ok"`
	Message       string   `json:"message"`
	TotalAligned  int      `json:"totalAligned"`
	ProfileCount  int      `json:"profileCount"`
	OverflowCount int      `json:"overflowCount"`
	Errors        []string `json:"errors,omitempty"`
}

func BoolPtr(v bool) *bool {
	return &v
}

func DefaultTemplates() []URLTemplate {
	return []URLTemplate{
		{ID: "tpl-messenger", Name: "Messenger 小组", Pattern: "https://www.messenger.com/t/{id}", Note: ""},
		{ID: "tpl-plain", Name: "纯网址（无模板）", Pattern: "", Note: ""},
	}
}

func DefaultWorkspace() Workspace {
	return Workspace{
		Version: 2,
		Presets: []Preset{
			{
				ID:               "preset-default",
				Name:             "默认方案",
				AnchorMode:       "followActive",
				IndependentSlots: []Slot{},
				Groups:           []Group{},
			},
		},
		ActivePresetID: "preset-default",
		URLTemplates:   DefaultTemplates(),
		Options: LayoutOptions{
			Gap:              0,
			WrapMode:         "anchor",
			OrderPriority:    "groupsFirst",
			WinBorderComp:    true,
			ReuseBlankAnchor: true,
		},
	}
}

func DefaultZone(id, name string) LayoutZone {
	return LayoutZone{
		ID:   id,
		Name: name,
		Anchor: ZoneAnchor{
			Type:         "monitorArea",
			DisplayIndex: 0,
			AreaPreset:   "full",
			FixedRect:    Rect{Left: -7, Top: 0, Width: 654, Height: 520},
		},
		Strategy: ZoneStrategy{
			Type:     "grid",
			Gap:      0,
			WrapMode: "anchor",
			Cols:     3,
			Rows:     2,
			OffsetX:  28,
			OffsetY:  28,
		},
	}
}

func DefaultHubSettings() HubSettings {
	return HubSettings{
		Version: 2,
		Global: GlobalDesktopSettings{
			WinBorderComp:      true,
			MinimizeUnselected: false,
		},
		Zones: []LayoutZone{
			DefaultZone("zone-1", "排版区 1"),
		},
	}
}

func NormalizeRect(r Rect) Rect {
	w := r.Width
	if w < 200 {
		w = 640
	}
	h := r.Height
	if h < 150 {
		h = 520
	}
	return Rect{
		Left:       r.Left,
		Top:        r.Top,
		Width:      w,
		Height:     h,
		Overflowed: r.Overflowed,
	}
}

func IsValidBounds(r *Rect) bool {
	return r != nil && r.Width >= 200 && r.Height >= 150
}

func NormalizeTemplates(in []URLTemplate) []URLTemplate {
	if len(in) == 0 {
		return DefaultTemplates()
	}
	out := make([]URLTemplate, 0, len(in))
	for idx, t := range in {
		id := strings.TrimSpace(t.ID)
		if id == "" {
			id = fmt.Sprintf("tpl-%d", idx+1)
		}
		name := strings.TrimSpace(t.Name)
		if name == "" {
			name = fmt.Sprintf("模板 %d", idx+1)
		}
		out = append(out, URLTemplate{
			ID:      id,
			Name:    name,
			Pattern: strings.TrimSpace(t.Pattern),
			Note:    strings.TrimSpace(t.Note),
		})
	}
	return out
}

func NormalizeWorkspace(ws Workspace) Workspace {
	if len(ws.Presets) == 0 {
		return DefaultWorkspace()
	}

	presets := make([]Preset, 0, len(ws.Presets))
	for pIdx, p := range ws.Presets {
		id := strings.TrimSpace(p.ID)
		if id == "" {
			id = fmt.Sprintf("preset-%d-%d", pIdx+1, time.Now().UnixNano()%100000)
		}
		name := strings.TrimSpace(p.Name)
		if name == "" {
			name = fmt.Sprintf("方案 %d", pIdx+1)
		}

		indSlots := make([]Slot, 0, len(p.IndependentSlots))
		for sIdx, s := range p.IndependentSlots {
			sid := strings.TrimSpace(s.ID)
			if sid == "" {
				sid = fmt.Sprintf("slot-%d-%d", pIdx, sIdx)
			}
			sname := strings.TrimSpace(s.Name)
			if sname == "" {
				sname = fmt.Sprintf("分页 %d", sIdx+1)
			}
			sel := s.IsSelected()
			indSlots = append(indSlots, Slot{
				ID:       sid,
				Name:     sname,
				URL:      strings.TrimSpace(s.URL),
				Selected: &sel,
			})
		}

		groups := make([]Group, 0, len(p.Groups))
		for gIdx, g := range p.Groups {
			gid := strings.TrimSpace(g.ID)
			if gid == "" {
				gid = fmt.Sprintf("grp-%d-%d", pIdx, gIdx)
			}
			gname := strings.TrimSpace(g.Name)
			if gname == "" {
				gname = fmt.Sprintf("窗口组 %d", gIdx+1)
			}
			gSlots := make([]Slot, 0, len(g.Slots))
			for sIdx, s := range g.Slots {
				sid := strings.TrimSpace(s.ID)
				if sid == "" {
					sid = fmt.Sprintf("gslot-%d-%d", gIdx, sIdx)
				}
				sname := strings.TrimSpace(s.Name)
				if sname == "" {
					sname = fmt.Sprintf("分页 %d", sIdx+1)
				}
				gSlots = append(gSlots, Slot{
					ID:   sid,
					Name: sname,
					URL:  strings.TrimSpace(s.URL),
				})
			}
			groups = append(groups, Group{
				ID:       gid,
				Name:     gname,
				Selected: g.Selected,
				Slots:    gSlots,
			})
		}

		var locked *Rect
		anchorMode := "followActive"
		if IsValidBounds(p.LockedAnchorBounds) {
			norm := NormalizeRect(*p.LockedAnchorBounds)
			locked = &norm
			if p.AnchorMode == "lockedBounds" {
				anchorMode = "lockedBounds"
			}
		}

		presets = append(presets, Preset{
			ID:                 id,
			Name:               name,
			AnchorMode:         anchorMode,
			LockedAnchorBounds: locked,
			IndependentSlots:   indSlots,
			Groups:             groups,
		})
	}

	activeID := presets[0].ID
	for _, p := range presets {
		if p.ID == ws.ActivePresetID {
			activeID = p.ID
			break
		}
	}

	wrapMode := "anchor"
	if ws.Options.WrapMode == "screenLeft" {
		wrapMode = "screenLeft"
	}
	orderPriority := "groupsFirst"
	if ws.Options.OrderPriority == "independentFirst" {
		orderPriority = "independentFirst"
	}

	return Workspace{
		Version:        2,
		Presets:        presets,
		ActivePresetID: activeID,
		URLTemplates:   NormalizeTemplates(ws.URLTemplates),
		Options: LayoutOptions{
			Gap:                ws.Options.Gap,
			WrapMode:           wrapMode,
			OrderPriority:      orderPriority,
			WinBorderComp:      ws.Options.WinBorderComp,
			ReuseBlankAnchor:   ws.Options.ReuseBlankAnchor,
			MinimizeUnselected: ws.Options.MinimizeUnselected,
		},
	}
}

func NormalizeZone(z LayoutZone, fallbackIdx int) LayoutZone {
	id := strings.TrimSpace(z.ID)
	if id == "" {
		id = fmt.Sprintf("zone-%d", fallbackIdx+1)
	}
	name := strings.TrimSpace(z.Name)
	if name == "" {
		name = fmt.Sprintf("排版区 %d", fallbackIdx+1)
	}

	a := z.Anchor
	if a.Type != "monitorArea" && a.Type != "fixedRect" && a.Type != "followActive" {
		a.Type = "monitorArea"
	}
	if a.DisplayIndex < 0 {
		a.DisplayIndex = 0
	}
	if a.AreaPreset != "leftHalf" && a.AreaPreset != "rightHalf" {
		a.AreaPreset = "full"
	}
	a.FixedRect = NormalizeRect(a.FixedRect)

	s := z.Strategy
	if s.Type != "tile" && s.Type != "grid" && s.Type != "cascade" && s.Type != "stack" {
		s.Type = "grid"
	}
	if s.WrapMode != "screenLeft" {
		s.WrapMode = "anchor"
	}
	if s.Cols < 1 {
		s.Cols = 3
	}
	if s.Cols > 12 {
		s.Cols = 12
	}
	if s.Rows < 1 {
		s.Rows = 2
	}
	if s.Rows > 12 {
		s.Rows = 12
	}
	if s.OffsetX <= 0 {
		s.OffsetX = 28
	}
	if s.OffsetY <= 0 {
		s.OffsetY = 28
	}
	if s.TileWidth < 0 {
		s.TileWidth = 0
	} else if s.TileWidth > 0 {
		s.TileWidth = max(200, min(3840, s.TileWidth))
	}
	if s.TileHeight < 0 {
		s.TileHeight = 0
	} else if s.TileHeight > 0 {
		s.TileHeight = max(150, min(2160, s.TileHeight))
	}

	return LayoutZone{
		ID:       id,
		Name:     name,
		Anchor:   a,
		Strategy: s,
	}
}

func NormalizeHubSettings(in HubSettings) HubSettings {
	g := in.Global

	zones := make([]LayoutZone, 0, len(in.Zones))
	seen := make(map[string]struct{}, len(in.Zones))
	for i, z := range in.Zones {
		nz := NormalizeZone(z, i)
		if _, dup := seen[nz.ID]; dup {
			continue
		}
		seen[nz.ID] = struct{}{}
		zones = append(zones, nz)
	}
	if len(zones) == 0 {
		zones = DefaultHubSettings().Zones
	}

	return HubSettings{
		Version: 2,
		Global:  g,
		Zones:   zones,
	}
}

var profilePalette = []string{
	"#2457d6",
	"#0f8a5f",
	"#7c3aed",
	"#c97a10",
	"#c83e6b",
	"#0e7490",
}

func PaletteColor(index int) string {
	if index < 0 {
		index = 0
	}
	return profilePalette[index%len(profilePalette)]
}

func ActivePreset(ws Workspace) Preset {
	for _, p := range ws.Presets {
		if p.ID == ws.ActivePresetID {
			return p
		}
	}
	if len(ws.Presets) > 0 {
		return ws.Presets[0]
	}
	return DefaultWorkspace().Presets[0]
}
