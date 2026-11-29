package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"

	"chrome-window-tiler-hub/internal/model"
)

// Store persists ONLY global desktop settings and LayoutZones (zero Profile/URL cache).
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
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	payload, err := json.MarshalIndent(s.settings, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, payload, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func (s *Store) UpdateGlobal(g model.GlobalDesktopSettings) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.settings.Global = g
	s.settings = model.NormalizeHubSettings(s.settings)
	return s.saveLocked()
}

func (s *Store) SaveZone(z model.LayoutZone) (model.LayoutZone, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	nz := model.NormalizeZone(z, len(s.settings.Zones))
	replaced := false
	for i := range s.settings.Zones {
		if s.settings.Zones[i].ID == nz.ID {
			s.settings.Zones[i] = nz
			replaced = true
			break
		}
	}
	if !replaced {
		s.settings.Zones = append(s.settings.Zones, nz)
	}
	s.settings = model.NormalizeHubSettings(s.settings)
	if err := s.saveLocked(); err != nil {
		return model.LayoutZone{}, err
	}
	return nz, nil
}

func (s *Store) DeleteZone(zoneID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if len(s.settings.Zones) <= 1 {
		return errors.New("至少保留一个排版区")
	}
	next := make([]model.LayoutZone, 0, len(s.settings.Zones))
	for _, z := range s.settings.Zones {
		if z.ID != zoneID {
			next = append(next, z)
		}
	}
	if len(next) == len(s.settings.Zones) {
		return nil
	}
	s.settings.Zones = next
	s.settings = model.NormalizeHubSettings(s.settings)
	return s.saveLocked()
}

func (s *Store) ReorderZones(zoneIDs []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	pos := make(map[string]int, len(zoneIDs))
	for i, id := range zoneIDs {
		pos[id] = i
	}
	sort.SliceStable(s.settings.Zones, func(i, j int) bool {
		pi, okI := pos[s.settings.Zones[i].ID]
		pj, okJ := pos[s.settings.Zones[j].ID]
		if okI && okJ {
			return pi < pj
		}
		if okI != okJ {
			return okI
		}
		return i < j
	})
	return s.saveLocked()
}

func cloneSettings(in model.HubSettings) model.HubSettings {
	b, _ := json.Marshal(in)
	var out model.HubSettings
	_ = json.Unmarshal(b, &out)
	return out
}
