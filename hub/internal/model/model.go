package model

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"sync/atomic"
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

const ZoneEquivTolPx = 8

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
	Type       string `json:"type"`                 // "tile" | "grid" | "cascade" | "stack" | "freeform"
	Gap        int    `json:"gap"`                  // px gap for tile/grid
	WrapMode   string `json:"wrapMode"`             // "anchor" | "screenLeft" for tile
	Cols       int    `json:"cols"`                 // grid cols
	Rows       int    `json:"rows"`                 // grid rows
	OffsetX    int    `json:"offsetX"`              // cascade dx
	OffsetY    int    `json:"offsetY"`              // cascade dy
	TileWidth  int    `json:"tileWidth,omitempty"`  // optional custom window width for tile
	TileHeight int    `json:"tileHeight,omitempty"` // optional custom window height for tile
}

// ZoneRule describes the shape and identity attributes of a layout zone (without persistent ID).
type ZoneRule struct {
	Name     string       `json:"name"`
	Anchor   ZoneAnchor   `json:"anchor"`
	Strategy ZoneStrategy `json:"strategy"`
}

type LayoutZone struct {
	ID          string       `json:"id"`
	Name        string       `json:"name"`
	DisplayName string       `json:"displayName,omitempty"`
	Anchor      ZoneAnchor   `json:"anchor"`
	Strategy    ZoneStrategy `json:"strategy"`
}

func (z LayoutZone) EffectiveName() string {
	if dn := strings.TrimSpace(z.DisplayName); dn != "" {
		return dn
	}
	return strings.TrimSpace(z.Name)
}

func (z LayoutZone) Rule() ZoneRule {
	return ZoneRule{
		Name:     z.Name,
		Anchor:   z.Anchor,
		Strategy: z.Strategy,
	}
}

type HubSettings struct {
	Version int                   `json:"version"`
	Global  GlobalDesktopSettings `json:"global"`
}

