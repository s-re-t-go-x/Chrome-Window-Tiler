package relay

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"chrome-window-tiler-hub/internal/model"
	"golang.org/x/net/websocket"
)

const (
	defaultGracePeriod = 3 * time.Second
	pingInterval       = 20 * time.Second
	helloReadTimeout   = 5 * time.Second
	wsReadTimeout      = 65 * time.Second
	wsWriteTimeout     = 5 * time.Second
	wsMaxPayloadBytes  = 8 << 20
	maxProfiles        = 128
	maxPendingPairs    = 64
	maxUnauthConns     = 64
	maxAuthAttempts    = 5
	maxPairRequests    = 5
	maxProfileUIDLen   = 128
	maxAliasRunes      = 64
	pairPendingTimeout = 5 * time.Minute
)

type CommandResult struct {
	CommandID  string          `json:"commandId"`
	ProfileUID string          `json:"profileUid"`
	OK         bool            `json:"ok"`
	Data       json.RawMessage `json:"data,omitempty"`
	Error      string          `json:"error,omitempty"`
}

// ExtMessage represents messages sent from the Chrome extension over WebSocket.
type ExtMessage struct {
	Type               string                       `json:"type"` // hello | report | focus | ack | pong | bye
	ProfileUID         string                       `json:"profileUid,omitempty"`
	Workspace          *model.Workspace             `json:"workspace,omitempty"`
	Bindings           map[string]model.SlotBinding `json:"bindings,omitempty"`
	HubMeta            *model.HubMeta               `json:"hubMeta,omitempty"`
	LiveTabIDs         []int                        `json:"liveTabIds,omitempty"`
	WindowCount        int                          `json:"windowCount,omitempty"`
	ActiveWindowBounds *model.Rect                  `json:"activeWindowBounds,omitempty"`
	LastFocusedAt      int64                        `json:"lastFocusedAt,omitempty"`
	Displays           []model.DisplayInfo          `json:"displays,omitempty"`
	CommandID          string                       `json:"commandId,omitempty"`
	OK                 bool                         `json:"ok,omitempty"`
	Data               json.RawMessage              `json:"data,omitempty"`
	Error              string                       `json:"error,omitempty"`
	TS                 int64                        `json:"ts,omitempty"`
	Reason             string                       `json:"reason,omitempty"`
	Alias              string                       `json:"alias,omitempty"`
	ClientNonce        string                       `json:"clientNonce,omitempty"`
	AuthProof          string                       `json:"authProof,omitempty"`
}

// HubMessage represents messages pushed from the Hub to the Chrome extension over WebSocket.
type HubMessage struct {
	Type        string `json:"type"` // auth_challenge | auth_ok | auth_required | pair_pending | pair_approved | pair_rejected | welcome | ping | command
	ConnID      int64  `json:"connId,omitempty"`
	Alias       string `json:"alias,omitempty"`
	Color       string `json:"color,omitempty"`
	TS          int64  `json:"ts,omitempty"`
	CommandID   string `json:"commandId,omitempty"`
	CommandType string `json:"commandType,omitempty"`
	Payload     any    `json:"payload,omitempty"`
	ServerNonce string `json:"serverNonce,omitempty"`
	ServerProof string `json:"serverProof,omitempty"`
	Token       string `json:"token,omitempty"`
	Reason      string `json:"reason,omitempty"`
}

// AuthConfig enforces mutual HMAC authentication, Hub-approved pairing, and strict Origin allowlisting.
type AuthConfig struct {
	RequirePairing bool
	AllowedOrigins []string
	LookupToken    func(uid string) (string, bool)
	ValidateToken  func(token string) bool
	OnPairApproved func(uid, token string) error
}

type pendingPairConn struct {
	uid           string
	alias         string
	requestedAt   int64
	alreadyPaired bool
	conn          *clientConn
}

type clientConn struct {
	id          int64
	uid         string
	ws          *websocket.Conn
	outCh       chan HubMessage
	done        chan struct{}
	closeOnce   sync.Once
	byeReceived atomic.Bool
}

func (c *clientConn) close() {
	c.closeOnce.Do(func() {
		close(c.done)
		_ = c.ws.Close()
	})
}

func (c *clientConn) enqueue(msg HubMessage) bool {
	select {
	case <-c.done:
		return false
	case c.outCh <- msg:
		return true
	default:
		return false
	}
}

func (c *clientConn) writePump() {
	ticker := time.NewTicker(pingInterval)
	defer ticker.Stop()

	sendMsg := func(msg HubMessage) error {
		_ = c.ws.SetWriteDeadline(time.Now().Add(wsWriteTimeout))
		return websocket.JSON.Send(c.ws, msg)
	}

	for {
		select {
		case <-c.done:
			return
		case msg := <-c.outCh:
			if err := sendMsg(msg); err != nil {
				c.close()
				return
			}
		case <-ticker.C:
			if err := sendMsg(HubMessage{Type: "ping", TS: time.Now().UnixMilli()}); err != nil {
				c.close()
				return
			}
		}
	}
}

