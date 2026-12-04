package main

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	"chrome-window-tiler-hub/internal/coordinator"
	"chrome-window-tiler-hub/internal/model"
)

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

	coordinator.SortMergeZones(selected)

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
