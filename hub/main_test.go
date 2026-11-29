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