// CarrierPlacement is opaque zone placement metadata stored inside each extension's HUB_META.
type CarrierPlacement struct {
	Zone         *ZoneRule `json:"zone,omitempty"`
	ZoneOrder    int       `json:"zoneOrder"`
	FreeformRect *Rect     `json:"freeformRect,omitempty"`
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
	ZoneID       string `json:"zoneId"` // runtime derived zoneKey, or "none" when unassigned
	ZoneOrder    int    `json:"zoneOrder"`
	FreeformRect *Rect  `json:"freeformRect,omitempty"`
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

type ZoneMutationResult struct {
	State         HubStateView `json:"state"`
	ActiveZoneKey string       `json:"activeZoneKey"`
}

type ExportZipResult struct {
	FileName     string `json:"fileName"`
	Base64Data   string `json:"base64Data"`
	ProfileCount int    `json:"profileCount"`
}

type SaveExportResult struct {
	Canceled     bool   `json:"canceled"`
	SavedPath    string `json:"savedPath"`
	FileName     string `json:"fileName"`
	ProfileCount int    `json:"profileCount"`
}

type BackupProfileEntry struct {
	UID       string    `json:"uid"`
	Alias     string    `json:"alias"`
	FileName  string    `json:"fileName"`
	Workspace Workspace `json:"workspace"`
}

type HubBackupProfile struct {
	UID       string    `json:"uid"`
	Alias     string    `json:"alias"`
	File      string    `json:"file"`
	Workspace Workspace `json:"workspace"`
	HubMeta   HubMeta   `json:"hubMeta"`
}

type HubBackupBundle struct {
	Format     string                `json:"format"`
	Version    int                   `json:"version"`
	ExportedAt string                `json:"exportedAt"`
	Global     GlobalDesktopSettings `json:"global"`
	Profiles   []HubBackupProfile    `json:"profiles"`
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

func DefaultDraftZoneRule() ZoneRule {
	return ZoneRule{
		Name: "",
		Anchor: ZoneAnchor{
			Type:         "monitorArea",
			DisplayIndex: 0,
			AreaPreset:   "full",
		},
		Strategy: ZoneStrategy{
			Type: "grid",
			Cols: 3,
			Rows: 2,
			Gap:  0,
		},
	}
}

func DefaultZone(id, name string) LayoutZone {
	r := DefaultDraftZoneRule()
	r.Name = name
	return LayoutZone{
		ID:          id,
		Name:        r.Name,
		DisplayName: DefaultDisplayNameForRule(r),
		Anchor:      r.Anchor,
		Strategy:    r.Strategy,
	}
}

func DefaultHubSettings() HubSettings {
	return HubSettings{
		Version: 3,
		Global: GlobalDesktopSettings{
			WinBorderComp:      true,
			MinimizeUnselected: false,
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

// NormalizeZoneRule trims Name and prunes fields unused by the active anchor/strategy types.
func NormalizeZoneRule(r ZoneRule) ZoneRule {
	name := strings.TrimSpace(r.Name)

	sType := r.Strategy.Type
	if sType != "tile" && sType != "grid" && sType != "cascade" && sType != "stack" && sType != "freeform" {
		sType = "grid"
	}

	var a ZoneAnchor
	if sType == "freeform" {
		dispIdx := r.Anchor.DisplayIndex
		if dispIdx < 0 {
			dispIdx = 0
		}
		a = ZoneAnchor{
			Type:         "monitorArea",
			DisplayIndex: dispIdx,
			AreaPreset:   "full",
		}
		return ZoneRule{
			Name:   name,
			Anchor: a,
			Strategy: ZoneStrategy{
				Type: "freeform",
			},
		}
	}

	aType := r.Anchor.Type
	if aType != "monitorArea" && aType != "fixedRect" && aType != "followActive" {
		aType = "monitorArea"
	}
	switch aType {
	case "monitorArea":
		dispIdx := r.Anchor.DisplayIndex
		if dispIdx < 0 {
			dispIdx = 0
		}
		preset := r.Anchor.AreaPreset
		if preset != "leftHalf" && preset != "rightHalf" {
			preset = "full"
		}
		a = ZoneAnchor{
			Type:         "monitorArea",
			DisplayIndex: dispIdx,
			AreaPreset:   preset,
		}
	case "followActive":
		a = ZoneAnchor{
			Type: "followActive",
		}
	case "fixedRect":
		fr := NormalizeRect(r.Anchor.FixedRect)
		fr.Overflowed = false
		a = ZoneAnchor{
			Type:      "fixedRect",
			FixedRect: fr,
		}
	}

	var s ZoneStrategy
	s.Type = sType
	switch sType {
	case "grid":
		cols := r.Strategy.Cols
		if cols < 1 {
			cols = 3
		} else if cols > 12 {
			cols = 12
		}
		rows := r.Strategy.Rows
		if rows < 1 {
			rows = 2
		} else if rows > 12 {
			rows = 12
		}
		gap := max(-20, min(60, r.Strategy.Gap))
		s.Cols = cols
		s.Rows = rows
		s.Gap = gap
	case "tile":
		gap := max(-20, min(60, r.Strategy.Gap))
		wrapMode := "anchor"
		if r.Strategy.WrapMode == "screenLeft" {
			wrapMode = "screenLeft"
		}
		s.Gap = gap
		s.WrapMode = wrapMode
		if a.Type == "monitorArea" {
			if r.Strategy.TileWidth > 0 {
				s.TileWidth = max(200, min(3840, r.Strategy.TileWidth))
			}
			if r.Strategy.TileHeight > 0 {
				s.TileHeight = max(150, min(2160, r.Strategy.TileHeight))
			}
		}
	case "cascade":
		ox := r.Strategy.OffsetX
		if ox <= 0 {
			ox = 28
		}
		ox = max(8, min(120, ox))
		oy := r.Strategy.OffsetY
		if oy <= 0 {
			oy = 28
		}
		oy = max(8, min(120, oy))
		s.OffsetX = ox
		s.OffsetY = oy
	case "stack":
		// No extra strategy fields
	}

	return ZoneRule{
		Name:     name,
		Anchor:   a,
		Strategy: s,
	}
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// ZoneRulesEquivalent determines whether two ZoneRules represent the same duck-typed zone.
func ZoneRulesEquivalent(a, b ZoneRule) bool {
	na := NormalizeZoneRule(a)
	nb := NormalizeZoneRule(b)

	if na.Name != "" && nb.Name != "" && na.Name != nb.Name {
		return false
	}
	if na.Anchor.Type != nb.Anchor.Type {
		return false
	}
	switch na.Anchor.Type {
	case "monitorArea":
		if na.Anchor.DisplayIndex != nb.Anchor.DisplayIndex {
			return false
		}
		if na.Strategy.Type != "freeform" && na.Anchor.AreaPreset != nb.Anchor.AreaPreset {
			return false
		}
	case "fixedRect":
		ra, rb := na.Anchor.FixedRect, nb.Anchor.FixedRect
		if absInt(ra.Left-rb.Left) > ZoneEquivTolPx ||
			absInt(ra.Top-rb.Top) > ZoneEquivTolPx ||
			absInt(ra.Width-rb.Width) > ZoneEquivTolPx ||
			absInt(ra.Height-rb.Height) > ZoneEquivTolPx {
			return false
		}
	}

	if na.Strategy.Type != nb.Strategy.Type {
		return false
	}
	switch na.Strategy.Type {
	case "grid":
		return na.Strategy.Cols == nb.Strategy.Cols &&
			na.Strategy.Rows == nb.Strategy.Rows &&
			na.Strategy.Gap == nb.Strategy.Gap
	case "tile":
		if na.Strategy.Gap != nb.Strategy.Gap || na.Strategy.WrapMode != nb.Strategy.WrapMode {
			return false
		}
		if na.Anchor.Type == "monitorArea" {
			if absInt(na.Strategy.TileWidth-nb.Strategy.TileWidth) > ZoneEquivTolPx ||
				absInt(na.Strategy.TileHeight-nb.Strategy.TileHeight) > ZoneEquivTolPx {
				return false
			}
		}
		return true
	case "cascade":
		return na.Strategy.OffsetX == nb.Strategy.OffsetX && na.Strategy.OffsetY == nb.Strategy.OffsetY
	case "stack", "freeform":
		return true
	}
	return false
}

// CanonicalZoneRuleString returns a deterministic canonical serialization string for a normalized ZoneRule.
func CanonicalZoneRuleString(r ZoneRule) string {
	nr := NormalizeZoneRule(r)
	return fmt.Sprintf(
		"n=%q|a=%s:%d:%s:%d,%d,%d,%d|s=%s:%d:%d:%d:%s:%d,%d:%d,%d",
		nr.Name,
		nr.Anchor.Type,
		nr.Anchor.DisplayIndex,
		nr.Anchor.AreaPreset,
		nr.Anchor.FixedRect.Left,
		nr.Anchor.FixedRect.Top,
		nr.Anchor.FixedRect.Width,
		nr.Anchor.FixedRect.Height,
		nr.Strategy.Type,
		nr.Strategy.Cols,
		nr.Strategy.Rows,
		nr.Strategy.Gap,
		nr.Strategy.WrapMode,
		nr.Strategy.TileWidth,
		nr.Strategy.TileHeight,
		nr.Strategy.OffsetX,
		nr.Strategy.OffsetY,
	)
}

func cmpInt(a, b int) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

// CompareZoneRules establishes a strict total deterministic ordering over normalized ZoneRules.
func CompareZoneRules(a, b ZoneRule) int {
	na := NormalizeZoneRule(a)
	nb := NormalizeZoneRule(b)

	if c := strings.Compare(na.Anchor.Type, nb.Anchor.Type); c != 0 {
		return c
	}
	if c := cmpInt(na.Anchor.DisplayIndex, nb.Anchor.DisplayIndex); c != 0 {
		return c
	}
	if c := strings.Compare(na.Anchor.AreaPreset, nb.Anchor.AreaPreset); c != 0 {
		return c
	}
	if c := cmpInt(na.Anchor.FixedRect.Top, nb.Anchor.FixedRect.Top); c != 0 {
		return c
	}
	if c := cmpInt(na.Anchor.FixedRect.Left, nb.Anchor.FixedRect.Left); c != 0 {
		return c
	}
	if c := cmpInt(na.Anchor.FixedRect.Width, nb.Anchor.FixedRect.Width); c != 0 {
		return c
	}
	if c := cmpInt(na.Anchor.FixedRect.Height, nb.Anchor.FixedRect.Height); c != 0 {
		return c
	}
	if c := strings.Compare(na.Strategy.Type, nb.Strategy.Type); c != 0 {
		return c
	}
	if c := cmpInt(na.Strategy.Cols, nb.Strategy.Cols); c != 0 {
		return c
	}
	if c := cmpInt(na.Strategy.Rows, nb.Strategy.Rows); c != 0 {
		return c
	}
	if c := cmpInt(na.Strategy.Gap, nb.Strategy.Gap); c != 0 {
		return c
	}
	if c := strings.Compare(na.Strategy.WrapMode, nb.Strategy.WrapMode); c != 0 {
		return c
	}
	if c := cmpInt(na.Strategy.TileWidth, nb.Strategy.TileWidth); c != 0 {
		return c
	}
	if c := cmpInt(na.Strategy.TileHeight, nb.Strategy.TileHeight); c != 0 {
		return c
	}
	if c := cmpInt(na.Strategy.OffsetX, nb.Strategy.OffsetX); c != 0 {
		return c
	}
	if c := cmpInt(na.Strategy.OffsetY, nb.Strategy.OffsetY); c != 0 {
		return c
	}
	return strings.Compare(na.Name, nb.Name)
}

// DeriveZoneKey generates the runtime zoneKey ("dz-<16 hex>") from the canonical representative rule.
func DeriveZoneKey(r ZoneRule) string {
	sum := sha256.Sum256([]byte(CanonicalZoneRuleString(r)))
	return "dz-" + hex.EncodeToString(sum[:8])
}

// DefaultDisplayNameForRule returns explicit Name if set, or a readable Chinese label for unnamed zones.
func DefaultDisplayNameForRule(r ZoneRule) string {
	nr := NormalizeZoneRule(r)
	if nr.Name != "" {
		return nr.Name
	}

	var prefix string
	switch nr.Anchor.Type {
	case "monitorArea":
		area := ""
		switch nr.Anchor.AreaPreset {
		case "leftHalf":
			area = "左半"
		case "rightHalf":
			area = "右半"
		}
		prefix = fmt.Sprintf("屏%d%s", nr.Anchor.DisplayIndex+1, area)
	case "fixedRect":
		prefix = "固定"
	case "followActive":
		prefix = "跟随活跃窗"
	}

	var strat string
	switch nr.Strategy.Type {
	case "grid":
		strat = fmt.Sprintf("网格 %d×%d", nr.Strategy.Cols, nr.Strategy.Rows)
	case "tile":
		if nr.Anchor.Type == "fixedRect" {
			strat = "平铺"
		} else {
			strat = "接龙平铺"
		}
	case "cascade":
		strat = "阶梯叠放"
	case "stack":
		strat = "同位叠放"
	case "freeform":
		strat = "自由坐标"
	}

	if prefix == "固定" && strat == "平铺" {
		return fmt.Sprintf("固定平铺 (%d,%d)", nr.Anchor.FixedRect.Left, nr.Anchor.FixedRect.Top)
	}
	if prefix == "固定" {
		return fmt.Sprintf("固定%s", strat)
	}
	return fmt.Sprintf("%s %s", prefix, strat)
}

func NormalizeZone(z LayoutZone, fallbackIdx int) LayoutZone {
	id := strings.TrimSpace(z.ID)
	if id == "" {
		id = fmt.Sprintf("draft-%d", fallbackIdx+1)
	}
	nr := NormalizeZoneRule(z.Rule())
	return LayoutZone{
		ID:          id,
		Name:        nr.Name,
		DisplayName: DefaultDisplayNameForRule(nr),
		Anchor:      nr.Anchor,
		Strategy:    nr.Strategy,
	}
}

func NormalizeHubSettings(in HubSettings) HubSettings {
	return HubSettings{
		Version: 3,
		Global:  in.Global,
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

var cloneIDSeq atomic.Uint64

func nextCloneID(prefix string) string {
	seq := cloneIDSeq.Add(1)
	return fmt.Sprintf("%s-%d-%d", prefix, time.Now().UnixMilli()%100000000, seq)
}

// ClonePresetWithNewIDs deep-copies a Preset with fresh unique IDs and deduplicates Name against existingNames.
func ClonePresetWithNewIDs(src Preset, existingNames map[string]bool) Preset {
	baseName := strings.TrimSpace(src.Name)
	if baseName == "" {
		baseName = "方案"
	}
	name := baseName
	if existingNames[name] {
		cand := baseName + " (副本)"
		idx := 2
		for existingNames[cand] {
			cand = fmt.Sprintf("%s (副本 %d)", baseName, idx)
			idx++
		}
		name = cand
	}

	var locked *Rect
	if IsValidBounds(src.LockedAnchorBounds) {
		r := NormalizeRect(*src.LockedAnchorBounds)
		locked = &r
	}
	anchorMode := "followActive"
	if src.AnchorMode == "lockedBounds" && locked != nil {
		anchorMode = "lockedBounds"
	}

	indSlots := make([]Slot, 0, len(src.IndependentSlots))
	for _, s := range src.IndependentSlots {
		sel := s.IsSelected()
		indSlots = append(indSlots, Slot{
			ID:       nextCloneID("slot"),
			Name:     s.Name,
			URL:      s.URL,
			Selected: &sel,
		})
	}

	groups := make([]Group, 0, len(src.Groups))
	for _, g := range src.Groups {
		gSlots := make([]Slot, 0, len(g.Slots))
		for _, gs := range g.Slots {
			gSlots = append(gSlots, Slot{
				ID:   nextCloneID("gslot"),
				Name: gs.Name,
				URL:  gs.URL,
			})
		}
		groups = append(groups, Group{
			ID:       nextCloneID("grp"),
			Name:     g.Name,
			Selected: g.Selected,
			Slots:    gSlots,
		})
	}

	return Preset{
		ID:                 nextCloneID("preset"),
		Name:               name,
		AnchorMode:         anchorMode,
		LockedAnchorBounds: locked,
		IndependentSlots:   indSlots,
		Groups:             groups,
	}
}
