package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"chrome-window-tiler-hub/internal/coordinator"
	"chrome-window-tiler-hub/internal/model"
	"chrome-window-tiler-hub/internal/relay"
	"chrome-window-tiler-hub/internal/store"

	"github.com/egoist/mygo"
	"golang.org/x/net/websocket"
)

type mockExtClient struct {
	ws       *websocket.Conn
	mu       sync.Mutex
	commands []relay.HubMessage
	onCmd    func(cmd relay.HubMessage) (bool, any, string)
	done     chan struct{}
}

func connectMockExt(
	t *testing.T,
	srv *relay.Server,
	addr string,
	uid string,
	wsObj model.Workspace,
	meta model.HubMeta,
	onCmd func(cmd relay.HubMessage) (bool, any, string),
) *mockExtClient {
	t.Helper()
	cfg, err := websocket.NewConfig("ws://"+addr+"/api/ext/ws", "chrome-extension://test-ext")
	if err != nil {
		t.Fatalf("ws config: %v", err)
	}
	conn, err := websocket.DialConfig(cfg)
	if err != nil {
		t.Fatalf("ws dial: %v", err)
	}

	displays := []model.DisplayInfo{
		{
			ID:       1,
			Label:    "主屏",
			Primary:  true,
			Bounds:   model.Rect{Left: 0, Top: 0, Width: 1920, Height: 1080},
			WorkArea: model.Rect{Left: 0, Top: 0, Width: 1920, Height: 1040},
		},
	}

	if err := websocket.JSON.Send(conn, relay.ExtMessage{
		Type:        "hello",
		ProfileUID:  uid,
		Workspace:   &wsObj,
		HubMeta:     &meta,
		Displays:    displays,
		WindowCount: 2,
	}); err != nil {
		t.Fatalf("send hello: %v", err)
	}

	var welcome relay.HubMessage
	if err := websocket.JSON.Receive(conn, &welcome); err != nil {
		t.Fatalf("recv welcome: %v", err)
	}

	mc := &mockExtClient{
		ws:    conn,
		onCmd: onCmd,
		done:  make(chan struct{}),
	}

	go func() {
		defer close(mc.done)
		for {
			var msg relay.HubMessage
			if err := websocket.JSON.Receive(conn, &msg); err != nil {
				return
			}
			if msg.Type != "command" {
				continue
			}
			mc.mu.Lock()
			mc.commands = append(mc.commands, msg)
			mc.mu.Unlock()

			ok, data, errMsg := true, any(map[string]any{"ok": true}), ""
			if mc.onCmd != nil {
				ok, data, errMsg = mc.onCmd(msg)
			}
			var raw json.RawMessage
			if data != nil {
				raw, _ = json.Marshal(data)
			}
			_ = websocket.JSON.Send(conn, relay.ExtMessage{
				Type:      "ack",
				CommandID: msg.CommandID,
				OK:        ok,
				Data:      raw,
				Error:     errMsg,
			})
		}
	}()

	t.Cleanup(func() {
		_ = conn.Close()
		<-mc.done
	})
	_ = srv
	return mc
}

func setupTestHubService(t *testing.T) (HubService, *relay.Server, string) {
	t.Helper()
	st, err := store.Load(filepath.Join(t.TempDir(), "hub-settings.json"))
	if err != nil {
		t.Fatalf("store.Load: %v", err)
	}
	srv := relay.NewServer(relay.Callbacks{})
	addr, err := srv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("relay.Start: %v", err)
	}
	t.Cleanup(func() {
		_ = srv.Stop(context.Background())
	})
	app := &HubApp{store: st, relay: srv}
	return HubService{app: app}, srv, addr
}

