package main

import (
	"archive/zip"
	"bytes"
	"context"
	"path/filepath"
	"encoding/base64"
	"encoding/json"
	"io"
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

	mc := &mockExtClient{ws: conn, onCmd: onCmd, done: make(chan struct{})}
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
	st, err := store.Load(filepath.Join(t.TempDir(), "settings.json"))
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	srv := relay.NewServer(relay.Callbacks{})
	addr, err := srv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("srv.Start: %v", err)
	}
	t.Cleanup(func() { _ = srv.Stop(context.Background()) })

	app := &HubApp{
		store: st,
		relay: srv,
	}
	return HubService{app: app}, srv, addr
}

func mkCarrier(id, name, url string, selected bool, meta *model.HubCarrierMeta) model.Carrier {
	c := model.Carrier{
		ID:       id,
		Name:     name,
		Selected: selected,
		Tabs:     []model.TabSlot{{ID: "tab-" + id, Name: name, URL: url}},
	}
	if meta != nil {
		c.SetHubMeta(meta)
	}
	return c
}

func carrierMeta(p model.LiveProfile, carrierID string) (model.HubCarrierMeta, bool) {
	for _, c := range model.ActivePreset(p.Workspace).Carriers {
		if c.ID == carrierID {
			return c.GetHubMeta()
		}
	}
	return model.HubCarrierMeta{}, false
}

func TestHubServiceZoneMutationsAndFreeformRules(t *testing.T) {
	svc, srv, addr := setupTestHubService(t)

	ffRule := model.ZoneRule{
		Anchor:   model.ZoneAnchor{Type: "monitorArea", MonitorArea: &model.MonitorAreaAnchor{Display: model.DisplayRefForIndex(0), AreaPreset: "full"}},
		Strategy: model.ZoneStrategy{Type: "freeform"},
	}
	gridRule := model.ZoneRule{
		Anchor:   model.ZoneAnchor{Type: "monitorArea", MonitorArea: &model.MonitorAreaAnchor{Display: model.DisplayRefForIndex(0), AreaPreset: "full"}},
		Strategy: model.ZoneStrategy{Type: "grid", Grid: &model.GridStrategy{Cols: 3, Rows: 2, Gap: 0}},
	}
	ffRect := model.Rect{Left: 20, Top: 30, Width: 500, Height: 400}

	ws := model.Workspace{
		Version:        3,
		ActivePresetID: "pr1",
		Presets: []model.Preset{{
			ID:          "pr1",
			DefaultRule: gridRule,
			Carriers: []model.Carrier{
				mkCarrier("s1", "S1", "https://a.com", true, &model.HubCarrierMeta{Rule: &ffRule, Rank: model.RankForIndex(0), FreeformRect: &ffRect}),
				mkCarrier("s2", "S2", "https://b.com", true, &model.HubCarrierMeta{Rule: &gridRule, Rank: model.RankForIndex(0)}),
			},
		}},
	}

	connectMockExt(t, srv, addr, "p1", ws, model.HubMeta{Alias: "号1"}, nil)

	gridKey := model.DeriveZoneKey(gridRule)
	ffKey := model.DeriveZoneKey(ffRule)

	if _, err := svc.UpdateZoneRule(gridKey, ffRule); err == nil {
		t.Fatalf("expected UpdateZoneRule grid -> freeform to be rejected")
	}

	res, err := svc.MergeZoneInto(gridKey, ffKey)
	if err != nil {
		t.Fatalf("MergeZoneInto grid -> freeform failed: %v", err)
	}
	if len(res.State.ZoneProjections) != 1 || len(res.State.ZoneProjections[0].Units) != 2 {
		t.Fatalf("expected 1 merged freeform zone with 2 units, got %+v", res.State.ZoneProjections)
	}
	p1, _ := srv.GetProfile("p1")
	hm2, ok := carrierMeta(p1, "s2")
	if !ok || hm2.FreeformRect == nil {
		t.Fatalf("expected s2 to snapshot FreeformRect when merged into freeform, got %+v", hm2)
	}
}

