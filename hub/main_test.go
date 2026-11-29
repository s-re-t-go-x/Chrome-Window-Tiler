package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"chrome-window-tiler-hub/internal/coordinator"
	"chrome-window-tiler-hub/internal/model"
	"chrome-window-tiler-hub/internal/relay"
	"chrome-window-tiler-hub/internal/store"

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
