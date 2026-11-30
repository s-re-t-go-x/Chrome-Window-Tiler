package main

import (
	"archive/zip"
	"bytes"
	"context"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"io/fs"
	"log"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"chrome-window-tiler-hub/internal/coordinator"
	"chrome-window-tiler-hub/internal/model"
	"chrome-window-tiler-hub/internal/relay"
	"chrome-window-tiler-hub/internal/store"

	"github.com/egoist/mygo"
)

const relayListenAddr = "127.0.0.1:17890"

//go:embed all:frontend
var embeddedFrontend embed.FS

var (
	stateEvent = mygo.NewEvent[model.HubStateView]("hub:state")
	toastEvent = mygo.NewEvent[model.ToastPayload]("hub:toast")
)

type HubApp struct {
	store *store.Store
	relay *relay.Server
	ready atomic.Bool

	draftMu    sync.Mutex
	draftZones []model.LayoutZone
	draftSeq   int

	profileOrderMu sync.Mutex
	profileOrder   []string

	winMu        sync.Mutex
	mainWin      *mygo.Window
	iconPNG      []byte
	saveDialogFn func(opts mygo.SaveDialogOptions) (string, error)
}

type HubService struct {
	app *HubApp
}

func main() {
	mygo.App.SetName("ChromeWindowTilerHub")
	if !mygo.App.RequestSingleInstanceLock() {
		return
	}

	subFS, err := fs.Sub(embeddedFrontend, "frontend")
	if err != nil {
		log.Fatal(err)
	}
	mygo.SetFrontend(subFS)

	cfgDir, err := os.UserConfigDir()
	if err != nil || cfgDir == "" {
		cfgDir = "."
	}
	cfgPath := filepath.Join(cfgDir, "ChromeWindowTilerHub", "hub-settings.json")
	st, err := store.Load(cfgPath)
	if err != nil {
		log.Fatal(err)
	}

	hubApp := &HubApp{
		store:   st,
		iconPNG: buildBrandIconPNG(),
	}

	hubApp.relay = relay.NewServer(relay.Callbacks{
		OnStateChanged: func() {
			hubApp.broadcastState()
		},
		OnFocusChanged: func(boundsChanged bool) {
			if !boundsChanged {
				return
			}
			if hubApp.hasFollowActiveZone() {
				hubApp.broadcastState()
			}
		},
		OnShowWindow: func() {
			hubApp.showMainWindow()
		},
	})

	if _, err := hubApp.relay.Start(relayListenAddr); err != nil {
		log.Fatalf("无法监听本地端口 %s: %v", relayListenAddr, err)
	}

	svc := &HubService{app: hubApp}
	mygo.Bind(svc)

	mygo.App.OnSecondInstance(func(_ []string, _ string) {
		hubApp.showMainWindow()
	})

	// On-demand mode: closing the main window quits the app cleanly.
	mygo.App.OnWindowAllClosed(func() {
		mygo.App.Quit()
	})

	mygo.App.WhenReady(func() {
		hubApp.ready.Store(true)
		mygo.Screen.OnDisplaysChanged(func() {
			hubApp.broadcastState()
		})
		hubApp.showMainWindow()
	})

	mygo.App.OnWillQuit(func(_ *mygo.QuitEvent) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = hubApp.relay.Stop(ctx)
	})

	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

func (a *HubApp) showMainWindow() {
	if !a.ready.Load() {
		return
	}
	a.winMu.Lock()
	defer a.winMu.Unlock()

	if a.mainWin != nil && !a.mainWin.IsDestroyed() {
		if a.mainWin.IsMinimized() {
			a.mainWin.Restore()
		}
		a.mainWin.Show()
		a.mainWin.Focus()
		return
	}

	win := mygo.NewWindow(mygo.WindowOptions{
		Title:           "多 Profile 排版总控台",
		Width:           1240,
		Height:          780,
		MinWidth:        960,
		MinHeight:       600,
		StateKey:        "hub-main-v2",
		BackgroundColor: "light-dark(#eceff2, #0d1117)",
		URL:             "/",
	})
	_ = win.SetIcon(a.iconPNG)
	win.OnClosed(func() {
		a.winMu.Lock()
		if a.mainWin == win {
			a.mainWin = nil
		}
		a.winMu.Unlock()
	})
	a.mainWin = win
}

func cleanDisplayLabel(rawLabel string, idx int, primary bool, workAreaW, workAreaH int) string {
	lbl := strings.TrimSpace(rawLabel)
	if strings.HasPrefix(strings.ToUpper(lbl), `\\.\DISPLAY`) {
		suffix := strings.TrimSpace(lbl[len(`\\.\DISPLAY`):])
		if suffix != "" {
			lbl = "显示器 " + suffix
		} else {
			lbl = fmt.Sprintf("显示器 %d", idx+1)
		}
	} else if lbl == "" {
		lbl = fmt.Sprintf("显示器 %d", idx+1)
	}
	if primary {
		lbl += " [主屏]"
	}
	return fmt.Sprintf("%s (%d×%d)", lbl, workAreaW, workAreaH)
}

func (a *HubApp) displaysSnapshot() ([]model.DisplayInfo, string) {
	if extDisplays := a.relay.DisplaysSnapshot(); len(extDisplays) > 0 {
		sort.SliceStable(extDisplays, func(i, j int) bool {
			if extDisplays[i].Primary != extDisplays[j].Primary {
				return extDisplays[i].Primary
			}
			return false
		})
		for idx := range extDisplays {
			d := &extDisplays[idx]
			d.Label = cleanDisplayLabel(d.Label, idx, d.Primary, d.WorkArea.Width, d.WorkArea.Height)
		}
		return extDisplays, "chrome"
	}

	if !a.ready.Load() {
		return []model.DisplayInfo{{
			ID:       0,
			Label:    "主显示器 (1920×1040)",
			Bounds:   model.Rect{Left: 0, Top: 0, Width: 1920, Height: 1080},
			WorkArea: coordinator.DefaultWorkArea,
			Primary:  true,
		}}, "system"
	}

	raw := mygo.Screen.Displays()
	if len(raw) == 0 {
		return []model.DisplayInfo{{
			ID:       0,
			Label:    "主显示器 (1920×1040)",
			Bounds:   model.Rect{Left: 0, Top: 0, Width: 1920, Height: 1080},
			WorkArea: coordinator.DefaultWorkArea,
			Primary:  true,
		}}, "system"
	}

	out := make([]model.DisplayInfo, 0, len(raw))
	for idx, d := range raw {
		lbl := cleanDisplayLabel(d.Label, idx, d.Primary, d.WorkArea.Width, d.WorkArea.Height)
		out = append(out, model.DisplayInfo{
			ID:       d.ID,
			Label:    lbl,
			Bounds:   model.Rect{Left: d.Bounds.X, Top: d.Bounds.Y, Width: d.Bounds.Width, Height: d.Bounds.Height},
			WorkArea: model.Rect{Left: d.WorkArea.X, Top: d.WorkArea.Y, Width: d.WorkArea.Width, Height: d.WorkArea.Height},
			Primary:  d.Primary,
		})
	}
	return out, "system"
}

func (a *HubApp) draftZonesSnapshot() []model.LayoutZone {
	a.draftMu.Lock()
	defer a.draftMu.Unlock()
	out := make([]model.LayoutZone, len(a.draftZones))
	copy(out, a.draftZones)
	return out
}

func (a *HubApp) addDraftZone(existing []model.ZoneProjection, displays []model.DisplayInfo) model.LayoutZone {
	a.draftMu.Lock()
	defer a.draftMu.Unlock()
	a.draftSeq++

	usedNames := make(map[string]bool, len(existing)+len(a.draftZones))
	existingRules := make([]model.ZoneRule, 0, len(existing)+len(a.draftZones))
	for _, zp := range existing {
		if n := strings.TrimSpace(zp.Zone.Name); n != "" {
			usedNames[n] = true
		}
		if dn := strings.TrimSpace(zp.Zone.DisplayName); dn != "" {
			usedNames[dn] = true
		}
		existingRules = append(existingRules, zp.Zone.Rule())
	}
	for _, dz := range a.draftZones {
		if n := strings.TrimSpace(dz.Name); n != "" {
			usedNames[n] = true
		}
		if dn := strings.TrimSpace(dz.DisplayName); dn != "" {
			usedNames[dn] = true
		}
		existingRules = append(existingRules, dz.Rule())
	}

	nameIdx := 1
	for usedNames[fmt.Sprintf("新建区 %d", nameIdx)] {
		nameIdx++
	}
	name := fmt.Sprintf("新建区 %d", nameIdx)

	disp0 := model.DisplayRefForIndex(0)
	if len(displays) > 0 {
		disp0 = model.DisplayRefFromInfo(displays[0], 0)
	}
	fullDisp0 := model.ZoneAnchor{
		Type:        "monitorArea",
		MonitorArea: &model.MonitorAreaAnchor{Display: disp0, AreaPreset: "full"},
	}
	defDraft := model.DefaultDraftZoneRule()
	defDraft.Anchor = fullDisp0
	candidates := []model.ZoneRule{
		defDraft,
		{
			Anchor:   fullDisp0,
			Strategy: model.ZoneStrategy{Type: "grid", Grid: &model.GridStrategy{Cols: 2, Rows: 2, Gap: 0}},
		},
		{
			Anchor:   fullDisp0,
			Strategy: model.ZoneStrategy{Type: "grid", Grid: &model.GridStrategy{Cols: 2, Rows: 1, Gap: 0}},
		},
		{
			Anchor:   fullDisp0,
			Strategy: model.ZoneStrategy{Type: "tile", Tile: &model.TileStrategy{Gap: 0, WrapMode: "anchor"}},
		},
		{
			Anchor:   fullDisp0,
			Strategy: model.ZoneStrategy{Type: "cascade", Cascade: &model.CascadeStrategy{OffsetX: 28, OffsetY: 28}},
		},
	}

	chosen := model.NormalizeZoneRule(candidates[0])
	chosen.Name = name
	for _, cand := range candidates {
		c := model.NormalizeZoneRule(cand)
		c.Name = name
		conflict := false
		for _, er := range existingRules {
			if coordinator.DeriveZoneKeyForDisplays(er, displays) == coordinator.DeriveZoneKeyForDisplays(c, displays) {
				conflict = true
				break
			}
		}
		if !conflict {
			chosen = c
			break
		}
	}

	dz := model.LayoutZone{
		ID:          fmt.Sprintf("draft-%d", a.draftSeq),
		Name:        chosen.Name,
		DisplayName: chosen.Name,
		Anchor:      chosen.Anchor,
		Strategy:    chosen.Strategy,
	}
	a.draftZones = append(a.draftZones, dz)
	return dz
}

