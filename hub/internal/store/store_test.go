package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"chrome-window-tiler-hub/internal/model"
)

func TestStorePersistsGlobalOnlyV3AndIgnoresLegacyZones(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "hub-settings.json")
	s, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}

	snap := s.Snapshot()
	if snap.Version != 3 || !snap.Global.WinBorderComp || snap.Global.MinimizeUnselected {
		t.Fatalf("unexpected default v3 settings: %+v", snap)
	}

	if err := s.UpdateGlobal(model.GlobalDesktopSettings{
		WinBorderComp:      false,
		MinimizeUnselected: true,
	}); err != nil {
		t.Fatalf("UpdateGlobal failed: %v", err)
	}

	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("ReadFile failed: %v", err)
	}
	text := string(raw)
	if strings.Contains(text, "zones") || strings.Contains(text, "profiles") {
		t.Fatalf("v3 hub-settings.json must only persist version and global, got: %s", text)
	}

	reloaded, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Reload failed: %v", err)
	}
	rs := reloaded.Snapshot()
	if rs.Version != 3 || rs.Global.WinBorderComp || !rs.Global.MinimizeUnselected {
		t.Fatalf("unexpected reloaded v3 settings: %+v", rs)
	}

	// Verify loading legacy v2 JSON with zones array ignores zones and upgrades to v3 cleanly
	legacyPath := filepath.Join(t.TempDir(), "legacy-settings.json")
	legacyJSON := `{
  "version": 2,
  "global": { "winBorderComp": true, "minimizeUnselected": true },
  "zones": [{ "id": "zone-1", "name": "Old" }]
}`
	if err := os.WriteFile(legacyPath, []byte(legacyJSON), 0o644); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}
	legacyStore, err := Load(legacyPath)
	if err != nil {
		t.Fatalf("Load legacy failed: %v", err)
	}
	ls := legacyStore.Snapshot()
	if ls.Version != 3 || !ls.Global.WinBorderComp || !ls.Global.MinimizeUnselected {
		t.Fatalf("expected v3 settings from legacy file, got: %+v", ls)
	}
	if err := legacyStore.UpdateGlobal(ls.Global); err != nil {
		t.Fatalf("UpdateGlobal on legacy store failed: %v", err)
	}
	rewritten, err := os.ReadFile(legacyPath)
	if err != nil {
		t.Fatalf("ReadFile legacy failed: %v", err)
	}
	if strings.Contains(string(rewritten), "zones") {
		t.Fatalf("rewritten v3 file must drop legacy zones field: %s", string(rewritten))
	}
}

func TestTokenStoreEnforcesMaxPairedTokensCap(t *testing.T) {
	tsPath := filepath.Join(t.TempDir(), "hub-paired-tokens.json")
	ts, err := LoadTokenStore(tsPath)
	if err != nil {
		t.Fatalf("LoadTokenStore failed: %v", err)
	}
	tok := strings.Repeat("a", 64)
	for i := 0; i < MaxPairedTokens; i++ {
		uid := "prof-" + string(rune(i/100+'0')) + string(rune((i/10)%10+'0')) + string(rune(i%10+'0'))
		if err := ts.Set(uid, tok); err != nil {
			t.Fatalf("Set(%d) unexpected error: %v", i, err)
		}
	}
	if err := ts.Set("prof-000", strings.Repeat("b", 64)); err != nil {
		t.Fatalf("updating existing UID should succeed, got: %v", err)
	}
	if err := ts.Set("prof-overflow", tok); err == nil {
		t.Fatalf("expected error when exceeding MaxPairedTokens (%d)", MaxPairedTokens)
	}
}
