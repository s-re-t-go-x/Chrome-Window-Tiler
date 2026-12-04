package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"path/filepath"
	"slices"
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

func TestDrawerSaveChecksPresetAtExtensionWrite(t *testing.T) {
	svc, srv, addr := setupTestHubService(t)
	ws := model.Workspace{Version: 3, ActivePresetID: "A", Presets: []model.Preset{{ID:"A"}, {ID:"B"}}}
	// The Hub still sees A while the extension has already switched to B.
	connectMockExt(t, srv, addr, "profile", ws, model.HubMeta{}, func(cmd relay.HubMessage) (bool, any, string) {
		payload := cmd.Payload.(map[string]any)
		if payload["expectedActivePresetId"] == "A" {
			return false, nil, "active preset changed"
		}
		return true, nil, ""
	})
	if _, err := svc.SaveProfileWorkspace("profile", ws); err == nil || !strings.Contains(err.Error(), "active preset changed") {
		t.Fatalf("stale drawer edit should be rejected by extension, got %v", err)
	}
}

func TestTemplateBroadcastAndSwitchSendOnlyChangedField(t *testing.T) {
	svc, srv, addr := setupTestHubService(t)
	ws := model.Workspace{Version: 3, ActivePresetID: "A", Presets: []model.Preset{{ID:"A"}, {ID:"B"}}}
	client := connectMockExt(t, srv, addr, "profile", ws, model.HubMeta{}, nil)
	if res := svc.BroadcastTemplates([]model.URLTemplate{{ID:"t", Name:"Template"}}); !res.OK {
		t.Fatalf("broadcast failed: %+v", res)
	}
	view, err := svc.SwitchProfilePreset("profile", "B")
	if err != nil || len(view.Profiles) != 1 || view.Profiles[0].Workspace.ActivePresetID != "B" {
		t.Fatalf("switch failed: %+v, %v", view.Profiles, err)
	}
	client.mu.Lock()
	defer client.mu.Unlock()
	if len(client.commands) != 2 {
		t.Fatalf("expected two commands, got %+v", client.commands)
	}
	templates := client.commands[0].Payload.(map[string]any)
	if len(templates) != 1 || templates["urlTemplates"] == nil {
		t.Errorf("template broadcast must send only urlTemplates, got %+v", templates)
	}
	switchPayload := client.commands[1].Payload.(map[string]any)
	if len(switchPayload) != 1 || switchPayload["activePresetId"] != "B" {
		t.Errorf("switch must send only activePresetId B, got %+v", switchPayload)
	}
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
				mkCarrier("a2", "A2", "https://a2.com", true, nil),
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
				mkCarrier("b2", "B2", "https://b2.com", true, nil),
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
	p1After, _ := srv.GetProfile("p1")
	p2After, _ := srv.GetProfile("p2")
	if hmA2, ok := carrierMeta(p1After, "a2"); !ok || hmA2.Rule != nil || !model.IsValidRank(hmA2.Rank) {
		t.Fatalf("expected inherited a2 to preserve Rule==nil and gain Rank, got %+v", hmA2)
	}
	if hmB2, ok := carrierMeta(p2After, "b2"); !ok || hmB2.Rule != nil || !model.IsValidRank(hmB2.Rank) {
		t.Fatalf("expected inherited b2 to preserve Rule==nil and gain Rank, got %+v", hmB2)
	}
}

