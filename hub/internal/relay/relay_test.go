package relay

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"chrome-window-tiler-hub/internal/model"
	"golang.org/x/net/websocket"
)

func dialExtWS(t *testing.T, addr, origin string) (*websocket.Conn, error) {
	t.Helper()
	cfg, err := websocket.NewConfig("ws://"+addr+"/api/ext/ws", origin)
	if err != nil {
		return nil, err
	}
	return websocket.DialConfig(cfg)
}

func waitUntil(t *testing.T, timeout time.Duration, cond func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting: %s", msg)
}

func TestRelayWebSocketHelloCommandAckAndBye(t *testing.T) {
	srv := NewServer(Callbacks{})
	addr, err := srv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("Start relay: %v", err)
	}
	defer srv.Stop(context.Background())

	ws, err := dialExtWS(t, addr, "chrome-extension://test-ext-id")
	if err != nil {
		t.Fatalf("ws dial failed: %v", err)
	}
	defer ws.Close()

	// Connecting without hello must NOT register a blank shell profile
	time.Sleep(50 * time.Millisecond)
	if srv.OnlineCount() != 0 {
		t.Fatalf("expected onlineCount=0 before hello, got %d", srv.OnlineCount())
	}

	wsDef := model.DefaultWorkspace()
	err = websocket.JSON.Send(ws, ExtMessage{
		Type:        "hello",
		ProfileUID:  "prof-live",
		Workspace:   &wsDef,
		HubMeta:     &model.HubMeta{Alias: "客服主号", Placements: map[string]model.CarrierPlacement{"ind-s1": {ZoneID: "zone-1", ZoneOrder: 0}}},
		WindowCount: 2,
		Displays: []model.DisplayInfo{
			{ID: 1, Label: "Primary", Primary: true, Bounds: model.Rect{Left: 0, Top: 0, Width: 2560, Height: 1440}, WorkArea: model.Rect{Left: 0, Top: 0, Width: 2560, Height: 1400}},
			{ID: 2, Label: "Secondary", Primary: false, Bounds: model.Rect{Left: -2560, Top: -240, Width: 2560, Height: 1440}, WorkArea: model.Rect{Left: -2560, Top: -240, Width: 2560, Height: 1400}},
		},
	})
	if err != nil {
		t.Fatalf("send hello failed: %v", err)
	}

	var welcome HubMessage
	if err := websocket.JSON.Receive(ws, &welcome); err != nil {
		t.Fatalf("receive welcome failed: %v", err)
	}
	if welcome.Type != "welcome" || welcome.Alias != "客服主号" {
		t.Fatalf("unexpected welcome message: %+v", welcome)
	}
	if srv.OnlineCount() != 1 {
		t.Fatalf("expected onlineCount=1, got %d", srv.OnlineCount())
	}
	if d := srv.DisplaysSnapshot(); len(d) != 2 || d[1].WorkArea.Left != -2560 {
		t.Fatalf("expected Chrome displays to be synced, got %+v", d)
	}

	// Pause / Resume in Hub memory
	srv.SetProfilePaused("prof-live", true)
	prof, ok := srv.GetProfile("prof-live")
	if !ok || !prof.Paused {
		t.Fatalf("expected profile to be paused")
	}
	srv.SetProfilePaused("prof-live", false)

	// SendCommand & Ack over the same WebSocket
	resCh := make(chan CommandResult, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		r, _ := srv.SendCommand(ctx, "prof-live", "EXECUTE_BY_KEY", map[string]any{"rectByCarrierKey": map[string]any{}})
		resCh <- r
	}()

	var cmd HubMessage
	if err := websocket.JSON.Receive(ws, &cmd); err != nil {
		t.Fatalf("receive command failed: %v", err)
	}
	if cmd.Type != "command" || cmd.CommandType != "EXECUTE_BY_KEY" {
		t.Fatalf("unexpected command: %+v", cmd)
	}

	if err := websocket.JSON.Send(ws, ExtMessage{
		Type:      "ack",
		CommandID: cmd.CommandID,
		OK:        true,
	}); err != nil {
		t.Fatalf("send ack failed: %v", err)
	}

	select {
	case r := <-resCh:
		if !r.OK {
			t.Fatalf("expected ack ok=true, got %+v", r)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for SendCommand")
	}

	// Explicit bye removes profile immediately (zero cache)
	_ = websocket.JSON.Send(ws, ExtMessage{Type: "bye", Reason: "user-disconnect"})
	waitUntil(t, time.Second, func() bool { return srv.OnlineCount() == 0 }, "bye should remove profile immediately")
	if d := srv.DisplaysSnapshot(); len(d) != 0 {
		t.Fatalf("expected displays snapshot to clear after all profiles disconnect, got %+v", d)
	}
}