func TestHubServiceZoneMutationsAndFreeformRules(t *testing.T) {
	svc, srv, addr := setupTestHubService(t)

	wsObj := model.Workspace{
		Version:        2,
		ActivePresetID: "pr1",
		Presets: []model.Preset{{
			ID: "pr1",
			IndependentSlots: []model.Slot{
				{ID: "s1", Name: "W1", URL: "https://a.com", Selected: model.BoolPtr(true)},
				{ID: "s2", Name: "W2", URL: "https://b.com", Selected: model.BoolPtr(true)},
			},
		}},
	}
	ffRule := model.ZoneRule{
		Anchor:   model.ZoneAnchor{Type: "monitorArea", DisplayIndex: 0},
		Strategy: model.ZoneStrategy{Type: "freeform"},
	}
	gridRule := model.ZoneRule{
		Name:     "网格区",
		Anchor:   model.ZoneAnchor{Type: "monitorArea", DisplayIndex: 0, AreaPreset: "full"},
		Strategy: model.ZoneStrategy{Type: "grid", Cols: 2, Rows: 1, Gap: 0},
	}
	ffRect := model.Rect{Left: 40, Top: 50, Width: 600, Height: 480}

	mc := connectMockExt(t, srv, addr, "p1", wsObj, model.HubMeta{
		Alias: "号1",
		Placements: map[string]model.CarrierPlacement{
			"ind-s1": {Zone: &ffRule, ZoneOrder: 0, FreeformRect: &ffRect},
			"ind-s2": {Zone: &gridRule, ZoneOrder: 0},
		},
	}, nil)

	view := svc.GetState()
	if len(view.ZoneProjections) != 2 {
		t.Fatalf("expected 2 zones, got %d", len(view.ZoneProjections))
	}
	ffKey := model.DeriveZoneKey(ffRule)
	gridKey := model.DeriveZoneKey(gridRule)

	// 1. Stale zoneKey must be rejected
	if _, err := svc.UpdateZoneRule("dz-nonexistent0000", gridRule); err == nil {
		t.Fatalf("expected stale zoneKey error")
	}

	// 2. Switching a non-freeform zone into freeform must be rejected
	if _, err := svc.UpdateZoneRule(gridKey, ffRule); err == nil {
		t.Fatalf("expected non-freeform -> freeform transition to be rejected")
	}

	// 3. Updating freeform zone name keeps FreeformRect and returns updated ActiveZoneKey
	ffRenamed := ffRule
	ffRenamed.Name = "散窗快照"
	mutRes, err := svc.UpdateZoneRule(ffKey, ffRenamed)
	if err != nil {
		t.Fatalf("UpdateZoneRule rename freeform failed: %v", err)
	}
	wantNewFFKey := model.DeriveZoneKey(ffRenamed)
	if mutRes.ActiveZoneKey != wantNewFFKey {
		t.Fatalf("expected ActiveZoneKey=%s, got %s", wantNewFFKey, mutRes.ActiveZoneKey)
	}
	p1, _ := srv.GetProfile("p1")
	if p1.HubMeta.Placements["ind-s1"].FreeformRect == nil || *p1.HubMeta.Placements["ind-s1"].FreeformRect != ffRect {
		t.Fatalf("expected FreeformRect preserved on freeform rename/display move")
	}

	// 4. Merging grid zone INTO freeform zone must snapshot planned Rect as FreeformRect
	mergeRes, err := svc.MergeZoneInto(gridKey, wantNewFFKey)
	if err != nil {
		t.Fatalf("MergeZoneInto freeform failed: %v", err)
	}
	if len(mergeRes.State.ZoneProjections) != 1 || len(mergeRes.State.ZoneProjections[0].Units) != 2 {
		t.Fatalf("expected 1 merged zone with 2 units, got %+v", mergeRes.State.ZoneProjections)
	}
	p1, _ = srv.GetProfile("p1")
	if p1.HubMeta.Placements["ind-s2"].FreeformRect == nil {
		t.Fatalf("expected ind-s2 merged into freeform to inherit planned Rect as FreeformRect")
	}

	// 5. DeleteZone uses selectionPatch (NOT workspace overwrite) and preserves HUB_META
	delView, err := svc.DeleteZone(mergeRes.ActiveZoneKey)
	if err != nil {
		t.Fatalf("DeleteZone failed: %v", err)
	}
	if len(delView.ZoneProjections) != 0 || len(delView.UnassignedUnits) != 2 {
		t.Fatalf("expected 0 zones and 2 unassigned units after DeleteZone, got %d / %d", len(delView.ZoneProjections), len(delView.UnassignedUnits))
	}
	p1, _ = srv.GetProfile("p1")
	if p1.HubMeta.Placements["ind-s1"].FreeformRect == nil || p1.HubMeta.Placements["ind-s1"].Zone.Name != "散窗快照" {
		t.Fatalf("expected HUB_META retained after DeleteZone, got %+v", p1.HubMeta.Placements["ind-s1"])
	}

	// Verify SAVE_PROFILE_STATE commands used patches and never full workspace/hubMeta replacement
	mc.mu.Lock()
	defer mc.mu.Unlock()
	for _, cmd := range mc.commands {
		if cmd.CommandType == "SAVE_PROFILE_STATE" {
			payload, ok := cmd.Payload.(map[string]any)
			if !ok {
				t.Fatalf("expected map payload, got %T", cmd.Payload)
			}
			if _, hasWs := payload["workspace"]; hasWs {
				t.Fatalf("unexpected full workspace overwrite in SAVE_PROFILE_STATE: %+v", payload)
			}
			if _, hasMeta := payload["hubMeta"]; hasMeta {
				t.Fatalf("unexpected full hubMeta overwrite in SAVE_PROFILE_STATE: %+v", payload)
			}
		}
	}
}