func TestHubServiceCaptureDesktopLayoutAndDraftZones(t *testing.T) {
	svc, srv, addr := setupTestHubService(t)
	cells := coordinator.ComputeGridPositions(model.Rect{Left: 0, Top: 0, Width: 1920, Height: 1040}, 2, 1, 2, 0, true)

	ws := model.Workspace{
		Version:        3,
		ActivePresetID: "pr1",
		Presets: []model.Preset{{
			ID:          "pr1",
			DefaultRule: model.DefaultPresetRule(),
			Carriers: []model.Carrier{
				mkCarrier("a", "A", "https://a.com", true, nil),
				mkCarrier("b", "B", "https://b.com", true, nil),
			},
		}},
	}

	connectMockExt(t, srv, addr, "p-cap", ws, model.HubMeta{Alias: "捕获号"}, func(msg relay.HubMessage) (bool, any, string) {
		if msg.CommandType == "CAPTURE_DESKTOP_BOUNDS" {
			return true, coordinator.CaptureBoundsPayload{
				ActivePresetID: "pr1",
				Carriers: []coordinator.CapturedCarrier{
					{CarrierID: "a", Selected: true, Bound: true, WindowState: "normal", Bounds: &cells[0].Rect},
					{CarrierID: "b", Selected: true, Bound: true, WindowState: "normal", Bounds: &cells[1].Rect},
				},
			}, ""
		}
		return true, map[string]any{"ok": true}, ""
	})

	res, err := svc.CaptureDesktopLayout()
	if err != nil || !res.OK {
		t.Fatalf("CaptureDesktopLayout failed: %+v", res)
	}
	p, _ := srv.GetProfile("p-cap")
	hmA, ok := carrierMeta(p, "a")
	if !ok || hmA.Rule == nil || hmA.Rule.Strategy.Type != "grid" || hmA.Rule.Strategy.Grid == nil ||
		hmA.Rule.Strategy.Grid.Cols != 2 || hmA.Rule.Strategy.Grid.Rows != 1 {
		t.Fatalf("expected inferred 2x1 grid, got %+v", hmA)
	}
}

func TestHubServiceCreateDraftZoneDoesNotCollideWithUnnamedGrid(t *testing.T) {
	svc, srv, addr := setupTestHubService(t)
	unnamed3x2 := model.DefaultDraftZoneRule()
	ws := model.Workspace{
		Version:        3,
		ActivePresetID: "pr1",
		Presets: []model.Preset{{
			ID:          "pr1",
			DefaultRule: unnamed3x2,
			Carriers: []model.Carrier{
				mkCarrier("s1", "S1", "https://a.com", true, nil),
				mkCarrier("s2", "S2", "https://b.com", true, nil),
			},
		}},
	}
	connectMockExt(t, srv, addr, "p-draft", ws, model.HubMeta{Alias: "号1"}, nil)
	view := svc.CreateDraftZone()
	if len(view.ZoneProjections) != 2 {
		t.Fatalf("expected 1 active + 1 draft zone, got %d", len(view.ZoneProjections))
	}
	if view.ZoneProjections[1].Zone.ID != "draft-1" {
		t.Fatalf("expected draft-1, got %q", view.ZoneProjections[1].Zone.ID)
	}
}

func TestHubServiceReorderProfilesSyncsMultiProfileZoneOrder(t *testing.T) {
	svc, srv, addr := setupTestHubService(t)
	sharedRule := model.ZoneRule{
		Name:     "共享网格",
		Anchor:   model.ZoneAnchor{Type: "monitorArea", MonitorArea: &model.MonitorAreaAnchor{Display: model.DisplayRefForIndex(0), AreaPreset: "full"}},
		Strategy: model.ZoneStrategy{Type: "grid", Grid: &model.GridStrategy{Cols: 2, Rows: 2, Gap: 0}},
	}
	ws1 := model.Workspace{
		Version:        3,
		ActivePresetID: "pr1",
		Presets: []model.Preset{{
			ID:          "pr1",
			DefaultRule: sharedRule,
			Carriers: []model.Carrier{
				mkCarrier("a1", "A1", "https://a1.com", true, &model.HubCarrierMeta{Rule: &sharedRule, Rank: model.RankForIndex(0)}),
				mkCarrier("a2", "A2", "https://a2.com", true, &model.HubCarrierMeta{Rule: &sharedRule, Rank: model.RankForIndex(1)}),
			},
		}},
	}
	ws2 := model.Workspace{
		Version:        3,
		ActivePresetID: "pr2",
		Presets: []model.Preset{{
			ID:          "pr2",
			DefaultRule: sharedRule,
			Carriers: []model.Carrier{
				mkCarrier("b1", "B1", "https://b1.com", true, &model.HubCarrierMeta{Rule: &sharedRule, Rank: model.RankForIndex(2)}),
				mkCarrier("b2", "B2", "https://b2.com", true, &model.HubCarrierMeta{Rule: &sharedRule, Rank: model.RankForIndex(3)}),
			},
		}},
	}
	connectMockExt(t, srv, addr, "p1", ws1, model.HubMeta{Alias: "号1"}, nil)
	connectMockExt(t, srv, addr, "p2", ws2, model.HubMeta{Alias: "号2"}, nil)

	view, err := svc.ReorderProfiles([]string{"p2", "p1"})
	if err != nil {
		t.Fatalf("ReorderProfiles failed: %v", err)
	}
	units := view.ZoneProjections[0].Units
	if units[0].ProfileUID != "p2" || units[2].ProfileUID != "p1" {
		t.Fatalf("expected p2 units before p1 units after ReorderProfiles, got %+v", units)
	}
}

