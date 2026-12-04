package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"chrome-window-tiler-hub/internal/model"
)

// Store persists ONLY global desktop settings (zero Profile/URL/Zone cache).
type Store struct {
	mu       sync.RWMutex
	path     string
	settings model.HubSettings
}

func Load(path string) (*Store, error) {
	s := &Store{
		path:     path,
		settings: model.DefaultHubSettings(),
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if err := s.saveLocked(); err != nil {
				return nil, err
			}
			return s, nil
		}
		return nil, err
	}

	var parsed model.HubSettings
	if err := json.Unmarshal(data, &parsed); err != nil {
		return nil, fmt.Errorf("解析总控设置失败: %w", err)
	}
	s.settings = model.NormalizeHubSettings(parsed)
	return s, nil
}

func (s *Store) Path() string {
	return s.path
}

func (s *Store) Snapshot() model.HubSettings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneSettings(s.settings)
}

func (s *Store) saveLocked() error {
	if s.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	payload, err := json.MarshalIndent(s.settings, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, payload, 0o600); err != nil {
		return err
	}
	_ = os.Chmod(tmp, 0o600)
	if err := os.Rename(tmp, s.path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func (s *Store) UpdateGlobal(g model.GlobalDesktopSettings) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.settings.Global = g
	s.settings = model.NormalizeHubSettings(s.settings)
	return s.saveLocked()
}

func cloneSettings(in model.HubSettings) model.HubSettings {
	b, _ := json.Marshal(in)
	var out model.HubSettings
	_ = json.Unmarshal(b, &out)
	return out
}
