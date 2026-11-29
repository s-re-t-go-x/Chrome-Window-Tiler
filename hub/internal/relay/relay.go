package relay

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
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
}

// HubMessage represents messages pushed from the Hub to the Chrome extension over WebSocket.
type HubMessage struct {
	Type        string `json:"type"` // welcome | ping | command
	ConnID      int64  `json:"connId,omitempty"`
	Alias       string `json:"alias,omitempty"`
	Color       string `json:"color,omitempty"`
	TS          int64  `json:"ts,omitempty"`
	CommandID   string `json:"commandId,omitempty"`
	CommandType string `json:"commandType,omitempty"`
	Payload     any    `json:"payload,omitempty"`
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
	callbacks   Callbacks
	gracePeriod time.Duration

	mu             sync.RWMutex
	clients        map[string]*clientConn
	profiles       map[string]*model.LiveProfile
	chromeDisplays []model.DisplayInfo
	uidSlots       map[string]int
	graceTimers    map[string]*time.Timer
	pending        map[string]pendingEntry
	seq            atomic.Int64

	ln   net.Listener
	srv  *http.Server
	addr string
}

func NewServer(cb Callbacks) *Server {
	return &Server{
		callbacks:   cb,
		gracePeriod: defaultGracePeriod,
		clients:     make(map[string]*clientConn),
		profiles:    make(map[string]*model.LiveProfile),
		uidSlots:    make(map[string]int),
		graceTimers: make(map[string]*time.Timer),
		pending:     make(map[string]pendingEntry),
	}
}

func (s *Server) SetGracePeriod(d time.Duration) {
	s.mu.Lock()
	s.gracePeriod = d
	s.mu.Unlock()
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
	s.srv = &http.Server{Handler: withCORS(mux)}

	go func() {
		_ = s.srv.Serve(ln)
	}()
	return s.addr, nil
}

func (s *Server) Stop(ctx context.Context) error {
	s.mu.Lock()
	for uid, t := range s.graceTimers {
		t.Stop()
		delete(s.graceTimers, uid)
	}
	conns := make([]*clientConn, 0, len(s.clients))
	for uid, c := range s.clients {
		conns = append(conns, c)
		s.failPendingForConnLocked(c.id, "总控台正在关闭")
		delete(s.clients, uid)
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
	if strings.HasPrefix(origin, "chrome-extension://") {
		return true
	}
	if origin == "http://127.0.0.1" || strings.HasPrefix(origin, "http://127.0.0.1:") {
		return true
	}
	if origin == "http://localhost" || strings.HasPrefix(origin, "http://localhost:") {
		return true
	}
	return false
}

func withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin != "" {
			if !isAllowedOrigin(origin) {
				http.Error(w, "forbidden origin", http.StatusForbidden)
				return
			}
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Vary", "Origin")
		}
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) wsHandshake(_ *websocket.Config, r *http.Request) error {
	origin := r.Header.Get("Origin")
	if !isAllowedOrigin(origin) {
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

func (s *Server) handleShowWindow(w http.ResponseWriter, _ *http.Request) {
	if s.callbacks.OnShowWindow != nil {
		s.callbacks.OnShowWindow()
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleWS(ws *websocket.Conn) {
	connID := s.seq.Add(1)
	conn := &clientConn{
		id:    connID,
		ws:    ws,
		outCh: make(chan HubMessage, 32),
		done:  make(chan struct{}),
	}
	go conn.writePump()

	var (
		uid     string
		greeted bool
	)

	defer func() {
		conn.close()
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
			} else {
				grace := s.gracePeriod
				if prevTimer, ok := s.graceTimers[uid]; ok {
					prevTimer.Stop()
				}
				log.Printf("[relay] drop uid=%s conn=%d, starting %s grace", uid, connID, grace)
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

	_ = ws.SetReadDeadline(time.Now().Add(helloReadTimeout))

	for {
		var msg ExtMessage
		if err := websocket.JSON.Receive(ws, &msg); err != nil {
			return
		}
		_ = ws.SetReadDeadline(time.Now().Add(wsReadTimeout))

		if !greeted {
			if msg.Type != "hello" || strings.TrimSpace(msg.ProfileUID) == "" {
				return
			}
			uid = strings.TrimSpace(msg.ProfileUID)
			conn.uid = uid
			greeted = true

			s.mu.Lock()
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
			} else if recoveredFromGrace {
				log.Printf("[relay] grace recovered uid=%s conn=%d", uid, connID)
			} else {
				log.Printf("[relay] hello uid=%s conn=%d displays=%d", uid, connID, len(msg.Displays))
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
					HubMeta:     model.HubMeta{Placements: map[string]model.CarrierPlacement{}},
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
	if p.HubMeta.Placements == nil {
		p.HubMeta.Placements = map[string]model.CarrierPlacement{}
	}
	if alias := strings.TrimSpace(p.HubMeta.Alias); alias != "" {
		p.Alias = alias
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
