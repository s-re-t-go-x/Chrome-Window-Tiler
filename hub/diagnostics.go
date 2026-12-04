package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"chrome-window-tiler-hub/internal/model"

	"github.com/egoist/mygo"
)

const (
	maxRunTraceHistory      = 20
	diagMismatchTolerancePx = 4
)

func (a *HubApp) recordRunTrace(trace model.RunTrace) {
	if trace.TS == 0 {
		trace.TS = time.Now().UnixMilli()
	}
	a.traceMu.Lock()
	a.traceSeq++
	if trace.ID == "" {
		trace.ID = fmt.Sprintf("%s-%d", trace.Kind, a.traceSeq)
	}
	a.runTraces = append(a.runTraces, trace)
	if len(a.runTraces) > maxRunTraceHistory {
		a.runTraces = append([]model.RunTrace(nil), a.runTraces[len(a.runTraces)-maxRunTraceHistory:]...)
	}
	a.traceMu.Unlock()
}

func (a *HubApp) recentRunTraces() []model.RunTrace {
	a.traceMu.Lock()
	defer a.traceMu.Unlock()
	if len(a.runTraces) == 0 {
		return []model.RunTrace{}
	}
	out := make([]model.RunTrace, len(a.runTraces))
	copy(out, a.runTraces)
	return out
}

func displaysRoughlyMatch(a, b []model.DisplayInfo) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].WorkArea != b[i].WorkArea || a[i].Bounds != b[i].Bounds {
			return false
		}
	}
	return true
}

