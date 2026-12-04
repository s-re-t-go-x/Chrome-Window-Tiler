package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"chrome-window-tiler-hub/internal/model"
)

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

func cloneHubCarrierMeta(pl model.HubCarrierMeta) model.HubCarrierMeta {
	return model.CloneHubCarrierMeta(pl)
}

func (a *HubApp) pushProfileSavePayload(uid string, payload map[string]any) error {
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

func (a *HubApp) pushProfileStateSync(uid string, ws *model.Workspace, meta *model.HubMeta) error {
	payload := map[string]any{}
	if ws != nil {
		payload["workspace"] = *ws
	}
	if meta != nil {
		payload["hubMeta"] = *meta
	}
	return a.pushProfileSavePayload(uid, payload)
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

func (s HubService) GetState() model.HubStateView {
	return s.app.buildStateView()
}

func (s HubService) ApproveAllPendingPairs() (model.HubStateView, error) {
	_, err := s.app.relay.ApproveAllPendingPairs()
	return s.app.buildStateView(), err
}

func (s HubService) RejectAllPendingPairs() model.HubStateView {
	s.app.relay.RejectAllPendingPairs()
	return s.app.buildStateView()
}

func (s HubService) ClearAllPairedTokens() (model.HubStateView, error) {
	if s.app.tokenStore != nil {
		if err := s.app.tokenStore.ClearAll(); err != nil {
			return model.HubStateView{}, fmt.Errorf("清空已配对凭据失败: %w", err)
		}
	}
	s.app.relay.ResetPairedSessions()
	view := s.app.buildStateView()
	_ = stateEvent.Broadcast(view)
	return view, nil
}

func (s HubService) SetPairOpenWindow(seconds int) model.HubStateView {
	if seconds <= 0 {
		s.app.relay.SetPairOpenWindow(0)
	} else {
		if seconds > 1800 {
			seconds = 1800
		}
		s.app.relay.SetPairOpenWindow(time.Duration(seconds) * time.Second)
	}
	return s.app.buildStateView()
}

func (s HubService) SetProfilePaused(uid string, paused bool) model.HubStateView {
	s.app.relay.SetProfilePaused(uid, paused)
	return s.app.buildStateView()
}

func sanitizeProfileAlias(raw string) string {
	const maxAliasRunes = 64
	var b strings.Builder
	runes := 0
	for _, r := range strings.TrimSpace(raw) {
		if r < 0x20 || r == 0x7f {
			continue
		}
		if runes >= maxAliasRunes {
			break
		}
		b.WriteRune(r)
		runes++
	}
	return strings.TrimSpace(b.String())
}

func (s HubService) RenameProfile(uid, alias string) (model.HubStateView, error) {
	trimmed := sanitizeProfileAlias(alias)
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
	found := false
	for _, p := range prof.Workspace.Presets {
		if p.ID == presetID {
			found = true
			break
		}
	}
	if !found {
		return model.HubStateView{}, errors.New("该方案已不存在，请重新选择")
	}

	if err := s.app.pushProfileSavePayload(uid, map[string]any{"activePresetId": presetID}); err != nil {
		return model.HubStateView{}, fmt.Errorf("切换方案失败（扩展未确认）: %w", err)
	}

	s.app.relay.UpdateProfileLocal(uid, func(p *model.LiveProfile) {
		p.Workspace.ActivePresetID = presetID
		p.Workspace = model.NormalizeWorkspace(p.Workspace)
	})
	return s.app.buildStateView(), nil
}

func (s HubService) SaveProfileWorkspace(uid string, ws model.Workspace) (model.HubStateView, error) {
	prof, ok := s.app.relay.GetProfile(uid)
	if !ok {
		return model.HubStateView{}, errors.New("Profile 已离线")
	}
	norm := model.NormalizeWorkspace(ws)
	expectedPresetID := model.ActivePreset(prof.Workspace).ID
	payload := map[string]any{
		"workspace": norm,
	}
	if expectedPresetID != "" {
		payload["expectedActivePresetId"] = expectedPresetID
	}

	if err := s.app.pushProfileSavePayload(uid, payload); err != nil {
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
			if err := s.app.pushProfileSavePayload(prof.UID, map[string]any{"urlTemplates": norm}); err != nil {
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