func TestRelayGracePeriodRecoveryAndStableIdentity(t *testing.T) {
	srv := NewServer(Callbacks{})
	srv.SetGracePeriod(180 * time.Millisecond)
	addr, err := srv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("Start relay: %v", err)
	}
	defer srv.Stop(context.Background())

	ws1, err := dialExtWS(t, addr, "chrome-extension://test-ext-id")
	if err != nil {
		t.Fatalf("ws1 dial failed: %v", err)
	}

	wsDef := model.DefaultWorkspace()
	_ = websocket.JSON.Send(ws1, ExtMessage{
		Type:       "hello",
		ProfileUID: "prof-grace",
		Workspace:  &wsDef,
	})
	var w1 HubMessage
	if err := websocket.JSON.Receive(ws1, &w1); err != nil {
		t.Fatalf("welcome 1 failed: %v", err)
	}
	if w1.Alias != "号1" {
		t.Fatalf("expected initial alias 号1, got %q", w1.Alias)
	}
	srv.SetProfilePaused("prof-grace", true)

	// Simulate abnormal drop (no bye frame)
	_ = ws1.Close()
	time.Sleep(40 * time.Millisecond)
	if srv.OnlineCount() != 1 {
		t.Fatalf("profile should stay alive during grace period, got %d", srv.OnlineCount())
	}

	// Reconnect within grace period -> preserves alias, color, and Paused state
	ws2, err := dialExtWS(t, addr, "chrome-extension://test-ext-id")
	if err != nil {
		t.Fatalf("ws2 dial failed: %v", err)
	}
	_ = websocket.JSON.Send(ws2, ExtMessage{
		Type:       "hello",
		ProfileUID: "prof-grace",
		Workspace:  &wsDef,
	})
	var w2 HubMessage
	if err := websocket.JSON.Receive(ws2, &w2); err != nil {
		t.Fatalf("welcome 2 failed: %v", err)
	}
	if w2.Alias != "号1" || w2.Color != w1.Color {
		t.Fatalf("expected stable identity after reconnect: w1=%+v w2=%+v", w1, w2)
	}
	prof, ok := srv.GetProfile("prof-grace")
	if !ok || !prof.Paused {
		t.Fatalf("expected paused state to survive grace reconnect, got ok=%v prof=%+v", ok, prof)
	}

	// Abnormal drop without reconnect -> removed once grace expires
	_ = ws2.Close()
	waitUntil(t, time.Second, func() bool { return srv.OnlineCount() == 0 }, "profile should expire after grace period")
}

func TestRelayConcurrentReplacementFailsPendingWithoutPanic(t *testing.T) {
	srv := NewServer(Callbacks{})
	addr, err := srv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("Start relay: %v", err)
	}
	defer srv.Stop(context.Background())

	ws1, err := dialExtWS(t, addr, "chrome-extension://test-ext-id")
	if err != nil {
		t.Fatalf("ws1 dial failed: %v", err)
	}
	defer ws1.Close()

	wsDef := model.DefaultWorkspace()
	_ = websocket.JSON.Send(ws1, ExtMessage{Type: "hello", ProfileUID: "prof-race", Workspace: &wsDef})
	var w1 HubMessage
	_ = websocket.JSON.Receive(ws1, &w1)

	errCh := make(chan error, 1)
	resCh := make(chan CommandResult, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		r, e := srv.SendCommand(ctx, "prof-race", "EXECUTE_BY_KEY", nil)
		resCh <- r
		errCh <- e
	}()

	// Wait for ws1 to actually receive the command before replacing ws1
	var cmd HubMessage
	if err := websocket.JSON.Receive(ws1, &cmd); err != nil {
		t.Fatalf("ws1 receive cmd failed: %v", err)
	}

	ws2, err := dialExtWS(t, addr, "chrome-extension://test-ext-id")
	if err != nil {
		t.Fatalf("ws2 dial failed: %v", err)
	}
	defer ws2.Close()
	_ = websocket.JSON.Send(ws2, ExtMessage{Type: "hello", ProfileUID: "prof-race", Workspace: &wsDef})

	select {
	case e := <-errCh:
		r := <-resCh
		if e == nil && r.OK {
			t.Fatalf("expected pending command on replaced connection to fail, got ok=true")
		}
	case <-time.After(time.Second):
		t.Fatalf("SendCommand did not fail fast when connection was replaced")
	}
}

func TestRelayRejectsDisallowedOrigin(t *testing.T) {
	srv := NewServer(Callbacks{})
	addr, err := srv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("Start relay: %v", err)
	}
	defer srv.Stop(context.Background())

	if _, err := dialExtWS(t, addr, "https://evil.example"); err == nil {
		t.Fatalf("expected external origin WebSocket handshake to be rejected")
	}

	req, _ := http.NewRequest(http.MethodGet, "http://"+addr+"/api/health", nil)
	req.Header.Set("Origin", "https://evil.example")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("health request failed: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for disallowed Origin, got %d", resp.StatusCode)
	}

	// Verify allowed chrome-extension origin works on HTTP CORS too
	reqOK, _ := http.NewRequest(http.MethodGet, "http://"+addr+"/api/health", nil)
	reqOK.Header.Set("Origin", "chrome-extension://abcdef")
	respOK, err := http.DefaultClient.Do(reqOK)
	if err != nil {
		t.Fatalf("allowed health request failed: %v", err)
	}
	respOK.Body.Close()
	if respOK.StatusCode != http.StatusOK || !strings.HasPrefix(respOK.Header.Get("Access-Control-Allow-Origin"), "chrome-extension://") {
		t.Fatalf("expected 200 with echoed chrome-extension CORS header, got status=%d allow=%q", respOK.StatusCode, respOK.Header.Get("Access-Control-Allow-Origin"))
	}
}
