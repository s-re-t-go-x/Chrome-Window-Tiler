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
		HubMeta:     &model.HubMeta{Alias: "客服主号"},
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

	for _, bad := range []string{"http://localhost:80@evil.com", "http://127.0.0.1.evil.com", "chrome-extension://id/path"} {
		if isAllowedOrigin(bad) {
			t.Fatalf("expected malformed origin %q to be rejected", bad)
		}
	}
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

func TestRelayAuthConfigEnforcesStrictOriginAndMutualHMAC(t *testing.T) {
	const (
		testToken  = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
		allowedExt = "chrome-extension://biinkenmgbklndlhpdmgjeohmjkljfmp"
	)
	srv := NewServer(Callbacks{})
	srv.SetAuthConfig(AuthConfig{
		RequirePairing: true,
		AllowedOrigins: []string{allowedExt},
		LookupToken: func(uid string) (string, bool) {
			if uid == "prof-auth-ok" {
				return testToken, true
			}
			return "", false
		},
		ValidateToken: func(cand string) bool {
			return constantTimeEqual(cand, testToken)
		},
	})
	addr, err := srv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("Start relay: %v", err)
	}
	defer srv.Stop(context.Background())

	// Disallowed origins including localhost, 127.0.0.1, and other chrome extensions must be rejected
	for _, badOrigin := range []string{"http://localhost:3000", "http://127.0.0.1:8080", "chrome-extension://other-ext-id"} {
		if _, err := dialExtWS(t, addr, badOrigin); err == nil {
			t.Fatalf("expected WS handshake with origin %q to be rejected", badOrigin)
		}
	}

	// POST /api/actions/show-window requires X-Hub-Token
	reqNoTok, _ := http.NewRequest(http.MethodPost, "http://"+addr+"/api/actions/show-window", nil)
	reqNoTok.Header.Set("Origin", allowedExt)
	respNoTok, err := http.DefaultClient.Do(reqNoTok)
	if err != nil {
		t.Fatalf("show-window request failed: %v", err)
	}
	respNoTok.Body.Close()
	if respNoTok.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without X-Hub-Token, got %d", respNoTok.StatusCode)
	}

	reqOK, _ := http.NewRequest(http.MethodPost, "http://"+addr+"/api/actions/show-window", nil)
	reqOK.Header.Set("Origin", allowedExt)
	reqOK.Header.Set("X-Hub-Token", testToken)
	respOK, err := http.DefaultClient.Do(reqOK)
	if err != nil {
		t.Fatalf("show-window auth request failed: %v", err)
	}
	respOK.Body.Close()
	if respOK.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 with valid X-Hub-Token, got %d", respOK.StatusCode)
	}

	// Non-loopback Host header (DNS rebinding) must be rejected
	reqRebind, _ := http.NewRequest(http.MethodGet, "http://"+addr+"/api/health", nil)
	reqRebind.Host = "evil.example:17890"
	respRebind, err := http.DefaultClient.Do(reqRebind)
	if err != nil {
		t.Fatalf("dns rebinding health request failed: %v", err)
	}
	respRebind.Body.Close()
	if respRebind.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for non-loopback Host header, got %d", respRebind.StatusCode)
	}

	// WS skipping auth (sending hello directly) must be rejected without registering a profile
	wsUnauth, err := dialExtWS(t, addr, allowedExt)
	if err != nil {
		t.Fatalf("ws dial failed: %v", err)
	}
	var chUnauth HubMessage
	if err := websocket.JSON.Receive(wsUnauth, &chUnauth); err != nil || chUnauth.Type != "auth_challenge" || len(chUnauth.ServerNonce) < 16 {
		t.Fatalf("expected auth_challenge first, got %+v err=%v", chUnauth, err)
	}
	wsDef := model.DefaultWorkspace()
	_ = websocket.JSON.Send(wsUnauth, ExtMessage{Type: "hello", ProfileUID: "rogue", Workspace: &wsDef})
	var dummy HubMessage
	if err := websocket.JSON.Receive(wsUnauth, &dummy); err == nil {
		t.Fatalf("expected unauthenticated hello to close connection, got %+v", dummy)
	}
	_ = wsUnauth.Close()
	if srv.OnlineCount() != 0 {
		t.Fatalf("expected onlineCount=0 after unauthenticated hello, got %d", srv.OnlineCount())
	}

	// Valid 3-way challenge-response mutual HMAC auth -> auth_ok -> hello -> welcome
	ws, err := dialExtWS(t, addr, allowedExt)
	if err != nil {
		t.Fatalf("ws dial failed: %v", err)
	}
	defer ws.Close()

	var challenge HubMessage
	if err := websocket.JSON.Receive(ws, &challenge); err != nil || challenge.Type != "auth_challenge" || len(challenge.ServerNonce) < 16 {
		t.Fatalf("expected auth_challenge, got %+v err=%v", challenge, err)
	}

	nonce := "abcdef0123456789abcdef0123456789"
	clientProof := computeHMACProof(testToken, "ext-auth:"+challenge.ServerNonce, nonce)
	if err := websocket.JSON.Send(ws, ExtMessage{
		Type:        "auth",
		ProfileUID:  "prof-auth-ok",
		ClientNonce: nonce,
		AuthProof:   clientProof,
	}); err != nil {
		t.Fatalf("send auth failed: %v", err)
	}
	var authResp HubMessage
	if err := websocket.JSON.Receive(ws, &authResp); err != nil {
		t.Fatalf("receive auth_ok failed: %v", err)
	}
	expectedServerProof := computeHMACProof(testToken, "hub-auth:"+challenge.ServerNonce, nonce)
	if authResp.Type != "auth_ok" || authResp.ServerProof != expectedServerProof {
		t.Fatalf("unexpected auth_ok: %+v", authResp)
	}

	// Replaying the previous connection's (clientNonce, clientProof) on a new connection must fail
	wsReplay, err := dialExtWS(t, addr, allowedExt)
	if err != nil {
		t.Fatalf("ws replay dial failed: %v", err)
	}
	var replayChallenge HubMessage
	if err := websocket.JSON.Receive(wsReplay, &replayChallenge); err != nil || replayChallenge.Type != "auth_challenge" {
		t.Fatalf("expected auth_challenge on replay conn, got %+v err=%v", replayChallenge, err)
	}
	_ = websocket.JSON.Send(wsReplay, ExtMessage{
		Type:        "auth",
		ProfileUID:  "prof-auth-ok",
		ClientNonce: nonce,
		AuthProof:   clientProof,
	})
	var replayResp HubMessage
	if err := websocket.JSON.Receive(wsReplay, &replayResp); err == nil && replayResp.Type == "auth_ok" {
		t.Fatalf("expected replayed authProof to be rejected, got %+v", replayResp)
	}
	_ = wsReplay.Close()

	if err := websocket.JSON.Send(ws, ExtMessage{
		Type:       "hello",
		ProfileUID: "prof-auth-ok",
		Workspace:  &wsDef,
	}); err != nil {
		t.Fatalf("send hello failed: %v", err)
	}
	var welcome HubMessage
	if err := websocket.JSON.Receive(ws, &welcome); err != nil {
		t.Fatalf("receive welcome failed: %v", err)
	}
	if welcome.Type != "welcome" || srv.OnlineCount() != 1 {
		t.Fatalf("expected welcome and onlineCount=1, got welcome=%+v count=%d", welcome, srv.OnlineCount())
	}
}