func (a *HubApp) updateDraftZone(id string, rule model.ZoneRule) (model.LayoutZone, bool) {
	a.draftMu.Lock()
	defer a.draftMu.Unlock()
	nr := model.NormalizeZoneRule(rule)
	for i := range a.draftZones {
		if a.draftZones[i].ID == id {
			a.draftZones[i].Name = nr.Name
			a.draftZones[i].DisplayName = model.DefaultDisplayNameForRule(nr)
			a.draftZones[i].Anchor = nr.Anchor
			a.draftZones[i].Strategy = nr.Strategy
			return a.draftZones[i], true
		}
	}
	return model.LayoutZone{}, false
}

func (a *HubApp) removeDraftZone(id string) bool {
	a.draftMu.Lock()
	defer a.draftMu.Unlock()
	for i := range a.draftZones {
		if a.draftZones[i].ID == id {
			a.draftZones = append(a.draftZones[:i], a.draftZones[i+1:]...)
			return true
		}
	}
	return false
}

func (a *HubApp) hasFollowActiveZone() bool {
	displays, _ := a.displaysSnapshot()
	projs, _ := coordinator.ProjectWindowUnits(a.relay.ProfilesSnapshot(), a.draftZonesSnapshot(), displays)
	for _, zp := range projs {
		if zp.Zone.Anchor.Type == "followActive" {
			return true
		}
	}
	return false
}

func (a *HubApp) sortProfilesByOrder(profiles []model.LiveProfile) {
	a.profileOrderMu.Lock()
	rank := make(map[string]int, len(a.profileOrder))
	for i, uid := range a.profileOrder {
		rank[uid] = i
	}
	a.profileOrderMu.Unlock()

	sort.SliceStable(profiles, func(i, j int) bool {
		ri, okI := rank[profiles[i].UID]
		rj, okJ := rank[profiles[j].UID]
		if okI && okJ && ri != rj {
			return ri < rj
		}
		if okI != okJ {
			return okI
		}
		if profiles[i].ConnectedAt != profiles[j].ConnectedAt {
			return profiles[i].ConnectedAt < profiles[j].ConnectedAt
		}
		return profiles[i].UID < profiles[j].UID
	})
}

func (a *HubApp) setProfileOrder(requested []string, currentProfiles []model.LiveProfile) map[string]int {
	seen := make(map[string]bool, len(requested)+len(currentProfiles))
	next := make([]string, 0, len(requested)+len(currentProfiles))
	for _, uid := range requested {
		if uid == "" || seen[uid] {
			continue
		}
		seen[uid] = true
		next = append(next, uid)
	}
	for _, p := range currentProfiles {
		if !seen[p.UID] {
			seen[p.UID] = true
			next = append(next, p.UID)
		}
	}

	a.profileOrderMu.Lock()
	a.profileOrder = next
	a.profileOrderMu.Unlock()

	rank := make(map[string]int, len(next))
	for i, uid := range next {
		rank[uid] = i
	}
	return rank
}

func (a *HubApp) currentPlan(onlyZoneID string) (model.HubSettings, []model.LiveProfile, []model.DisplayInfo, coordinator.PlanResult) {
	settings := a.store.Snapshot()
	profiles := a.relay.ProfilesSnapshot()
	a.sortProfilesByOrder(profiles)
	displays, _ := a.displaysSnapshot()
	plan := coordinator.PlanZones(settings, profiles, a.draftZonesSnapshot(), displays, onlyZoneID)
	return settings, profiles, displays, plan
}

func (a *HubApp) buildStateView() model.HubStateView {
	settings := a.store.Snapshot()
	profiles := a.relay.ProfilesSnapshot()
	a.sortProfilesByOrder(profiles)

	displays, displaySource := a.displaysSnapshot()
	plan := coordinator.PlanZones(settings, profiles, a.draftZonesSnapshot(), displays, "")

	return model.HubStateView{
		Settings:              settings,
		Profiles:              profiles,
		ZoneProjections:       plan.ZoneProjections,
		UnassignedUnits:       plan.UnassignedUnits,
		Displays:              displays,
		DisplaySource:         displaySource,
		PreviewTilesByDisplay: plan.PreviewTilesByDisplay,
		MergeSuggestions:      plan.MergeSuggestions,
	}
}

func (a *HubApp) broadcastState() {
	if !a.ready.Load() {
		return
	}
	_ = stateEvent.Broadcast(a.buildStateView())
}

func (a *HubApp) emitToast(text string, isError bool) {
	if !a.ready.Load() {
		return
	}
	_ = toastEvent.Broadcast(model.ToastPayload{Text: text, IsError: isError})
}

func cloneHubCarrierMeta(pl model.HubCarrierMeta) model.HubCarrierMeta {
	return model.CloneHubCarrierMeta(pl)
}

func (a *HubApp) pushProfileStateSync(uid string, ws *model.Workspace, meta *model.HubMeta) error {
	payload := map[string]any{}
	if ws != nil {
		payload["workspace"] = *ws
	}
	if meta != nil {
		payload["hubMeta"] = *meta
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	res, err := a.relay.SendCommand(ctx, uid, "SAVE_PROFILE_STATE", payload)
	if err != nil {
		return err
	}
	if !res.OK {
		if res.Error != "" {
			return errors.New(res.Error)
		}
		return errors.New("扩展保存失败")
	}
	return nil
}

func (a *HubApp) pushProfilePatchSync(
	uid string,
	expectedActivePresetID string,
	selectionPatch map[string]bool,
	placementsPatch map[string]model.HubCarrierMeta,
) error {
	payload := map[string]any{}
	if expectedActivePresetID != "" {
		payload["expectedActivePresetId"] = expectedActivePresetID
	}
	if len(selectionPatch) > 0 {
		payload["selectionPatch"] = selectionPatch
	}
	if len(placementsPatch) > 0 {
		payload["hubMetaPatch"] = placementsPatch
	}
	if len(payload) == 0 {
		return nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	res, err := a.relay.SendCommand(ctx, uid, "SAVE_PROFILE_STATE", payload)
	if err != nil {
		return err
	}
	if !res.OK {
		if res.Error != "" {
			return errors.New(res.Error)
		}
		return errors.New("扩展保存失败")
	}

	a.relay.UpdateProfileLocal(uid, func(p *model.LiveProfile) {
		if expectedActivePresetID != "" && p.Workspace.ActivePresetID != expectedActivePresetID {
			return
		}
		if len(selectionPatch) > 0 {
			for k, sel := range selectionPatch {
				setCarrierSelectedInWorkspace(&p.Workspace, k, sel)
			}
		}
		if len(placementsPatch) > 0 {
			for k, pl := range placementsPatch {
				setCarrierHubMetaInWorkspace(&p.Workspace, k, &pl)
			}
		}
	})
	return nil
}

func (a *HubApp) executeZones(onlyZoneID string) model.GlobalActionResult {
	settings, profiles, _, plan := a.currentPlan(onlyZoneID)

	profMap := make(map[string]model.LiveProfile, len(profiles))
	for _, p := range profiles {
		if !p.Paused {
			profMap[p.UID] = p
		}
	}

	// Include active non-paused profiles that only have unassigned units when running all zones
	if onlyZoneID == "" {
		for _, u := range plan.UnassignedUnits {
			if _, exists := plan.RectsByProfile[u.ProfileUID]; !exists {
				if _, ok := profMap[u.ProfileUID]; ok {
					plan.RectsByProfile[u.ProfileUID] = map[string]model.LayoutRect{}
				}
			}
		}
	}

	if len(plan.RectsByProfile) == 0 {
		msg := "没有可排版的在线窗口"
		if onlyZoneID != "" {
			msg = "该排版区当前没有在线窗口"
		}
		res := model.GlobalActionResult{OK: false, Message: msg}
		a.emitToast(res.Message, true)
		return res
	}

	var (
		mu           sync.Mutex
		wg           sync.WaitGroup
		totalAligned int
		okProfiles   int
		errs         []string
	)

	for uid, rectMap := range plan.RectsByProfile {
		prof, ok := profMap[uid]
		if !ok {
			continue
		}
		wg.Add(1)
		go func(p model.LiveProfile, rMap map[string]model.LayoutRect) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()

			payload := map[string]any{
				"workspace": p.Workspace,
				"options": map[string]any{
					"winBorderComp":      settings.Global.WinBorderComp,
					"minimizeUnselected": settings.Global.MinimizeUnselected,
				},
				"rectByCarrierId": rMap,
			}
			if onlyZoneID != "" {
				scopedKeys := make([]string, 0, len(rMap))
				for k := range rMap {
					scopedKeys = append(scopedKeys, k)
				}
				payload["scopedCarrierIds"] = scopedKeys
			}

			cmdRes, err := a.relay.SendCommand(ctx, p.UID, "EXECUTE_BY_KEY", payload)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs = append(errs, fmt.Sprintf("%s: %v", p.Alias, err))
				return
			}
			if !cmdRes.OK {
				errs = append(errs, fmt.Sprintf("%s: %s", p.Alias, cmdRes.Error))
				return
			}
			var resPayload struct {
				AlignedCount int `json:"alignedCount"`
			}
			_ = json.Unmarshal(cmdRes.Data, &resPayload)
			totalAligned += resPayload.AlignedCount
			okProfiles++
		}(prof, rectMap)
	}
	wg.Wait()

	// Apply cross-profile Z-order (back-to-front) for cascade and stack zones
	for _, zp := range plan.ZoneProjections {
		if onlyZoneID != "" && zp.Zone.ID != onlyZoneID {
			continue
		}
		targets := plan.ZOrderByZone[zp.Zone.ID]
		if len(targets) <= 1 {
			continue
		}
		i := 0
		for i < len(targets) {
			uid := targets[i].ProfileUID
			keys := []string{targets[i].CarrierID}
			j := i + 1
			for j < len(targets) && targets[j].ProfileUID == uid {
				keys = append(keys, targets[j].CarrierID)
				j++
			}
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			_, _ = a.relay.SendCommand(ctx, uid, "FOCUS_CARRIERS", map[string]any{"carrierIds": keys})
			cancel()
			i = j
		}
	}

	a.broadcastState()
	if okProfiles == 0 {
		res := model.GlobalActionResult{
			OK:      false,
			Message: "排版失败：" + joinErrors(errs),
			Errors:  errs,
		}
		a.emitToast(res.Message, true)
		return res
	}

	msg := fmt.Sprintf("已完成 %d 个 Profile 共 %d 个窗口排版", okProfiles, totalAligned)
	if plan.OverflowCount > 0 {
		msg += fmt.Sprintf("（%d 个溢出）", plan.OverflowCount)
	}
	if len(errs) > 0 {
		msg += fmt.Sprintf("，%d 个失败：%s", len(errs), joinErrors(errs))
	}
	res := model.GlobalActionResult{
		OK:            true,
		Message:       msg,
		TotalAligned:  totalAligned,
		ProfileCount:  okProfiles,
		OverflowCount: plan.OverflowCount,
		Errors:        errs,
	}
	a.emitToast(res.Message, false)
	return res
}