func TestHubServiceExportAndParseBackupZip(t *testing.T) {
	svc, srv, addr := setupTestHubService(t)
	ws1 := model.DefaultWorkspace()
	ws1.Presets[0].Carriers = []model.Carrier{mkCarrier("c1", "A", "https://a.com", true, nil)}
	connectMockExt(t, srv, addr, "p1", ws1, model.HubMeta{Alias: "号1"}, nil)

	exp, err := svc.ExportAllProfilesZip()
	if err != nil {
		t.Fatalf("ExportAllProfilesZip failed: %v", err)
	}
	raw, err := base64.StdEncoding.DecodeString(exp.Base64Data)
	if err != nil {
		t.Fatalf("base64 decode: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil || len(zr.File) == 0 {
		t.Fatalf("invalid zip: %v", err)
	}
	rc, _ := zr.File[0].Open()
	data, _ := io.ReadAll(rc)
	_ = rc.Close()
	if !strings.Contains(string(data), "https://a.com") {
		t.Fatalf("expected exported zip to contain carrier URL")
	}
}

func TestHubServiceMoveProfileBackIntoGridDenseOrderNoRewrite(t *testing.T) {
	svc, srv, addr := setupTestHubService(t)
	grid2x2 := model.ZoneRule{
		Name:     "二乘二",
		Anchor:   model.ZoneAnchor{Type: "monitorArea", MonitorArea: &model.MonitorAreaAnchor{Display: model.DisplayRefForIndex(0), AreaPreset: "full"}},
		Strategy: model.ZoneStrategy{Type: "grid", Grid: &model.GridStrategy{Cols: 2, Rows: 2, Gap: 0}},
	}
	sideZone := model.ZoneRule{
		Name:     "暂存区",
		Anchor:   model.ZoneAnchor{Type: "monitorArea", MonitorArea: &model.MonitorAreaAnchor{Display: model.DisplayRefForIndex(0), AreaPreset: "rightHalf"}},
		Strategy: model.ZoneStrategy{Type: "stack"},
	}

	ws1 := model.Workspace{
		Version:        3,
		ActivePresetID: "pr1",
		Presets: []model.Preset{{
			ID:          "pr1",
			DefaultRule: grid2x2,
			Carriers: []model.Carrier{
				mkCarrier("a1", "A1", "https://a1.com", true, &model.HubCarrierMeta{Rule: &grid2x2, Rank: model.RankForIndex(0)}),
				mkCarrier("a2", "A2", "https://a2.com", true, &model.HubCarrierMeta{Rule: &grid2x2, Rank: model.RankForIndex(1)}),
				mkCarrier("hold", "Hold", "https://hold.com", true, &model.HubCarrierMeta{Rule: &sideZone, Rank: model.RankForIndex(0)}),
			},
		}},
	}
	ws2 := model.Workspace{
		Version:        3,
		ActivePresetID: "pr2",
		Presets: []model.Preset{{
			ID:          "pr2",
			DefaultRule: grid2x2,
			Carriers: []model.Carrier{
				mkCarrier("b1", "B1", "https://b1.com", true, &model.HubCarrierMeta{Rule: &grid2x2, Rank: model.RankForIndex(2)}),
				mkCarrier("b2", "B2", "https://b2.com", true, &model.HubCarrierMeta{Rule: &grid2x2, Rank: model.RankForIndex(3)}),
			},
		}},
	}

	connectMockExt(t, srv, addr, "p1", ws1, model.HubMeta{Alias: "号1"}, nil)
	connectMockExt(t, srv, addr, "p2", ws2, model.HubMeta{Alias: "号2"}, nil)

	gridKey := model.DeriveZoneKey(grid2x2)
	sideKey := model.DeriveZoneKey(sideZone)

	if _, err := svc.MoveProfileUnitsToZone("p1", gridKey, sideKey); err != nil {
		t.Fatalf("move p1 out failed: %v", err)
	}
	if _, err := svc.AssignUnitZone("p1", "a1", gridKey); err != nil {
		t.Fatalf("assign a1 back failed: %v", err)
	}
	if _, err := svc.AssignUnitZone("p1", "a2", gridKey); err != nil {
		t.Fatalf("assign a2 back failed: %v", err)
	}

	p1, _ := srv.GetProfile("p1")
	p2, _ := srv.GetProfile("p2")
	hmB1, _ := carrierMeta(p2, "b1")
	hmB2, _ := carrierMeta(p2, "b2")
	hmA1, _ := carrierMeta(p1, "a1")
	hmA2, _ := carrierMeta(p1, "a2")

	if hmB1.Rank != model.RankForIndex(2) || hmB2.Rank != model.RankForIndex(3) {
		t.Fatalf("expected p2 ranks untouched, got %q, %q", hmB1.Rank, hmB2.Rank)
	}
	if !(hmB2.Rank < hmA1.Rank && hmA1.Rank < hmA2.Rank) {
		t.Fatalf("expected p1 ranks appended strictly after p2")
	}

	_, _, _, plan := svc.app.currentPlan("")
	if plan.RectsByProfile["p2"]["b1"].Top != 0 || plan.RectsByProfile["p1"]["a1"].Top == 0 {
		t.Fatalf("expected p2 in row 1 and p1 in row 2, got p2=%+v p1=%+v",
			plan.RectsByProfile["p2"]["b1"], plan.RectsByProfile["p1"]["a1"])
	}
}

func TestHubServiceReorderZoneUnitsSingleProfileFractionalWrite(t *testing.T) {
	svc, srv, addr := setupTestHubService(t)
	sharedGrid := model.ZoneRule{
		Name:     "共享网格",
		Anchor:   model.ZoneAnchor{Type: "monitorArea", MonitorArea: &model.MonitorAreaAnchor{Display: model.DisplayRefForIndex(0), AreaPreset: "full"}},
		Strategy: model.ZoneStrategy{Type: "grid", Grid: &model.GridStrategy{Cols: 3, Rows: 1, Gap: 0}},
	}

	ws1 := model.Workspace{
		Version:        3,
		ActivePresetID: "pr1",
		Presets: []model.Preset{{
			ID:          "pr1",
			DefaultRule: sharedGrid,
			Carriers: []model.Carrier{
				mkCarrier("a1", "A1", "https://a1.com", true, &model.HubCarrierMeta{Rule: &sharedGrid, Rank: model.RankForIndex(0)}),
				mkCarrier("a2", "A2", "https://a2.com", true, &model.HubCarrierMeta{Rule: &sharedGrid, Rank: model.RankForIndex(1)}),
			},
		}},
	}
	ws2 := model.Workspace{
		Version:        3,
		ActivePresetID: "pr2",
		Presets: []model.Preset{{
			ID:          "pr2",
			DefaultRule: sharedGrid,
			Carriers: []model.Carrier{
				mkCarrier("b1", "B1", "https://b1.com", true, &model.HubCarrierMeta{Rule: &sharedGrid, Rank: model.RankForIndex(2)}),
			},
		}},
	}

	var p1Writes, p2Writes int
	connectMockExt(t, srv, addr, "p1", ws1, model.HubMeta{Alias: "号1"}, func(msg relay.HubMessage) (bool, any, string) {
		if msg.CommandType == "SAVE_PROFILE_STATE" {
			p1Writes++
		}
		return true, map[string]any{"ok": true}, ""
	})
	connectMockExt(t, srv, addr, "p2", ws2, model.HubMeta{Alias: "号2"}, func(msg relay.HubMessage) (bool, any, string) {
		if msg.CommandType == "SAVE_PROFILE_STATE" {
			p2Writes++
		}
		return true, map[string]any{"ok": true}, ""
	})

	zoneKey := model.DeriveZoneKey(sharedGrid)
	view, err := svc.ReorderZoneUnits(zoneKey, []string{"p1::a1", "p2::b1", "p1::a2"})
	if err != nil {
		t.Fatalf("ReorderZoneUnits failed: %v", err)
	}
	if p1Writes != 0 || p2Writes != 1 {
		t.Fatalf("expected O(1) single-profile write (p1Writes=0, p2Writes=1), got p1Writes=%d p2Writes=%d", p1Writes, p2Writes)
	}
	if view.ZoneProjections[0].Units[1].ID != "p2::b1" {
		t.Fatalf("expected p2::b1 in middle slot, got %+v", view.ZoneProjections[0].Units)
	}
}

func TestHubServiceMergeZoneGroupAndResetToDefault(t *testing.T) {
	svc, srv, addr := setupTestHubService(t)

	r1 := model.Rect{Left: 0, Top: 0, Width: 360, Height: 200}
	r2 := model.Rect{Left: 0, Top: 200, Width: 360, Height: 200}
	r3 := model.Rect{Left: 0, Top: 400, Width: 360, Height: 200}
	rule1 := model.ZoneRule{Anchor: model.ZoneAnchor{Type: "fixedRect", FixedRect: &r1}, Strategy: model.ZoneStrategy{Type: "tile", Tile: &model.TileStrategy{WrapMode: "anchor"}}}
	rule2 := model.ZoneRule{Anchor: model.ZoneAnchor{Type: "fixedRect", FixedRect: &r2}, Strategy: model.ZoneStrategy{Type: "tile", Tile: &model.TileStrategy{WrapMode: "anchor"}}}
	rule3 := model.ZoneRule{Anchor: model.ZoneAnchor{Type: "fixedRect", FixedRect: &r3}, Strategy: model.ZoneStrategy{Type: "tile", Tile: &model.TileStrategy{WrapMode: "anchor"}}}

	makeWS := func(id string, defRule model.ZoneRule) model.Workspace {
		return model.Workspace{
			Version:        3,
			ActivePresetID: "pr-" + id,
			Presets: []model.Preset{{
				ID:          "pr-" + id,
				DefaultRule: defRule,
				Carriers: []model.Carrier{
					mkCarrier(id+"1", id+"1", "https://example.com/"+id+"1", true, nil),
					mkCarrier(id+"2", id+"2", "https://example.com/"+id+"2", true, nil),
				},
			}},
		}
	}

	connectMockExt(t, srv, addr, "p1", makeWS("a", rule1), model.HubMeta{Alias: "号1"}, nil)
	connectMockExt(t, srv, addr, "p2", makeWS("b", rule2), model.HubMeta{Alias: "号2"}, nil)
	connectMockExt(t, srv, addr, "p3", makeWS("c", rule3), model.HubMeta{Alias: "号3"}, nil)

	stateBefore := svc.GetState()
	if len(stateBefore.MergeSuggestions) != 1 || len(stateBefore.MergeSuggestions[0].ZoneKeys) != 3 {
		t.Fatalf("expected 1 merge suggestion covering 3 profiles' DefaultRules, got %+v", stateBefore.MergeSuggestions)
	}

	// One-click merge writes only carrier.Ext["hub"], preserving each profile's standalone DefaultRule!
	res, err := svc.MergeZoneGroup(stateBefore.MergeSuggestions[0].ZoneKeys, true)
	if err != nil {
		t.Fatalf("MergeZoneGroup failed: %v", err)
	}
	if len(res.State.ZoneProjections) != 1 || len(res.State.ZoneProjections[0].Units) != 6 {
		t.Fatalf("expected 1 merged zone with 6 units, got %d zones", len(res.State.ZoneProjections))
	}
	p2, _ := srv.GetProfile("p2")
	if p2.Workspace.Presets[0].DefaultRule.Anchor.FixedRect.Top != 200 {
		t.Fatalf("expected standalone DefaultRule on p2 untouched (Top=200), got %+v", p2.Workspace.Presets[0].DefaultRule)
	}

	// Resetting p2::b1 clears ext.hub so b1 immediately returns to p2's standalone DefaultRule (Top=200)
	resetView, err := svc.ResetUnitRuleToDefault("p2", "b1")
	if err != nil {
		t.Fatalf("ResetUnitRuleToDefault failed: %v", err)
	}
	if len(resetView.ZoneProjections) != 2 {
		t.Fatalf("expected 2 zones after resetting p2::b1 to DefaultRule, got %d", len(resetView.ZoneProjections))
	}
}