func TestRelayPairingSecurityHardening(t *testing.T) {
	const allowedExt = "chrome-extension://biinkenmgbklndlhpdmgjeohmjkljfmp"
	tokens := map[string]string{
		"prof-a": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		"prof-b": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
	}
	srv := NewServer(Callbacks{})
	srv.SetAuthConfig(AuthConfig{
		RequirePairing: true,
		AllowedOrigins: []string{allowedExt},
		LookupToken: func(uid string) (string, bool) {
			tok, ok := tokens[uid]
			return tok, ok
		},
		ValidateToken: func(cand string) bool {
			for _, tok := range tokens {
				if constantTimeEqual(tok, cand) {
					return true
				}
			}
			return false
		},
		OnPairApproved: func(uid, tok string) error {
			tokens[uid] = tok
			return nil
		},
	})
	addr, err := srv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("Start relay: %v", err)
	}
	defer srv.Stop(context.Background())

	// 1. Profile A authenticates with prof-a token, then tries to impersonate prof-b in hello -> must disconnect
	wsImp, err := dialExtWS(t, addr, allowedExt)
	if err != nil {
		t.Fatalf("dial wsImp: %v", err)
	}
	var ch HubMessage
	if err := websocket.JSON.Receive(wsImp, &ch); err != nil || ch.Type != "auth_challenge" {
		t.Fatalf("expected auth_challenge, got %+v err=%v", ch, err)
	}
	nonce := "11112222333344445555666677778888"
	proof := computeHMACProof(tokens["prof-a"], "ext-auth:"+ch.ServerNonce, nonce)
	if err := websocket.JSON.Send(wsImp, ExtMessage{
		Type:        "auth",
		ProfileUID:  "prof-a",
		ClientNonce: nonce,
		AuthProof:   proof,
	}); err != nil {
		t.Fatalf("send auth: %v", err)
	}
	var authOK HubMessage
	if err := websocket.JSON.Receive(wsImp, &authOK); err != nil || authOK.Type != "auth_ok" {
		t.Fatalf("expected auth_ok, got %+v err=%v", authOK, err)
	}
	wsDef := model.DefaultWorkspace()
	_ = websocket.JSON.Send(wsImp, ExtMessage{Type: "hello", ProfileUID: "prof-b", Workspace: &wsDef})
	var impResp HubMessage
	if err := websocket.JSON.Receive(wsImp, &impResp); err == nil {
		t.Fatalf("expected impersonating hello to close connection, got %+v", impResp)
	}
	_ = wsImp.Close()
	if srv.OnlineCount() != 0 {
		t.Fatalf("expected onlineCount=0 after impersonation attempt, got %d", srv.OnlineCount())
	}

	// 2. PairOpenWindow must NOT auto-overwrite an already-paired UID's token
	srv.SetPairOpenWindow(2 * time.Minute)
	wsRePair, err := dialExtWS(t, addr, allowedExt)
	if err != nil {
		t.Fatalf("dial wsRePair: %v", err)
	}
	defer wsRePair.Close()
	var ch2 HubMessage
	_ = websocket.JSON.Receive(wsRePair, &ch2)
	_ = websocket.JSON.Send(wsRePair, ExtMessage{Type: "pair_request", ProfileUID: "prof-a", Alias: "spoofed"})
	var pairResp HubMessage
	if err := websocket.JSON.Receive(wsRePair, &pairResp); err != nil {
		t.Fatalf("receive pairResp: %v", err)
	}
	if pairResp.Type != "pair_pending" {
		t.Fatalf("expected already-paired UID to require manual approval (pair_pending), got %+v", pairResp)
	}
	if tokens["prof-a"] != "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" {
		t.Fatalf("expected existing token for prof-a to remain unchanged")
	}
	// Pending pair snapshot must flag alreadyPaired=true, and re-opening PairOpenWindow must NOT auto-overwrite it
	pendingBefore := srv.PendingPairsSnapshot()
	if len(pendingBefore) != 1 || !pendingBefore[0].AlreadyPaired {
		t.Fatalf("expected prof-a pending pair to have AlreadyPaired=true, got %+v", pendingBefore)
	}
	srv.SetPairOpenWindow(2 * time.Minute)
	if tokens["prof-a"] != "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" {
		t.Fatalf("expected SetPairOpenWindow not to auto-overwrite already-paired pending entry")
	}
	if len(srv.PendingPairsSnapshot()) != 1 {
		t.Fatalf("expected already-paired pending entry to remain pending until explicit approval")
	}

	// 3. New unpaired UID still auto-approves during PairOpenWindow
	wsNew, err := dialExtWS(t, addr, allowedExt)
	if err != nil {
		t.Fatalf("dial wsNew: %v", err)
	}
	defer wsNew.Close()
	var ch3 HubMessage
	_ = websocket.JSON.Receive(wsNew, &ch3)
	_ = websocket.JSON.Send(wsNew, ExtMessage{Type: "pair_request", ProfileUID: "prof-new", Alias: "BrandNew"})
	var newResp HubMessage
	if err := websocket.JSON.Receive(wsNew, &newResp); err != nil || newResp.Type != "pair_approved" || len(newResp.Token) < 32 {
		t.Fatalf("expected new UID to auto-approve during PairOpenWindow, got %+v err=%v", newResp, err)
	}

	// 4. Repeated failed auth attempts exceed maxAuthAttempts and close connection
	wsBrute, err := dialExtWS(t, addr, allowedExt)
	if err != nil {
		t.Fatalf("dial wsBrute: %v", err)
	}
	defer wsBrute.Close()
	var ch4 HubMessage
	_ = websocket.JSON.Receive(wsBrute, &ch4)
	closed := false
	for i := 0; i <= maxAuthAttempts+1; i++ {
		_ = websocket.JSON.Send(wsBrute, ExtMessage{
			Type:        "auth",
			ProfileUID:  "prof-a",
			ClientNonce: "99998888777766665555444433332222",
			AuthProof:   "0000000000000000000000000000000000000000000000000000000000000000",
		})
		var resp HubMessage
		if err := websocket.JSON.Receive(wsBrute, &resp); err != nil {
			closed = true
			break
		}
	}
	if !closed {
		t.Fatalf("expected connection to close after exceeding maxAuthAttempts")
	}
}