func (a *HubApp) alignAllZones() model.GlobalActionResult {
	settings, profiles, _, plan := a.currentPlan("")

	if len(plan.RectsByProfile) == 0 {
		res := model.GlobalActionResult{OK: false, Message: "没有可对齐的在线窗口"}
		a.emitToast(res.Message, true)
		return res
	}

	profMap := make(map[string]model.LiveProfile, len(profiles))
	for _, p := range profiles {
		if !p.Paused {
			profMap[p.UID] = p
		}
	}

	var (
		mu           sync.Mutex
		wg           sync.WaitGroup
		totalAligned int
		okProfiles   int
		errs         []string
	)

	for uid, rectMap := range plan.RectsByProfile {
		prof, ok := profMap[uid]
		if !ok {
			continue
		}
		wg.Add(1)
		go func(p model.LiveProfile, rMap map[string]model.LayoutRect) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cmdRes, err := a.relay.SendCommand(ctx, p.UID, "ALIGN_BY_KEY", map[string]any{
				"options": map[string]any{
					"winBorderComp":      settings.Global.WinBorderComp,
					"minimizeUnselected": settings.Global.MinimizeUnselected,
				},
				"rectByCarrierId": rMap,
			})
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs = append(errs, fmt.Sprintf("%s: %v", p.Alias, err))
				return
			}
			if !cmdRes.OK {
				errs = append(errs, fmt.Sprintf("%s: %s", p.Alias, cmdRes.Error))
				return
			}
			var payload struct {
				AlignedCount int `json:"alignedCount"`
			}
			_ = json.Unmarshal(cmdRes.Data, &payload)
			totalAligned += payload.AlignedCount
			okProfiles++
		}(prof, rectMap)
	}
	wg.Wait()

	if okProfiles == 0 {
		res := model.GlobalActionResult{OK: false, Message: "对齐失败：" + joinErrors(errs), Errors: errs}
		a.emitToast(res.Message, true)
		return res
	}
	res := model.GlobalActionResult{
		OK:           true,
		Message:      fmt.Sprintf("已对齐 %d 个 Profile 的 %d 个窗口", okProfiles, totalAligned),
		TotalAligned: totalAligned,
		ProfileCount: okProfiles,
		Errors:       errs,
	}
	a.emitToast(res.Message, false)
	return res
}

func (a *HubApp) mergeAllProfiles() model.GlobalActionResult {
	profiles := a.relay.ProfilesSnapshot()

	var (
		mu         sync.Mutex
		wg         sync.WaitGroup
		okProfiles int
		totalTabs  int
		errs       []string
	)

	for _, p := range profiles {
		if p.Paused {
			continue
		}
		wg.Add(1)
		go func(prof model.LiveProfile) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cmdRes, err := a.relay.SendCommand(ctx, prof.UID, "MERGE_ALL", nil)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs = append(errs, fmt.Sprintf("%s: %v", prof.Alias, err))
				return
			}
			if !cmdRes.OK {
				errs = append(errs, fmt.Sprintf("%s: %s", prof.Alias, cmdRes.Error))
				return
			}
			var payload struct {
				MergedTabCount int `json:"mergedTabCount"`
			}
			_ = json.Unmarshal(cmdRes.Data, &payload)
			totalTabs += payload.MergedTabCount
			okProfiles++
		}(p)
	}
	wg.Wait()

	a.broadcastState()
	if okProfiles == 0 {
		res := model.GlobalActionResult{OK: false, Message: "没有活跃的在线 Profile 可合窗"}
		a.emitToast(res.Message, true)
		return res
	}
	res := model.GlobalActionResult{
		OK:           true,
		Message:      fmt.Sprintf("已将 %d 个 Profile 各自合回单窗（共移动 %d 个标签页）", okProfiles, totalTabs),
		ProfileCount: okProfiles,
		Errors:       errs,
	}
	a.emitToast(res.Message, false)
	return res
}

// ---------------- Bound HubService (Frontend IPC) ----------------

func (s HubService) GetState() model.HubStateView {
	return s.app.buildStateView()
}

func (s HubService) SetProfilePaused(uid string, paused bool) model.HubStateView {
	s.app.relay.SetProfilePaused(uid, paused)
	return s.app.buildStateView()
}

func (s HubService) RenameProfile(uid, alias string) (model.HubStateView, error) {
	trimmed := strings.TrimSpace(alias)
	if trimmed == "" {
		return s.app.buildStateView(), nil
	}
	prof, ok := s.app.relay.GetProfile(uid)
	if !ok {
		return model.HubStateView{}, errors.New("Profile 已离线")
	}
	nextMeta := prof.HubMeta
	nextMeta.Alias = trimmed

	if err := s.app.pushProfileStateSync(uid, nil, &nextMeta); err != nil {
		return model.HubStateView{}, fmt.Errorf("保存备注失败（扩展未确认）: %w", err)
	}

	s.app.relay.UpdateProfileLocal(uid, func(p *model.LiveProfile) {
		p.Alias = trimmed
		p.HubMeta = nextMeta
	})
	return s.app.buildStateView(), nil
}

func (s HubService) SwitchProfilePreset(uid, presetID string) (model.HubStateView, error) {
	prof, ok := s.app.relay.GetProfile(uid)
	if !ok {
		return model.HubStateView{}, errors.New("Profile 已离线")
	}
	nextWs := prof.Workspace
	nextWs.ActivePresetID = presetID
	nextWs = model.NormalizeWorkspace(nextWs)

	if err := s.app.pushProfileStateSync(uid, &nextWs, nil); err != nil {
		return model.HubStateView{}, fmt.Errorf("切换方案失败（扩展未确认）: %w", err)
	}

	s.app.relay.UpdateProfileLocal(uid, func(p *model.LiveProfile) {
		p.Workspace = nextWs
	})
	return s.app.buildStateView(), nil
}

func (s HubService) SaveProfileWorkspace(uid string, ws model.Workspace) (model.HubStateView, error) {
	if _, ok := s.app.relay.GetProfile(uid); !ok {
		return model.HubStateView{}, errors.New("Profile 已离线")
	}
	norm := model.NormalizeWorkspace(ws)

	if err := s.app.pushProfileStateSync(uid, &norm, nil); err != nil {
		return model.HubStateView{}, fmt.Errorf("保存配置失败（扩展未确认）: %w", err)
	}

	s.app.relay.UpdateProfileLocal(uid, func(p *model.LiveProfile) {
		p.Workspace = norm
	})
	return s.app.buildStateView(), nil
}

func (s HubService) BroadcastTemplates(templates []model.URLTemplate) model.GlobalActionResult {
	norm := model.NormalizeTemplates(templates)
	profiles := s.app.relay.ProfilesSnapshot()

	var (
		mu      sync.Mutex
		wg      sync.WaitGroup
		okCount int
		errs    []string
	)

	for _, p := range profiles {
		if p.Paused {
			continue
		}
		wg.Add(1)
		go func(prof model.LiveProfile) {
			defer wg.Done()
			nextWs := prof.Workspace
			nextWs.URLTemplates = norm
			if err := s.app.pushProfileStateSync(prof.UID, &nextWs, nil); err != nil {
				mu.Lock()
				errs = append(errs, fmt.Sprintf("%s: %v", prof.Alias, err))
				mu.Unlock()
				return
			}
			s.app.relay.UpdateProfileLocal(prof.UID, func(lp *model.LiveProfile) {
				lp.Workspace.URLTemplates = norm
			})
			mu.Lock()
			okCount++
			mu.Unlock()
		}(p)
	}
	wg.Wait()

	if len(errs) > 0 && okCount == 0 {
		return model.GlobalActionResult{
			OK:      false,
			Message: "模板同步失败：" + joinErrors(errs),
			Errors:  errs,
		}
	}
	msg := fmt.Sprintf("已将模板同步到 %d 个在线 Profile", okCount)
	if len(errs) > 0 {
		msg += fmt.Sprintf("（%d 个失败：%s）", len(errs), joinErrors(errs))
	}
	return model.GlobalActionResult{
		OK:           true,
		Message:      msg,
		ProfileCount: okCount,
		Errors:       errs,
	}
}

func sanitizeBackupFileName(alias, fallback string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(alias) {
		switch {
		case r < 0x20 || r == '\\' || r == '/' || r == ':' || r == '*' || r == '?' || r == '"' || r == '<' || r == '>' || r == '|':
			b.WriteByte('_')
		default:
			b.WriteRune(r)
		}
	}
	cleaned := strings.Trim(b.String(), ". ")
	if cleaned == "" {
		return fallback
	}
	return cleaned
}

func (a *HubApp) currentMainWin() *mygo.Window {
	a.winMu.Lock()
	defer a.winMu.Unlock()
	return a.mainWin
}

func (a *HubApp) showSaveDialog(opts mygo.SaveDialogOptions) (string, error) {
	if a.saveDialogFn != nil {
		return a.saveDialogFn(opts)
	}
	if opts.Parent == nil {
		opts.Parent = a.currentMainWin()
	}
	return mygo.Dialog.Save(opts)
}

func defaultSavePath(fileName string) string {
	home, err := os.UserHomeDir()
	if err == nil && home != "" {
		dl := filepath.Join(home, "Downloads")
		if info, statErr := os.Stat(dl); statErr == nil && info.IsDir() {
			return filepath.Join(dl, fileName)
		}
	}
	return fileName
}