func TestHubServiceCaptureDesktopLayoutAndDraftZones(t *testing.T) {
	svc, srv, addr := setupTestHubService(t)

	wsObj := model.Workspace{
		Version:        2,
		ActivePresetID: "pr1",
		Presets: []model.Preset{{
			ID: "pr1",
			IndependentSlots: []model.Slot{
				{ID: "a", Name: "A", URL: "https://a.com", Selected: model.BoolPtr(true)},
				{ID: "b", Name: "B", URL: "https://b.com", Selected: model.BoolPtr(true)},
			},
		}},
	}

	cells := coordinator.ComputeGridPositions(model.Rect{Left: 0, Top: 0, Width: 1920, Height: 1040}, 2, 1, 2, 0, true)
	connectMockExt(t, srv, addr, "p-cap", wsObj, model.HubMeta{Alias: "捕获号", Placements: map[string]model.CarrierPlacement{}}, func(cmd relay.HubMessage) (bool, any, string) {
		if cmd.CommandType == "CAPTURE_DESKTOP_BOUNDS" {
			return true, coordinator.CaptureBoundsPayload{
				ActivePresetID: "pr1",
				Carriers: []coordinator.CapturedCarrier{
					{CarrierKey: "ind-a", Selected: true, Bound: true, WindowState: "normal", WindowID: 1, Bounds: &cells[0]},
					{CarrierKey: "ind-b", Selected: true, Bound: true, WindowState: "normal", WindowID: 2, Bounds: &cells[1]},
				},
				UnboundWindowCount: 1,
			}, ""
		}
		return true, map[string]any{"ok": true}, ""
	})

	// Create draft zone & assign / discard behavior
	vDraft := svc.CreateDraftZone()
	if len(vDraft.ZoneProjections) < 2 {
		t.Fatalf("expected draft zone added to projections")
	}
	draftID := ""
	for _, zp := range vDraft.ZoneProjections {
		if strings.HasPrefix(zp.Zone.ID, "draft-") {
			draftID = zp.Zone.ID
		}
	}
	if draftID == "" {
		t.Fatalf("expected draft-* zone in projections")
	}
	vAfterDel, err := svc.DeleteZone(draftID)
	if err != nil {
		t.Fatalf("DeleteZone on draft failed: %v", err)
	}
	for _, zp := range vAfterDel.ZoneProjections {
		if zp.Zone.ID == draftID {
			t.Fatalf("draft zone %s should be removed", draftID)
		}
	}

	// Capture desktop layout -> infers 2x1 grid
	capRes, err := svc.CaptureDesktopLayout()
	if err != nil || !capRes.OK || capRes.ProfileCount != 1 || capRes.TotalAligned != 2 {
		t.Fatalf("unexpected CaptureDesktopLayout result: %+v, err=%v", capRes, err)
	}
	if !strings.Contains(capRes.Message, "忽略 1 个") {
		t.Fatalf("expected unboundWindowCount mention in message, got %q", capRes.Message)
	}
	pCap, _ := srv.GetProfile("p-cap")
	plA := pCap.HubMeta.Placements["ind-a"]
	if plA.Zone == nil || plA.Zone.Strategy.Type != "grid" || plA.Zone.Strategy.Cols != 2 || plA.Zone.Strategy.Rows != 1 {
		t.Fatalf("expected inferred 2x1 grid saved in HubMeta, got %+v", plA.Zone)
	}
}

func TestHubServiceCreateDraftZoneDoesNotCollideWithUnnamedGrid(t *testing.T) {
	svc, srv, addr := setupTestHubService(t)

	wsObj := model.Workspace{
		Version:        2,
		ActivePresetID: "pr1",
		Presets: []model.Preset{{
			ID: "pr1",
			IndependentSlots: []model.Slot{
				{ID: "s1", Name: "W1", URL: "https://a.com", Selected: model.BoolPtr(true)},
				{ID: "s2", Name: "W2", URL: "https://b.com", Selected: model.BoolPtr(true)},
			},
		}},
	}
	unnamed3x2 := model.DefaultDraftZoneRule()
	connectMockExt(t, srv, addr, "p-draft", wsObj, model.HubMeta{
		Alias: "号1",
		Placements: map[string]model.CarrierPlacement{
			"ind-s1": {Zone: &unnamed3x2, ZoneOrder: 0},
			"ind-s2": {Zone: &unnamed3x2, ZoneOrder: 1},
		},
	}, nil)

	vDraft := svc.CreateDraftZone()
	if len(vDraft.ZoneProjections) != 2 {
		t.Fatalf("expected 2 zones (existing + draft), got %d", len(vDraft.ZoneProjections))
	}
	draft := vDraft.ZoneProjections[1].Zone
	if draft.Name != "新建区 1" {
		t.Fatalf("expected non-empty draft name '新建区 1', got %q", draft.Name)
	}

	// Assigning ind-s2 into draft must create 2 distinct zones instead of silently merging back
	vAfterAssign, err := svc.AssignUnitZone("p-draft", "ind-s2", draft.ID)
	if err != nil {
		t.Fatalf("AssignUnitZone into draft failed: %v", err)
	}
	if len(vAfterAssign.ZoneProjections) != 2 {
		t.Fatalf("expected 2 separate zones after moving window to new draft, got %d", len(vAfterAssign.ZoneProjections))
	}
	if len(vAfterAssign.ZoneProjections[0].Units) != 1 || len(vAfterAssign.ZoneProjections[1].Units) != 1 {
		t.Fatalf("expected 1 unit in each zone, got %d and %d",
			len(vAfterAssign.ZoneProjections[0].Units), len(vAfterAssign.ZoneProjections[1].Units))
	}
}