type pendingEntry struct {
	connID int64
	ch     chan CommandResult
}

type Callbacks struct {
	OnStateChanged func()
	OnFocusChanged func(boundsChanged bool)
	OnShowWindow   func()
}

// Server keeps strictly live in-memory profile sessions over WebSocket (zero disk persistence).
type Server struct {
	callbacks      Callbacks
	gracePeriod    time.Duration
	requirePairing bool
	allowedOrigins map[string]bool
	lookupToken    func(uid string) (string, bool)
	validateToken  func(token string) bool
	onPairApproved func(uid, token string) error

	mu             sync.RWMutex
	clients        map[string]*clientConn
	profiles       map[string]*model.LiveProfile
	pendingPairs   map[string]*pendingPairConn
	pairOpenUntil  int64
	pairOpenTimer  *time.Timer
	chromeDisplays []model.DisplayInfo
	uidSlots       map[string]int
	graceTimers    map[string]*time.Timer
	pending        map[string]pendingEntry
	events         []model.RelayEvent
	seq            atomic.Int64
	unauthConns    atomic.Int64

	ln   net.Listener
	srv  *http.Server
	addr string
}

func NewServer(cb Callbacks) *Server {
	return &Server{
		callbacks:   cb,
		gracePeriod: defaultGracePeriod,
		clients:      make(map[string]*clientConn),
		profiles:     make(map[string]*model.LiveProfile),
		pendingPairs: make(map[string]*pendingPairConn),
		uidSlots:     make(map[string]int),
		graceTimers: make(map[string]*time.Timer),
		pending:     make(map[string]pendingEntry),
	}
}

func (s *Server) SetGracePeriod(d time.Duration) {
	s.mu.Lock()
	s.gracePeriod = d
	s.mu.Unlock()
}

func (s *Server) SetAuthConfig(cfg AuthConfig) {
	s.mu.Lock()
	s.requirePairing = cfg.RequirePairing
	s.lookupToken = cfg.LookupToken
	s.validateToken = cfg.ValidateToken
	s.onPairApproved = cfg.OnPairApproved
	if len(cfg.AllowedOrigins) > 0 {
		s.allowedOrigins = make(map[string]bool, len(cfg.AllowedOrigins))
		for _, o := range cfg.AllowedOrigins {
			if trimmed := strings.TrimSpace(o); trimmed != "" {
				s.allowedOrigins[trimmed] = true
			}
		}
	} else {
		s.allowedOrigins = nil
	}
	s.mu.Unlock()
}

func generateRandomHex(byteLen int) (string, error) {
	b := make([]byte, byteLen)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func (s *Server) PendingPairsSnapshot() []model.PendingPair {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.pendingPairs) == 0 {
		return nil
	}
	out := make([]model.PendingPair, 0, len(s.pendingPairs))
	for _, item := range s.pendingPairs {
		out = append(out, model.PendingPair{
			UID:           item.uid,
			Alias:         item.alias,
			RequestedAt:   item.requestedAt,
			AlreadyPaired: item.alreadyPaired,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].RequestedAt != out[j].RequestedAt {
			return out[i].RequestedAt < out[j].RequestedAt
		}
		return out[i].UID < out[j].UID
	})
	return out
}

func (s *Server) PairOpenUntil() int64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.pairOpenUntil <= time.Now().UnixMilli() {
		return 0
	}
	return s.pairOpenUntil
}

func (s *Server) SetPairOpenWindow(d time.Duration) int64 {
	s.mu.Lock()
	if s.pairOpenTimer != nil {
		s.pairOpenTimer.Stop()
		s.pairOpenTimer = nil
	}
	var until int64
	if d > 0 {
		until = time.Now().Add(d).UnixMilli()
		s.pairOpenUntil = until
		s.pairOpenTimer = time.AfterFunc(d+100*time.Millisecond, func() {
			s.mu.Lock()
			if s.pairOpenUntil <= time.Now().UnixMilli() {
				s.pairOpenUntil = 0
			}
			s.pairOpenTimer = nil
			s.mu.Unlock()
			s.notifyChanged()
		})
	} else {
		s.pairOpenUntil = 0
	}
	s.mu.Unlock()

	if d > 0 {
		_, _ = s.ApproveNewPendingPairs()
	}
	s.notifyChanged()
	return until
}