func (a *HubApp) buildAllProfilesZipBytes() (string, []byte, int, error) {
	settings := a.store.Snapshot()
	profiles := a.relay.ProfilesSnapshot()
	if len(profiles) == 0 {
		return "", nil, 0, errors.New("当前没有在线的 Profile 可导出")
	}
	a.sortProfilesByOrder(profiles)

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	usedNames := make(map[string]bool, len(profiles))
	bundleProfiles := make([]model.HubBackupProfile, 0, len(profiles))

	for idx, p := range profiles {
		ws := model.NormalizeWorkspace(p.Workspace)
		base := sanitizeBackupFileName(p.Alias, fmt.Sprintf("profile-%d", idx+1))
		name := base
		suffix := 2
		for usedNames[strings.ToLower(name)] {
			name = fmt.Sprintf("%s_%d", base, suffix)
			suffix++
		}
		usedNames[strings.ToLower(name)] = true

		relPath := "profiles/" + name + ".json"
		rawWS, err := json.MarshalIndent(ws, "", "  ")
		if err != nil {
			_ = zw.Close()
			return "", nil, 0, err
		}
		fw, err := zw.Create(relPath)
		if err != nil {
			_ = zw.Close()
			return "", nil, 0, err
		}
		if _, err := fw.Write(rawWS); err != nil {
			_ = zw.Close()
			return "", nil, 0, err
		}

		metaCopy := p.HubMeta
		bundleProfiles = append(bundleProfiles, model.HubBackupProfile{
			UID:       p.UID,
			Alias:     p.Alias,
			File:      relPath,
			Workspace: ws,
			HubMeta:   metaCopy,
		})
	}

	bundle := model.HubBackupBundle{
		Format:     "tiler-hub-backup",
		Version:    1,
		ExportedAt: time.Now().Format(time.RFC3339),
		Global:     settings.Global,
		Profiles:   bundleProfiles,
	}
	rawBundle, err := json.MarshalIndent(bundle, "", "  ")
	if err != nil {
		_ = zw.Close()
		return "", nil, 0, err
	}
	bw, err := zw.Create("hub-backup.json")
	if err != nil {
		_ = zw.Close()
		return "", nil, 0, err
	}
	if _, err := bw.Write(rawBundle); err != nil {
		_ = zw.Close()
		return "", nil, 0, err
	}
	if err := zw.Close(); err != nil {
		return "", nil, 0, err
	}

	fileName := fmt.Sprintf("tiler-hub-backup-%s.zip", time.Now().Format("20060102-150405"))
	return fileName, buf.Bytes(), len(bundleProfiles), nil
}

func (s HubService) ExportAllProfilesZip() (model.ExportZipResult, error) {
	fileName, rawZip, count, err := s.app.buildAllProfilesZipBytes()
	if err != nil {
		return model.ExportZipResult{}, err
	}
	return model.ExportZipResult{
		FileName:     fileName,
		Base64Data:   base64.StdEncoding.EncodeToString(rawZip),
		ProfileCount: count,
	}, nil
}

func (s HubService) ExportAllProfilesZipToFile() (model.SaveExportResult, error) {
	fileName, rawZip, count, err := s.app.buildAllProfilesZipBytes()
	if err != nil {
		return model.SaveExportResult{}, err
	}
	savedPath, err := s.app.showSaveDialog(mygo.SaveDialogOptions{
		Title:             "导出全部 Profile 配置 (ZIP)",
		DefaultPath:       defaultSavePath(fileName),
		CreateDirectories: true,
		Filters: []mygo.FileFilter{
			{Name: "ZIP 备份包", Extensions: []string{"zip"}},
		},
	})
	if err != nil {
		if errors.Is(err, mygo.ErrCanceled) {
			return model.SaveExportResult{Canceled: true}, nil
		}
		return model.SaveExportResult{}, err
	}
	if strings.TrimSpace(savedPath) == "" {
		return model.SaveExportResult{Canceled: true}, nil
	}
	if !strings.EqualFold(filepath.Ext(savedPath), ".zip") {
		savedPath += ".zip"
	}
	if err := os.WriteFile(savedPath, rawZip, 0o644); err != nil {
		return model.SaveExportResult{}, fmt.Errorf("写入备份文件失败: %w", err)
	}
	return model.SaveExportResult{
		SavedPath:    savedPath,
		FileName:     filepath.Base(savedPath),
		ProfileCount: count,
	}, nil
}

func (s HubService) ExportProfileJSONToFile(uid string) (model.SaveExportResult, error) {
	prof, ok := s.app.relay.GetProfile(uid)
	if !ok {
		return model.SaveExportResult{}, errors.New("Profile 已离线")
	}
	ws := model.NormalizeWorkspace(prof.Workspace)
	rawJSON, err := json.MarshalIndent(ws, "", "  ")
	if err != nil {
		return model.SaveExportResult{}, err
	}
	fileName := sanitizeBackupFileName(prof.Alias, "profile") + "-config.json"
	savedPath, err := s.app.showSaveDialog(mygo.SaveDialogOptions{
		Title:             fmt.Sprintf("导出「%s」配置 (JSON)", prof.Alias),
		DefaultPath:       defaultSavePath(fileName),
		CreateDirectories: true,
		Filters: []mygo.FileFilter{
			{Name: "JSON 配置文件", Extensions: []string{"json"}},
		},
	})
	if err != nil {
		if errors.Is(err, mygo.ErrCanceled) {
			return model.SaveExportResult{Canceled: true}, nil
		}
		return model.SaveExportResult{}, err
	}
	if strings.TrimSpace(savedPath) == "" {
		return model.SaveExportResult{Canceled: true}, nil
	}
	if !strings.EqualFold(filepath.Ext(savedPath), ".json") {
		savedPath += ".json"
	}
	if err := os.WriteFile(savedPath, rawJSON, 0o644); err != nil {
		return model.SaveExportResult{}, fmt.Errorf("写入配置文件失败: %w", err)
	}
	return model.SaveExportResult{
		SavedPath:    savedPath,
		FileName:     filepath.Base(savedPath),
		ProfileCount: 1,
	}, nil
}

func validateBackupWorkspaceVersion(version int) error {
	if version == 0 {
		return errors.New("配置缺少有效的版本号，当前版本仅支持 v3 备份")
	}
	if version != 3 {
		return fmt.Errorf("不支持导入 v%d 配置，当前版本仅支持 v3 备份", version)
	}
	return nil
}

func (s HubService) ParseBackupZip(base64Data string) ([]model.BackupProfileEntry, error) {
	const maxZipBytes = 20 << 20
	const maxEntryBytes = 4 << 20

	trimmed := strings.TrimSpace(base64Data)
	if idx := strings.Index(trimmed, ","); idx >= 0 && strings.Contains(trimmed[:idx], "base64") {
		trimmed = trimmed[idx+1:]
	}
	rawZip, err := base64.StdEncoding.DecodeString(trimmed)
	if err != nil {
		return nil, fmt.Errorf("解析 ZIP 数据失败: %w", err)
	}
	if len(rawZip) > maxZipBytes {
		return nil, errors.New("ZIP 文件过大（超过 20MB 限制）")
	}

	zr, err := zip.NewReader(bytes.NewReader(rawZip), int64(len(rawZip)))
	if err != nil {
		return nil, fmt.Errorf("无法读取 ZIP 文件: %w", err)
	}

	readEntry := func(zf *zip.File) ([]byte, error) {
		rc, err := zf.Open()
		if err != nil {
			return nil, err
		}
		defer rc.Close()
		data, err := io.ReadAll(io.LimitReader(rc, maxEntryBytes+1))
		if err != nil {
			return nil, err
		}
		if len(data) > maxEntryBytes {
			return nil, fmt.Errorf("文件 %s 体积过大", zf.Name)
		}
		return data, nil
	}

	for _, zf := range zr.File {
		if path.Clean(zf.Name) == "hub-backup.json" {
			data, err := readEntry(zf)
			if err != nil {
				return nil, err
			}
			var bundle model.HubBackupBundle
			if err := json.Unmarshal(data, &bundle); err == nil && bundle.Format == "tiler-hub-backup" && len(bundle.Profiles) > 0 {
				out := make([]model.BackupProfileEntry, 0, len(bundle.Profiles))
				for i, bp := range bundle.Profiles {
					if len(bp.Workspace.Presets) == 0 {
						continue
					}
					if err := validateBackupWorkspaceVersion(bp.Workspace.Version); err != nil {
						return nil, fmt.Errorf("ZIP 备份配置 %d: %w", i+1, err)
					}
					alias := strings.TrimSpace(bp.Alias)
					if alias == "" {
						alias = fmt.Sprintf("配置 %d", i+1)
					}
					out = append(out, model.BackupProfileEntry{
						UID:       bp.UID,
						Alias:     alias,
						FileName:  bp.File,
						Workspace: model.NormalizeWorkspace(bp.Workspace),
					})
				}
				if len(out) > 0 {
					return out, nil
				}
			}
		}
	}

	files := make([]*zip.File, 0, len(zr.File))
	for _, zf := range zr.File {
		if !zf.FileInfo().IsDir() && strings.HasSuffix(strings.ToLower(zf.Name), ".json") && path.Clean(zf.Name) != "hub-backup.json" {
			files = append(files, zf)
		}
	}
	sort.Slice(files, func(i, j int) bool {
		return files[i].Name < files[j].Name
	})

	out := make([]model.BackupProfileEntry, 0, len(files))
	for _, zf := range files {
		data, err := readEntry(zf)
		if err != nil {
			continue
		}
		var ws model.Workspace
		if err := json.Unmarshal(data, &ws); err != nil || len(ws.Presets) == 0 {
			continue
		}
		if err := validateBackupWorkspaceVersion(ws.Version); err != nil {
			return nil, fmt.Errorf("%s: %w", zf.Name, err)
		}
		base := strings.TrimSuffix(path.Base(zf.Name), path.Ext(zf.Name))
		out = append(out, model.BackupProfileEntry{
			Alias:     base,
			FileName:  zf.Name,
			Workspace: model.NormalizeWorkspace(ws),
		})
	}
	if len(out) == 0 {
		return nil, errors.New("ZIP 包中未找到有效的 Profile 配置文件")
	}
	return out, nil
}

func (s HubService) ImportProfileWorkspaceJSON(uid string, rawJSON string) (model.HubStateView, error) {
	if _, ok := s.app.relay.GetProfile(uid); !ok {
		return model.HubStateView{}, errors.New("Profile 已离线")
	}
	var parsed model.Workspace
	if err := json.Unmarshal([]byte(rawJSON), &parsed); err != nil {
		return model.HubStateView{}, fmt.Errorf("JSON 解析失败: %w", err)
	}
	if len(parsed.Presets) == 0 {
		return model.HubStateView{}, errors.New("配置 JSON 中缺少有效的方案列表（presets）")
	}
	if err := validateBackupWorkspaceVersion(parsed.Version); err != nil {
		return model.HubStateView{}, err
	}
	norm := model.NormalizeWorkspace(parsed)
	if err := s.app.pushProfileStateSync(uid, &norm, nil); err != nil {
		return model.HubStateView{}, fmt.Errorf("导入配置失败（扩展未确认）: %w", err)
	}
	s.app.relay.UpdateProfileLocal(uid, func(p *model.LiveProfile) {
		p.Workspace = norm
	})
	view := s.app.buildStateView()
	_ = stateEvent.Broadcast(view)
	return view, nil
}