func TestHubServiceReorderProfilesSyncsMultiProfileZoneOrder(t *testing.T) {
	svc, srv, addr := setupTestHubService(t)

	sharedRule := model.ZoneRule{
		Name:     "共享区",
		Anchor:   model.ZoneAnchor{Type: "monitorArea", DisplayIndex: 0, AreaPreset: "full"},
		Strategy: model.ZoneStrategy{Type: "tile", Gap: 0, WrapMode: "anchor"},
	}
	soloRule := model.ZoneRule{
		Name:     "单号区",
		Anchor:   model.ZoneAnchor{Type: "monitorArea", DisplayIndex: 0, AreaPreset: "leftHalf"},
		Strategy: model.ZoneStrategy{Type: "stack"},
	}

	ws1 := model.Workspace{
		Version:        2,
		ActivePresetID: "pr1",
		Presets: []model.Preset{{
			ID: "pr1",
			IndependentSlots: []model.Slot{
				{ID: "a1", Name: "A1", URL: "https://a1.com", Selected: model.BoolPtr(true)},
				{ID: "a2", Name: "A2", URL: "https://a2.com", Selected: model.BoolPtr(true)},
				{ID: "solo", Name: "Solo", URL: "https://solo.com", Selected: model.BoolPtr(true)},
			},
		}},
	}
	ws2 := model.Workspace{
		Version:        2,
		ActivePresetID: "pr2",
		Presets: []model.Preset{{
			ID: "pr2",
			IndependentSlots: []model.Slot{
				{ID: "b1", Name: "B1", URL: "https://b1.com", Selected: model.BoolPtr(true)},
				{ID: "b2", Name: "B2", URL: "https://b2.com", Selected: model.BoolPtr(true)},
			},
		}},
	}

	mc1 := connectMockExt(t, srv, addr, "p1", ws1, model.HubMeta{
		Alias: "号1",
		Placements: map[string]model.CarrierPlacement{
			"ind-a1":   {Zone: &sharedRule, ZoneOrder: 0},
			"ind-a2":   {Zone: &sharedRule, ZoneOrder: 1},
			"ind-solo": {Zone: &soloRule, ZoneOrder: 0},
		},
	}, nil)
	mc2 := connectMockExt(t, srv, addr, "p2", ws2, model.HubMeta{
		Alias: "号2",
		Placements: map[string]model.CarrierPlacement{
			"ind-b1": {Zone: &sharedRule, ZoneOrder: 2},
			"ind-b2": {Zone: &sharedRule, ZoneOrder: 3},
		},
	}, nil)

	// Reorder left-column profiles to [p2, p1]
	view, err := svc.ReorderProfiles([]string{"p2", "p1"})
	if err != nil {
		t.Fatalf("ReorderProfiles failed: %v", err)
	}
	if len(view.Profiles) != 2 || view.Profiles[0].UID != "p2" || view.Profiles[1].UID != "p1" {
		t.Fatalf("expected left-column Profiles order [p2, p1], got %+v", view.Profiles)
	}

	sharedKey := model.DeriveZoneKey(sharedRule)
	var sharedUnits []model.WindowUnit
	for _, zp := range view.ZoneProjections {
		if zp.Zone.ID == sharedKey {
			sharedUnits = zp.Units
			break
		}
	}
	wantOrder := []string{"p2::ind-b1", "p2::ind-b2", "p1::ind-a1", "p1::ind-a2"}
	if len(sharedUnits) != len(wantOrder) {
		t.Fatalf("expected %d units in shared zone, got %d", len(wantOrder), len(sharedUnits))
	}
	for i, wantID := range wantOrder {
		if sharedUnits[i].ID != wantID {
			t.Fatalf("sharedUnits[%d] = %s, want %s", i, sharedUnits[i].ID, wantID)
		}
	}

	// Single-profile zone ind-solo must NOT receive unnecessary patches
	mc1.mu.Lock()
	for _, cmd := range mc1.commands {
		if cmd.CommandType == "SAVE_PROFILE_STATE" {
			payload, _ := cmd.Payload.(map[string]any)
			if _, hasWs := payload["workspace"]; hasWs {
				t.Fatalf("unexpected workspace overwrite during ReorderProfiles")
			}
			if pp, ok := payload["placementsPatch"].(map[string]any); ok {
				if _, touchedSolo := pp["ind-solo"]; touchedSolo {
					t.Fatalf("single-profile zone carrier ind-solo should not be rewritten on ReorderProfiles")
				}
			}
		}
	}
	mc1.mu.Unlock()
	_ = mc2
}