func (s *Server) issuePairToken(uid string) (string, error) {
	tok, err := generateRandomHex(32)
	if err != nil {
		return "", err
	}
	s.mu.RLock()
	onApprove := s.onPairApproved
	s.mu.RUnlock()
	if onApprove != nil {
		if err := onApprove(uid, tok); err != nil {
			return "", err
		}
	}
	return tok, nil
}

func (s *Server) ApproveNewPendingPairs() (int, error) {
	s.mu.Lock()
	entries := make([]*pendingPairConn, 0, len(s.pendingPairs))
	for uid, entry := range s.pendingPairs {
		if entry != nil && !entry.alreadyPaired {
			entries = append(entries, entry)
			delete(s.pendingPairs, uid)
		}
	}
	s.mu.Unlock()

	count := 0
	var firstErr error
	for _, entry := range entries {
		tok, err := s.issuePairToken(entry.uid)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		entry.conn.enqueue(HubMessage{
			Type:  "pair_approved",
			Token: tok,
		})
		count++
	}
	if len(entries) > 0 {
		s.notifyChanged()
	}
	return count, firstErr
}

func (s *Server) ResetPairedSessions() {
	s.mu.Lock()
	if s.pairOpenTimer != nil {
		s.pairOpenTimer.Stop()
		s.pairOpenTimer = nil
	}
	s.pairOpenUntil = 0
	for uid, t := range s.graceTimers {
		t.Stop()
		delete(s.graceTimers, uid)
	}
	conns := make([]*clientConn, 0, len(s.clients)+len(s.pendingPairs))
	for uid, c := range s.clients {
		conns = append(conns, c)
		s.failPendingForConnLocked(c.id, "已清空所有已配对凭据")
		delete(s.clients, uid)
	}
	for uid, pending := range s.pendingPairs {
		if pending != nil && pending.conn != nil {
			conns = append(conns, pending.conn)
		}
		delete(s.pendingPairs, uid)
	}
	s.profiles = make(map[string]*model.LiveProfile)
	s.chromeDisplays = nil
	s.mu.Unlock()

	for _, c := range conns {
		c.close()
	}
	s.notifyChanged()
}

func (s *Server) ApproveAllPendingPairs() (int, error) {
	s.mu.Lock()
	entries := make([]*pendingPairConn, 0, len(s.pendingPairs))
	for _, entry := range s.pendingPairs {
		entries = append(entries, entry)
	}
	s.pendingPairs = make(map[string]*pendingPairConn)
	s.mu.Unlock()

	count := 0
	var firstErr error
	for _, entry := range entries {
		tok, err := s.issuePairToken(entry.uid)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		entry.conn.enqueue(HubMessage{
			Type:  "pair_approved",
			Token: tok,
		})
		count++
	}
	if len(entries) > 0 {
		s.notifyChanged()
	}
	return count, firstErr
}

func (s *Server) RejectAllPendingPairs() int {
	s.mu.Lock()
	entries := make([]*pendingPairConn, 0, len(s.pendingPairs))
	for _, entry := range s.pendingPairs {
		entries = append(entries, entry)
	}
	s.pendingPairs = make(map[string]*pendingPairConn)
	s.mu.Unlock()

	for _, entry := range entries {
		entry.conn.enqueue(HubMessage{Type: "pair_rejected"})
		go func(c *clientConn) {
			time.Sleep(80 * time.Millisecond)
			c.close()
		}(entry.conn)
	}
	if len(entries) > 0 {
		s.notifyChanged()
	}
	return len(entries)
}

func computeHMACProof(token, label, nonce string) string {
	mac := hmac.New(sha256.New, []byte(token))
	mac.Write([]byte(label))
	mac.Write([]byte(":"))
	mac.Write([]byte(nonce))
	return hex.EncodeToString(mac.Sum(nil))
}