func (s HubService) CopyProfileConfig(sourceUID string, targetUIDs []string, mode string) (model.GlobalActionResult, error) {
	srcProf, ok := s.app.relay.GetProfile(sourceUID)
	if !ok {
		return model.GlobalActionResult{}, errors.New("源 Profile 已离线")
	}
	if mode != "appendActivePreset" && mode != "overwriteAll" {
		return model.GlobalActionResult{}, fmt.Errorf("不支持的复制模式: %s", mode)
	}

	seen := map[string]bool{sourceUID: true}
	targets := make([]model.LiveProfile, 0, len(targetUIDs))
	for _, tid := range targetUIDs {
		if tid == "" || seen[tid] {
			continue
		}
		seen[tid] = true
		if tp, exists := s.app.relay.GetProfile(tid); exists {
			targets = append(targets, tp)
		}
	}
	if len(targets) == 0 {
		return model.GlobalActionResult{}, errors.New("请选择至少一个有效的在线目标 Profile")
	}

	srcNorm := model.NormalizeWorkspace(srcProf.Workspace)
	srcActivePreset := model.ActivePreset(srcNorm)

	var (
		mu      sync.Mutex
		wg      sync.WaitGroup
		okCount int
		errs    []string
	)

	for _, target := range targets {
		wg.Add(1)
		go func(tp model.LiveProfile) {
			defer wg.Done()

			var nextWs model.Workspace
			if mode == "overwriteAll" {
				nextWs = model.CloneWorkspaceStrippingHubMeta(srcNorm)
			} else {
				nextWs = model.NormalizeWorkspace(tp.Workspace)
				existingNames := make(map[string]bool, len(nextWs.Presets))
				for _, p := range nextWs.Presets {
					if n := strings.TrimSpace(p.Name); n != "" {
						existingNames[n] = true
					}
				}
				clonedPreset := model.ClonePresetWithNewIDs(srcActivePreset, existingNames)
				nextWs.Presets = append(nextWs.Presets, clonedPreset)
				nextWs = model.NormalizeWorkspace(nextWs)
			}

			if err := s.app.pushProfileStateSync(tp.UID, &nextWs, nil); err != nil {
				mu.Lock()
				errs = append(errs, fmt.Sprintf("%s: %v", tp.Alias, err))
				mu.Unlock()
				return
			}
			s.app.relay.UpdateProfileLocal(tp.UID, func(lp *model.LiveProfile) {
				lp.Workspace = nextWs
			})
			mu.Lock()
			okCount++
			mu.Unlock()
		}(target)
	}
	wg.Wait()

	s.app.broadcastState()

	if okCount == 0 {
		res := model.GlobalActionResult{
			OK:      false,
			Message: "复制配置失败：" + joinErrors(errs),
			Errors:  errs,
		}
		s.app.emitToast(res.Message, true)
		return res, errors.New(res.Message)
	}

	actionLabel := "追加当前方案"
	if mode == "overwriteAll" {
		actionLabel = "覆盖整套配置"
	}
	msg := fmt.Sprintf("已将「%s」的%s复制到 %d 个 Profile", srcProf.Alias, actionLabel, okCount)
	if len(errs) > 0 {
		msg += fmt.Sprintf("（%d 个失败：%s）", len(errs), joinErrors(errs))
	}
	res := model.GlobalActionResult{
		OK:           true,
		Message:      msg,
		ProfileCount: okCount,
		Errors:       errs,
	}
	s.app.emitToast(res.Message, false)
	return res, nil
}

func setCarrierSelectedInWorkspace(ws *model.Workspace, carrierID string, selected bool) bool {
	for pIdx := range ws.Presets {
		if ws.Presets[pIdx].ID != ws.ActivePresetID {
			continue
		}
		for cIdx := range ws.Presets[pIdx].Carriers {
			if ws.Presets[pIdx].Carriers[cIdx].ID == carrierID {
				ws.Presets[pIdx].Carriers[cIdx].Selected = selected
				return true
			}
		}
	}
	return false
}

func setCarrierHubMetaInWorkspace(ws *model.Workspace, carrierID string, meta *model.HubCarrierMeta) bool {
	for pIdx := range ws.Presets {
		if ws.Presets[pIdx].ID != ws.ActivePresetID {
			continue
		}
		for cIdx := range ws.Presets[pIdx].Carriers {
			if ws.Presets[pIdx].Carriers[cIdx].ID == carrierID {
				ws.Presets[pIdx].Carriers[cIdx].SetHubMeta(meta)
				return true
			}
		}
	}
	return false
}

func findProjectionInPlan(plan coordinator.PlanResult, zoneKey string) (model.ZoneProjection, bool) {
	for _, zp := range plan.ZoneProjections {
		if zp.Zone.ID == zoneKey {
			return zp, true
		}
	}
	return model.ZoneProjection{}, false
}

func maxRankInProjection(zp model.ZoneProjection) string {
	maxRank := ""
	for _, u := range zp.Units {
		if u.SortRank > maxRank {
			maxRank = u.SortRank
		}
	}
	return maxRank
}

func addBatchPlacement(
	batches map[string]*profilePatchBatch,
	uid string,
	carrierID string,
	rule model.ZoneRule,
	rank string,
	ff *model.Rect,
	selectCarrier bool,
) {
	b := batches[uid]
	if b == nil {
		b = &profilePatchBatch{
			selection:  make(map[string]bool),
			placements: make(map[string]model.HubCarrierMeta),
		}
		batches[uid] = b
	}
	if selectCarrier {
		if b.selection == nil {
			b.selection = make(map[string]bool)
		}
		b.selection[carrierID] = true
	}
	rCopy := rule
	b.placements[carrierID] = model.HubCarrierMeta{
		Rule:         &rCopy,
		Rank:         rank,
		FreeformRect: ff,
	}
}

func findUnitInPlan(plan coordinator.PlanResult, unitID string) (model.WindowUnit, bool) {
	for _, zp := range plan.ZoneProjections {
		for _, u := range zp.Units {
			if u.ID == unitID {
				return u, true
			}
		}
	}
	for _, u := range plan.UnassignedUnits {
		if u.ID == unitID {
			return u, true
		}
	}
	return model.WindowUnit{}, false
}

func resolveFreeformRectForTarget(
	u model.WindowUnit,
	targetZone model.ZoneProjection,
	plan coordinator.PlanResult,
	winBorderComp bool,
) *model.Rect {
	if targetZone.Zone.Strategy.Type != "freeform" {
		return nil
	}
	if u.FreeformRect != nil {
		cp := *u.FreeformRect
		return &cp
	}
	if planned, ok := plan.PlannedRectByUnit[u.ID]; ok {
		snap := coordinator.SnapshotFreeformRect(planned.Rect, targetZone.WorkArea, winBorderComp)
		return &snap
	}
	return nil
}

func resolveActiveZoneKey(projections []model.ZoneProjection, trackedUnitIDs []string, fallbackRule model.ZoneRule, displays []model.DisplayInfo) string {
	tracked := make(map[string]bool, len(trackedUnitIDs))
	for _, id := range trackedUnitIDs {
		tracked[id] = true
	}
	if len(tracked) > 0 {
		for _, zp := range projections {
			for _, u := range zp.Units {
				if tracked[u.ID] {
					return zp.Zone.ID
				}
			}
		}
	}
	derived := coordinator.DeriveZoneKeyForDisplays(fallbackRule, displays)
	for _, zp := range projections {
		if zp.Zone.ID == derived {
			return zp.Zone.ID
		}
	}
	return ""
}

type profilePatchBatch struct {
	expectedPresetID string
	selection        map[string]bool
	placements       map[string]model.HubCarrierMeta
}

func plannedPresetIDs(profiles []model.LiveProfile) map[string]string {
	out := make(map[string]string, len(profiles))
	for _, p := range profiles {
		out[p.UID] = model.ActivePreset(p.Workspace).ID
	}
	return out
}

func attachExpectedPresetIDs(batches map[string]*profilePatchBatch, profiles []model.LiveProfile) {
	presetByUID := plannedPresetIDs(profiles)
	for uid, b := range batches {
		if b != nil && b.expectedPresetID == "" {
			b.expectedPresetID = presetByUID[uid]
		}
	}
}

func (a *HubApp) applyProfileBatches(batches map[string]*profilePatchBatch) (int, []string) {
	var (
		mu      sync.Mutex
		wg      sync.WaitGroup
		okCount int
		errs    []string
	)
	for uid, batch := range batches {
		prof, ok := a.relay.GetProfile(uid)
		if !ok {
			mu.Lock()
			errs = append(errs, fmt.Sprintf("%s: Profile 已离线", uid))
			mu.Unlock()
			continue
		}
		if batch.expectedPresetID == "" {
			batch.expectedPresetID = prof.Workspace.ActivePresetID
		}
		wg.Add(1)
		go func(p model.LiveProfile, b *profilePatchBatch) {
			defer wg.Done()
			if err := a.pushProfilePatchSync(p.UID, b.expectedPresetID, b.selection, b.placements); err != nil {
				mu.Lock()
				errs = append(errs, fmt.Sprintf("%s: %v", p.Alias, err))
				mu.Unlock()
				return
			}
			mu.Lock()
			okCount++
			mu.Unlock()
		}(prof, batch)
	}
	wg.Wait()
	return okCount, errs
}

func (s HubService) CreateDraftZone() model.HubStateView {
	_, _, displays, plan := s.app.currentPlan("")
	s.app.addDraftZone(plan.ZoneProjections, displays)
	view := s.app.buildStateView()
	_ = stateEvent.Broadcast(view)
	return view
}

