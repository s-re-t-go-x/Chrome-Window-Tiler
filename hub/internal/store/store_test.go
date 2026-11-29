package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"chrome-window-tiler-hub/internal/model"
)

func TestStorePersistsZonesAndGlobalOnly(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "hub-settings.json")
	s, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}

	snap := s.Snapshot()
	if len(snap.Zones) != 1 || snap.Zones[0].ID != "zone-1" {
		t.Fatalf("unexpected default zones: %+v", snap.Zones)
	}

	z2 := model.DefaultZone("zone-2", "副屏叠放区")
	z2.Anchor.DisplayIndex = 1
	z2.Anchor.AreaPreset = "rightHalf"
	z2.Strategy.Type = "cascade"
	if _, err := s.SaveZone(z2); err != nil {
		t.Fatalf("SaveZone failed: %v", err)
	}

	if err := s.UpdateGlobal(model.GlobalDesktopSettings{
		WinBorderComp:      true,
		MinimizeUnselected: true,
	}); err != nil {
		t.Fatalf("UpdateGlobal failed: %v", err)
	}

	if err := s.ReorderZones([]string{"zone-2", "zone-1"}); err != nil {
		t.Fatalf("ReorderZones failed: %v", err)
	}

	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("ReadFile failed: %v", err)
	}
	if strings.Contains(string(raw), "profiles") {
		t.Fatalf("hub-settings.json must never store profile caches: %s", string(raw))
	}

	reloaded, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Reload failed: %v", err)
	}
	rs := reloaded.Snapshot()
	if len(rs.Zones) != 2 || rs.Zones[0].ID != "zone-2" || !rs.Global.MinimizeUnselected {
		t.Fatalf("unexpected reloaded settings: %+v", rs)
	}

	if err := reloaded.DeleteZone("zone-2"); err != nil {
		t.Fatalf("DeleteZone failed: %v", err)
	}
	if err := reloaded.DeleteZone("zone-1"); err == nil {
		t.Fatalf("expected error deleting last remaining zone")
	}
}