func (a *HubApp) buildDiagnosticsBundle() model.DiagnosticsBundle {
	displays, displaySource := a.displaysSnapshot()
	settings, profiles, planDisplays, plan := a.currentPlan("")
	if len(planDisplays) > 0 {
		displays = planDisplays
	}

	// Query INSPECT_LAYOUT concurrently from all online profiles (read-only, zero URLs).
	type inspectResult struct {
		payload *model.ExtensionInspectionPayload
		err     string
	}
	inspections := make(map[string]inspectResult, len(profiles))
	var (
		mu sync.Mutex
		wg sync.WaitGroup
	)
	for _, p := range profiles {
		wg.Add(1)
		go func(prof model.LiveProfile) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			cmdRes, err := a.relay.SendCommand(ctx, prof.UID, "INSPECT_LAYOUT", map[string]any{
				"options": map[string]any{
					"winBorderComp":      settings.Global.WinBorderComp,
					"minimizeUnselected": settings.Global.MinimizeUnselected,
				},
			})
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				inspections[prof.UID] = inspectResult{err: err.Error()}
				return
			}
			if !cmdRes.OK {
				inspections[prof.UID] = inspectResult{err: cmdRes.Error}
				return
			}
			var parsed model.ExtensionInspectionPayload
			if err := json.Unmarshal(cmdRes.Data, &parsed); err != nil {
				inspections[prof.UID] = inspectResult{err: "解析扩展诊断数据失败: " + err.Error()}
				return
			}
			inspections[prof.UID] = inspectResult{payload: &parsed}
		}(p)
	}
	wg.Wait()

	anomalies := make([]model.DiagnosticAnomaly, 0)
	addAnomaly := func(an model.DiagnosticAnomaly) {
		anomalies = append(anomalies, an)
	}

	if len(profiles) > 0 && displaySource != "chrome" {
		addAnomaly(model.DiagnosticAnomaly{
			Code:     "display_source_fallback",
			Severity: "warn",
			Message:  "Hub 当前使用系统回退显示器坐标而非 Chrome 上报坐标，可能与浏览器 DPI/工作区存在偏差",
			Detail:   map[string]any{"displaySource": displaySource},
		})
	}

	// Build Hub unit lookup by profileUid::carrierId.
	type hubUnitMeta struct {
		unit         model.WindowUnit
		zoneName     string
		zoneRule     *model.ZoneRule
		displayIndex int
	}
	hubUnitsByID := make(map[string]hubUnitMeta)
	for _, zp := range plan.ZoneProjections {
		ruleCopy := zp.Zone.Rule()
		if zp.DisplayMissing {
			addAnomaly(model.DiagnosticAnomaly{
				Code:     "display_missing",
				Severity: "warn",
				ZoneID:   zp.Zone.ID,
				Message:  fmt.Sprintf("排版区「%s」目标显示器未命中，已回退到显示器 #%d", zp.Zone.EffectiveName(), zp.DisplayIndex),
				Detail:   map[string]any{"displayIndex": zp.DisplayIndex, "zoneName": zp.Zone.EffectiveName()},
			})
		}
		for _, u := range zp.Units {
			hubUnitsByID[u.ID] = hubUnitMeta{
				unit:         u,
				zoneName:     zp.Zone.EffectiveName(),
				zoneRule:     &ruleCopy,
				displayIndex: zp.DisplayIndex,
			}
		}
	}
	for _, u := range plan.UnassignedUnits {
		hubUnitsByID[u.ID] = hubUnitMeta{
			unit:         u,
			zoneName:     "未分配",
			displayIndex: -1,
		}
	}

	profileSummaries := make([]model.ProfileInspectionSummary, 0, len(profiles))
	comparison := make([]model.DiagnosticComparisonRow, 0)
	untracked := make([]model.DiagnosticUntrackedWindow, 0)

	for _, p := range profiles {
		res := inspections[p.UID]
		summary := model.ProfileInspectionSummary{
			ProfileUID:   p.UID,
			ProfileAlias: p.Alias,
			Paused:       p.Paused,
			InspectOK:    res.payload != nil,
			InspectError: res.err,
		}

		if res.payload == nil {
			profileSummaries = append(profileSummaries, summary)
			addAnomaly(model.DiagnosticAnomaly{
				Code:         "inspect_failed",
				Severity:     "error",
				ProfileUID:   p.UID,
				ProfileAlias: p.Alias,
				Message:      fmt.Sprintf("无法采集「%s」的扩展诊断快照: %s", p.Alias, res.err),
			})
			// Still emit Hub-side planned rows for this profile.
			preset := model.ActivePreset(p.Workspace)
			for idx, c := range preset.Carriers {
				if len(c.Tabs) == 0 {
					continue
				}
				unitID := p.UID + "::" + c.ID
				row := model.DiagnosticComparisonRow{
					UnitID:       unitID,
					ProfileUID:   p.UID,
					ProfileAlias: p.Alias,
					CarrierID:    c.ID,
					Title:        fallbackCarrierTitle(c.Name, idx),
					Selected:     c.Selected,
					ZoneID:       "none",
					DisplayIndex: -1,
				}
				if hm, ok := hubUnitsByID[unitID]; ok {
					row.ZoneID = hm.unit.ZoneID
					row.ZoneName = hm.zoneName
					row.ZoneRule = hm.zoneRule
					row.DisplayIndex = hm.displayIndex
					row.SortRank = hm.unit.Rank
					row.Bound = hm.unit.Bound
					if hm.unit.ZoneID != "none" {
						tr := hm.unit.TargetRect
						row.HubPlan = &tr
					}
				}
				comparison = append(comparison, row)
			}
			continue
		}

		insp := res.payload
		summary.ActivePresetID = insp.ActivePresetID
		summary.AnchorWindowID = insp.AnchorWindowID
		summary.ActiveBounds = insp.ActiveBounds
		summary.DefaultRule = insp.DefaultRule
		optsCopy := insp.Options
		summary.ExtOptions = &optsCopy
		summary.ExtDisplays = insp.Displays
		summary.LocalPlanError = insp.LocalPlanError
		summary.LiveWinCount = len(insp.LiveWindows)
		profileSummaries = append(profileSummaries, summary)

		if len(insp.Displays) > 0 && len(displays) > 0 && !displaysRoughlyMatch(displays, insp.Displays) {
			addAnomaly(model.DiagnosticAnomaly{
				Code:         "display_mismatch_between_hub_and_ext",
				Severity:     "warn",
				ProfileUID:   p.UID,
				ProfileAlias: p.Alias,
				Message:      fmt.Sprintf("「%s」扩展上报的显示器工作区与 Hub 当前显示器列表不一致", p.Alias),
			})
		}

		// Detect untracked live windows & duplicate carrier-to-window bindings.
		dupWinIDs := make(map[int][]string)
		for _, lw := range insp.LiveWindows {
			if len(lw.BoundCarrierIDs) == 0 {
				untracked = append(untracked, model.DiagnosticUntrackedWindow{
					ProfileUID:   p.UID,
					ProfileAlias: p.Alias,
					WindowID:     lw.WindowID,
					State:        lw.State,
					Focused:      lw.Focused,
					TabCount:     lw.TabCount,
					Bounds:       lw.Bounds,
				})
			} else if len(lw.BoundCarrierIDs) > 1 {
				dupWinIDs[lw.WindowID] = lw.BoundCarrierIDs
				addAnomaly(model.DiagnosticAnomaly{
					Code:         "duplicate_window_binding",
					Severity:     "error",
					ProfileUID:   p.UID,
					ProfileAlias: p.Alias,
					Message:      fmt.Sprintf("「%s」多个配置条目绑定到同一窗口 #%d (%s)", p.Alias, lw.WindowID, strings.Join(lw.BoundCarrierIDs, ", ")),
					Detail:       map[string]any{"windowId": lw.WindowID, "carrierIds": lw.BoundCarrierIDs},
				})
			}
		}

		for _, ec := range insp.Carriers {
			unitID := p.UID + "::" + ec.CarrierID
			row := model.DiagnosticComparisonRow{
				UnitID:       unitID,
				ProfileUID:   p.UID,
				ProfileAlias: p.Alias,
				CarrierID:    ec.CarrierID,
				Title:        ec.Title,
				Selected:     ec.Selected,
				ZoneID:       "none",
				DisplayIndex: -1,
				Bound:        ec.Bound,
				WindowID:     ec.WindowID,
				WindowState:  ec.WindowState,
				LiveActual:   ec.ActualBounds,
			}
			if ec.LocalPlanRect != nil {
				row.ExtLocalPlan = &model.LayoutRect{
					Rect:       *ec.LocalPlanRect,
					Overflowed: ec.LocalOverflowed,
				}
			}
			if hm, ok := hubUnitsByID[unitID]; ok {
				row.ZoneID = hm.unit.ZoneID
				row.ZoneName = hm.zoneName
				row.ZoneRule = hm.zoneRule
				row.DisplayIndex = hm.displayIndex
				row.SortRank = hm.unit.Rank
				if hm.unit.ZoneID != "none" {
					tr := hm.unit.TargetRect
					row.HubPlan = &tr
				}
			}

			rowCodes := make([]string, 0)
			if row.Selected && !row.Bound {
				rowCodes = append(rowCodes, "unbound_carrier")
				addAnomaly(model.DiagnosticAnomaly{
					Code:         "unbound_carrier",
					Severity:     "warn",
					ProfileUID:   p.UID,
					ProfileAlias: p.Alias,
					CarrierID:    ec.CarrierID,
					ZoneID:       row.ZoneID,
					Message:      fmt.Sprintf("「%s · %s」已勾选参与排版，但当前未绑定到任何已打开窗口", p.Alias, ec.Title),
				})
			}
			if row.WindowID > 0 && len(dupWinIDs[row.WindowID]) > 1 {
				rowCodes = append(rowCodes, "duplicate_window_binding")
			}
			if row.Selected && row.Bound && row.WindowState != "" && row.WindowState != "normal" {
				rowCodes = append(rowCodes, "window_not_normal")
				addAnomaly(model.DiagnosticAnomaly{
					Code:         "window_not_normal",
					Severity:     "warn",
					ProfileUID:   p.UID,
					ProfileAlias: p.Alias,
					CarrierID:    ec.CarrierID,
					ZoneID:       row.ZoneID,
					Message:      fmt.Sprintf("「%s · %s」窗口 #%d 当前状态为 %s（非 normal）", p.Alias, ec.Title, row.WindowID, row.WindowState),
					Detail:       map[string]any{"windowId": row.WindowID, "windowState": row.WindowState},
				})
			}
			if row.HubPlan != nil && row.HubPlan.Overflowed {
				rowCodes = append(rowCodes, "overflowed")
				addAnomaly(model.DiagnosticAnomaly{
					Code:         "overflowed",
					Severity:     "warn",
					ProfileUID:   p.UID,
					ProfileAlias: p.Alias,
					CarrierID:    ec.CarrierID,
					ZoneID:       row.ZoneID,
					Message:      fmt.Sprintf("「%s · %s」在 Hub 规划中超出网格/屏幕容量（overflowed）", p.Alias, ec.Title),
				})
			}
			if row.HubPlan != nil && row.LiveActual != nil {
				d := model.ComputeRectDelta(*row.LiveActual, row.HubPlan.Rect)
				row.ActualMinusHub = &d
				if d.MaxAbs() > diagMismatchTolerancePx {
					rowCodes = append(rowCodes, "actual_vs_hub_mismatch")
					addAnomaly(model.DiagnosticAnomaly{
						Code:         "actual_vs_hub_mismatch",
						Severity:     "warn",
						ProfileUID:   p.UID,
						ProfileAlias: p.Alias,
						CarrierID:    ec.CarrierID,
						ZoneID:       row.ZoneID,
						Message:      fmt.Sprintf("「%s · %s」实际窗口坐标与 Hub 规划偏差最大 %dpx (ΔL=%d, ΔT=%d, ΔW=%d, ΔH=%d)", p.Alias, ec.Title, d.MaxAbs(), d.DL, d.DT, d.DW, d.DH),
						Detail:       map[string]any{"maxDeltaPx": d.MaxAbs(), "delta": d},
					})
				}
			}
			if row.HubPlan != nil && row.ExtLocalPlan != nil {
				d := model.ComputeRectDelta(row.HubPlan.Rect, row.ExtLocalPlan.Rect)
				row.HubMinusExt = &d
				if d.MaxAbs() > diagMismatchTolerancePx {
					rowCodes = append(rowCodes, "hub_vs_ext_mismatch")
					addAnomaly(model.DiagnosticAnomaly{
						Code:         "hub_vs_ext_mismatch",
						Severity:     "info",
						ProfileUID:   p.UID,
						ProfileAlias: p.Alias,
						CarrierID:    ec.CarrierID,
						ZoneID:       row.ZoneID,
						Message:      fmt.Sprintf("「%s · %s」Hub 规划与单扩展本地规则坐标差异最大 %dpx (ΔL=%d, ΔT=%d, ΔW=%d, ΔH=%d)", p.Alias, ec.Title, d.MaxAbs(), d.DL, d.DT, d.DW, d.DH),
						Detail:       map[string]any{"maxDeltaPx": d.MaxAbs(), "delta": d},
					})
				}
			}
			if len(rowCodes) > 0 {
				row.AnomalyCodes = rowCodes
			}
			comparison = append(comparison, row)
		}
	}

	recentRuns := a.recentRunTraces()
	// Surface recent freeform fallback or apply verification mismatches as anomalies if present in the latest run.
	if len(recentRuns) > 0 {
		last := recentRuns[len(recentRuns)-1]
		if last.Kind == "capture" {
			for _, it := range last.InferProfiles {
				if it.ScatterOutcome == "freeform" || it.CrossProfileFallbackFreeform {
					addAnomaly(model.DiagnosticAnomaly{
						Code:         "infer_fallback_freeform",
						Severity:     "info",
						ProfileUID:   it.ProfileUID,
						ProfileAlias: it.ProfileAlias,
						Message:      fmt.Sprintf("最近一次捕获反推中「%s」触发了 freeform 降级（scatter=%s, crossProfileFallback=%v）", it.ProfileAlias, it.ScatterOutcome, it.CrossProfileFallbackFreeform),
						Detail:       map[string]any{"runId": last.ID, "mismatchedCarriers": it.MismatchedCarriers},
					})
				}
			}
		}
	}

	recentEvents := a.relay.RecentEvents()
	anomalyByCode := make(map[string]int)
	for _, an := range anomalies {
		anomalyByCode[an.Code]++
	}

	sort.SliceStable(comparison, func(i, j int) bool {
		if comparison[i].ProfileUID != comparison[j].ProfileUID {
			return comparison[i].ProfileUID < comparison[j].ProfileUID
		}
		return comparison[i].CarrierID < comparison[j].CarrierID
	})

	return model.DiagnosticsBundle{
		Format:     "tiler-hub-diagnostics",
		Version:    1,
		ExportedAt: time.Now().Format(time.RFC3339),
		AIGuide:    buildDiagnosticsAIGuide(),
		Meta: model.DiagnosticsMeta{
			GlobalSettings: settings.Global,
			DisplaySource:  displaySource,
			HubDisplays:    displays,
			OnlineProfiles: len(profiles),
			ZoneCount:      len(plan.ZoneProjections),
			URLsExcluded:   true,
		},
		Summary: model.DiagnosticsSummary{
			TotalComparedCarriers: len(comparison),
			AnomalyCount:          len(anomalies),
			AnomalyByCode:         anomalyByCode,
			UntrackedWindowCount:  len(untracked),
			RecentRunCount:        len(recentRuns),
			RecentWsEventCount:    len(recentEvents),
		},
		Anomalies:            anomalies,
		Comparison:           comparison,
		UntrackedLiveWindows: untracked,
		ProfileInspections:   profileSummaries,
		RecentRuns:           recentRuns,
		RecentWsEvents:       recentEvents,
	}
}