func (s HubService) ReorderProfiles(profileUIDs []string) (model.HubStateView, error) {
	_, profiles, _, plan := s.app.currentPlan("")
	rankByUID := s.app.setProfileOrder(profileUIDs, profiles)

	metaByUnit := make(map[string]model.HubCarrierMeta)
	for _, p := range profiles {
		preset := model.ActivePreset(p.Workspace)
		for _, c := range preset.Carriers {
			if hm, ok := c.GetHubMeta(); ok {
				metaByUnit[p.UID+"::"+c.ID] = hm
			}
		}
	}

	batches := make(map[string]*profilePatchBatch)
	for _, zp := range plan.ZoneProjections {
		if strings.HasPrefix(zp.Zone.ID, "draft-") || len(zp.Units) < 2 {
			continue
		}
		distinct := make(map[string]bool)
		for _, u := range zp.Units {
			distinct[u.ProfileUID] = true
		}
		if len(distinct) < 2 {
			continue
		}

		reordered := make([]model.WindowUnit, len(zp.Units))
		copy(reordered, zp.Units)
		sort.SliceStable(reordered, func(i, j int) bool {
			ri, okI := rankByUID[reordered[i].ProfileUID]
			rj, okJ := rankByUID[reordered[j].ProfileUID]
			if okI != okJ {
				return okI
			}
			return ri < rj
		})

		ranks := model.InitialRanks(len(reordered))
		for idx, u := range reordered {
			b := batches[u.ProfileUID]
			if b == nil {
				b = &profilePatchBatch{placements: make(map[string]model.HubCarrierMeta)}
				batches[u.ProfileUID] = b
			}
			meta := model.CloneHubCarrierMeta(metaByUnit[u.ID])
			meta.Rank = ranks[idx]
			if zp.Zone.Strategy.Type == "freeform" && u.FreeformRect != nil && meta.FreeformRect == nil {
				cp := *u.FreeformRect
				meta.FreeformRect = &cp
			}
			b.placements[u.CarrierID] = meta
		}
	}

	var errs []string
	if len(batches) > 0 {
		attachExpectedPresetIDs(batches, profiles)
		_, errs = s.app.applyProfileBatches(batches)
	}
	view := s.app.buildStateView()
	_ = stateEvent.Broadcast(view)
	if len(errs) > 0 {
		return view, fmt.Errorf("部分账号顺序同步失败（扩展未确认）: %s", joinErrors(errs))
	}
	return view, nil
}

func (s HubService) UpdateZoneRule(zoneKey string, rule model.ZoneRule) (model.ZoneMutationResult, error) {
	norm := model.NormalizeZoneRule(rule)

	if strings.HasPrefix(zoneKey, "draft-") {
		if norm.Strategy.Type == "freeform" {
			return model.ZoneMutationResult{}, errors.New("freeform 仅能通过「从桌面捕获布局」产生，不支持从普通区切入")
		}
		if _, ok := s.app.updateDraftZone(zoneKey, norm); !ok {
			view := s.app.buildStateView()
			_ = stateEvent.Broadcast(view)
			return model.ZoneMutationResult{State: view}, errors.New("目标排版区已变化，请刷新后重试")
		}
		view := s.app.buildStateView()
		_ = stateEvent.Broadcast(view)
		return model.ZoneMutationResult{State: view, ActiveZoneKey: zoneKey}, nil
	}

	_, profiles, displays, plan := s.app.currentPlan("")
	zp, found := findProjectionInPlan(plan, zoneKey)
	if !found {
		view := s.app.buildStateView()
		_ = stateEvent.Broadcast(view)
		return model.ZoneMutationResult{State: view}, errors.New("目标排版区已变化，请刷新后重试")
	}

	if zp.Zone.Strategy.Type != "freeform" && norm.Strategy.Type == "freeform" {
		return model.ZoneMutationResult{}, errors.New("freeform 仅能通过「从桌面捕获布局」产生，不支持从普通区切入")
	}

	batches := make(map[string]*profilePatchBatch)
	trackedIDs := make([]string, 0, len(zp.Units))
	for _, u := range zp.Units {
		trackedIDs = append(trackedIDs, u.ID)
		b := batches[u.ProfileUID]
		if b == nil {
			b = &profilePatchBatch{placements: make(map[string]model.HubCarrierMeta)}
			batches[u.ProfileUID] = b
		}
		rCopy := norm
		var ff *model.Rect
		if norm.Strategy.Type == "freeform" && u.FreeformRect != nil {
			cp := *u.FreeformRect
			ff = &cp
		}
		b.placements[u.CarrierID] = model.HubCarrierMeta{
			Rule:         &rCopy,
			Rank:         u.Rank,
			FreeformRect: ff,
		}
	}

	attachExpectedPresetIDs(batches, profiles)
	_, errs := s.app.applyProfileBatches(batches)
	view := s.app.buildStateView()
	_ = stateEvent.Broadcast(view)
	activeKey := resolveActiveZoneKey(view.ZoneProjections, trackedIDs, norm, displays)
	res := model.ZoneMutationResult{State: view, ActiveZoneKey: activeKey}
	if len(errs) > 0 {
		return res, fmt.Errorf("部分规则保存失败（扩展未确认）: %s", joinErrors(errs))
	}
	return res, nil
}

func (s HubService) MergeZoneInto(sourceZoneKey, targetZoneKey string) (model.ZoneMutationResult, error) {
	if sourceZoneKey == targetZoneKey {
		return model.ZoneMutationResult{}, errors.New("源排版区与目标排版区相同")
	}

	settings, profiles, displays, plan := s.app.currentPlan("")
	srcZP, srcOK := findProjectionInPlan(plan, sourceZoneKey)
	dstZP, dstOK := findProjectionInPlan(plan, targetZoneKey)
	if !srcOK || !dstOK {
		view := s.app.buildStateView()
		_ = stateEvent.Broadcast(view)
		return model.ZoneMutationResult{State: view}, errors.New("目标排版区已变化，请刷新后重试")
	}

	targetRule := model.NormalizeZoneRule(dstZP.Zone.Rule())
	if len(srcZP.Units) == 0 {
		if strings.HasPrefix(sourceZoneKey, "draft-") {
			s.app.removeDraftZone(sourceZoneKey)
		}
		view := s.app.buildStateView()
		_ = stateEvent.Broadcast(view)
		return model.ZoneMutationResult{State: view, ActiveZoneKey: targetZoneKey}, nil
	}

	curRank := maxRankInProjection(dstZP)
	batches := make(map[string]*profilePatchBatch)
	trackedIDs := make([]string, 0, len(srcZP.Units)+len(dstZP.Units))
	for _, u := range dstZP.Units {
		trackedIDs = append(trackedIDs, u.ID)
	}

	for _, u := range srcZP.Units {
		trackedIDs = append(trackedIDs, u.ID)
		curRank = model.RankAfter(curRank)
		ff := resolveFreeformRectForTarget(u, dstZP, plan, settings.Global.WinBorderComp)
		addBatchPlacement(batches, u.ProfileUID, u.CarrierID, targetRule, curRank, ff, false)
	}

	attachExpectedPresetIDs(batches, profiles)
	okCount, errs := s.app.applyProfileBatches(batches)
	if okCount > 0 && strings.HasPrefix(targetZoneKey, "draft-") {
		s.app.removeDraftZone(targetZoneKey)
	}
	view := s.app.buildStateView()
	_ = stateEvent.Broadcast(view)
	activeKey := resolveActiveZoneKey(view.ZoneProjections, trackedIDs, targetRule, displays)
	res := model.ZoneMutationResult{State: view, ActiveZoneKey: activeKey}
	if len(errs) > 0 {
		return res, fmt.Errorf("部分合并失败（扩展未确认）: %s", joinErrors(errs))
	}
	return res, nil
}

func (s HubService) MoveProfileUnitsToZone(profileUID, sourceZoneKey, targetZoneKey string) (model.ZoneMutationResult, error) {
	prof, ok := s.app.relay.GetProfile(profileUID)
	if !ok {
		return model.ZoneMutationResult{}, errors.New("Profile 已离线")
	}
	if prof.Paused {
		return model.ZoneMutationResult{}, errors.New("该 Profile 当前已断开总控")
	}
	if sourceZoneKey != "" && sourceZoneKey == targetZoneKey {
		return model.ZoneMutationResult{State: s.app.buildStateView(), ActiveZoneKey: targetZoneKey}, nil
	}

	settings, profiles, displays, plan := s.app.currentPlan("")
	targetZP, found := findProjectionInPlan(plan, targetZoneKey)
	if !found {
		view := s.app.buildStateView()
		_ = stateEvent.Broadcast(view)
		return model.ZoneMutationResult{State: view}, errors.New("目标排版区已变化，请刷新后重试")
	}

	expectedPresetID := model.ActivePreset(prof.Workspace).ID
	for _, p := range profiles {
		if p.UID == profileUID {
			expectedPresetID = model.ActivePreset(p.Workspace).ID
			break
		}
	}

	unitsToMove := make([]model.WindowUnit, 0)
	if sourceZoneKey != "" {
		srcZP, srcFound := findProjectionInPlan(plan, sourceZoneKey)
		if !srcFound {
			view := s.app.buildStateView()
			_ = stateEvent.Broadcast(view)
			return model.ZoneMutationResult{State: view}, errors.New("源排版区已变化，请刷新后重试")
		}
		for _, u := range srcZP.Units {
			if u.ProfileUID == profileUID {
				unitsToMove = append(unitsToMove, u)
			}
		}
	} else {
		for _, zp := range plan.ZoneProjections {
			if strings.HasPrefix(zp.Zone.ID, "draft-") || zp.Zone.ID == targetZoneKey {
				continue
			}
			for _, u := range zp.Units {
				if u.ProfileUID == profileUID {
					unitsToMove = append(unitsToMove, u)
				}
			}
		}
	}

	if len(unitsToMove) == 0 {
		return model.ZoneMutationResult{State: s.app.buildStateView(), ActiveZoneKey: targetZoneKey}, nil
	}

	targetRule := model.NormalizeZoneRule(targetZP.Zone.Rule())
	trackedIDs := make([]string, 0, len(targetZP.Units)+len(unitsToMove))
	for _, u := range targetZP.Units {
		trackedIDs = append(trackedIDs, u.ID)
	}

	curRank := maxRankInProjection(targetZP)
	placements := make(map[string]model.HubCarrierMeta, len(unitsToMove))
	for _, u := range unitsToMove {
		trackedIDs = append(trackedIDs, u.ID)
		curRank = model.RankAfter(curRank)
		rCopy := targetRule
		ff := resolveFreeformRectForTarget(u, targetZP, plan, settings.Global.WinBorderComp)
		placements[u.CarrierID] = model.HubCarrierMeta{
			Rule:         &rCopy,
			Rank:         curRank,
			FreeformRect: ff,
		}
	}

	if err := s.app.pushProfilePatchSync(profileUID, expectedPresetID, nil, placements); err != nil {
		return model.ZoneMutationResult{}, fmt.Errorf("移入目标区失败（扩展未确认）: %w", err)
	}
	if strings.HasPrefix(targetZoneKey, "draft-") {
		s.app.removeDraftZone(targetZoneKey)
	}

	view := s.app.buildStateView()
	_ = stateEvent.Broadcast(view)
	activeKey := resolveActiveZoneKey(view.ZoneProjections, trackedIDs, targetRule, displays)
	return model.ZoneMutationResult{State: view, ActiveZoneKey: activeKey}, nil
}

