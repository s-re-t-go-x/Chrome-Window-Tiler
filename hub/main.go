package main

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io/fs"
	"log"
	"os"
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

	winMu   sync.Mutex
	mainWin *mygo.Window
	iconPNG []byte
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
			for _, z := range hubApp.store.Snapshot().Zones {
				if z.Anchor.Type == "followActive" {
					hubApp.broadcastState()
					return
				}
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

func (a *HubApp) buildStateView() model.HubStateView {
	settings := a.store.Snapshot()
	profiles := a.relay.ProfilesSnapshot()
	sort.SliceStable(profiles, func(i, j int) bool {
		if profiles[i].ConnectedAt != profiles[j].ConnectedAt {
			return profiles[i].ConnectedAt < profiles[j].ConnectedAt
		}
		return profiles[i].UID < profiles[j].UID
	})

	displays, displaySource := a.displaysSnapshot()
	plan := coordinator.PlanZones(settings, profiles, displays, "")

	return model.HubStateView{
		Settings:              settings,
		Profiles:              profiles,
		ZoneProjections:       plan.ZoneProjections,
		UnassignedUnits:       plan.UnassignedUnits,
		Displays:              displays,
		DisplaySource:         displaySource,
		PreviewTilesByDisplay: plan.PreviewTilesByDisplay,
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

func (a *HubApp) executeZones(onlyZoneID string) model.GlobalActionResult {
	settings := a.store.Snapshot()
	profiles := a.relay.ProfilesSnapshot()
	displays, _ := a.displaysSnapshot()
	plan := coordinator.PlanZones(settings, profiles, displays, onlyZoneID)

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
					plan.RectsByProfile[u.ProfileUID] = map[string]model.Rect{}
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
		go func(p model.LiveProfile, rMap map[string]model.Rect) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()

			payload := map[string]any{
				"workspace": p.Workspace,
				"options": map[string]any{
					"winBorderComp":      settings.Global.WinBorderComp,
					"minimizeUnselected": settings.Global.MinimizeUnselected,
				},
				"rectByCarrierKey": rMap,
			}
			if onlyZoneID != "" {
				scopedKeys := make([]string, 0, len(rMap))
				for k := range rMap {
					scopedKeys = append(scopedKeys, k)
				}
				payload["scopedCarrierKeys"] = scopedKeys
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
	for _, z := range settings.Zones {
		if onlyZoneID != "" && z.ID != onlyZoneID {
			continue
		}
		targets := plan.ZOrderByZone[z.ID]
		if len(targets) <= 1 {
			continue
		}
		i := 0
		for i < len(targets) {
			uid := targets[i].ProfileUID
			keys := []string{targets[i].CarrierKey}
			j := i + 1
			for j < len(targets) && targets[j].ProfileUID == uid {
				keys = append(keys, targets[j].CarrierKey)
				j++
			}
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			_, _ = a.relay.SendCommand(ctx, uid, "FOCUS_CARRIERS", map[string]any{"carrierKeys": keys})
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
	settings := a.store.Snapshot()
	profiles := a.relay.ProfilesSnapshot()
	displays, _ := a.displaysSnapshot()
	plan := coordinator.PlanZones(settings, profiles, displays, "")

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
		go func(p model.LiveProfile, rMap map[string]model.Rect) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cmdRes, err := a.relay.SendCommand(ctx, p.UID, "ALIGN_BY_KEY", map[string]any{
				"options": map[string]any{
					"winBorderComp":      settings.Global.WinBorderComp,
					"minimizeUnselected": settings.Global.MinimizeUnselected,
				},
				"rectByCarrierKey": rMap,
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
	if nextMeta.Placements == nil {
		nextMeta.Placements = map[string]model.CarrierPlacement{}
	}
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

func setCarrierSelectedInWorkspace(ws *model.Workspace, carrierKey string, selected bool) bool {
	for pIdx := range ws.Presets {
		if ws.Presets[pIdx].ID != ws.ActivePresetID {
			continue
		}
		if strings.HasPrefix(carrierKey, "ind-") {
			slotID := strings.TrimPrefix(carrierKey, "ind-")
			for sIdx := range ws.Presets[pIdx].IndependentSlots {
				if ws.Presets[pIdx].IndependentSlots[sIdx].ID == slotID {
					sel := selected
					ws.Presets[pIdx].IndependentSlots[sIdx].Selected = &sel
					return true
				}
			}
		} else if strings.HasPrefix(carrierKey, "grp-") {
			grpID := strings.TrimPrefix(carrierKey, "grp-")
			for gIdx := range ws.Presets[pIdx].Groups {
				if ws.Presets[pIdx].Groups[gIdx].ID == grpID {
					ws.Presets[pIdx].Groups[gIdx].Selected = selected
					return true
				}
			}
		}
	}
	return false
}

func (s HubService) AssignUnitZone(profileUID, carrierKey, zoneID string) (model.HubStateView, error) {
	settings := s.app.store.Snapshot()
	profiles := s.app.relay.ProfilesSnapshot()
	projs, _ := coordinator.ProjectWindowUnits(settings, profiles)

	nextOrder := 0
	for _, zp := range projs {
		if zp.Zone.ID == zoneID {
			nextOrder = len(zp.Units)
			break
		}
	}

	prof, ok := s.app.relay.GetProfile(profileUID)
	if !ok {
		return model.HubStateView{}, errors.New("Profile 已离线")
	}

	nextMeta := prof.HubMeta
	if nextMeta.Placements == nil {
		nextMeta.Placements = map[string]model.CarrierPlacement{}
	}
	nextMeta.Placements[carrierKey] = model.CarrierPlacement{
		ZoneID:    zoneID,
		ZoneOrder: nextOrder,
	}
	nextWs := prof.Workspace
	wsChanged := setCarrierSelectedInWorkspace(&nextWs, carrierKey, zoneID != "none")

	var wsArg *model.Workspace
	if wsChanged {
		wsArg = &nextWs
	}
	if err := s.app.pushProfileStateSync(profileUID, wsArg, &nextMeta); err != nil {
		return model.HubStateView{}, fmt.Errorf("分配排版区失败（扩展未确认）: %w", err)
	}

	s.app.relay.UpdateProfileLocal(profileUID, func(p *model.LiveProfile) {
		p.HubMeta = nextMeta
		if wsChanged {
			p.Workspace = nextWs
		}
	})
	return s.app.buildStateView(), nil
}

func (s HubService) ReorderZoneUnits(zoneID string, unitIDs []string) (model.HubStateView, error) {
	byProfile := make(map[string][]struct {
		key   string
		order int
	})
	for idx, unitID := range unitIDs {
		parts := strings.SplitN(unitID, "::", 2)
		if len(parts) != 2 {
			continue
		}
		byProfile[parts[0]] = append(byProfile[parts[0]], struct {
			key   string
			order int
		}{key: parts[1], order: idx})
	}

	var (
		mu   sync.Mutex
		wg   sync.WaitGroup
		errs []string
	)

	for uid, updates := range byProfile {
		prof, ok := s.app.relay.GetProfile(uid)
		if !ok {
			errs = append(errs, fmt.Sprintf("%s: Profile 已离线", uid))
			continue
		}
		wg.Add(1)
		go func(p model.LiveProfile, ups []struct {
			key   string
			order int
		}) {
			defer wg.Done()
			nextMeta := p.HubMeta
			if nextMeta.Placements == nil {
				nextMeta.Placements = map[string]model.CarrierPlacement{}
			}
			nextWs := p.Workspace
			var wsChanged bool
			for _, u := range ups {
				nextMeta.Placements[u.key] = model.CarrierPlacement{
					ZoneID:    zoneID,
					ZoneOrder: u.order,
				}
				if setCarrierSelectedInWorkspace(&nextWs, u.key, zoneID != "none") {
					wsChanged = true
				}
			}
			var wsArg *model.Workspace
			if wsChanged {
				wsArg = &nextWs
			}
			if err := s.app.pushProfileStateSync(p.UID, wsArg, &nextMeta); err != nil {
				mu.Lock()
				errs = append(errs, fmt.Sprintf("%s: %v", p.Alias, err))
				mu.Unlock()
				return
			}
			s.app.relay.UpdateProfileLocal(p.UID, func(lp *model.LiveProfile) {
				lp.HubMeta = nextMeta
				if wsChanged {
					lp.Workspace = nextWs
				}
			})
		}(prof, updates)
	}
	wg.Wait()

	view := s.app.buildStateView()
	if len(errs) > 0 {
		return view, fmt.Errorf("部分排序保存失败（扩展未确认）: %s", joinErrors(errs))
	}
	return view, nil
}

func (s HubService) UpdateGlobalSettings(g model.GlobalDesktopSettings) (model.HubStateView, error) {
	if err := s.app.store.UpdateGlobal(g); err != nil {
		return model.HubStateView{}, err
	}
	view := s.app.buildStateView()
	_ = stateEvent.Broadcast(view)
	return view, nil
}

func (s HubService) SaveZone(z model.LayoutZone) (model.HubStateView, error) {
	if _, err := s.app.store.SaveZone(z); err != nil {
		return model.HubStateView{}, err
	}
	view := s.app.buildStateView()
	_ = stateEvent.Broadcast(view)
	return view, nil
}

func (s HubService) DeleteZone(zoneID string) (model.HubStateView, error) {
	if err := s.app.store.DeleteZone(zoneID); err != nil {
		return model.HubStateView{}, err
	}
	view := s.app.buildStateView()
	_ = stateEvent.Broadcast(view)
	return view, nil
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

func (s HubService) NavigateSlot(uid string, slot model.Slot) error {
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
	res, err := s.app.relay.SendCommand(ctx, uid, "FOCUS_TAB", map[string]any{"tabId": tabID})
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
