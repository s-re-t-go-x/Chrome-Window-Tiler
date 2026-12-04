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

	"chrome-window-tiler-hub/internal/coordinator"
	"chrome-window-tiler-hub/internal/model"
)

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

	startedAt := time.Now()
	var (
		mu            sync.Mutex
		wg            sync.WaitGroup
		totalAligned  int
		okProfiles    int
		errs          []string
		applyProfiles []model.ApplyProfileTrace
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

			profStart := time.Now()
			var scopedKeysCopy []string
			if onlyZoneID != "" {
				for k := range rMap {
					scopedKeysCopy = append(scopedKeysCopy, k)
				}
				sort.Strings(scopedKeysCopy)
			}
			cmdRes, err := a.relay.SendCommand(ctx, p.UID, "EXECUTE_BY_KEY", payload)
			profDurMs := time.Since(profStart).Milliseconds()
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs = append(errs, fmt.Sprintf("%s: %v", p.Alias, err))
				applyProfiles = append(applyProfiles, model.ApplyProfileTrace{
					ProfileUID:       p.UID,
					ProfileAlias:     p.Alias,
					ScopedCarrierIDs: scopedKeysCopy,
					SentRects:        rMap,
					Error:            err.Error(),
					DurationMs:       profDurMs,
				})
				return
			}
			if !cmdRes.OK {
				errs = append(errs, fmt.Sprintf("%s: %s", p.Alias, cmdRes.Error))
				applyProfiles = append(applyProfiles, model.ApplyProfileTrace{
					ProfileUID:       p.UID,
					ProfileAlias:     p.Alias,
					ScopedCarrierIDs: scopedKeysCopy,
					SentRects:        rMap,
					Error:            cmdRes.Error,
					DurationMs:       profDurMs,
				})
				return
			}
			var resPayload struct {
				AlignedCount  int                                  `json:"alignedCount"`
				MatchedCount  int                                  `json:"matchedCount"`
				MismatchCount int                                  `json:"mismatchCount"`
				Verifications map[string]model.CarrierVerification `json:"verifications"`
			}
			_ = json.Unmarshal(cmdRes.Data, &resPayload)
			totalAligned += resPayload.AlignedCount
			okProfiles++
			applyProfiles = append(applyProfiles, model.ApplyProfileTrace{
				ProfileUID:       p.UID,
				ProfileAlias:     p.Alias,
				ScopedCarrierIDs: scopedKeysCopy,
				SentRects:        rMap,
				AlignedCount:     resPayload.AlignedCount,
				MatchedCount:     resPayload.MatchedCount,
				MismatchCount:    resPayload.MismatchCount,
				Verifications:    resPayload.Verifications,
				DurationMs:       profDurMs,
			})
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
	scopeLabel := "all"
	if onlyZoneID != "" {
		scopeLabel = "zone:" + onlyZoneID
	}
	if okProfiles == 0 {
		res := model.GlobalActionResult{
			OK:      false,
			Message: "排版失败：" + joinErrors(errs),
			Errors:  errs,
		}
		a.recordRunTrace(model.RunTrace{
			Kind:          "apply",
			DurationMs:    time.Since(startedAt).Milliseconds(),
			Scope:         scopeLabel,
			OK:            false,
			Message:       res.Message,
			Errors:        errs,
			ApplyProfiles: applyProfiles,
		})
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
	a.recordRunTrace(model.RunTrace{
		Kind:          "apply",
		DurationMs:    time.Since(startedAt).Milliseconds(),
		Scope:         scopeLabel,
		OK:            true,
		Message:       res.Message,
		Errors:        errs,
		ApplyProfiles: applyProfiles,
	})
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

	capStart := time.Now()
	inferredByProfile, inferTraces := coordinator.InferDesktopLayoutsWithTrace(settings, online, displays, captures, existingOnlineRules)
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
		s.app.recordRunTrace(model.RunTrace{
			Kind:          "capture",
			DurationMs:    time.Since(capStart).Milliseconds(),
			Scope:         "desktop",
			OK:            false,
			Message:       res.Message,
			Errors:        allErrs,
			InferProfiles: inferTraces,
		})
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
	s.app.recordRunTrace(model.RunTrace{
		Kind:          "capture",
		DurationMs:    time.Since(capStart).Milliseconds(),
		Scope:         "desktop",
		OK:            true,
		Message:       res.Message,
		Errors:        allErrs,
		InferProfiles: inferTraces,
	})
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