func (s HubService) AssignUnitZone(profileUID, carrierID, targetZoneKey string) (model.HubStateView, error) {
	prof, ok := s.app.relay.GetProfile(profileUID)
	if !ok {
		return model.HubStateView{}, errors.New("Profile 已离线")
	}

	if targetZoneKey == "none" {
		if err := s.app.pushProfilePatchSync(profileUID, prof.Workspace.ActivePresetID, map[string]bool{carrierID: false}, nil); err != nil {
			return model.HubStateView{}, fmt.Errorf("移出排版区失败（扩展未确认）: %w", err)
		}
		view := s.app.buildStateView()
		_ = stateEvent.Broadcast(view)
		return view, nil
	}

	settings, _, _, plan := s.app.currentPlan("")
	targetZP, found := findProjectionInPlan(plan, targetZoneKey)
	if !found {
		view := s.app.buildStateView()
		_ = stateEvent.Broadcast(view)
		return view, errors.New("目标排版区已变化，请刷新后重试")
	}

	targetRule := model.NormalizeZoneRule(targetZP.Zone.Rule())
	unitID := profileUID + "::" + carrierID
	u, _ := findUnitInPlan(plan, unitID)
	ff := resolveFreeformRectForTarget(u, targetZP, plan, settings.Global.WinBorderComp)

	nextRank := model.RankAfter(maxRankInProjection(targetZP))
	rCopy := targetRule
	placements := map[string]model.HubCarrierMeta{
		carrierID: {
			Rule:         &rCopy,
			Rank:         nextRank,
			FreeformRect: ff,
		},
	}
	selection := map[string]bool{carrierID: true}

	if err := s.app.pushProfilePatchSync(profileUID, prof.Workspace.ActivePresetID, selection, placements); err != nil {
		return model.HubStateView{}, fmt.Errorf("分配排版区失败（扩展未确认）: %w", err)
	}
	if strings.HasPrefix(targetZoneKey, "draft-") {
		s.app.removeDraftZone(targetZoneKey)
	}
	view := s.app.buildStateView()
	_ = stateEvent.Broadcast(view)
	return view, nil
}

// ResetUnitRuleToDefault clears carrier.ext.hub.rule so the unit immediately follows Preset.DefaultRule again.
func (s HubService) ResetUnitRuleToDefault(profileUID, carrierID string) (model.HubStateView, error) {
	prof, ok := s.app.relay.GetProfile(profileUID)
	if !ok {
		return model.HubStateView{}, errors.New("Profile 已离线")
	}
	cleared := map[string]model.HubCarrierMeta{
		carrierID: {},
	}
	if err := s.app.pushProfilePatchSync(profileUID, prof.Workspace.ActivePresetID, nil, cleared); err != nil {
		return model.HubStateView{}, fmt.Errorf("恢复默认规则失败（扩展未确认）: %w", err)
	}
	view := s.app.buildStateView()
	_ = stateEvent.Broadcast(view)
	return view, nil
}

func (s HubService) ReorderZoneUnits(targetZoneKey, unitID, targetUnitID string, before bool) (model.HubStateView, error) {
	settings, profiles, _, plan := s.app.currentPlan("")
	target, found := findProjectionInPlan(plan, targetZoneKey)
	moved, exists := findUnitInPlan(plan, unitID)
	if !found || !exists {
		return s.app.buildStateView(), errors.New("排版区或窗口已变化，请刷新后重试")
	}
	if targetUnitID == unitID {
		return s.app.buildStateView(), nil
	}

	remaining := make([]model.WindowUnit, 0, len(target.Units))
	original, insert := -1, -1
	for i, u := range target.Units {
		if u.ID == unitID {
			original = i
			continue
		}
		if u.ID == targetUnitID {
			insert = len(remaining)
			if !before {
				insert++
			}
		}
		remaining = append(remaining, u)
	}
	if targetUnitID == "" {
		insert = len(remaining)
	}
	if insert < 0 {
		return s.app.buildStateView(), errors.New("目标窗口已变化，请刷新后重试")
	}
	if insert == original {
		return s.app.buildStateView(), nil
	}

	// Reassign only a run of identical ranks if the drop splits one.
	// All ordinary moves, including moves between inherited ranks, write one carrier.
	start, end := insert, insert
	if insert > 0 && insert < len(remaining) && remaining[insert-1].SortRank == remaining[insert].SortRank {
		tied := remaining[insert].SortRank
		for start > 0 && remaining[start-1].SortRank == tied {
			start--
		}
		for end < len(remaining) && remaining[end].SortRank == tied {
			end++
		}
	}
	left, right := "", ""
	if start > 0 {
		left = remaining[start-1].SortRank
	}
	if end < len(remaining) {
		right = remaining[end].SortRank
	}
	changed := make([]model.WindowUnit, 0, end-start+1)
	changed = append(changed, remaining[start:insert]...)
	changed = append(changed, moved)
	changed = append(changed, remaining[insert:end]...)

	presetsByProfile := make(map[string]model.Preset, len(profiles))
	for _, p := range profiles {
		presetsByProfile[p.UID] = model.ActivePreset(p.Workspace)
	}
	targetRule := model.NormalizeZoneRule(target.Zone.Rule())
	batches := make(map[string]*profilePatchBatch)
	for _, u := range changed {
		preset := presetsByProfile[u.ProfileUID]
		var meta model.HubCarrierMeta
		for _, c := range preset.Carriers {
			if c.ID == u.CarrierID {
				meta, _ = c.GetHubMeta()
				break
			}
		}
		left = model.RankBetween(left, right)
		meta.Rank = left
		if u.ZoneID != targetZoneKey {
			meta.Rule = &targetRule
			meta.FreeformRect = resolveFreeformRectForTarget(u, target, plan, settings.Global.WinBorderComp)
		}
		batch := batches[u.ProfileUID]
		if batch == nil {
			batch = &profilePatchBatch{
				expectedPresetID: preset.ID,
				selection:        make(map[string]bool),
				placements:       make(map[string]model.HubCarrierMeta),
			}
			batches[u.ProfileUID] = batch
		}
		if !u.Selected {
			batch.selection[u.CarrierID] = true
		}
		batch.placements[u.CarrierID] = meta
	}

	okCount, errs := s.app.applyProfileBatches(batches)
	if okCount > 0 && strings.HasPrefix(targetZoneKey, "draft-") {
		s.app.removeDraftZone(targetZoneKey)
	}
	view := s.app.buildStateView()
	_ = stateEvent.Broadcast(view)
	if len(errs) > 0 {
		return view, fmt.Errorf("部分排序保存失败（扩展未确认）: %s", joinErrors(errs))
	}
	return view, nil
}

// MergeZoneGroup performs one-click batch merge for a suggested group of geometrically similar tile zones,
// writing only HUB_META placements (never mutating single-extension Preset rules).
func (s HubService) MergeZoneGroup(zoneKeys []string, breakByProfile bool) (model.ZoneMutationResult, error) {
	if len(zoneKeys) < 2 {
		return model.ZoneMutationResult{}, errors.New("至少需要选择 2 个排版区进行批量合并")
	}

	_, profiles, displays, plan := s.app.currentPlan("")
	selected := make([]model.ZoneProjection, 0, len(zoneKeys))
	seen := make(map[string]bool, len(zoneKeys))
	for _, k := range zoneKeys {
		if seen[k] {
			continue
		}
		seen[k] = true
		zp, ok := findProjectionInPlan(plan, k)
		if ok && len(zp.Units) > 0 {
			selected = append(selected, zp)
		}
	}
	if len(selected) < 2 {
		view := s.app.buildStateView()
		_ = stateEvent.Broadcast(view)
		return model.ZoneMutationResult{State: view}, errors.New("目标排版区已变化，请刷新后重试")
	}

	// Sort by top-left reading order with rowGroupTolPx (16px) tolerance, matching DetectMergeableZoneGroups.
	const mergeRowTolPx = 16
	sort.SliceStable(selected, func(i, j int) bool {
		ri, rj := selected[i].Units[0].TargetRect.Rect, selected[j].Units[0].TargetRect.Rect
		dy := ri.Top - rj.Top
		if dy < 0 {
			dy = -dy
		}
		if dy > mergeRowTolPx {
			return ri.Top < rj.Top
		}
		if ri.Left != rj.Left {
			return ri.Left < rj.Left
		}
		return selected[i].Zone.ID < selected[j].Zone.ID
	})

	baseRule := model.NormalizeZoneRule(selected[0].Zone.Rule())
	if baseRule.Strategy.Type == "tile" {
		if baseRule.Strategy.Tile == nil {
			baseRule.Strategy.Tile = &model.TileStrategy{WrapMode: "anchor"}
		}
		baseRule.Strategy.Tile.BreakByProfile = breakByProfile
		baseRule = model.NormalizeZoneRule(baseRule)
	}

	allUnits := make([]model.WindowUnit, 0)
	for _, zp := range selected {
		allUnits = append(allUnits, zp.Units...)
	}
	ranks := model.InitialRanks(len(allUnits))
	batches := make(map[string]*profilePatchBatch)
	trackedIDs := make([]string, 0, len(allUnits))
	for i, u := range allUnits {
		trackedIDs = append(trackedIDs, u.ID)
		addBatchPlacement(batches, u.ProfileUID, u.CarrierID, baseRule, ranks[i], nil, false)
	}

	attachExpectedPresetIDs(batches, profiles)
	_, errs := s.app.applyProfileBatches(batches)
	view := s.app.buildStateView()
	_ = stateEvent.Broadcast(view)
	activeKey := resolveActiveZoneKey(view.ZoneProjections, trackedIDs, baseRule, displays)
	res := model.ZoneMutationResult{State: view, ActiveZoneKey: activeKey}
	if len(errs) > 0 {
		return res, fmt.Errorf("部分区合并失败（扩展未确认）: %s", joinErrors(errs))
	}
	return res, nil
}

func (s HubService) UpdateGlobalSettings(g model.GlobalDesktopSettings) (model.HubStateView, error) {
	if err := s.app.store.UpdateGlobal(g); err != nil {
		return model.HubStateView{}, err
	}
	view := s.app.buildStateView()
	_ = stateEvent.Broadcast(view)
	return view, nil
}

