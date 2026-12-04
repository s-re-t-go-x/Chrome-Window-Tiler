package model

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"sync/atomic"
	"time"
)

// Rect is a pure geometric value object used for configuration persistence (no runtime flags).
type Rect struct {
	Left   int `json:"left"`
	Top    int `json:"top"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

// LayoutRect wraps a computed Rect with runtime overflow state for preview and execution.
type LayoutRect struct {
	Rect
	Overflowed bool `json:"overflowed,omitempty"`
}

type DisplayInfo struct {
	ID       int64  `json:"id"`
	Label    string `json:"label"`
	Bounds   Rect   `json:"bounds"`
	WorkArea Rect   `json:"workArea"`
	Primary  bool   `json:"primary"`
}

// DisplayRef is a stable display fingerprint resilient to monitor hot-plugging and re-indexing.
type DisplayRef struct {
	Primary       bool   `json:"primary,omitempty"`
	Label         string `json:"label,omitempty"`
	Width         int    `json:"width,omitempty"`
	Height        int    `json:"height,omitempty"`
	FallbackIndex int    `json:"fallbackIndex"`
}

func DisplayRefForIndex(idx int) DisplayRef {
	if idx < 0 {
		idx = 0
	}
	return DisplayRef{FallbackIndex: idx}
}

func DisplayRefFromInfo(d DisplayInfo, idx int) DisplayRef {
	if idx < 0 {
		idx = 0
	}
	w, h := d.Bounds.Width, d.Bounds.Height
	if w <= 0 || h <= 0 {
		w, h = d.WorkArea.Width, d.WorkArea.Height
	}
	return DisplayRef{
		Primary:       d.Primary,
		Label:         strings.TrimSpace(d.Label),
		Width:         w,
		Height:        h,
		FallbackIndex: idx,
	}
}

func NormalizeDisplayRef(ref DisplayRef) DisplayRef {
	idx := ref.FallbackIndex
	if idx < 0 {
		idx = 0
	}
	w, h := ref.Width, ref.Height
	if w < 0 {
		w = 0
	}
	if h < 0 {
		h = 0
	}
	return DisplayRef{
		Primary:       ref.Primary,
		Label:         strings.TrimSpace(ref.Label),
		Width:         w,
		Height:        h,
		FallbackIndex: idx,
	}
}

// ---------------- Unified v3 Workspace Models ----------------

const HubExtNamespace = "hub"

type TabSlot struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	URL  string `json:"url"`
}

// HubCarrierMeta is Hub-specific orchestration metadata stored inside Carrier.Ext["hub"].
// Single-extension core ignores Ext and preserves it opaquely.
type HubCarrierMeta struct {
	Rule         *ZoneRule `json:"rule,omitempty"`
	Rank         string    `json:"rank,omitempty"`
	FreeformRect *Rect     `json:"freeformRect,omitempty"`
}

// Carrier unifies single-tab windows (len(Tabs)==1) and multi-tab window groups (len(Tabs)>1).
type Carrier struct {
	ID       string         `json:"id"`
	Name     string         `json:"name"`
	Selected bool           `json:"selected"`
	Tabs     []TabSlot      `json:"tabs"`
	Ext      map[string]any `json:"ext,omitempty"`
}

func (c Carrier) GetHubMeta() (HubCarrierMeta, bool) {
	if c.Ext == nil {
		return HubCarrierMeta{}, false
	}
	raw, ok := c.Ext[HubExtNamespace]
	if !ok || raw == nil {
		return HubCarrierMeta{}, false
	}
	if m, ok := raw.(HubCarrierMeta); ok {
		return m, true
	}
	if mp, ok := raw.(*HubCarrierMeta); ok && mp != nil {
		return *mp, true
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return HubCarrierMeta{}, false
	}
	var out HubCarrierMeta
	if err := json.Unmarshal(b, &out); err != nil {
		return HubCarrierMeta{}, false
	}
	return out, true
}

func (c *Carrier) SetHubMeta(meta *HubCarrierMeta) {
	if meta == nil || (meta.Rule == nil && meta.Rank == "" && meta.FreeformRect == nil) {
		if c.Ext != nil {
			delete(c.Ext, HubExtNamespace)
			if len(c.Ext) == 0 {
				c.Ext = nil
			}
		}
		return
	}
	if c.Ext == nil {
		c.Ext = make(map[string]any)
	}
	cp := CloneHubCarrierMeta(*meta)
	c.Ext[HubExtNamespace] = cp
}

func CloneHubCarrierMeta(m HubCarrierMeta) HubCarrierMeta {
	out := HubCarrierMeta{Rank: m.Rank}
	if m.Rule != nil {
		r := NormalizeZoneRule(*m.Rule)
		out.Rule = &r
	}
	if m.FreeformRect != nil && IsValidBounds(m.FreeformRect) {
		fr := NormalizeRect(*m.FreeformRect)
		out.FreeformRect = &fr
	}
	return out
}

func cloneExtMap(in map[string]any) map[string]any {
	if len(in) == 0 {
		return nil
	}
	b, err := json.Marshal(in)
	if err != nil {
		return nil
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		return nil
	}
	return out
}

type Preset struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	DefaultRule ZoneRule  `json:"defaultRule"`
	Carriers    []Carrier `json:"carriers"`
}

type URLTemplate struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Pattern string `json:"pattern"`
	Note    string `json:"note"`
}

type ExtensionOptions struct {
	WinBorderComp           bool `json:"winBorderComp"`
	ReuseBlankAnchor        bool `json:"reuseBlankAnchor"`
	MinimizeUnselected      bool `json:"minimizeUnselected"`
	AllowExtendedUrlSchemes bool `json:"allowExtendedUrlSchemes,omitempty"`
}

type Workspace struct {
	Version        int              `json:"version"` // 3
	Presets        []Preset         `json:"presets"`
	ActivePresetID string           `json:"activePresetId"`
	URLTemplates   []URLTemplate    `json:"urlTemplates"`
	Options        ExtensionOptions `json:"options"`
}

type SlotBinding struct {
	TabID          int    `json:"tabId"`
	LastAppliedURL string `json:"lastAppliedUrl"`
}

// ---------------- Multi-Zone & Zero-Cache Hub Models (v3) ----------------

const ZoneEquivTolPx = 8

type GlobalDesktopSettings struct {
	WinBorderComp      bool `json:"winBorderComp"`
	MinimizeUnselected bool `json:"minimizeUnselected"`
}

type MonitorAreaAnchor struct {
	Display    DisplayRef `json:"display"`
	AreaPreset string     `json:"areaPreset"` // "full" | "leftHalf" | "rightHalf"
}

type ZoneAnchor struct {
	Type        string             `json:"type"` // "monitorArea" | "fixedRect" | "followActive"
	MonitorArea *MonitorAreaAnchor `json:"monitorArea,omitempty"`
	FixedRect   *Rect              `json:"fixedRect,omitempty"`
}

type TileStrategy struct {
	Gap            int    `json:"gap"`
	WrapMode       string `json:"wrapMode"`                 // "anchor" | "screenLeft"
	Width          int    `json:"width,omitempty"`          // optional custom window width
	Height         int    `json:"height,omitempty"`         // optional custom window height
	MaxPerRow      int    `json:"maxPerRow,omitempty"`      // 0 = auto wrap by screen width
	BreakByProfile bool   `json:"breakByProfile,omitempty"` // force new row when ProfileUID changes
}

type GridStrategy struct {
	Cols int `json:"cols"`
	Rows int `json:"rows"`
	Gap  int `json:"gap"`
}

type CascadeStrategy struct {
	OffsetX int `json:"offsetX"`
	OffsetY int `json:"offsetY"`
}

type ZoneStrategy struct {
	Type    string           `json:"type"` // "tile" | "grid" | "cascade" | "stack" | "freeform"
	Tile    *TileStrategy    `json:"tile,omitempty"`
	Grid    *GridStrategy    `json:"grid,omitempty"`
	Cascade *CascadeStrategy `json:"cascade,omitempty"`
}

// ZoneRule describes the shape and identity attributes of a layout zone (without persistent ID).
type ZoneRule struct {
	Name     string       `json:"name,omitempty"`
	Anchor   ZoneAnchor   `json:"anchor"`
	Strategy ZoneStrategy `json:"strategy"`
}

type LayoutZone struct {
	ID          string       `json:"id"`
	Name        string       `json:"name,omitempty"`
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

// HubMeta holds lightweight profile-level Hub metadata (Alias only; per-carrier orchestration lives in Carrier.Ext["hub"]).
type HubMeta struct {
	Alias string `json:"alias"`
}

// LiveProfile exists ONLY in memory while the browser extension WebSocket stream is connected.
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

// WindowUnit is the unified schedulable window in Layout IR.
type WindowUnit struct {
	ID              string     `json:"id"` // profileUid + "::" + carrierId
	ProfileUID      string     `json:"profileUid"`
	ProfileAlias    string     `json:"profileAlias"`
	ProfileColor    string     `json:"profileColor"`
	CarrierID       string     `json:"carrierId"`
	Title           string     `json:"title"`
	Sub             string     `json:"sub"`
	TabCount        int        `json:"tabCount"`
	Bound           bool       `json:"bound"`
	FirstTabID      int        `json:"firstTabId"`
	Selected        bool       `json:"selected"`
	HasRuleOverride bool       `json:"hasRuleOverride,omitempty"`
	ZoneID          string     `json:"zoneId"` // runtime derived zoneKey, or "none" when unassigned
	Rank            string     `json:"rank,omitempty"`
	SortRank        string     `json:"-"`
	FreeformRect    *Rect      `json:"freeformRect,omitempty"`
	TargetRect      LayoutRect `json:"targetRect"`
}

type ZoneProjection struct {
	Zone           LayoutZone   `json:"zone"`
	Units          []WindowUnit `json:"units"`
	DisplayIndex   int          `json:"displayIndex"`
	DisplayMissing bool         `json:"displayMissing,omitempty"`
	WorkArea       Rect         `json:"workArea"`
	OverflowCount  int          `json:"overflowCount"`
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

// MergeSuggestion is a read-only UI recommendation for merging geometrically similar tile zones.
type MergeSuggestion struct {
	ID                        string   `json:"id"`
	DisplayIndex              int      `json:"displayIndex"`
	ZoneKeys                  []string `json:"zoneKeys"`
	ZoneNames                 []string `json:"zoneNames"`
	UnitCount                 int      `json:"unitCount"`
	TileWidth                 int      `json:"tileWidth"`
	TileHeight                int      `json:"tileHeight"`
	RecommendedBreakByProfile bool     `json:"recommendedBreakByProfile"`
	Reason                    string   `json:"reason"`
}

// PendingPair represents an unauthenticated browser Profile awaiting user approval in Hub.
type PendingPair struct {
	UID           string `json:"uid"`
	Alias         string `json:"alias"`
	RequestedAt   int64  `json:"requestedAt"`
	AlreadyPaired bool   `json:"alreadyPaired,omitempty"`
}

type HubStateView struct {
	Settings              HubSettings              `json:"settings"`
	Profiles              []LiveProfile            `json:"profiles"`
	PendingPairs          []PendingPair            `json:"pendingPairs,omitempty"`
	PairOpenUntil         int64                    `json:"pairOpenUntil,omitempty"`
	ZoneProjections       []ZoneProjection         `json:"zoneProjections"`
	UnassignedUnits       []WindowUnit             `json:"unassignedUnits"`
	Displays              []DisplayInfo            `json:"displays"`
	DisplaySource         string                   `json:"displaySource"`
	PreviewTilesByDisplay map[string][]PreviewTile `json:"previewTilesByDisplay"`
	MergeSuggestions      []MergeSuggestion        `json:"mergeSuggestions,omitempty"`
}

type ZoneMutationResult struct {
	State         HubStateView `json:"state"`
	ActiveZoneKey string       `json:"activeZoneKey"`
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

func DefaultTemplates() []URLTemplate {
	return []URLTemplate{
		{ID: "tpl-messenger", Name: "Messenger 小组", Pattern: "https://www.messenger.com/t/{id}", Note: ""},
		{ID: "tpl-plain", Name: "纯网址（无模板）", Pattern: "", Note: ""},
	}
}

func DefaultPresetRule() ZoneRule {
	return ZoneRule{
		Name: "",
		Anchor: ZoneAnchor{
			Type: "followActive",
		},
		Strategy: ZoneStrategy{
			Type: "tile",
			Tile: &TileStrategy{
				Gap:      0,
				WrapMode: "anchor",
			},
		},
	}
}

func DefaultWorkspace() Workspace {
	return Workspace{
		Version: 3,
		Presets: []Preset{
			{
				ID:          "preset-default",
				Name:        "默认方案",
				DefaultRule: DefaultPresetRule(),
				Carriers:    []Carrier{},
			},
		},
		ActivePresetID: "preset-default",
		URLTemplates:   DefaultTemplates(),
		Options: ExtensionOptions{
			WinBorderComp:      true,
			ReuseBlankAnchor:   true,
			MinimizeUnselected: false,
		},
	}
}

func DefaultDraftZoneRule() ZoneRule {
	return ZoneRule{
		Name: "",
		Anchor: ZoneAnchor{
			Type: "monitorArea",
			MonitorArea: &MonitorAreaAnchor{
				Display:    DisplayRefForIndex(0),
				AreaPreset: "full",
			},
		},
		Strategy: ZoneStrategy{
			Type: "grid",
			Grid: &GridStrategy{
				Cols: 3,
				Rows: 2,
				Gap:  0,
			},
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
		Left:   r.Left,
		Top:    r.Top,
		Width:  w,
		Height: h,
	}
}

// QuantizePx rounds v to the nearest multiple of ZoneEquivTolPx (8px) for transitive equivalence.
func QuantizePx(v int) int {
	return int(math.Round(float64(v)/float64(ZoneEquivTolPx))) * ZoneEquivTolPx
}

// QuantizeRect normalizes and snaps a Rect to the 8px quantization grid.
func QuantizeRect(r Rect) Rect {
	nr := NormalizeRect(r)
	w := QuantizePx(nr.Width)
	if w < 200 {
		w = 200
	}
	h := QuantizePx(nr.Height)
	if h < 150 {
		h = 152
	}
	return Rect{
		Left:   QuantizePx(nr.Left),
		Top:    QuantizePx(nr.Top),
		Width:  w,
		Height: h,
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

		defRule := p.DefaultRule
		if defRule.Anchor.Type == "" && defRule.Strategy.Type == "" {
			defRule = DefaultPresetRule()
		} else {
			defRule = NormalizeZoneRule(defRule)
		}

		carriers := make([]Carrier, 0, len(p.Carriers))
		for cIdx, c := range p.Carriers {
			cid := strings.TrimSpace(c.ID)
			if cid == "" {
				cid = fmt.Sprintf("car-%d-%d", pIdx, cIdx)
			}
			cname := strings.TrimSpace(c.Name)
			if cname == "" {
				cname = fmt.Sprintf("窗口 %d", cIdx+1)
			}
			tabs := make([]TabSlot, 0, len(c.Tabs))
			for tIdx, tab := range c.Tabs {
				tid := strings.TrimSpace(tab.ID)
				if tid == "" {
					tid = fmt.Sprintf("tab-%d-%d-%d", pIdx, cIdx, tIdx)
				}
				tname := strings.TrimSpace(tab.Name)
				if tname == "" {
					tname = fmt.Sprintf("分页 %d", tIdx+1)
				}
				tabs = append(tabs, TabSlot{
					ID:   tid,
					Name: tname,
					URL:  strings.TrimSpace(tab.URL),
				})
			}
			ext := cloneExtMap(c.Ext)
			nc := Carrier{
				ID:       cid,
				Name:     cname,
				Selected: c.Selected,
				Tabs:     tabs,
				Ext:      ext,
			}
			if hm, ok := nc.GetHubMeta(); ok {
				nc.SetHubMeta(&hm)
			}
			carriers = append(carriers, nc)
		}

		presets = append(presets, Preset{
			ID:          id,
			Name:        name,
			DefaultRule: defRule,
			Carriers:    carriers,
		})
	}

	activeID := presets[0].ID
	for _, p := range presets {
		if p.ID == ws.ActivePresetID {
			activeID = p.ID
			break
		}
	}

	return Workspace{
		Version:        3,
		Presets:        presets,
		ActivePresetID: activeID,
		URLTemplates:   NormalizeTemplates(ws.URLTemplates),
		Options: ExtensionOptions{
			WinBorderComp:           ws.Options.WinBorderComp,
			ReuseBlankAnchor:        ws.Options.ReuseBlankAnchor,
			MinimizeUnselected:      ws.Options.MinimizeUnselected,
			AllowExtendedUrlSchemes: ws.Options.AllowExtendedUrlSchemes,
		},
	}
}

// NormalizeZoneRule trims Name, prunes unused nested branches, and snaps fixedRect/tile sizes to 8px grid.
func NormalizeZoneRule(r ZoneRule) ZoneRule {
	name := strings.TrimSpace(r.Name)

	sType := r.Strategy.Type
	if sType != "tile" && sType != "grid" && sType != "cascade" && sType != "stack" && sType != "freeform" {
		sType = "grid"
	}

	var a ZoneAnchor
	if sType == "freeform" {
		var disp DisplayRef
		if r.Anchor.MonitorArea != nil {
			disp = NormalizeDisplayRef(r.Anchor.MonitorArea.Display)
		}
		a = ZoneAnchor{
			Type: "monitorArea",
			MonitorArea: &MonitorAreaAnchor{
				Display:    disp,
				AreaPreset: "full",
			},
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
		var disp DisplayRef
		preset := "full"
		if r.Anchor.MonitorArea != nil {
			disp = NormalizeDisplayRef(r.Anchor.MonitorArea.Display)
			if r.Anchor.MonitorArea.AreaPreset == "leftHalf" || r.Anchor.MonitorArea.AreaPreset == "rightHalf" {
				preset = r.Anchor.MonitorArea.AreaPreset
			}
		}
		a = ZoneAnchor{
			Type: "monitorArea",
			MonitorArea: &MonitorAreaAnchor{
				Display:    disp,
				AreaPreset: preset,
			},
		}
	case "followActive":
		a = ZoneAnchor{
			Type: "followActive",
		}
	case "fixedRect":
		var raw Rect
		if r.Anchor.FixedRect != nil {
			raw = *r.Anchor.FixedRect
		}
		q := QuantizeRect(raw)
		a = ZoneAnchor{
			Type:      "fixedRect",
			FixedRect: &q,
		}
	}

	s := ZoneStrategy{Type: sType}
	switch sType {
	case "grid":
		cols, rows, gap := 3, 2, 0
		if r.Strategy.Grid != nil {
			cols = r.Strategy.Grid.Cols
			rows = r.Strategy.Grid.Rows
			gap = r.Strategy.Grid.Gap
		}
		if cols < 1 {
			cols = 3
		} else if cols > 12 {
			cols = 12
		}
		if rows < 1 {
			rows = 2
		} else if rows > 12 {
			rows = 12
		}
		gap = max(-20, min(60, gap))
		s.Grid = &GridStrategy{
			Cols: cols,
			Rows: rows,
			Gap:  gap,
		}
	case "tile":
		ts := TileStrategy{WrapMode: "anchor"}
		if r.Strategy.Tile != nil {
			ts.Gap = max(-20, min(60, r.Strategy.Tile.Gap))
			if r.Strategy.Tile.WrapMode == "screenLeft" {
				ts.WrapMode = "screenLeft"
			}
			if r.Strategy.Tile.MaxPerRow > 0 {
				ts.MaxPerRow = min(24, r.Strategy.Tile.MaxPerRow)
			}
			ts.BreakByProfile = r.Strategy.Tile.BreakByProfile
			if a.Type == "monitorArea" {
				if r.Strategy.Tile.Width > 0 {
					ts.Width = QuantizePx(max(200, min(3840, r.Strategy.Tile.Width)))
				}
				if r.Strategy.Tile.Height > 0 {
					ts.Height = QuantizePx(max(150, min(2160, r.Strategy.Tile.Height)))
				}
			}
		}
		s.Tile = &ts
	case "cascade":
		ox, oy := 28, 28
		if r.Strategy.Cascade != nil {
			if r.Strategy.Cascade.OffsetX > 0 {
				ox = max(8, min(120, r.Strategy.Cascade.OffsetX))
			}
			if r.Strategy.Cascade.OffsetY > 0 {
				oy = max(8, min(120, r.Strategy.Cascade.OffsetY))
			}
		}
		s.Cascade = &CascadeStrategy{
			OffsetX: ox,
			OffsetY: oy,
		}
	case "stack":
		// No extra strategy fields
	}

	return ZoneRule{
		Name:     name,
		Anchor:   a,
		Strategy: s,
	}
}

func displayRefCanonical(ref DisplayRef) string {
	nr := NormalizeDisplayRef(ref)
	return fmt.Sprintf("%t:%q:%dx%d:%d", nr.Primary, nr.Label, nr.Width, nr.Height, nr.FallbackIndex)
}

// CanonicalZoneRuleString returns a deterministic canonical serialization string for a normalized ZoneRule.
func CanonicalZoneRuleString(r ZoneRule) string {
	nr := NormalizeZoneRule(r)

	var aPart string
	switch nr.Anchor.Type {
	case "monitorArea":
		ma := nr.Anchor.MonitorArea
		aPart = fmt.Sprintf("monitorArea:%s:%s", displayRefCanonical(ma.Display), ma.AreaPreset)
	case "fixedRect":
		fr := nr.Anchor.FixedRect
		aPart = fmt.Sprintf("fixedRect:%d,%d,%d,%d", fr.Left, fr.Top, fr.Width, fr.Height)
	case "followActive":
		aPart = "followActive"
	}

	var sPart string
	switch nr.Strategy.Type {
	case "grid":
		g := nr.Strategy.Grid
		sPart = fmt.Sprintf("grid:%dx%d:%d", g.Cols, g.Rows, g.Gap)
	case "tile":
		t := nr.Strategy.Tile
		sPart = fmt.Sprintf("tile:%d:%s:%dx%d:%d:%t", t.Gap, t.WrapMode, t.Width, t.Height, t.MaxPerRow, t.BreakByProfile)
	case "cascade":
		c := nr.Strategy.Cascade
		sPart = fmt.Sprintf("cascade:%d,%d", c.OffsetX, c.OffsetY)
	case "stack":
		sPart = "stack"
	case "freeform":
		sPart = "freeform"
	}

	return fmt.Sprintf("n=%q|a=%s|s=%s", nr.Name, aPart, sPart)
}

func ZoneRulesEquivalent(a, b ZoneRule) bool {
	return CanonicalZoneRuleString(a) == CanonicalZoneRuleString(b)
}

func CompareZoneRules(a, b ZoneRule) int {
	return strings.Compare(CanonicalZoneRuleString(a), CanonicalZoneRuleString(b))
}

func DeriveZoneKey(r ZoneRule) string {
	sum := sha256.Sum256([]byte(CanonicalZoneRuleString(r)))
	return "dz-" + hex.EncodeToString(sum[:8])
}

func DefaultDisplayNameForRule(r ZoneRule) string {
	nr := NormalizeZoneRule(r)
	if nr.Name != "" {
		return nr.Name
	}

	var prefix string
	switch nr.Anchor.Type {
	case "monitorArea":
		ma := nr.Anchor.MonitorArea
		area := ""
		switch ma.AreaPreset {
		case "leftHalf":
			area = "左半"
		case "rightHalf":
			area = "右半"
		}
		prefix = fmt.Sprintf("屏%d%s", ma.Display.FallbackIndex+1, area)
	case "fixedRect":
		prefix = "固定"
	case "followActive":
		prefix = "跟随活跃窗"
	}

	var strat string
	switch nr.Strategy.Type {
	case "grid":
		strat = fmt.Sprintf("网格 %d×%d", nr.Strategy.Grid.Cols, nr.Strategy.Grid.Rows)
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

	if prefix == "固定" && strat == "平铺" && nr.Anchor.FixedRect != nil {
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

// ClonePresetWithNewIDs deep-copies a Preset with fresh unique IDs, deduplicating Name against existingNames.
// Strips carrier.Ext["hub"] so copied presets do not leak source profile Hub zone overrides.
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

	carriers := make([]Carrier, 0, len(src.Carriers))
	for _, c := range src.Carriers {
		tabs := make([]TabSlot, 0, len(c.Tabs))
		for _, tab := range c.Tabs {
			tabs = append(tabs, TabSlot{
				ID:   nextCloneID("tab"),
				Name: tab.Name,
				URL:  tab.URL,
			})
		}
		ext := cloneExtMap(c.Ext)
		if ext != nil {
			delete(ext, HubExtNamespace)
			if len(ext) == 0 {
				ext = nil
			}
		}
		carriers = append(carriers, Carrier{
			ID:       nextCloneID("car"),
			Name:     c.Name,
			Selected: c.Selected,
			Tabs:     tabs,
			Ext:      ext,
		})
	}

	defRule := src.DefaultRule
	if defRule.Anchor.Type == "" && defRule.Strategy.Type == "" {
		defRule = DefaultPresetRule()
	} else {
		defRule = NormalizeZoneRule(defRule)
	}

	return Preset{
		ID:          nextCloneID("preset"),
		Name:        name,
		DefaultRule: defRule,
		Carriers:    carriers,
	}
}

// CloneWorkspaceStrippingHubMeta normalizes src and removes all carrier.Ext["hub"] overrides/ranks.
func CloneWorkspaceStrippingHubMeta(src Workspace) Workspace {
	out := NormalizeWorkspace(src)
	for pIdx := range out.Presets {
		for cIdx := range out.Presets[pIdx].Carriers {
			out.Presets[pIdx].Carriers[cIdx].SetHubMeta(nil)
		}
	}
	return out
}
