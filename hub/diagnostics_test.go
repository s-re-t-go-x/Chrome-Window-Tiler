package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"chrome-window-tiler-hub/internal/coordinator"
	"chrome-window-tiler-hub/internal/model"
	"chrome-window-tiler-hub/internal/relay"
	"chrome-window-tiler-hub/internal/store"

	"github.com/egoist/mygo"
)

func TestDiagnosticsExportEndToEndZeroURLsAndTraces(t *testing.T) {
	st, err := store.Load(filepath.Join(t.TempDir(), "hub-settings.json"))
	if err != nil {
		t.Fatalf("load store: %v", err)
	}
	srv := relay.NewServer(relay.Callbacks{})
	addr, err := srv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("start relay: %v", err)
	}
	t.Cleanup(func() { _ = srv.Stop(context.Background()) })

	app := &HubApp{store: st, relay: srv}
	svc := HubService{app: app}

	secretURL := "https://secret.internal.example/admin?token=SUPER_SECRET_TOKEN_999"
	wsObj := model.Workspace{
		Version:        3,
		ActivePresetID: "p1",
		Presets: []model.Preset{{
			ID:   "p1",
			Name: "默认方案",
			DefaultRule: model.ZoneRule{
				Anchor:   model.ZoneAnchor{Type: "monitorArea", MonitorArea: &model.MonitorAreaAnchor{Display: model.DisplayRefForIndex(0), AreaPreset: "full"}},
				Strategy: model.ZoneStrategy{Type: "grid", Grid: &model.GridStrategy{Cols: 2, Rows: 1, Gap: 0}},
			},
			Carriers: []model.Carrier{
				{
					ID:       "c1",
					Name:     "窗口A",
					Selected: true,
					Tabs:     []model.TabSlot{{ID: "s1", URL: secretURL}},
				},
				{
					ID:       "c2",
					Name:     "窗口B",
					Selected: true,
					Tabs:     []model.TabSlot{{ID: "s2", URL: "https://another.secret.example/path?key=XYZ"}},
				},
			},
		}},
		Options: model.ExtensionOptions{WinBorderComp: true},
	}

	mc := connectMockExt(t, srv, addr, "prof-diag-1", wsObj, model.HubMeta{Alias: "测试号"}, func(cmd relay.HubMessage) (bool, any, string) {
		switch cmd.CommandType {
		case "EXECUTE_BY_KEY":
			return true, map[string]any{
				"ok":            true,
				"alignedCount":  2,
				"matchedCount":  1,
				"mismatchCount": 1,
				"verifications": map[string]any{
					"c1": map[string]any{
						"carrierId":  "c1",
						"windowId":   101,
						"targetRect": map[string]int{"left": -7, "top": 0, "width": 974, "height": 1047},
						"actualRect": map[string]int{"left": -7, "top": 0, "width": 974, "height": 1047},
						"state":      "normal",
						"delta":      map[string]int{"dl": 0, "dt": 0, "dw": 0, "dh": 0},
						"matched":    true,
						"retries":    0,
					},
					"c2": map[string]any{
						"carrierId":  "c2",
						"windowId":   102,
						"targetRect": map[string]int{"left": 953, "top": 0, "width": 974, "height": 1047},
						"actualRect": map[string]int{"left": 953, "top": 0, "width": 1010, "height": 1047},
						"state":      "normal",
						"delta":      map[string]int{"dl": 0, "dt": 0, "dw": 36, "dh": 0},
						"matched":    false,
						"retries":    2,
					},
				},
			}, ""
		case "CAPTURE_DESKTOP_BOUNDS":
			// Irregular sizes -> forces freeform scatter fallback in infer.go
			return true, coordinator.CaptureBoundsPayload{
				ActivePresetID: "p1",
				Carriers: []coordinator.CapturedCarrier{
					{CarrierID: "c1", Selected: true, Bound: true, WindowState: "normal", WindowID: 101, Bounds: &model.Rect{Left: 10, Top: 10, Width: 500, Height: 400}},
					{CarrierID: "c2", Selected: true, Bound: true, WindowState: "normal", WindowID: 102, Bounds: &model.Rect{Left: 620, Top: 90, Width: 880, Height: 610}},
				},
				UnboundWindowCount: 1,
			}, ""
		case "SAVE_PROFILE_STATE":
			return true, map[string]any{"ok": true}, ""
		case "INSPECT_LAYOUT":
			return true, model.ExtensionInspectionPayload{
				ActivePresetID: "p1",
				AnchorWindowID: 101,
				ActiveBounds:   &model.Rect{Left: -7, Top: 0, Width: 974, Height: 1047},
				Displays: []model.DisplayInfo{{
					ID: 1, Label: "主屏", Primary: true,
					Bounds:   model.Rect{Left: 0, Top: 0, Width: 1920, Height: 1080},
					WorkArea: model.Rect{Left: 0, Top: 0, Width: 1920, Height: 1040},
				}},
				Carriers: []model.ExtensionInspectionCarrier{
					{
						CarrierID:     "c1",
						Title:         "窗口A",
						Selected:      true,
						TabCount:      1,
						Bound:         true,
						WindowID:      101,
						WindowState:   "normal",
						ActualBounds:  &model.Rect{Left: -7, Top: 0, Width: 974, Height: 1047},
						LocalPlanRect: &model.Rect{Left: -7, Top: 0, Width: 974, Height: 1047},
					},
					{
						CarrierID:     "c2",
						Title:         "窗口B",
						Selected:      true,
						TabCount:      1,
						Bound:         true,
						WindowID:      102,
						WindowState:   "maximized",
						ActualBounds:  &model.Rect{Left: 953, Top: 0, Width: 1010, Height: 1047},
						LocalPlanRect: &model.Rect{Left: 953, Top: 0, Width: 974, Height: 1047},
					},
				},
				LiveWindows: []model.ExtensionInspectionWindow{
					{WindowID: 101, State: "normal", Focused: true, TabCount: 1, Bounds: model.Rect{Left: -7, Top: 0, Width: 974, Height: 1047}, BoundCarrierIDs: []string{"c1"}},
					{WindowID: 102, State: "maximized", Focused: false, TabCount: 1, Bounds: model.Rect{Left: 953, Top: 0, Width: 1010, Height: 1047}, BoundCarrierIDs: []string{"c2"}},
					{WindowID: 205, State: "normal", Focused: false, TabCount: 3, Bounds: model.Rect{Left: 300, Top: 200, Width: 800, Height: 600}},
				},
			}, ""
		default:
			return true, map[string]any{"ok": true}, ""
		}
	})
	t.Cleanup(func() { _ = mc.ws.Close() })

	// 1. Trigger an Apply run -> recorded in recentRuns
	applyRes := app.executeZones("")
	if !applyRes.OK {
		t.Fatalf("executeZones failed: %+v", applyRes)
	}

	// 2. Trigger a CaptureDesktopLayout run -> recorded with InferProfileTrace (freeform fallback)
	capRes, err := svc.CaptureDesktopLayout()
	if err != nil || !capRes.OK {
		t.Fatalf("CaptureDesktopLayout failed: err=%v res=%+v", err, capRes)
	}

	// 3. Export diagnostics to file via mocked save dialog
	outPath := filepath.Join(t.TempDir(), "diag-export.json")
	app.saveDialogFn = func(opts mygo.SaveDialogOptions) (string, error) {
		return outPath, nil
	}
	saveRes, err := svc.ExportDiagnosticsJSONToFile()
	if err != nil {
		t.Fatalf("ExportDiagnosticsJSONToFile failed: %v", err)
	}
	if saveRes.Canceled || saveRes.SavedPath != outPath {
		t.Fatalf("unexpected saveRes: %+v", saveRes)
	}

	raw, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("read exported file: %v", err)
	}
	rawStr := string(raw)

	// Strictly zero URLs anywhere in exported diagnostics
	if strings.Contains(rawStr, "SUPER_SECRET_TOKEN_999") || strings.Contains(rawStr, "secret.internal.example") || strings.Contains(rawStr, "another.secret.example") {
		t.Fatalf("diagnostics file leaked URL content!")
	}

	var bundle model.DiagnosticsBundle
	if err := json.Unmarshal(raw, &bundle); err != nil {
		t.Fatalf("unmarshal diagnostics bundle: %v", err)
	}

	if bundle.AIGuide == nil || len(bundle.AIGuide.CoordinateRules) == 0 || len(bundle.AIGuide.TriageSteps) == 0 {
		t.Fatalf("expected non-empty aiGuide in bundle")
	}
	if bundle.Format != "tiler-hub-diagnostics" || bundle.Version != 1 || !bundle.Meta.URLsExcluded {
		t.Fatalf("unexpected bundle header: %+v", bundle.Meta)
	}
	if len(bundle.Comparison) != 2 {
		t.Fatalf("expected 2 comparison rows, got %d", len(bundle.Comparison))
	}
	if len(bundle.UntrackedLiveWindows) != 1 || bundle.UntrackedLiveWindows[0].WindowID != 205 {
		t.Fatalf("expected 1 untracked live window (#205), got %+v", bundle.UntrackedLiveWindows)
	}
	if bundle.Summary.AnomalyByCode["actual_vs_hub_mismatch"] == 0 {
		t.Fatalf("expected actual_vs_hub_mismatch anomaly, got %+v", bundle.Summary.AnomalyByCode)
	}
	if bundle.Summary.AnomalyByCode["window_not_normal"] == 0 {
		t.Fatalf("expected window_not_normal anomaly, got %+v", bundle.Summary.AnomalyByCode)
	}
	if bundle.Summary.AnomalyByCode["infer_fallback_freeform"] == 0 {
		t.Fatalf("expected infer_fallback_freeform anomaly, got %+v", bundle.Summary.AnomalyByCode)
	}
	if len(bundle.RecentRuns) != 2 {
		t.Fatalf("expected 2 recentRuns (apply + capture), got %d", len(bundle.RecentRuns))
	}
	if bundle.RecentRuns[0].Kind != "apply" || len(bundle.RecentRuns[0].ApplyProfiles) != 1 || bundle.RecentRuns[0].ApplyProfiles[0].MismatchCount != 1 {
		t.Fatalf("unexpected apply trace: %+v", bundle.RecentRuns[0])
	}
	if bundle.RecentRuns[1].Kind != "capture" || len(bundle.RecentRuns[1].InferProfiles) != 1 || bundle.RecentRuns[1].InferProfiles[0].ScatterOutcome != "freeform" {
		t.Fatalf("unexpected capture infer trace: %+v", bundle.RecentRuns[1])
	}
	if len(bundle.RecentWsEvents) == 0 || bundle.RecentWsEvents[0].Kind != "hello" {
		t.Fatalf("expected hello event in RecentWsEvents, got %+v", bundle.RecentWsEvents)
	}
}