func (s HubService) DeleteZone(zoneKey string) (model.HubStateView, error) {
	if strings.HasPrefix(zoneKey, "draft-") {
		s.app.removeDraftZone(zoneKey)
		view := s.app.buildStateView()
		_ = stateEvent.Broadcast(view)
		return view, nil
	}

	_, profiles, _, plan := s.app.currentPlan("")
	zp, found := findProjectionInPlan(plan, zoneKey)
	if !found {
		view := s.app.buildStateView()
		_ = stateEvent.Broadcast(view)
		return view, errors.New("目标排版区已变化，请刷新后重试")
	}

	batches := make(map[string]*profilePatchBatch)
	for _, u := range zp.Units {
		b := batches[u.ProfileUID]
		if b == nil {
			b = &profilePatchBatch{selection: make(map[string]bool)}
			batches[u.ProfileUID] = b
		}
		b.selection[u.CarrierID] = false
	}

	attachExpectedPresetIDs(batches, profiles)
	_, errs := s.app.applyProfileBatches(batches)
	view := s.app.buildStateView()
	_ = stateEvent.Broadcast(view)
	if len(errs) > 0 {
		return view, fmt.Errorf("部分窗口移出失败（扩展未确认）: %s", joinErrors(errs))
	}
	return view, nil
}

func (s HubService) CaptureDesktopLayout() (model.GlobalActionResult, error) {
	settings, profiles, displays, plan := s.app.currentPlan("")

	existingOnlineRules := make([]model.ZoneRule, 0, len(plan.ZoneProjections))
	for _, zp := range plan.ZoneProjections {
		if strings.HasPrefix(zp.Zone.ID, "draft-") || zp.Zone.Strategy.Type == "freeform" {
			continue
		}
		existingOnlineRules = append(existingOnlineRules, zp.Zone.Rule())
	}

	online := make([]model.LiveProfile, 0, len(profiles))
	for _, p := range profiles {
		if !p.Paused {
			online = append(online, p)
		}
	}
	if len(online) == 0 {
		res := model.GlobalActionResult{OK: false, Message: "没有在线的 Profile 可捕获桌面布局"}
		s.app.emitToast(res.Message, true)
		return res, nil
	}

	var (
		mu              sync.Mutex
		wg              sync.WaitGroup
		capturedProfs   int
		capturedWindows int
		ignoredUnbound  int
		skippedPresets  []string
		errs            []string
	)
	captures := make(map[string]coordinator.CaptureBoundsPayload, len(online))

	for _, prof := range online {
		wg.Add(1)
		go func(p model.LiveProfile) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			cmdRes, err := s.app.relay.SendCommand(ctx, p.UID, "CAPTURE_DESKTOP_BOUNDS", nil)
			cancel()
			if err != nil {
				mu.Lock()
				errs = append(errs, fmt.Sprintf("%s: %v", p.Alias, err))
				mu.Unlock()
				return
			}
			if !cmdRes.OK {
				mu.Lock()
				errs = append(errs, fmt.Sprintf("%s: %s", p.Alias, cmdRes.Error))
				mu.Unlock()
				return
			}

			var capPayload coordinator.CaptureBoundsPayload
			if err := json.Unmarshal(cmdRes.Data, &capPayload); err != nil {
				mu.Lock()
				errs = append(errs, fmt.Sprintf("%s: 解析捕获数据失败", p.Alias))
				mu.Unlock()
				return
			}

			mu.Lock()
			defer mu.Unlock()
			if capPayload.ActivePresetID != model.ActivePreset(p.Workspace).ID {
				skippedPresets = append(skippedPresets, p.Alias)
				return
			}
			captures[p.UID] = capPayload
		}(prof)
	}
	wg.Wait()

	inferredByProfile := coordinator.InferDesktopLayouts(settings, online, displays, captures, existingOnlineRules)
	for _, p := range online {
		inferred := inferredByProfile[p.UID]
		if !inferred.Changed {
			mu.Lock()
			ignoredUnbound += inferred.UnboundWindowCount
			mu.Unlock()
			continue
		}
		wg.Add(1)
		go func(p model.LiveProfile, inferred coordinator.InferProfileResult) {
			defer wg.Done()
			if err := s.app.pushProfilePatchSync(p.UID, captures[p.UID].ActivePresetID, nil, inferred.PlacementsPatch); err != nil {
				mu.Lock()
				if strings.Contains(err.Error(), "方案已切换") {
					skippedPresets = append(skippedPresets, p.Alias)
				} else {
					errs = append(errs, fmt.Sprintf("%s: %v", p.Alias, err))
				}
				mu.Unlock()
				return
			}

			mu.Lock()
			capturedProfs++
			capturedWindows += inferred.CapturedWindows
			ignoredUnbound += inferred.UnboundWindowCount
			mu.Unlock()
		}(p, inferred)
	}
	wg.Wait()

	s.app.broadcastState()

	allErrs := append([]string(nil), errs...)
	for _, alias := range skippedPresets {
		allErrs = append(allErrs, fmt.Sprintf("%s: 捕获期间扩展方案已切换，已跳过写回", alias))
	}

	if capturedProfs == 0 && len(allErrs) > 0 {
		res := model.GlobalActionResult{
			OK:      false,
			Message: "捕获桌面布局失败：" + joinErrors(allErrs),
			Errors:  allErrs,
		}
		s.app.emitToast(res.Message, true)
		return res, nil
	}

	var msg string
	if capturedProfs == 0 {
		msg = "未检测到可捕获的已打开方案窗口"
		if ignoredUnbound > 0 {
			msg += fmt.Sprintf("（忽略 %d 个未加入方案的临时窗口）", ignoredUnbound)
		}
	} else {
		msg = fmt.Sprintf("已捕获 %d 个 Profile 共 %d 个窗口布局", capturedProfs, capturedWindows)
		if ignoredUnbound > 0 {
			msg += fmt.Sprintf("，忽略 %d 个未在方案中的临时窗口", ignoredUnbound)
		}
		if len(skippedPresets) > 0 {
			msg += fmt.Sprintf("，跳过 %d 个已切换方案的号（%s）", len(skippedPresets), strings.Join(skippedPresets, "、"))
		}
		if len(errs) > 0 {
			msg += fmt.Sprintf("，%d 个失败：%s", len(errs), joinErrors(errs))
		}
	}

	res := model.GlobalActionResult{
		OK:           true,
		Message:      msg,
		TotalAligned: capturedWindows,
		ProfileCount: capturedProfs,
		Errors:       allErrs,
	}
	s.app.emitToast(res.Message, false)
	return res, nil
}

func (s HubService) ReadActiveWindowRect() (model.Rect, error) {
	profiles := s.app.relay.ProfilesSnapshot()
	var best *model.LiveProfile
	for i := range profiles {
		p := &profiles[i]
		if p.Paused || p.ActiveWindowBounds == nil || !model.IsValidBounds(p.ActiveWindowBounds) {
			continue
		}
		if best == nil || p.LastFocusedAt > best.LastFocusedAt {
			best = p
		}
	}
	if best == nil {
		return model.Rect{}, errors.New("当前没有检测到在线浏览器活跃窗口")
	}
	return model.NormalizeRect(*best.ActiveWindowBounds), nil
}

func (s HubService) ExecuteAllZones() model.GlobalActionResult {
	return s.app.executeZones("")
}

func (s HubService) ExecuteZone(zoneID string) model.GlobalActionResult {
	return s.app.executeZones(zoneID)
}

func (s HubService) AlignAllZones() model.GlobalActionResult {
	return s.app.alignAllZones()
}

func (s HubService) MergeAllProfiles() model.GlobalActionResult {
	return s.app.mergeAllProfiles()
}

func (s HubService) CaptureProfile(uid string) (model.HubStateView, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmdRes, err := s.app.relay.SendCommand(ctx, uid, "CAPTURE_CURRENT", nil)
	if err != nil {
		return model.HubStateView{}, err
	}
	if !cmdRes.OK {
		return model.HubStateView{}, errors.New(cmdRes.Error)
	}
	var payload struct {
		Workspace model.Workspace              `json:"workspace"`
		Bindings  map[string]model.SlotBinding `json:"bindings"`
	}
	if err := json.Unmarshal(cmdRes.Data, &payload); err != nil {
		return model.HubStateView{}, err
	}
	s.app.relay.UpdateProfileLocal(uid, func(p *model.LiveProfile) {
		p.Workspace = model.NormalizeWorkspace(payload.Workspace)
		if payload.Bindings != nil {
			p.Bindings = payload.Bindings
		}
	})
	return s.app.buildStateView(), nil
}

func (s HubService) NavigateSlot(uid string, slot model.TabSlot) error {
	prof, ok := s.app.relay.GetProfile(uid)
	if !ok {
		return errors.New("Profile 已离线")
	}
	binding, exists := prof.Bindings[slot.ID]
	if !exists {
		return errors.New("该分页尚未绑定到活动标签页")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	res, err := s.app.relay.SendCommand(ctx, uid, "NAVIGATE_SLOT", map[string]any{
		"slot":    slot,
		"binding": binding,
	})
	if err != nil {
		return err
	}
	if !res.OK {
		return errors.New(res.Error)
	}
	s.app.broadcastState()
	return nil
}

func (s HubService) FocusTab(uid string, tabID int) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res, err := s.app.relay.SendCommand(ctx, uid, "FOCUS_TAB", map[string]any{"tabId": tabID, "activateTab": true})
	if err != nil {
		return err
	}
	if !res.OK {
		return errors.New(res.Error)
	}
	return nil
}

func (s HubService) FocusCarrierWindow(uid string, tabID int) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res, err := s.app.relay.SendCommand(ctx, uid, "FOCUS_TAB", map[string]any{"tabId": tabID, "activateTab": false})
	if err != nil {
		return err
	}
	if !res.OK {
		return errors.New(res.Error)
	}
	return nil
}

func (s HubService) FocusProfileWindow(uid string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res, err := s.app.relay.SendCommand(ctx, uid, "FOCUS_PROFILE_WINDOW", nil)
	if err != nil {
		return err
	}
	if !res.OK {
		return errors.New(res.Error)
	}
	return nil
}

func joinErrors(errs []string) string {
	if len(errs) == 0 {
		return ""
	}
	out := errs[0]
	for i := 1; i < len(errs); i++ {
		out += "；" + errs[i]
	}
	return out
}

func buildBrandIconPNG() []byte {
	img := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	fillTile := func(x0, y0, x1, y1 int, c color.NRGBA) {
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				img.SetNRGBA(x, y, c)
			}
		}
	}
	fillTile(3, 3, 14, 14, color.NRGBA{R: 245, G: 158, B: 11, A: 255})
	fillTile(18, 3, 29, 14, color.NRGBA{R: 37, G: 99, B: 235, A: 255})
	fillTile(3, 18, 14, 29, color.NRGBA{R: 16, G: 185, B: 129, A: 255})
	fillTile(18, 18, 29, 29, color.NRGBA{R: 139, G: 92, B: 246, A: 255})

	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}