func TestHubServiceExportAndParseBackupZip(t *testing.T) {
	svc, srv, addr := setupTestHubService(t)

	ws1 := model.Workspace{
		Version:        2,
		ActivePresetID: "pr1",
		Presets: []model.Preset{{
			ID:               "pr1",
			Name:             "日常",
			IndependentSlots: []model.Slot{{ID: "s1", Name: "A", URL: "https://a.com", Selected: model.BoolPtr(true)}},
		}},
	}
	ws2 := model.Workspace{
		Version:        2,
		ActivePresetID: "pr2",
		Presets: []model.Preset{{
			ID:               "pr2",
			Name:             "工作",
			IndependentSlots: []model.Slot{{ID: "s2", Name: "B", URL: "https://b.com", Selected: model.BoolPtr(true)}},
		}},
	}

	// Duplicate/illegal alias characters to test sanitization and dedupe
	connectMockExt(t, srv, addr, "p1", ws1, model.HubMeta{Alias: "号:1/主", Placements: map[string]model.CarrierPlacement{}}, nil)
	connectMockExt(t, srv, addr, "p2", ws2, model.HubMeta{Alias: "号:1/主", Placements: map[string]model.CarrierPlacement{}}, nil)

	res, err := svc.ExportAllProfilesZip()
	if err != nil {
		t.Fatalf("ExportAllProfilesZip failed: %v", err)
	}
	if res.ProfileCount != 2 || !strings.HasSuffix(res.FileName, ".zip") || res.Base64Data == "" {
		t.Fatalf("unexpected export zip result: %+v", res)
	}

	rawZip, err := base64.StdEncoding.DecodeString(res.Base64Data)
	if err != nil {
		t.Fatalf("decode base64 zip: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(rawZip), int64(len(rawZip)))
	if err != nil {
		t.Fatalf("open zip: %v", err)
	}
	names := map[string]bool{}
	for _, f := range zr.File {
		names[f.Name] = true
		if f.Name == "profiles/号_1_主.json" {
			rc, _ := f.Open()
			b, _ := io.ReadAll(rc)
			_ = rc.Close()
			var parsed model.Workspace
			if err := json.Unmarshal(b, &parsed); err != nil || len(parsed.Presets) != 1 {
				t.Fatalf("expected valid standalone workspace JSON in %s, got %s", f.Name, string(b))
			}
		}
	}
	if !names["hub-backup.json"] || !names["profiles/号_1_主.json"] || !names["profiles/号_1_主_2.json"] {
		t.Fatalf("unexpected zip entries: %+v", names)
	}

	entries, err := svc.ParseBackupZip(res.Base64Data)
	if err != nil {
		t.Fatalf("ParseBackupZip failed: %v", err)
	}
	if len(entries) != 2 || entries[0].Workspace.Presets[0].Name != "日常" || entries[1].Workspace.Presets[0].Name != "工作" {
		t.Fatalf("unexpected parsed zip entries: %+v", entries)
	}
}

func TestHubServiceCopyProfileConfigBothModesPreserveHubMeta(t *testing.T) {
	svc, srv, addr := setupTestHubService(t)

	srcWs := model.Workspace{
		Version:        2,
		ActivePresetID: "pr-src",
		Presets: []model.Preset{
			{
				ID:               "pr-src",
				Name:             "共享方案",
				IndependentSlots: []model.Slot{{ID: "src1", Name: "S1", URL: "https://src.com", Selected: model.BoolPtr(true)}},
			},
			{
				ID:               "pr-src-2",
				Name:             "备用方案",
				IndependentSlots: []model.Slot{{ID: "src2", Name: "S2", URL: "https://src2.com", Selected: model.BoolPtr(true)}},
			},
		},
	}
	dstWsAppend := model.Workspace{
		Version:        2,
		ActivePresetID: "pr-dst-a",
		Presets: []model.Preset{{
			ID:               "pr-dst-a",
			Name:             "共享方案",
			IndependentSlots: []model.Slot{{ID: "dst1", Name: "D1", URL: "https://dst.com", Selected: model.BoolPtr(true)}},
		}},
	}
	dstWsOverwrite := model.Workspace{
		Version:        2,
		ActivePresetID: "pr-dst-b",
		Presets: []model.Preset{{
			ID:               "pr-dst-b",
			Name:             "旧方案",
			IndependentSlots: []model.Slot{{ID: "dst2", Name: "D2", URL: "https://old.com", Selected: model.BoolPtr(true)}},
		}},
	}

	keepRule := model.ZoneRule{
		Name:     "目标原区",
		Anchor:   model.ZoneAnchor{Type: "monitorArea", DisplayIndex: 1, AreaPreset: "full"},
		Strategy: model.ZoneStrategy{Type: "stack"},
	}

	connectMockExt(t, srv, addr, "src", srcWs, model.HubMeta{Alias: "母号", Placements: map[string]model.CarrierPlacement{}}, nil)
	mcA := connectMockExt(t, srv, addr, "dstA", dstWsAppend, model.HubMeta{
		Alias:      "目标A",
		Placements: map[string]model.CarrierPlacement{"ind-dst1": {Zone: &keepRule, ZoneOrder: 0}},
	}, nil)
	mcB := connectMockExt(t, srv, addr, "dstB", dstWsOverwrite, model.HubMeta{
		Alias:      "目标B",
		Placements: map[string]model.CarrierPlacement{"ind-dst2": {Zone: &keepRule, ZoneOrder: 0}},
	}, nil)

	// 1. appendActivePreset mode
	resAppend, err := svc.CopyProfileConfig("src", []string{"dstA"}, "appendActivePreset")
	if err != nil || !resAppend.OK || resAppend.ProfileCount != 1 {
		t.Fatalf("CopyProfileConfig appendActivePreset failed: %+v, err=%v", resAppend, err)
	}
	profA, _ := srv.GetProfile("dstA")
	if len(profA.Workspace.Presets) != 2 || profA.Workspace.ActivePresetID != "pr-dst-a" {
		t.Fatalf("expected 2 presets and activePresetId preserved on dstA, got %+v", profA.Workspace)
	}
	if profA.Workspace.Presets[1].Name != "共享方案 (副本)" || profA.Workspace.Presets[1].IndependentSlots[0].ID == "src1" {
		t.Fatalf("expected cloned preset with deduplicated name and fresh IDs, got %+v", profA.Workspace.Presets[1])
	}
	if profA.HubMeta.Alias != "目标A" || profA.HubMeta.Placements["ind-dst1"].Zone.Name != "目标原区" {
		t.Fatalf("expected HUB_META untouched on dstA, got %+v", profA.HubMeta)
	}

	// 2. overwriteAll mode
	resOver, err := svc.CopyProfileConfig("src", []string{"dstB"}, "overwriteAll")
	if err != nil || !resOver.OK || resOver.ProfileCount != 1 {
		t.Fatalf("CopyProfileConfig overwriteAll failed: %+v, err=%v", resOver, err)
	}
	profB, _ := srv.GetProfile("dstB")
	if len(profB.Workspace.Presets) != 2 || profB.Workspace.ActivePresetID != "pr-src" {
		t.Fatalf("expected full src workspace copied to dstB, got %+v", profB.Workspace)
	}
	if profB.HubMeta.Alias != "目标B" || profB.HubMeta.Placements["ind-dst2"].Zone.Name != "目标原区" {
		t.Fatalf("expected HUB_META untouched on dstB, got %+v", profB.HubMeta)
	}

	// Confirm SAVE_PROFILE_STATE never sent hubMeta
	for _, mc := range []*mockExtClient{mcA, mcB} {
		mc.mu.Lock()
		for _, cmd := range mc.commands {
			if cmd.CommandType == "SAVE_PROFILE_STATE" {
				payload, _ := cmd.Payload.(map[string]any)
				if _, hasMeta := payload["hubMeta"]; hasMeta {
					t.Fatalf("CopyProfileConfig must never overwrite hubMeta")
				}
			}
		}
		mc.mu.Unlock()
	}
}

func TestHubServiceImportProfileWorkspaceJSON(t *testing.T) {
	svc, srv, addr := setupTestHubService(t)

	wsInit := model.DefaultWorkspace()
	keepRule := model.ZoneRule{
		Name:     "原区",
		Anchor:   model.ZoneAnchor{Type: "monitorArea", DisplayIndex: 0, AreaPreset: "full"},
		Strategy: model.ZoneStrategy{Type: "grid", Cols: 2, Rows: 2},
	}
	connectMockExt(t, srv, addr, "p-imp", wsInit, model.HubMeta{
		Alias:      "导入号",
		Placements: map[string]model.CarrierPlacement{"ind-old": {Zone: &keepRule, ZoneOrder: 0}},
	}, nil)

	if _, err := svc.ImportProfileWorkspaceJSON("p-imp", `{"not":"valid"}`); err == nil {
		t.Fatalf("expected error importing JSON without presets")
	}

	validJSON := `{
  "version": 2,
  "activePresetId": "p-new",
  "presets": [
    {
      "id": "p-new",
      "name": "新导入",
      "anchorMode": "followActive",
      "independentSlots": [{ "id": "ns1", "name": "页1", "url": "https://new.com", "selected": true }],
      "groups": []
    }
  ]
}`
	view, err := svc.ImportProfileWorkspaceJSON("p-imp", validJSON)
	if err != nil {
		t.Fatalf("ImportProfileWorkspaceJSON failed: %v", err)
	}
	if len(view.Profiles) != 1 || view.Profiles[0].Workspace.Presets[0].Name != "新导入" {
		t.Fatalf("unexpected imported workspace in view: %+v", view.Profiles)
	}
	pImp, _ := srv.GetProfile("p-imp")
	if pImp.HubMeta.Alias != "导入号" || pImp.HubMeta.Placements["ind-old"].Zone.Name != "原区" {
		t.Fatalf("expected HUB_META untouched on import, got %+v", pImp.HubMeta)
	}
}

func TestHubServiceSaveDialogExports(t *testing.T) {
	svc, srv, addr := setupTestHubService(t)

	ws1 := model.Workspace{
		Version:        2,
		ActivePresetID: "pr1",
		Presets: []model.Preset{{
			ID:               "pr1",
			Name:             "保存方案",
			IndependentSlots: []model.Slot{{ID: "s1", Name: "A", URL: "https://a.com", Selected: model.BoolPtr(true)}},
		}},
	}
	connectMockExt(t, srv, addr, "p-save", ws1, model.HubMeta{Alias: "主号", Placements: map[string]model.CarrierPlacement{}}, nil)

	tmpDir := t.TempDir()

	// 1. Cancel case
	svc.app.saveDialogFn = func(_ mygo.SaveDialogOptions) (string, error) {
		return "", mygo.ErrCanceled
	}
	resCancel, err := svc.ExportAllProfilesZipToFile()
	if err != nil || !resCancel.Canceled {
		t.Fatalf("expected canceled result without error, got %+v, err=%v", resCancel, err)
	}

	// 2. ZIP save to path (without .zip ext -> auto-appended)
	zipTarget := filepath.Join(tmpDir, "all-backup")
	svc.app.saveDialogFn = func(_ mygo.SaveDialogOptions) (string, error) {
		return zipTarget, nil
	}
	resZip, err := svc.ExportAllProfilesZipToFile()
	if err != nil || resZip.Canceled || resZip.FileName != "all-backup.zip" || resZip.ProfileCount != 1 {
		t.Fatalf("unexpected ZIP save result: %+v, err=%v", resZip, err)
	}
	rawZip, err := os.ReadFile(resZip.SavedPath)
	if err != nil {
		t.Fatalf("read saved zip: %v", err)
	}
	if _, err := zip.NewReader(bytes.NewReader(rawZip), int64(len(rawZip))); err != nil {
		t.Fatalf("saved file is not a valid zip: %v", err)
	}

	// 3. Single JSON save to path
	jsonTarget := filepath.Join(tmpDir, "single.json")
	svc.app.saveDialogFn = func(_ mygo.SaveDialogOptions) (string, error) {
		return jsonTarget, nil
	}
	resJSON, err := svc.ExportProfileJSONToFile("p-save")
	if err != nil || resJSON.Canceled || resJSON.SavedPath != jsonTarget {
		t.Fatalf("unexpected JSON save result: %+v, err=%v", resJSON, err)
	}
	rawJSON, err := os.ReadFile(jsonTarget)
	if err != nil {
		t.Fatalf("read saved json: %v", err)
	}
	var parsed model.Workspace
	if err := json.Unmarshal(rawJSON, &parsed); err != nil || len(parsed.Presets) != 1 || parsed.Presets[0].Name != "保存方案" {
		t.Fatalf("unexpected saved JSON contents: %s", string(rawJSON))
	}
}

func TestHubServiceMoveProfileUnitsToZone(t *testing.T) {
	svc, srv, addr := setupTestHubService(t)

	ruleA := model.ZoneRule{
		Name:     "区A",
		Anchor:   model.ZoneAnchor{Type: "monitorArea", DisplayIndex: 0, AreaPreset: "leftHalf"},
		Strategy: model.ZoneStrategy{Type: "grid", Cols: 1, Rows: 3},
	}
	ruleB := model.ZoneRule{
		Name:     "区B",
		Anchor:   model.ZoneAnchor{Type: "monitorArea", DisplayIndex: 0, AreaPreset: "rightHalf"},
		Strategy: model.ZoneStrategy{Type: "stack"},
	}
	ruleC := model.ZoneRule{
		Name:     "区C",
		Anchor:   model.ZoneAnchor{Type: "monitorArea", DisplayIndex: 0, AreaPreset: "full"},
		Strategy: model.ZoneStrategy{Type: "tile", Gap: 0, WrapMode: "anchor"},
	}

	ws1 := model.Workspace{
		Version:        2,
		ActivePresetID: "pr1",
		Presets: []model.Preset{{
			ID: "pr1",
			IndependentSlots: []model.Slot{
				{ID: "a1", Name: "A1", URL: "https://a1.com", Selected: model.BoolPtr(true)},
				{ID: "a2", Name: "A2", URL: "https://a2.com", Selected: model.BoolPtr(true)},
				{ID: "b1", Name: "B1", URL: "https://b1.com", Selected: model.BoolPtr(true)},
				{ID: "off", Name: "Off", URL: "https://off.com", Selected: model.BoolPtr(false)},
			},
		}},
	}
	ws2 := model.Workspace{
		Version:        2,
		ActivePresetID: "pr2",
		Presets: []model.Preset{{
			ID: "pr2",
			IndependentSlots: []model.Slot{
				{ID: "p2a", Name: "P2A", URL: "https://p2a.com", Selected: model.BoolPtr(true)},
				{ID: "p2c", Name: "P2C", URL: "https://p2c.com", Selected: model.BoolPtr(true)},
			},
		}},
	}

	connectMockExt(t, srv, addr, "p1", ws1, model.HubMeta{
		Alias: "号1",
		Placements: map[string]model.CarrierPlacement{
			"ind-a1":  {Zone: &ruleA, ZoneOrder: 0},
			"ind-a2":  {Zone: &ruleA, ZoneOrder: 1},
			"ind-b1":  {Zone: &ruleB, ZoneOrder: 0},
			"ind-off": {Zone: &ruleA, ZoneOrder: 9},
		},
	}, nil)
	connectMockExt(t, srv, addr, "p2", ws2, model.HubMeta{
		Alias: "号2",
		Placements: map[string]model.CarrierPlacement{
			"ind-p2a": {Zone: &ruleA, ZoneOrder: 2},
			"ind-p2c": {Zone: &ruleC, ZoneOrder: 0},
		},
	}, nil)

	keyA := model.DeriveZoneKey(ruleA)
	keyB := model.DeriveZoneKey(ruleB)
	keyC := model.DeriveZoneKey(ruleC)

	// 1. Move ONLY p1's units in Zone A -> Zone C (p1 in Zone B, p1 unselected, and p2 in Zone A must stay untouched)
	res1, err := svc.MoveProfileUnitsToZone("p1", keyA, keyC)
	if err != nil {
		t.Fatalf("MoveProfileUnitsToZone single-zone failed: %v", err)
	}
	countInZone := func(view model.HubStateView, zk, uid string) int {
		for _, zp := range view.ZoneProjections {
			if zp.Zone.ID == zk {
				n := 0
				for _, u := range zp.Units {
					if u.ProfileUID == uid {
						n++
					}
				}
				return n
			}
		}
		return 0
	}
	if countInZone(res1.State, keyA, "p1") != 0 || countInZone(res1.State, keyA, "p2") != 1 ||
		countInZone(res1.State, keyB, "p1") != 1 || countInZone(res1.State, keyC, "p1") != 2 ||
		len(res1.State.UnassignedUnits) != 1 {
		t.Fatalf("unexpected distribution after single-zone move: A(p1=%d,p2=%d) B(p1=%d) C(p1=%d) un=%d",
			countInZone(res1.State, keyA, "p1"), countInZone(res1.State, keyA, "p2"),
			countInZone(res1.State, keyB, "p1"), countInZone(res1.State, keyC, "p1"), len(res1.State.UnassignedUnits))
	}

	// 2. Move ALL active units of p1 (sourceZoneKey="") into Zone A (from B and C, keeping unselected off)
	res2, err := svc.MoveProfileUnitsToZone("p1", "", keyA)
	if err != nil {
		t.Fatalf("MoveProfileUnitsToZone whole-profile failed: %v", err)
	}
	if countInZone(res2.State, keyA, "p1") != 3 || countInZone(res2.State, keyB, "p1") != 0 ||
		countInZone(res2.State, keyC, "p1") != 0 || len(res2.State.UnassignedUnits) != 1 {
		t.Fatalf("unexpected distribution after whole-profile move: A(p1=%d) B(p1=%d) C(p1=%d) un=%d",
			countInZone(res2.State, keyA, "p1"), countInZone(res2.State, keyB, "p1"),
			countInZone(res2.State, keyC, "p1"), len(res2.State.UnassignedUnits))
	}
}

func TestHubServiceMoveProfileBackIntoGridCompactsZoneOrder(t *testing.T) {
	svc, srv, addr := setupTestHubService(t)

	grid2x2 := model.ZoneRule{
		Name:     "二乘二",
		Anchor:   model.ZoneAnchor{Type: "monitorArea", DisplayIndex: 0, AreaPreset: "full"},
		Strategy: model.ZoneStrategy{Type: "grid", Cols: 2, Rows: 2, Gap: 0},
	}
	sideZone := model.ZoneRule{
		Name:     "暂存区",
		Anchor:   model.ZoneAnchor{Type: "monitorArea", DisplayIndex: 0, AreaPreset: "rightHalf"},
		Strategy: model.ZoneStrategy{Type: "stack"},
	}

	ws1 := model.Workspace{
		Version:        2,
		ActivePresetID: "pr1",
		Presets: []model.Preset{{
			ID: "pr1",
			IndependentSlots: []model.Slot{
				{ID: "a1", Name: "A1", URL: "https://a1.com", Selected: model.BoolPtr(true)},
				{ID: "a2", Name: "A2", URL: "https://a2.com", Selected: model.BoolPtr(true)},
				{ID: "hold", Name: "Hold", URL: "https://hold.com", Selected: model.BoolPtr(true)},
			},
		}},
	}
	ws2 := model.Workspace{
		Version:        2,
		ActivePresetID: "pr2",
		Presets: []model.Preset{{
			ID: "pr2",
			IndependentSlots: []model.Slot{
				{ID: "b1", Name: "B1", URL: "https://b1.com", Selected: model.BoolPtr(true)},
				{ID: "b2", Name: "B2", URL: "https://b2.com", Selected: model.BoolPtr(true)},
			},
		}},
	}

	connectMockExt(t, srv, addr, "p1", ws1, model.HubMeta{
		Alias: "号1",
		Placements: map[string]model.CarrierPlacement{
			"ind-a1":   {Zone: &grid2x2, ZoneOrder: 0},
			"ind-a2":   {Zone: &grid2x2, ZoneOrder: 1},
			"ind-hold": {Zone: &sideZone, ZoneOrder: 0},
		},
	}, nil)
	connectMockExt(t, srv, addr, "p2", ws2, model.HubMeta{
		Alias: "号2",
		Placements: map[string]model.CarrierPlacement{
			"ind-b1": {Zone: &grid2x2, ZoneOrder: 2},
			"ind-b2": {Zone: &grid2x2, ZoneOrder: 3},
		},
	}, nil)

	gridKey := model.DeriveZoneKey(grid2x2)
	sideKey := model.DeriveZoneKey(sideZone)

	// Move p1 out of grid2x2 to sideZone, leaving p2 at ZoneOrder 2,3 in grid2x2
	if _, err := svc.MoveProfileUnitsToZone("p1", gridKey, sideKey); err != nil {
		t.Fatalf("move p1 out failed: %v", err)
	}
	// Move p1 back (only p1 from sideZone? MoveProfileUnitsToZone moves all of p1 in sideZone, so let's move ind-a1 & ind-a2 back individually or move zone)
	// First check AssignUnitZone for ind-a1 and ind-a2 back into gridKey
	if _, err := svc.AssignUnitZone("p1", "ind-a1", gridKey); err != nil {
		t.Fatalf("assign ind-a1 back failed: %v", err)
	}
	if _, err := svc.AssignUnitZone("p1", "ind-a2", gridKey); err != nil {
		t.Fatalf("assign ind-a2 back failed: %v", err)
	}

	p1, _ := srv.GetProfile("p1")
	p2, _ := srv.GetProfile("p2")
	if p2.HubMeta.Placements["ind-b1"].ZoneOrder != 0 || p2.HubMeta.Placements["ind-b2"].ZoneOrder != 1 ||
		p1.HubMeta.Placements["ind-a1"].ZoneOrder != 2 || p1.HubMeta.Placements["ind-a2"].ZoneOrder != 3 {
		t.Fatalf("expected compacted ZoneOrder p2=(0,1) p1=(2,3), got p2=(%d,%d) p1=(%d,%d)",
			p2.HubMeta.Placements["ind-b1"].ZoneOrder, p2.HubMeta.Placements["ind-b2"].ZoneOrder,
			p1.HubMeta.Placements["ind-a1"].ZoneOrder, p1.HubMeta.Placements["ind-a2"].ZoneOrder)
	}

	_, profiles, displays, plan := svc.app.currentPlan("")
	_ = profiles
	_ = displays
	if plan.RectsByProfile["p2"]["ind-b1"].Top != 0 || plan.RectsByProfile["p1"]["ind-a1"].Top == 0 {
		t.Fatalf("expected p2 in row 1 and p1 in row 2 matching #1..#4, got p2=%+v p1=%+v",
			plan.RectsByProfile["p2"]["ind-b1"], plan.RectsByProfile["p1"]["ind-a1"])
	}
}