func TestHubServiceExportAndParseBackupZip(t *testing.T) {
	svc, srv, addr := setupTestHubService(t)
	ws1 := model.DefaultWorkspace()
	ws1.Presets[0].Carriers = []model.Carrier{mkCarrier("c1", "A", "https://a.com", true, nil)}
	connectMockExt(t, srv, addr, "p1", ws1, model.HubMeta{Alias: "号1"}, nil)

	_, raw, count, err := svc.app.buildAllProfilesZipBytes()
	if err != nil || count != 1 || len(raw) == 0 {
		t.Fatalf("buildAllProfilesZipBytes failed: count=%d len=%d err=%v", count, len(raw), err)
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
	view, err := svc.ReorderZoneUnits(zoneKey, "p2::b1", "p1::a2", true)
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

func TestHubServiceReorderZoneUnitsWritesDraggedInheritedCarrier(t *testing.T) {
	svc, srv, addr := setupTestHubService(t)
	makeWorkspace := func(id string) model.Workspace {
		ws := model.DefaultWorkspace()
		ws.Presets[0].Carriers = []model.Carrier{mkCarrier(id, id, "https://example.com", true, nil)}
		return ws
	}
	a := connectMockExt(t, srv, addr, "p1", makeWorkspace("a"), model.HubMeta{}, nil)
	b := connectMockExt(t, srv, addr, "p2", makeWorkspace("b"), model.HubMeta{}, nil)
	zoneKey := svc.GetState().ZoneProjections[0].Zone.ID
	view, err := svc.ReorderZoneUnits(zoneKey, "p1::a", "p2::b", false)
	if err != nil {
		t.Fatal(err)
	}
	units := view.ZoneProjections[0].Units
	if len(units) != 2 || units[0].ID != "p2::b" || units[1].ID != "p1::a" {
		t.Fatalf("dragged a after b, got %+v", units)
	}

	p, _ := srv.GetProfile("p1")
	meta, ok := carrierMeta(p, "a")
	if !ok || meta.Rule != nil || !model.IsValidRank(meta.Rank) {
		t.Fatalf("expected a rank and preserved inheritance, got %+v", meta)
	}
	a.mu.Lock()
	aCount := len(a.commands)
	a.mu.Unlock()
	b.mu.Lock()
	bCount := len(b.commands)
	b.mu.Unlock()
	if aCount != 1 || bCount != 0 {
		t.Fatalf("unexpected bridge writes a=%d b=%d", aCount, bCount)
	}

	if _, err := svc.ReorderZoneUnits(zoneKey, "p1::a", "", false); err != nil {
		t.Fatal(err)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.commands) != aCount {
		t.Fatal("no-op reorder wrote a new rank")
	}
}

func TestHubServiceReorderBreaksOnlyTheRankTieAtDrop(t *testing.T) {
	svc, srv, addr := setupTestHubService(t)
	makeWorkspace := func(id, rank string) model.Workspace {
		ws := model.DefaultWorkspace()
		ws.Presets[0].Carriers = []model.Carrier{
			mkCarrier(id, id, "https://example.com", true, &model.HubCarrierMeta{Rank: rank}),
		}
		return ws
	}
	for _, pair := range []struct{ id, rank string }{{"a", "B"}, {"b", "B"}, {"c", "D"}, {"d", "E"}} {
		connectMockExt(t, srv, addr, pair.id, makeWorkspace(pair.id, pair.rank), model.HubMeta{}, nil)
	}
	zoneKey := svc.GetState().ZoneProjections[0].Zone.ID
	view, err := svc.ReorderZoneUnits(zoneKey, "c::c", "b::b", true)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"a::a", "c::c", "b::b", "d::d"} {
		unit := view.ZoneProjections[0].Units[i]
		if unit.ID != want || unit.HasRuleOverride || (unit.ID == "d::d" && unit.Rank != "E") {
			t.Fatalf("slot %d = %+v, want inherited %s", i, unit, want)
		}
	}
}

func TestHubServiceRejectsLegacyBackupBeforeSaving(t *testing.T) {
	svc, srv, addr := setupTestHubService(t)
	ext := connectMockExt(t, srv, addr, "p1", model.DefaultWorkspace(), model.HubMeta{}, nil)
	raw := `{"version":2,"presets":[{"id":"legacy","independentSlots":[{"id":"s1","url":"https://example.com"}]}]}`
	if _, err := svc.ImportProfileWorkspaceJSON("p1", raw); err == nil || !strings.Contains(err.Error(), "不支持导入 v2") {
		t.Fatalf("unexpected legacy JSON result: %v", err)
	}

	for _, tc := range []struct{ name, content string }{
		{"profiles/legacy.json", raw},
		{"hub-backup.json", `{"format":"tiler-hub-backup","version":1,"profiles":[{"workspace":` + raw + `}]}`},
	} {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		f, err := zw.Create(tc.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(f, tc.content); err != nil {
			t.Fatal(err)
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.ParseBackupZip(base64.StdEncoding.EncodeToString(buf.Bytes())); err == nil ||
			!strings.Contains(err.Error(), "不支持导入 v2") {
			t.Fatalf("unexpected legacy ZIP %s result: %v", tc.name, err)
		}
	}
	ext.mu.Lock()
	defer ext.mu.Unlock()
	if len(ext.commands) != 0 {
		t.Fatalf("invalid import sent commands: %+v", ext.commands)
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

func TestHubServiceExecutionCommandsUseBridgeContractKeys(t *testing.T) {
	svc, srv, addr := setupTestHubService(t)
	stackRule := model.ZoneRule{
		Name:     "叠放区",
		Anchor:   model.ZoneAnchor{Type: "monitorArea", MonitorArea: &model.MonitorAreaAnchor{Display: model.DisplayRefForIndex(0), AreaPreset: "full"}},
		Strategy: model.ZoneStrategy{Type: "stack"},
	}
	tileRule := model.ZoneRule{
		Name:     "平铺区",
		Anchor:   model.ZoneAnchor{Type: "monitorArea", MonitorArea: &model.MonitorAreaAnchor{Display: model.DisplayRefForIndex(0), AreaPreset: "leftHalf"}},
		Strategy: model.ZoneStrategy{Type: "tile", Tile: &model.TileStrategy{WrapMode: "anchor"}},
	}

	ws := model.Workspace{
		Version:        3,
		ActivePresetID: "pr1",
		Presets: []model.Preset{{
			ID:          "pr1",
			DefaultRule: stackRule,
			Carriers: []model.Carrier{
				mkCarrier("c1", "C1", "https://1.com", true, nil),
				mkCarrier("c2", "C2", "https://2.com", true, nil),
				mkCarrier("c3", "C3", "https://3.com", true, &model.HubCarrierMeta{Rule: &tileRule, Rank: model.RankForIndex(0)}),
			},
		}},
	}

	var mu sync.Mutex
	payloads := make(map[string][]map[string]any)
	connectMockExt(t, srv, addr, "p1", ws, model.HubMeta{Alias: "号1"}, func(msg relay.HubMessage) (bool, any, string) {
		raw, _ := json.Marshal(msg.Payload)
		var m map[string]any
		_ = json.Unmarshal(raw, &m)
		mu.Lock()
		payloads[msg.CommandType] = append(payloads[msg.CommandType], m)
		mu.Unlock()
		return true, map[string]any{"alignedCount": 2}, ""
	})

	if res := svc.ExecuteAllZones(); !res.OK {
		t.Fatalf("ExecuteAllZones failed: %+v", res)
	}
	stackKey := model.DeriveZoneKey(stackRule)
	if res := svc.ExecuteZone(stackKey); !res.OK {
		t.Fatalf("ExecuteZone failed: %+v", res)
	}
	if res := svc.AlignAllZones(); !res.OK {
		t.Fatalf("AlignAllZones failed: %+v", res)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(payloads["EXECUTE_BY_KEY"]) < 2 {
		t.Fatalf("expected 2 EXECUTE_BY_KEY commands, got %d", len(payloads["EXECUTE_BY_KEY"]))
	}
	execAll := payloads["EXECUTE_BY_KEY"][0]
	if _, ok := execAll["rectByCarrierId"]; !ok {
		t.Fatalf("EXECUTE_BY_KEY missing rectByCarrierId: %+v", execAll)
	}
	if _, bad := execAll["rectByCarrierID"]; bad {
		t.Fatalf("EXECUTE_BY_KEY must not send legacy rectByCarrierID")
	}
	execScoped := payloads["EXECUTE_BY_KEY"][1]
	if _, ok := execScoped["scopedCarrierIds"]; !ok {
		t.Fatalf("scoped EXECUTE_BY_KEY missing scopedCarrierIds: %+v", execScoped)
	}
	if _, bad := execScoped["scopedCarrierIDs"]; bad {
		t.Fatalf("scoped EXECUTE_BY_KEY must not send legacy scopedCarrierIDs")
	}
	if len(payloads["ALIGN_BY_KEY"]) != 1 || payloads["ALIGN_BY_KEY"][0]["rectByCarrierId"] == nil {
		t.Fatalf("ALIGN_BY_KEY missing rectByCarrierId: %+v", payloads["ALIGN_BY_KEY"])
	}
	if len(payloads["FOCUS_CARRIERS"]) == 0 || payloads["FOCUS_CARRIERS"][0]["carrierIds"] == nil {
		t.Fatalf("FOCUS_CARRIERS missing carrierIds: %+v", payloads["FOCUS_CARRIERS"])
	}
	if _, bad := payloads["FOCUS_CARRIERS"][0]["carrierIDs"]; bad {
		t.Fatalf("FOCUS_CARRIERS must not send legacy carrierIDs")
	}
}

func TestHubServiceApplyBatchesRejectsStalePresetSwitch(t *testing.T) {
	svc, srv, addr := setupTestHubService(t)
	ws := model.Workspace{
		Version:        3,
		ActivePresetID: "prA",
		Presets: []model.Preset{
			{
				ID:          "prA",
				Name:        "方案A",
				DefaultRule: model.DefaultDraftZoneRule(),
				Carriers:    []model.Carrier{mkCarrier("same", "Same", "https://a.com", true, nil)},
			},
			{
				ID:          "prB",
				Name:        "方案B",
				DefaultRule: model.DefaultPresetRule(),
				Carriers:    []model.Carrier{mkCarrier("same", "Same", "https://b.com", true, nil)},
			},
		},
	}
	connectMockExt(t, srv, addr, "p1", ws, model.HubMeta{Alias: "号1"}, func(msg relay.HubMessage) (bool, any, string) {
		if msg.CommandType == "SAVE_PROFILE_STATE" {
			raw, _ := json.Marshal(msg.Payload)
			var p struct {
				ExpectedActivePresetID string `json:"expectedActivePresetId"`
			}
			_ = json.Unmarshal(raw, &p)
			if p.ExpectedActivePresetID != "prB" {
				return false, nil, "扩展当前方案已切换，已取消写回"
			}
		}
		return true, map[string]any{"ok": true}, ""
	})

	_, profiles, _, plan := svc.app.currentPlan("")
	zoneA := plan.ZoneProjections[0].Zone
	batches := map[string]*profilePatchBatch{
		"p1": {selection: map[string]bool{"same": false}},
	}
	attachExpectedPresetIDs(batches, profiles)

	// Simulate extension switching to prB after plan snapshot was taken
	srv.UpdateProfileLocal("p1", func(p *model.LiveProfile) {
		p.Workspace.ActivePresetID = "prB"
	})

	okCount, errs := svc.app.applyProfileBatches(batches)
	if okCount != 0 || len(errs) == 0 {
		t.Fatalf("expected stale batch write for prA to be rejected after switch to prB, got okCount=%d errs=%v", okCount, errs)
	}
	pAfter, _ := srv.GetProfile("p1")
	if !pAfter.Workspace.Presets[1].Carriers[0].Selected {
		t.Fatalf("expected prB carrier selection untouched")
	}
	_ = zoneA
}

func TestHubServiceCopyProfileOverwriteStripsHubMeta(t *testing.T) {
	svc, srv, addr := setupTestHubService(t)
	overrideRule := model.ZoneRule{
		Name:     "源专属区",
		Anchor:   model.ZoneAnchor{Type: "monitorArea", MonitorArea: &model.MonitorAreaAnchor{Display: model.DisplayRefForIndex(0), AreaPreset: "rightHalf"}},
		Strategy: model.ZoneStrategy{Type: "stack"},
	}
	wsSrc := model.Workspace{
		Version:        3,
		ActivePresetID: "pr1",
		Presets: []model.Preset{{
			ID:          "pr1",
			Name:        "主力",
			DefaultRule: model.DefaultPresetRule(),
			Carriers: []model.Carrier{
				mkCarrier("c1", "C1", "https://1.com", true, &model.HubCarrierMeta{Rule: &overrideRule, Rank: "11"}),
			},
		}},
	}
	wsDst := model.DefaultWorkspace()
	connectMockExt(t, srv, addr, "src", wsSrc, model.HubMeta{Alias: "源号"}, nil)
	connectMockExt(t, srv, addr, "dst", wsDst, model.HubMeta{Alias: "目标号"}, nil)

	res, err := svc.CopyProfileConfig("src", []string{"dst"}, "overwriteAll")
	if err != nil || !res.OK {
		t.Fatalf("CopyProfileConfig overwriteAll failed: %v %+v", err, res)
	}
	dstAfter, _ := srv.GetProfile("dst")
	if _, hasHub := carrierMeta(dstAfter, "c1"); hasHub {
		t.Fatalf("expected overwriteAll copy to strip ext.hub metadata")
	}
	if dstAfter.Alias != "目标号" {
		t.Fatalf("expected target alias preserved, got %q", dstAfter.Alias)
	}
}

func TestHubServiceMergeZoneGroupUsesRowTolerance(t *testing.T) {
	svc, srv, addr := setupTestHubService(t)
	rLeft := model.Rect{Left: 40, Top: 104, Width: 360, Height: 200}
	rRight := model.Rect{Left: 800, Top: 96, Width: 360, Height: 200}
	ruleLeft := model.ZoneRule{
		Anchor:   model.ZoneAnchor{Type: "fixedRect", FixedRect: &rLeft},
		Strategy: model.ZoneStrategy{Type: "tile", Tile: &model.TileStrategy{WrapMode: "anchor"}},
	}
	ruleRight := model.ZoneRule{
		Anchor:   model.ZoneAnchor{Type: "fixedRect", FixedRect: &rRight},
		Strategy: model.ZoneStrategy{Type: "tile", Tile: &model.TileStrategy{WrapMode: "anchor"}},
	}
	makeWS := func(id string, r model.ZoneRule) model.Workspace {
		return model.Workspace{
			Version:        3,
			ActivePresetID: "pr-" + id,
			Presets: []model.Preset{{
				ID:          "pr-" + id,
				DefaultRule: r,
				Carriers:    []model.Carrier{mkCarrier(id, id, "https://example.com/"+id, true, nil)},
			}},
		}
	}
	connectMockExt(t, srv, addr, "p1", makeWS("a", ruleLeft), model.HubMeta{Alias: "左号"}, nil)
	connectMockExt(t, srv, addr, "p2", makeWS("b", ruleRight), model.HubMeta{Alias: "右号"}, nil)

	stateBefore := svc.GetState()
	if len(stateBefore.MergeSuggestions) != 1 {
		t.Fatalf("expected 1 merge suggestion, got %+v", stateBefore.MergeSuggestions)
	}
	res, err := svc.MergeZoneGroup(stateBefore.MergeSuggestions[0].ZoneKeys, false)
	if err != nil {
		t.Fatalf("MergeZoneGroup failed: %v", err)
	}
	if len(res.State.ZoneProjections) != 1 {
		t.Fatalf("expected 1 merged zone, got %d", len(res.State.ZoneProjections))
	}
	anchor := res.State.ZoneProjections[0].Zone.Anchor.FixedRect
	if anchor == nil || anchor.Left != 40 {
		t.Fatalf("expected leftmost zone (Left=40) to be chosen as base anchor on same visual row, got %+v", anchor)
	}
}

func TestMergeReadingOrderAcrossOverlappingRowTolerance(t *testing.T) {
	for _, order := range []string{"abc", "acb", "bac", "bca", "cab", "cba"} {
		t.Run(order, func(t *testing.T) {
			svc, srv, addr := setupTestHubService(t)
			var carriers []model.Carrier
			anchors := []model.Rect{
				{Left: 840, Top: 96, Width: 360, Height: 200},
				{Left: 440, Top: 112, Width: 360, Height: 200},
				{Left: 40, Top: 120, Width: 360, Height: 200},
			}
			for i, anchor := range anchors {
				id := string("abc"[i])
				rule := model.ZoneRule{
					Anchor:   model.ZoneAnchor{Type: "fixedRect", FixedRect: &anchor},
					Strategy: model.ZoneStrategy{Type: "tile", Tile: &model.TileStrategy{WrapMode: "anchor"}},
				}
				carriers = append(carriers, mkCarrier(id, id, "https://example.com/"+id, true, &model.HubCarrierMeta{Rule: &rule}))
			}
			ws := model.Workspace{Version: 3, ActivePresetID: "p", Presets: []model.Preset{{ID: "p", Carriers: carriers}}}
			connectMockExt(t, srv, addr, "profile", ws, model.HubMeta{}, nil)
			byCarrier := make(map[string]model.ZoneProjection)
			for _, z := range svc.GetState().ZoneProjections {
				byCarrier[z.Units[0].CarrierID] = z
			}
			var projections []model.ZoneProjection
			var keys []string
			for _, id := range order {
				z := byCarrier[string(id)]
				projections = append(projections, z)
				keys = append(keys, z.Zone.ID)
			}
			wantKeys := []string{byCarrier["b"].Zone.ID, byCarrier["a"].Zone.ID, byCarrier["c"].Zone.ID}
			suggestions := coordinator.DetectMergeableZoneGroups(projections, false)
			if len(suggestions) != 1 || !slices.Equal(suggestions[0].ZoneKeys, wantKeys) {
				t.Errorf("suggested order for %s should be b,a,c, got %+v", order, suggestions)
			}
			merged, err := svc.MergeZoneGroup(keys, false)
			if err != nil || len(merged.State.ZoneProjections) != 1 {
				t.Fatalf("merge failed: %v, zones %d", err, len(merged.State.ZoneProjections))
			}
			z := merged.State.ZoneProjections[0]
			var ids []string
			for _, u := range z.Units {
				ids = append(ids, u.CarrierID)
			}
			if !slices.Equal(ids, []string{"b", "a", "c"}) || z.Zone.Anchor.FixedRect == nil || *z.Zone.Anchor.FixedRect != anchors[1] {
				t.Errorf("merged anchor %+v, carriers %v; expected anchor %+v and b,a,c", z.Zone.Anchor.FixedRect, ids, anchors[1])
			}
		})
	}
}

func TestHubServiceEquivalentDisplayRefsAutoMerge(t *testing.T) {
	svc, srv, addr := setupTestHubService(t)
	displays := []model.DisplayInfo{{
		ID:       1,
		Label:    "主屏",
		Primary:  true,
		Bounds:   model.Rect{Left: 0, Top: 0, Width: 1920, Height: 1080},
		WorkArea: model.Rect{Left: 0, Top: 0, Width: 1920, Height: 1040},
	}}
	rIndex := model.ZoneRule{
		Anchor:   model.ZoneAnchor{Type: "monitorArea", MonitorArea: &model.MonitorAreaAnchor{Display: model.DisplayRefForIndex(0), AreaPreset: "full"}},
		Strategy: model.ZoneStrategy{Type: "grid", Grid: &model.GridStrategy{Cols: 3, Rows: 2}},
	}
	rOldTaskbar := model.ZoneRule{
		Anchor: model.ZoneAnchor{Type: "monitorArea", MonitorArea: &model.MonitorAreaAnchor{
			Display: model.DisplayRef{Primary: true, Label: "主屏 (1920×1032)", Width: 1920, Height: 1032, FallbackIndex: 0}, AreaPreset: "full",
		}},
		Strategy: model.ZoneStrategy{Type: "grid", Grid: &model.GridStrategy{Cols: 3, Rows: 2}},
	}

	ws1 := model.Workspace{Version: 3, ActivePresetID: "pr1", Presets: []model.Preset{{ID: "pr1", DefaultRule: rIndex, Carriers: []model.Carrier{mkCarrier("a", "A", "https://a.com", true, nil)}}}}
	ws2 := model.Workspace{Version: 3, ActivePresetID: "pr2", Presets: []model.Preset{{ID: "pr2", DefaultRule: rOldTaskbar, Carriers: []model.Carrier{mkCarrier("b", "B", "https://b.com", true, nil)}}}}
	connectMockExt(t, srv, addr, "p1", ws1, model.HubMeta{Alias: "号1"}, nil)
	connectMockExt(t, srv, addr, "p2", ws2, model.HubMeta{Alias: "号2"}, nil)

	projs, _ := coordinator.ProjectWindowUnits(srv.ProfilesSnapshot(), nil, displays)
	if len(projs) != 1 || len(projs[0].Units) != 2 {
		t.Fatalf("expected equivalent display refs on same monitor to merge into 1 zone, got %+v", projs)
	}
	_ = svc
}

func TestImportWorkspaceResetsAllowExtendedUrlSchemes(t *testing.T) {
	svc, srv, addr := setupTestHubService(t)
	ws := model.DefaultWorkspace()
	connectMockExt(t, srv, addr, "prof-sec05", ws, model.HubMeta{Alias: "测试号"}, nil)

	rawJSON := `{
		"version": 3,
		"activePresetId": "p1",
		"presets": [{"id": "p1", "name": "导入方案", "defaultRule": {"anchor": {"type": "followActive"}, "strategy": {"type": "tile"}}, "carriers": []}],
		"urlTemplates": [],
		"options": {"winBorderComp": true, "reuseBlankAnchor": true, "minimizeUnselected": false, "allowExtendedUrlSchemes": true}
	}`
	if _, err := svc.ImportProfileWorkspaceJSON("prof-sec05", rawJSON); err != nil {
		t.Fatalf("ImportProfileWorkspaceJSON failed: %v", err)
	}
	prof, ok := srv.GetProfile("prof-sec05")
	if !ok {
		t.Fatalf("profile missing after import")
	}
	if prof.Workspace.Options.AllowExtendedUrlSchemes {
		t.Fatalf("expected AllowExtendedUrlSchemes to be reset to false on JSON import")
	}

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	fw, err := zw.Create("profiles/ext.json")
	if err != nil {
		t.Fatalf("zip create: %v", err)
	}
	if _, err := fw.Write([]byte(rawJSON)); err != nil {
		t.Fatalf("zip write: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	entries, err := svc.ParseBackupZip(base64.StdEncoding.EncodeToString(buf.Bytes()))
	if err != nil {
		t.Fatalf("ParseBackupZip failed: %v", err)
	}
	if len(entries) != 1 || entries[0].Workspace.Options.AllowExtendedUrlSchemes {
		t.Fatalf("expected AllowExtendedUrlSchemes to be reset to false in ParseBackupZip, got %+v", entries)
	}
}

func TestHubServiceClearAllPairedTokens(t *testing.T) {
	svc, srv, addr := setupTestHubService(t)
	tsPath := filepath.Join(t.TempDir(), "hub-paired-tokens.json")
	ts, err := store.LoadTokenStore(tsPath)
	if err != nil {
		t.Fatalf("load token store: %v", err)
	}
	if err := ts.Set("prof-clear-1", strings.Repeat("a", 64)); err != nil {
		t.Fatalf("set token: %v", err)
	}
	svc.app.tokenStore = ts

	_ = connectMockExt(t, srv, addr, "prof-clear-1", model.DefaultWorkspace(), model.HubMeta{Alias: "ClearTest"}, nil)

	if srv.OnlineCount() != 1 {
		t.Fatalf("expected 1 online profile before clear, got %d", srv.OnlineCount())
	}

	view, err := svc.ClearAllPairedTokens()
	if err != nil {
		t.Fatalf("ClearAllPairedTokens: %v", err)
	}
	if len(view.Profiles) != 0 || srv.OnlineCount() != 0 {
		t.Fatalf("expected all sessions disconnected, got online=%d view=%d", srv.OnlineCount(), len(view.Profiles))
	}
	if _, ok := ts.Lookup("prof-clear-1"); ok {
		t.Fatalf("expected token to be cleared from memory")
	}
	reloaded, err := store.LoadTokenStore(tsPath)
	if err != nil {
		t.Fatalf("reload token store: %v", err)
	}
	if _, ok := reloaded.Lookup("prof-clear-1"); ok {
		t.Fatalf("expected token to be cleared from disk")
	}
}
