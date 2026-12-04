package store

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const MaxPairedTokens = 256

type persistedTokenFile struct {
	Version int               `json:"version"`
	Tokens  map[string]string `json:"tokens"`
}

// TokenStore persists per-profile pairing tokens with 0600 permissions so
// approved Chromium profiles reconnect silently across Hub/browser restarts.
type TokenStore struct {
	mu     sync.RWMutex
	path   string
	tokens map[string]string
}

func LoadTokenStore(path string) (*TokenStore, error) {
	ts := &TokenStore{
		path:   path,
		tokens: make(map[string]string),
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ts, nil
		}
		return nil, err
	}
	var parsed persistedTokenFile
	if err := json.Unmarshal(data, &parsed); err != nil {
		// Ignore corrupt token file and start clean; user can re-approve profiles in Hub.
		return ts, nil
	}
	for uid, tok := range parsed.Tokens {
		u := strings.TrimSpace(uid)
		t := strings.TrimSpace(tok)
		if u != "" && len(t) >= 32 {
			ts.tokens[u] = t
		}
	}
	return ts, nil
}

func (ts *TokenStore) Lookup(uid string) (string, bool) {
	ts.mu.RLock()
	defer ts.mu.RUnlock()
	tok, ok := ts.tokens[strings.TrimSpace(uid)]
	return tok, ok && tok != ""
}

func (ts *TokenStore) MatchesAny(candidate string) bool {
	c := strings.TrimSpace(candidate)
	if len(c) < 32 {
		return false
	}
	ts.mu.RLock()
	defer ts.mu.RUnlock()
	cb := []byte(c)
	for _, tok := range ts.tokens {
		if len(tok) == len(c) && subtle.ConstantTimeCompare([]byte(tok), cb) == 1 {
			return true
		}
	}
	return false
}

func (ts *TokenStore) Set(uid, token string) error {
	u := strings.TrimSpace(uid)
	t := strings.TrimSpace(token)
	if u == "" || t == "" {
		return nil
	}
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if _, exists := ts.tokens[u]; !exists && len(ts.tokens) >= MaxPairedTokens {
		return fmt.Errorf("已配对凭据数量已达上限（%d），请先清理旧凭据", MaxPairedTokens)
	}
	ts.tokens[u] = t
	return ts.saveLocked()
}

func (ts *TokenStore) ClearAll() error {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.tokens = make(map[string]string)
	return ts.saveLocked()
}

func (ts *TokenStore) saveLocked() error {
	if ts.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(ts.path), 0o700); err != nil {
		return err
	}
	payload, err := json.MarshalIndent(persistedTokenFile{
		Version: 1,
		Tokens:  ts.tokens,
	}, "", "  ")
	if err != nil {
		return err
	}
	tmp := ts.path + ".tmp"
	if err := os.WriteFile(tmp, payload, 0o600); err != nil {
		return err
	}
	_ = os.Chmod(tmp, 0o600)
	if err := os.Rename(tmp, ts.path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