func buildDiagnosticsAIGuide() *model.DiagnosticsAIGuide {
	return &model.DiagnosticsAIGuide{
		ProjectSummary: "Chrome Window Tiler = per-Chrome-Profile MV3 extension + local Go desktop Hub over WebSocket (127.0.0.1:17890). Hub plans multi-profile/multi-zone window rects and dispatches EXECUTE_BY_KEY; extension moves Chrome windows and verifies actual bounds. All URLs are intentionally excluded from this file.",
		CoordinateRules: []string{
			"winBorderComp=true (Windows invisible 7px left/right/bottom DWM border compensation): planned rects intentionally shift left by -7px, width by +14px, height by +7px relative to workArea. Seeing left=-7 or right=workArea.right+7 is NORMAL, NOT an off-screen bug.",
			"actualMinusHub (liveActual - hubPlan): values >4px indicate a real placement discrepancy (e.g., Chrome min window width/height clamp, maximized/minimized state, user moved window after apply, or DPI/display mismatch).",
			"hubMinusExt (hubPlan - extLocalPlan): differences are NORMAL when Hub uses cross-profile zones, custom zone rules, or freeform; only suspicious if both use the exact same single-profile rule and still diverge.",
			"infer.go (CaptureDesktopLayout): windows are size-clustered within 12px (sizeClusterTolPx=12) and matched against prior/stack/cascade/grid/tile within 16px (inferMatchTolPx=16) with zero overflow. 'freeform' is strictly a fallback when >=2 scattered windows fail structural rules or cross-profile joint replay fails.",
			"displaySource!='chrome' means Hub fell back to OS display metrics instead of Chrome's chrome.system.display coordinates, which can cause DPI scaling drift.",
		},
		FieldMeanings: map[string]string{
			"anomalies":            "Pre-computed discrepancy alerts (start here).",
			"comparison":           "Per-carrier alignment of extLocalPlan (extension standalone rule), hubPlan (Hub coordinator), liveActual (real Chrome window bounds), and pre-computed deltas.",
			"untrackedLiveWindows": "Open normal Chrome windows not currently bound to any workspace carrier.",
			"profileInspections":   "Per-profile live INSPECT_LAYOUT status, active anchor window, defaultRule, and extension-reported displays.",
			"recentRuns":           "In-memory ring buffer (last 20) of apply runs (with post-apply per-window verification retries/deltas) and capture/infer runs (with bucket candidate rejections and freeform fallback reasons).",
			"recentWsEvents":       "In-memory ring buffer (last 80) of WebSocket connect/disconnect/grace-period/command-timeout events.",
		},
		TriageSteps: []string{
			"1. Check summary & anomalies first for immediate root causes (e.g., inspect_failed, display_source_fallback, actual_vs_hub_mismatch, duplicate_window_binding, window_not_normal).",
			"2. Compare meta.hubDisplays vs each profileInspections[].extDisplays to rule out monitor/DPI coordinate mismatch.",
			"3. Inspect comparison[] rows with non-empty anomalyCodes: compare hubPlan vs liveActual (actualMinusHub) and check windowState & bound status.",
			"4. Check recentRuns[] (apply verifications show whether Chrome refused the target rect during apply; capture inferProfiles show why a layout fell back to freeform).",
			"5. Check recentWsEvents[] if a profile intermittently missed commands or disconnected.",
		},
	}
}