func constantTimeEqual(a, b string) bool {
	return len(a) == len(b) && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func (s *Server) Start(listenAddr string) (string, error) {
	ln, err := net.Listen("tcp", listenAddr)
	if err != nil {
		return "", err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.Handle("GET /api/ext/ws", websocket.Server{
		Handshake: s.wsHandshake,
		Handler:   s.handleWS,
	})
	mux.HandleFunc("POST /api/actions/show-window", s.handleShowWindow)

	s.ln = ln
	s.addr = ln.Addr().String()
	s.srv = &http.Server{
		Handler:           s.withCORS(mux),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 16,
	}

	go func() {
		_ = s.srv.Serve(ln)
	}()
	return s.addr, nil
}

func (s *Server) Stop(ctx context.Context) error {
	s.mu.Lock()
	if s.pairOpenTimer != nil {
		s.pairOpenTimer.Stop()
		s.pairOpenTimer = nil
	}
	s.pairOpenUntil = 0
	for uid, t := range s.graceTimers {
		t.Stop()
		delete(s.graceTimers, uid)
	}
	conns := make([]*clientConn, 0, len(s.clients)+len(s.pendingPairs))
	for uid, c := range s.clients {
		conns = append(conns, c)
		s.failPendingForConnLocked(c.id, "总控台正在关闭")
		delete(s.clients, uid)
	}
	for uid, pending := range s.pendingPairs {
		if pending != nil && pending.conn != nil {
			conns = append(conns, pending.conn)
		}
		delete(s.pendingPairs, uid)
	}
	s.mu.Unlock()

	for _, c := range conns {
		c.close()
	}

	if s.srv == nil {
		return nil
	}
	return s.srv.Shutdown(ctx)
}

func (s *Server) ProfilesSnapshot() []model.LiveProfile {
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make([]model.LiveProfile, 0, len(s.profiles))
	for _, p := range s.profiles {
		out = append(out, cloneLiveProfile(*p))
	}
	return out
}

func (s *Server) GetProfile(uid string) (model.LiveProfile, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	p, ok := s.profiles[uid]
	if !ok {
		return model.LiveProfile{}, false
	}
	return cloneLiveProfile(*p), true
}

func (s *Server) OnlineCount() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.profiles)
}

func (s *Server) DisplaysSnapshot() []model.DisplayInfo {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.chromeDisplays) == 0 {
		return nil
	}
	out := make([]model.DisplayInfo, len(s.chromeDisplays))
	copy(out, s.chromeDisplays)
	return out
}

func (s *Server) SetProfilePaused(uid string, paused bool) bool {
	s.mu.Lock()
	p, ok := s.profiles[uid]
	if ok {
		p.Paused = paused
	}
	s.mu.Unlock()
	if ok {
		s.notifyChanged()
	}
	return ok
}

func (s *Server) UpdateProfileLocal(uid string, fn func(*model.LiveProfile)) bool {
	s.mu.Lock()
	p, ok := s.profiles[uid]
	if ok {
		fn(p)
	}
	s.mu.Unlock()
	if ok {
		s.notifyChanged()
	}
	return ok
}

func (s *Server) SendCommand(ctx context.Context, profileUID, cmdType string, payload any) (CommandResult, error) {
	cmdID := fmt.Sprintf("cmd-%d", s.seq.Add(1))
	ch := make(chan CommandResult, 1)

	s.mu.Lock()
	client, ok := s.clients[profileUID]
	if !ok {
		s.mu.Unlock()
		return CommandResult{}, fmt.Errorf("Profile %s 当前不在线", profileUID)
	}
	s.pending[cmdID] = pendingEntry{connID: client.id, ch: ch}
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		delete(s.pending, cmdID)
		s.mu.Unlock()
	}()

	msg := HubMessage{
		Type:        "command",
		CommandID:   cmdID,
		CommandType: cmdType,
		Payload:     payload,
	}

	select {
	case client.outCh <- msg:
	case <-client.done:
		return CommandResult{}, fmt.Errorf("Profile %s 连接已断开", profileUID)
	case <-ctx.Done():
		return CommandResult{}, ctx.Err()
	}

	select {
	case res := <-ch:
		return res, nil
	case <-client.done:
		select {
		case res := <-ch:
			return res, nil
		default:
			return CommandResult{}, fmt.Errorf("Profile %s 连接已断开", profileUID)
		}
	case <-ctx.Done():
		s.mu.Lock()
		s.recordEventLocked("cmd_timeout", profileUID, client.id, fmt.Sprintf("%s: %v", cmdType, ctx.Err()))
		s.mu.Unlock()
		return CommandResult{}, ctx.Err()
	}
}

func (s *Server) failPendingForConnLocked(connID int64, reason string) {
	for cmdID, entry := range s.pending {
		if entry.connID != connID {
			continue
		}
		select {
		case entry.ch <- CommandResult{CommandID: cmdID, OK: false, Error: reason}:
		default:
		}
		delete(s.pending, cmdID)
	}
}

const maxRelayEvents = 80

func (s *Server) recordEventLocked(kind, uid string, connID int64, detail string) {
	s.events = append(s.events, model.RelayEvent{
		TS:         time.Now().UnixMilli(),
		Kind:       kind,
		ProfileUID: uid,
		ConnID:     connID,
		Detail:     detail,
	})
	if len(s.events) > maxRelayEvents {
		s.events = append([]model.RelayEvent(nil), s.events[len(s.events)-maxRelayEvents:]...)
	}
}

func (s *Server) RecentEvents() []model.RelayEvent {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.events) == 0 {
		return []model.RelayEvent{}
	}
	out := make([]model.RelayEvent, len(s.events))
	copy(out, s.events)
	return out
}