func TestRelayUnauthInputValidationAndConnectionCap(t *testing.T) {
	const allowedExt = "chrome-extension://biinkenmgbklndlhpdmgjeohmjkljfmp"
	srv := NewServer(Callbacks{})
	srv.SetAuthConfig(AuthConfig{
		RequirePairing: true,
		AllowedOrigins: []string{allowedExt},
		LookupToken:    func(string) (string, bool) { return "", false },
	})
	addr, err := srv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("Start relay: %v", err)
	}
	defer srv.Stop(context.Background())

	// Oversized UID in pair_request must be rejected and closed
	wsBadUID, err := dialExtWS(t, addr, allowedExt)
	if err != nil {
		t.Fatalf("dial wsBadUID: %v", err)
	}
	var ch HubMessage
	_ = websocket.JSON.Receive(wsBadUID, &ch)
	_ = websocket.JSON.Send(wsBadUID, ExtMessage{
		Type:       "pair_request",
		ProfileUID: strings.Repeat("x", maxProfileUIDLen+10),
		Alias:      "bad",
	})
	var dummy HubMessage
	if err := websocket.JSON.Receive(wsBadUID, &dummy); err == nil {
		t.Fatalf("expected oversized UID pair_request to close connection, got %+v", dummy)
	}
	_ = wsBadUID.Close()

	// Control characters and oversized alias must be sanitized
	wsSan, err := dialExtWS(t, addr, allowedExt)
	if err != nil {
		t.Fatalf("dial wsSan: %v", err)
	}
	defer wsSan.Close()
	_ = websocket.JSON.Receive(wsSan, &ch)
	_ = websocket.JSON.Send(wsSan, ExtMessage{
		Type:       "pair_request",
		ProfileUID: "prof-clean-1",
		Alias:      "ok\x00\x1f" + strings.Repeat("A", maxAliasRunes+20),
	})
	var resp HubMessage
	if err := websocket.JSON.Receive(wsSan, &resp); err != nil || resp.Type != "pair_pending" {
		t.Fatalf("expected pair_pending, got %+v err=%v", resp, err)
	}
	pending := srv.PendingPairsSnapshot()
	if len(pending) != 1 {
		t.Fatalf("expected 1 pending pair, got %d", len(pending))
	}
	if len([]rune(pending[0].Alias)) > maxAliasRunes || strings.ContainsAny(pending[0].Alias, "\x00\x1f") {
		t.Fatalf("expected sanitized alias <= %d runes without control chars, got %q", maxAliasRunes, pending[0].Alias)
	}

	// Verify sanitizeProfileUID rejects control/whitespace characters
	if _, ok := sanitizeProfileUID("bad uid"); ok {
		t.Fatalf("expected whitespace UID to be rejected")
	}
	if _, ok := sanitizeProfileUID("bad\nuid"); ok {
		t.Fatalf("expected control-char UID to be rejected")
	}
}