func fallbackCarrierTitle(name string, idx int) string {
	if trimmed := strings.TrimSpace(name); trimmed != "" {
		return trimmed
	}
	return fmt.Sprintf("窗口%d", idx+1)
}

func (s HubService) ExportDiagnosticsJSONToFile() (model.SaveExportResult, error) {
	bundle := s.app.buildDiagnosticsBundle()
	rawJSON, err := json.MarshalIndent(bundle, "", "  ")
	if err != nil {
		return model.SaveExportResult{}, err
	}
	fileName := fmt.Sprintf("tiler-diagnostics-%s.json", time.Now().Format("20060102-150405"))
	savedPath, err := s.app.showSaveDialog(mygo.SaveDialogOptions{
		Title:             "导出排版诊断数据 (JSON)",
		DefaultPath:       defaultSavePath(fileName),
		CreateDirectories: true,
		Filters: []mygo.FileFilter{
			{Name: "JSON 诊断数据", Extensions: []string{"json"}},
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
	if err := os.WriteFile(savedPath, rawJSON, 0o600); err != nil {
		return model.SaveExportResult{}, fmt.Errorf("写入诊断文件失败: %w", err)
	}
	return model.SaveExportResult{
		SavedPath:    savedPath,
		FileName:     filepath.Base(savedPath),
		ProfileCount: bundle.Meta.OnlineProfiles,
	}, nil
}