func (s *Server) slotForUIDLocked(uid string) int {
	if slot, exists := s.uidSlots[uid]; exists {
		return slot
	}
	slot := len(s.uidSlots)
	s.uidSlots[uid] = slot
	return slot
}

func (s *Server) notifyChanged() {
	if s.callbacks.OnStateChanged != nil {
		s.callbacks.OnStateChanged()
	}
}

func isAllowedOrigin(origin string) bool {
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	return u.Scheme == "chrome-extension" && u.Host != "" && !strings.ContainsAny(u.Host, "/\\@")
}

func (s *Server) isOriginPermitted(origin string) bool {
	s.mu.RLock()
	allowlist := s.allowedOrigins
	s.mu.RUnlock()

	if len(allowlist) > 0 {
		if origin == "" {
			return false
		}
		return allowlist[origin]
	}
	return isAllowedOrigin(origin)
}

func isAllowedLoopbackHost(hostHeader string) bool {
	h := strings.TrimSpace(hostHeader)
	if h == "" {
		return false
	}
	host, _, err := net.SplitHostPort(h)
	if err != nil {
		host = strings.Trim(h, "[]")
	}
	host = strings.ToLower(host)
	return host == "127.0.0.1" || host == "localhost" || host == "::1"
}

func (s *Server) withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		if !isAllowedLoopbackHost(r.Host) {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		origin := r.Header.Get("Origin")
		if origin != "" {
			if !s.isOriginPermitted(origin) {
				http.Error(w, "forbidden origin", http.StatusForbidden)
				return
			}
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, X-Hub-Token")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) wsHandshake(_ *websocket.Config, r *http.Request) error {
	origin := r.Header.Get("Origin")
	if !s.isOriginPermitted(origin) {
		return fmt.Errorf("forbidden origin: %s", origin)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	source := "system"
	if len(s.DisplaysSnapshot()) > 0 {
		source = "chrome"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"onlineCount":   s.OnlineCount(),
		"displaySource": source,
	})
}

func (s *Server) handleShowWindow(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if !s.isOriginPermitted(r.Header.Get("Origin")) {
		http.Error(w, "forbidden origin", http.StatusForbidden)
		return
	}
	s.mu.RLock()
	requirePairing := s.requirePairing
	validateToken := s.validateToken
	s.mu.RUnlock()
	reqTok := strings.TrimSpace(r.Header.Get("X-Hub-Token"))
	if requirePairing {
		if reqTok == "" || validateToken == nil || !validateToken(reqTok) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
	}
	if s.callbacks.OnShowWindow != nil {
		s.callbacks.OnShowWindow()
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func sanitizeProfileUID(raw string) (string, bool) {
	u := strings.TrimSpace(raw)
	if u == "" || len(u) > maxProfileUIDLen {
		return "", false
	}
	for _, r := range u {
		if r <= 0x20 || r == 0x7f {
			return "", false
		}
	}
	return u, true
}

func sanitizeAlias(raw string) string {
	var b strings.Builder
	runes := 0
	for _, r := range strings.TrimSpace(raw) {
		if r < 0x20 || r == 0x7f {
			continue
		}
		if runes >= maxAliasRunes {
			break
		}
		b.WriteRune(r)
		runes++
	}
	return strings.TrimSpace(b.String())
}

func (s *Server) handleWS(ws *websocket.Conn) {
	s.mu.RLock()
	requirePairing := s.requirePairing
	lookupToken := s.lookupToken
	s.mu.RUnlock()

	authenticated := !requirePairing
	countedUnauth := false
	if !authenticated {
		if s.unauthConns.Add(1) > maxUnauthConns {
			s.unauthConns.Add(-1)
			_ = ws.Close()
			return
		}
		countedUnauth = true
	}

	ws.MaxPayloadBytes = wsMaxPayloadBytes
	connID := s.seq.Add(1)
	conn := &clientConn{
		id:    connID,
		ws:    ws,
		outCh: make(chan HubMessage, 32),
		done:  make(chan struct{}),
	}
	go conn.writePump()

	var (
		uid              string
		authenticatedUID string
		pendingPairUID   string
		serverNonce      string
		authAttempts     int
		pairRequests     int
		greeted          bool
		pairDeadlineSet  bool
	)

	defer func() {
		if countedUnauth {
			s.unauthConns.Add(-1)
			countedUnauth = false
		}
		conn.close()
		if pendingPairUID != "" {
			var removedPending bool
			s.mu.Lock()
			if cur, exists := s.pendingPairs[pendingPairUID]; exists && cur.conn.id == connID {
				delete(s.pendingPairs, pendingPairUID)
				removedPending = true
			}
			s.mu.Unlock()
			if removedPending {
				s.notifyChanged()
			}
		}
		if !greeted || uid == "" {
			return
		}

		var notifyImmediate bool
		s.mu.Lock()
		s.failPendingForConnLocked(connID, "Profile 连接已断开")
		if cur, exists := s.clients[uid]; exists && cur.id == connID {
			delete(s.clients, uid)
			if conn.byeReceived.Load() || s.gracePeriod <= 0 {
				delete(s.profiles, uid)
				if len(s.profiles) == 0 {
					s.chromeDisplays = nil
				}
				notifyImmediate = true
				log.Printf("[relay] bye disconnect uid=%s conn=%d", uid, connID)
				s.recordEventLocked("bye_disconnect", uid, connID, "")
			} else {
				grace := s.gracePeriod
				if prevTimer, ok := s.graceTimers[uid]; ok {
					prevTimer.Stop()
				}
				log.Printf("[relay] drop uid=%s conn=%d, starting %s grace", uid, connID, grace)
				s.recordEventLocked("drop_grace_start", uid, connID, grace.String())
				s.graceTimers[uid] = time.AfterFunc(grace, func() {
					var expired bool
					s.mu.Lock()
					delete(s.graceTimers, uid)
					if _, reconnected := s.clients[uid]; !reconnected {
						if _, hadProfile := s.profiles[uid]; hadProfile {
							delete(s.profiles, uid)
							if len(s.profiles) == 0 {
								s.chromeDisplays = nil
							}
							expired = true
						}
					}
					s.mu.Unlock()
					if expired {
						log.Printf("[relay] grace expired uid=%s", uid)
						s.mu.Lock()
						s.recordEventLocked("grace_expired", uid, connID, "")
						s.mu.Unlock()
						s.notifyChanged()
					}
				})
			}
		}
		s.mu.Unlock()

		if notifyImmediate {
			s.notifyChanged()
		}
	}()

	if !authenticated {
		challengeBytes := make([]byte, 16)
		if _, err := rand.Read(challengeBytes); err != nil {
			return
		}
		serverNonce = hex.EncodeToString(challengeBytes)
		conn.enqueue(HubMessage{
			Type:        "auth_challenge",
			ServerNonce: serverNonce,
		})
	}

	authDeadline := time.Now().Add(helloReadTimeout)
	_ = ws.SetReadDeadline(authDeadline)

	for {
		var msg ExtMessage
		if err := websocket.JSON.Receive(ws, &msg); err != nil {
			return
		}

		if !authenticated {
			// Keep absolute pre-auth deadline so unauthenticated clients cannot extend lifetime via pong/noise.
			_ = ws.SetReadDeadline(authDeadline)
			if msg.Type == "pong" {
				continue
			}
			if msg.Type == "pair_request" && requirePairing {
				pairRequests++
				if pairRequests > maxPairRequests {
					return
				}
				reqUID, validUID := sanitizeProfileUID(msg.ProfileUID)
				if !validUID {
					return
				}
				reqAlias := sanitizeAlias(msg.Alias)
				if reqAlias == "" {
					short := reqUID
					if len(short) > 6 {
						short = short[len(short)-6:]
					}
					reqAlias = "新浏览器-" + short
				}
				alreadyPaired := false
				if lookupToken != nil {
					if existingTok, ok := lookupToken(reqUID); ok && existingTok != "" {
						alreadyPaired = true
					}
				}
				if s.PairOpenUntil() > 0 && !alreadyPaired {
					tok, err := s.issuePairToken(reqUID)
					if err != nil {
						return
					}
					conn.enqueue(HubMessage{
						Type:  "pair_approved",
						Token: tok,
					})
					continue
				}
				s.mu.Lock()
				if pendingPairUID != "" && pendingPairUID != reqUID {
					if oldEntry, exists := s.pendingPairs[pendingPairUID]; exists && oldEntry.conn.id == connID {
						delete(s.pendingPairs, pendingPairUID)
					}
				}
				if _, exists := s.pendingPairs[reqUID]; !exists && len(s.pendingPairs) >= maxPendingPairs {
					s.mu.Unlock()
					return
				}
				if prev, exists := s.pendingPairs[reqUID]; exists && prev.conn.id != connID {
					prev.conn.close()
				}
				s.pendingPairs[reqUID] = &pendingPairConn{
					uid:           reqUID,
					alias:         reqAlias,
					requestedAt:   time.Now().UnixMilli(),
					alreadyPaired: alreadyPaired,
					conn:          conn,
				}
				s.mu.Unlock()
				pendingPairUID = reqUID
				if !pairDeadlineSet {
					authDeadline = time.Now().Add(pairPendingTimeout)
					_ = ws.SetReadDeadline(authDeadline)
					pairDeadlineSet = true
				}
				conn.enqueue(HubMessage{Type: "pair_pending"})
				s.notifyChanged()
				continue
			}

			nonce := strings.TrimSpace(msg.ClientNonce)
			if msg.Type != "auth" || len(nonce) < 16 || len(nonce) > 128 {
				return
			}
			authAttempts++
			if authAttempts > maxAuthAttempts {
				return
			}
			reqUID, validUID := sanitizeProfileUID(msg.ProfileUID)
			if !validUID || lookupToken == nil {
				conn.enqueue(HubMessage{Type: "auth_required", Reason: "pairing_required"})
				continue
			}
			expectedToken, ok := lookupToken(reqUID)
			if !ok || expectedToken == "" {
				conn.enqueue(HubMessage{Type: "auth_required", Reason: "pairing_required"})
				continue
			}
			expectedProof := computeHMACProof(expectedToken, "ext-auth:"+serverNonce, nonce)
			if !constantTimeEqual(strings.TrimSpace(msg.AuthProof), expectedProof) {
				conn.enqueue(HubMessage{Type: "auth_required", Reason: "invalid_token"})
				continue
			}
			boundUID := reqUID
			authenticated = true
			authenticatedUID = boundUID
			if countedUnauth {
				s.unauthConns.Add(-1)
				countedUnauth = false
			}
			_ = ws.SetReadDeadline(time.Now().Add(wsReadTimeout))
			if pendingPairUID != "" {
				s.mu.Lock()
				if cur, exists := s.pendingPairs[pendingPairUID]; exists && cur.conn.id == connID {
					delete(s.pendingPairs, pendingPairUID)
				}
				s.mu.Unlock()
				pendingPairUID = ""
			}
			conn.enqueue(HubMessage{
				Type:        "auth_ok",
				ServerProof: computeHMACProof(expectedToken, "hub-auth:"+serverNonce, nonce),
			})
			continue
		}

		_ = ws.SetReadDeadline(time.Now().Add(wsReadTimeout))

		if !greeted {
			helloUID, validUID := sanitizeProfileUID(msg.ProfileUID)
			if msg.Type != "hello" || !validUID {
				return
			}
			uid = helloUID
			if authenticatedUID != "" && uid != authenticatedUID {
				return
			}
			conn.uid = uid
			greeted = true

			s.mu.Lock()
			if _, exists := s.profiles[uid]; !exists && len(s.profiles) >= maxProfiles {
				s.mu.Unlock()
				return
			}
			recoveredFromGrace := false
			if t, ok := s.graceTimers[uid]; ok {
				t.Stop()
				delete(s.graceTimers, uid)
				recoveredFromGrace = true
			}
			if prev, exists := s.clients[uid]; exists {
				s.failPendingForConnLocked(prev.id, "连接已被新会话替换")
				prev.close()
				log.Printf("[relay] replaced uid=%s oldConn=%d newConn=%d", uid, prev.id, connID)
				s.recordEventLocked("replaced", uid, connID, fmt.Sprintf("oldConn=%d", prev.id))
			} else if recoveredFromGrace {
				log.Printf("[relay] grace recovered uid=%s conn=%d", uid, connID)
				s.recordEventLocked("grace_recovered", uid, connID, "")
			} else {
				log.Printf("[relay] hello uid=%s conn=%d displays=%d", uid, connID, len(msg.Displays))
				s.recordEventLocked("hello", uid, connID, fmt.Sprintf("displays=%d", len(msg.Displays)))
			}
			s.clients[uid] = conn

			slot := s.slotForUIDLocked(uid)
			p, exists := s.profiles[uid]
			if !exists {
				p = &model.LiveProfile{
					UID:         uid,
					Alias:       fmt.Sprintf("号%d", slot+1),
					Color:       model.PaletteColor(slot),
					ConnectedAt: time.Now().UnixMilli(),
					Workspace:   model.DefaultWorkspace(),
					Bindings:    map[string]model.SlotBinding{},
					HubMeta:     model.HubMeta{},
				}
				s.profiles[uid] = p
			}
			applySnapshotToProfile(p, slot, msg)
			if len(msg.Displays) > 0 {
				s.chromeDisplays = cloneDisplays(msg.Displays)
			}
			welcome := HubMessage{
				Type:   "welcome",
				ConnID: connID,
				Alias:  p.Alias,
				Color:  p.Color,
			}
			s.mu.Unlock()

			conn.enqueue(welcome)
			s.notifyChanged()
			continue
		}

		switch msg.Type {
		case "report":
			var changed bool
			s.mu.Lock()
			cur := s.clients[uid]
			p, exists := s.profiles[uid]
			if cur != nil && cur.id == connID && exists {
				slot := s.slotForUIDLocked(uid)
				before := profileStateDigest(*p)
				applySnapshotToProfile(p, slot, msg)
				after := profileStateDigest(*p)
				changed = !bytes.Equal(before, after)
				if len(msg.Displays) > 0 && !displaysEqual(s.chromeDisplays, msg.Displays) {
					s.chromeDisplays = cloneDisplays(msg.Displays)
					changed = true
				}
			}
			s.mu.Unlock()
			if changed {
				s.notifyChanged()
			}

		case "focus":
			var (
				valid         bool
				boundsChanged bool
			)
			s.mu.Lock()
			cur := s.clients[uid]
			p, exists := s.profiles[uid]
			if cur != nil && cur.id == connID && exists {
				valid = true
				boundsChanged = !rectPtrEqual(p.ActiveWindowBounds, msg.ActiveWindowBounds)
				p.ActiveWindowBounds = cloneRectPtr(msg.ActiveWindowBounds)
				p.LastFocusedAt = msg.LastFocusedAt
			}
			s.mu.Unlock()
			if valid && s.callbacks.OnFocusChanged != nil {
				s.callbacks.OnFocusChanged(boundsChanged)
			}

		case "ack":
			if msg.CommandID == "" {
				continue
			}
			s.mu.RLock()
			entry, ok := s.pending[msg.CommandID]
			s.mu.RUnlock()
			if ok && entry.connID == connID {
				res := CommandResult{
					CommandID:  msg.CommandID,
					ProfileUID: uid,
					OK:         msg.OK,
					Data:       msg.Data,
					Error:      msg.Error,
				}
				select {
				case entry.ch <- res:
				default:
				}
			}

		case "pong":
			// Keepalive acknowledged

		case "bye":
			conn.byeReceived.Store(true)
			return
		}
	}
}

func applySnapshotToProfile(p *model.LiveProfile, slot int, msg ExtMessage) {
	if msg.Workspace != nil {
		p.Workspace = model.NormalizeWorkspace(*msg.Workspace)
	}
	if msg.Bindings != nil {
		p.Bindings = msg.Bindings
	} else if p.Bindings == nil {
		p.Bindings = map[string]model.SlotBinding{}
	}
	if msg.HubMeta != nil {
		p.HubMeta = *msg.HubMeta
	}
	if alias := sanitizeAlias(p.HubMeta.Alias); alias != "" {
		p.Alias = alias
		p.HubMeta.Alias = alias
	} else {
		p.Alias = fmt.Sprintf("号%d", slot+1)
	}
	p.Color = model.PaletteColor(slot)
	if msg.LiveTabIDs != nil {
		p.LiveTabIDs = msg.LiveTabIDs
	} else if p.LiveTabIDs == nil {
		p.LiveTabIDs = []int{}
	}
	p.WindowCount = msg.WindowCount
	p.ActiveWindowBounds = cloneRectPtr(msg.ActiveWindowBounds)
	if msg.LastFocusedAt > 0 {
		p.LastFocusedAt = msg.LastFocusedAt
	}
}

func profileStateDigest(p model.LiveProfile) []byte {
	type digest struct {
		Alias              string                       `json:"alias"`
		Workspace          model.Workspace              `json:"workspace"`
		Bindings           map[string]model.SlotBinding `json:"bindings"`
		HubMeta            model.HubMeta                `json:"hubMeta"`
		LiveTabIDs         []int                        `json:"liveTabIds"`
		WindowCount        int                          `json:"windowCount"`
		ActiveWindowBounds *model.Rect                  `json:"activeWindowBounds,omitempty"`
	}
	b, _ := json.Marshal(digest{
		Alias:              p.Alias,
		Workspace:          p.Workspace,
		Bindings:           p.Bindings,
		HubMeta:            p.HubMeta,
		LiveTabIDs:         p.LiveTabIDs,
		WindowCount:        p.WindowCount,
		ActiveWindowBounds: p.ActiveWindowBounds,
	})
	return b
}

func rectPtrEqual(a, b *model.Rect) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Left == b.Left && a.Top == b.Top && a.Width == b.Width && a.Height == b.Height
}

func cloneRectPtr(in *model.Rect) *model.Rect {
	if in == nil {
		return nil
	}
	cp := *in
	return &cp
}

func cloneDisplays(in []model.DisplayInfo) []model.DisplayInfo {
	if len(in) == 0 {
		return nil
	}
	out := make([]model.DisplayInfo, len(in))
	copy(out, in)
	return out
}

func displaysEqual(a, b []model.DisplayInfo) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func cloneLiveProfile(in model.LiveProfile) model.LiveProfile {
	b, _ := json.Marshal(in)
	var out model.LiveProfile
	_ = json.Unmarshal(b, &out)
	return out
}