func TestRelayPairRequestRateLimitAndSecurityHeaders(t *testing.T) {
	const allowedExt = "chrome-extension://biinkenmgbklndlhpdmgjeohmjkljfmp"
	srv := NewServer(Callbacks{})
	srv.SetAuthConfig(AuthConfig{
		RequirePairing: true,
		AllowedOrigins: []string{allowedExt},
		LookupToken:    func(string) (string, bool) { return "", false },
		ValidateToken:  func(string) bool { return false },
		OnPairApproved: func(string, string) error { return nil },
	})
	addr, err := srv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("start relay: %v", err)
	}
	defer srv.Stop(context.Background())

	resp, err := http.Get("http://" + addr + "/api/health")
	if err != nil {
		t.Fatalf("health GET: %v", err)
	}
	resp.Body.Close()
	if got := resp.Header.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("expected X-Content-Type-Options=nosniff, got %q", got)
	}
	if got := resp.Header.Get("Cache-Control"); got != "no-store" {
		t.Fatalf("expected Cache-Control=no-store, got %q", got)
	}

	ws, err := dialExtWS(t, addr, allowedExt)
	if err != nil {
		t.Fatalf("dial ws: %v", err)
	}
	defer ws.Close()
	var ch HubMessage
	if err := websocket.JSON.Receive(ws, &ch); err != nil {
		t.Fatalf("receive challenge: %v", err)
	}
	for i := 0; i < maxPairRequests; i++ {
		_ = websocket.JSON.Send(ws, ExtMessage{
			Type:       "pair_request",
			ProfileUID: "prof-spam-" + string(rune('0'+i)),
			Alias:      "Spam",
		})
		var ack HubMessage
		if err := websocket.JSON.Receive(ws, &ack); err != nil || ack.Type != "pair_pending" {
			t.Fatalf("pair_request %d expected pair_pending, got %+v err=%v", i, ack, err)
		}
	}
	_ = websocket.JSON.Send(ws, ExtMessage{
		Type:       "pair_request",
		ProfileUID: "prof-spam-over",
		Alias:      "Spam",
	})
	_ = ws.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
	var closedMsg HubMessage
	if err := websocket.JSON.Receive(ws, &closedMsg); err == nil {
		t.Fatalf("expected connection close after exceeding maxPairRequests, got %+v", closedMsg)
	}
}
