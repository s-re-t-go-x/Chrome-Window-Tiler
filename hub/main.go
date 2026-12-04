package main

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"chrome-window-tiler-hub/internal/coordinator"
	"chrome-window-tiler-hub/internal/model"
	"chrome-window-tiler-hub/internal/relay"
	"chrome-window-tiler-hub/internal/store"

	"github.com/egoist/mygo"
)

const (
	relayListenAddr        = "127.0.0.1:17890"
	defaultExtensionOrigin = "chrome-extension://biinkenmgbklndlhpdmgjeohmjkljfmp"
)

//go:generate go run ./tools/genicons

//go:embed all:frontend
var embeddedFrontend embed.FS

//go:embed assets/app-icon.png
var embeddedAppIconPNG []byte

var (
	stateEvent = mygo.NewEvent[model.HubStateView]("hub:state")
	toastEvent = mygo.NewEvent[model.ToastPayload]("hub:toast")
)

type HubApp struct {
	store      *store.Store
	tokenStore *store.TokenStore
	relay      *relay.Server
	ready      atomic.Bool

	draftMu    sync.Mutex
	draftZones []model.LayoutZone
	draftSeq   int

	profileOrderMu sync.Mutex
	profileOrder   []string

	winMu        sync.Mutex
	mainWin      *mygo.Window
	iconPNG      []byte
	saveDialogFn func(opts mygo.SaveDialogOptions) (string, error)

	traceMu   sync.Mutex
	traceSeq  int
	runTraces []model.RunTrace
}

type HubService struct {
	app *HubApp
}

func main() {
	cfgDir, err := os.UserConfigDir()
	if err != nil || cfgDir == "" {
		homeDir, homeErr := os.UserHomeDir()
		if homeErr != nil || homeDir == "" {
			log.Fatalf("无法确定用户配置目录: %v", err)
		}
		cfgDir = filepath.Join(homeDir, ".config")
	}
	appCfgDir := filepath.Join(cfgDir, "ChromeWindowTilerHub")

	mygo.App.SetName("ChromeWindowTilerHub")
	if !mygo.App.RequestSingleInstanceLock() {
		return
	}

	subFS, err := fs.Sub(embeddedFrontend, "frontend")
	if err != nil {
		log.Fatal(err)
	}
	mygo.SetFrontend(subFS)

	cfgPath := filepath.Join(appCfgDir, "hub-settings.json")
	st, err := store.Load(cfgPath)
	if err != nil {
		log.Fatal(err)
	}
	tokenStorePath := filepath.Join(appCfgDir, "hub-paired-tokens.json")
	tokenStore, err := store.LoadTokenStore(tokenStorePath)
	if err != nil {
		log.Fatal(err)
	}

	hubApp := &HubApp{
		store:      st,
		tokenStore: tokenStore,
		iconPNG:    embeddedAppIconPNG,
	}

	hubApp.relay = relay.NewServer(relay.Callbacks{
		OnStateChanged: func() {
			hubApp.broadcastState()
		},
		OnFocusChanged: func(boundsChanged bool) {
			if !boundsChanged {
				return
			}
			if hubApp.hasFollowActiveZone() {
				hubApp.broadcastState()
			}
		},
		OnShowWindow: func() {
			hubApp.showMainWindow()
		},
	})

	hubApp.relay.SetAuthConfig(relay.AuthConfig{
		RequirePairing: true,
		AllowedOrigins: []string{defaultExtensionOrigin},
		LookupToken:    tokenStore.Lookup,
		ValidateToken:  tokenStore.MatchesAny,
		OnPairApproved: tokenStore.Set,
	})
	if _, err := hubApp.relay.Start(relayListenAddr); err != nil {
		log.Fatalf("无法监听本地端口 %s: %v", relayListenAddr, err)
	}

	svc := &HubService{app: hubApp}
	mygo.Bind(svc)

	mygo.App.OnSecondInstance(func(_ []string, _ string) {
		hubApp.showMainWindow()
	})

	// On-demand mode: closing the main window quits the app cleanly.
	mygo.App.OnWindowAllClosed(func() {
		mygo.App.Quit()
	})

	mygo.App.WhenReady(func() {
		hubApp.ready.Store(true)
		mygo.Screen.OnDisplaysChanged(func() {
			hubApp.broadcastState()
		})
		hubApp.showMainWindow()
	})

	mygo.App.OnWillQuit(func(_ *mygo.QuitEvent) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = hubApp.relay.Stop(ctx)
	})

	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

func (a *HubApp) showMainWindow() {
	if !a.ready.Load() {
		return
	}
	a.winMu.Lock()
	defer a.winMu.Unlock()

	if a.mainWin != nil && !a.mainWin.IsDestroyed() {
		if a.mainWin.IsMinimized() {
			a.mainWin.Restore()
		}
		a.mainWin.Show()
		a.mainWin.Focus()
		return
	}

	win := mygo.NewWindow(mygo.WindowOptions{
		Title:           "多 Profile 排版总控台",
		Width:           1240,
		Height:          780,
		MinWidth:        960,
		MinHeight:       600,
		StateKey:        "hub-main-v2",
		BackgroundColor: "light-dark(#eceff2, #0d1117)",
		URL:             "/",
	})
	_ = win.SetIcon(a.iconPNG)
	win.OnClosed(func() {
		a.winMu.Lock()
		if a.mainWin == win {
			a.mainWin = nil
		}
		a.winMu.Unlock()
	})
	a.mainWin = win
}

func cleanDisplayLabel(rawLabel string, idx int, primary bool, workAreaW, workAreaH int) string {
	lbl := strings.TrimSpace(rawLabel)
	if strings.HasPrefix(strings.ToUpper(lbl), `\\.\DISPLAY`) {
		suffix := strings.TrimSpace(lbl[len(`\\.\DISPLAY`):])
		if suffix != "" {
			lbl = "显示器 " + suffix
		} else {
			lbl = fmt.Sprintf("显示器 %d", idx+1)
		}
	} else if lbl == "" {
		lbl = fmt.Sprintf("显示器 %d", idx+1)
	}
	if primary {
		lbl += " [主屏]"
	}
	return fmt.Sprintf("%s (%d×%d)", lbl, workAreaW, workAreaH)
}

func (a *HubApp) displaysSnapshot() ([]model.DisplayInfo, string) {
	if extDisplays := a.relay.DisplaysSnapshot(); len(extDisplays) > 0 {
		sort.SliceStable(extDisplays, func(i, j int) bool {
			if extDisplays[i].Primary != extDisplays[j].Primary {
				return extDisplays[i].Primary
			}
			return false
		})
		for idx := range extDisplays {
			d := &extDisplays[idx]
			d.Label = cleanDisplayLabel(d.Label, idx, d.Primary, d.WorkArea.Width, d.WorkArea.Height)
		}
		return extDisplays, "chrome"
	}

	if !a.ready.Load() {
		return []model.DisplayInfo{{
			ID:       0,
			Label:    "主显示器 (1920×1040)",
			Bounds:   model.Rect{Left: 0, Top: 0, Width: 1920, Height: 1080},
			WorkArea: coordinator.DefaultWorkArea,
			Primary:  true,
		}}, "system"
	}

	raw := mygo.Screen.Displays()
	if len(raw) == 0 {
		return []model.DisplayInfo{{
			ID:       0,
			Label:    "主显示器 (1920×1040)",
			Bounds:   model.Rect{Left: 0, Top: 0, Width: 1920, Height: 1080},
			WorkArea: coordinator.DefaultWorkArea,
			Primary:  true,
		}}, "system"
	}

	out := make([]model.DisplayInfo, 0, len(raw))
	for idx, d := range raw {
		lbl := cleanDisplayLabel(d.Label, idx, d.Primary, d.WorkArea.Width, d.WorkArea.Height)
		out = append(out, model.DisplayInfo{
			ID:       d.ID,
			Label:    lbl,
			Bounds:   model.Rect{Left: d.Bounds.X, Top: d.Bounds.Y, Width: d.Bounds.Width, Height: d.Bounds.Height},
			WorkArea: model.Rect{Left: d.WorkArea.X, Top: d.WorkArea.Y, Width: d.WorkArea.Width, Height: d.WorkArea.Height},
			Primary:  d.Primary,
		})
	}
	return out, "system"
}

func (a *HubApp) currentPlan(onlyZoneID string) (model.HubSettings, []model.LiveProfile, []model.DisplayInfo, coordinator.PlanResult) {
	settings := a.store.Snapshot()
	profiles := a.relay.ProfilesSnapshot()
	a.sortProfilesByOrder(profiles)
	displays, _ := a.displaysSnapshot()
	plan := coordinator.PlanZones(settings, profiles, a.draftZonesSnapshot(), displays, onlyZoneID)
	return settings, profiles, displays, plan
}

func (a *HubApp) buildStateView() model.HubStateView {
	settings := a.store.Snapshot()
	profiles := a.relay.ProfilesSnapshot()
	a.sortProfilesByOrder(profiles)

	displays, displaySource := a.displaysSnapshot()
	plan := coordinator.PlanZones(settings, profiles, a.draftZonesSnapshot(), displays, "")

	return model.HubStateView{
		Settings:              settings,
		Profiles:              profiles,
		PendingPairs:          a.relay.PendingPairsSnapshot(),
		PairOpenUntil:         a.relay.PairOpenUntil(),
		ZoneProjections:       plan.ZoneProjections,
		UnassignedUnits:       plan.UnassignedUnits,
		Displays:              displays,
		DisplaySource:         displaySource,
		PreviewTilesByDisplay: plan.PreviewTilesByDisplay,
		MergeSuggestions:      plan.MergeSuggestions,
	}
}

func (a *HubApp) broadcastState() {
	if !a.ready.Load() {
		return
	}
	_ = stateEvent.Broadcast(a.buildStateView())
}

func (a *HubApp) emitToast(text string, isError bool) {
	if !a.ready.Load() {
		return
	}
	_ = toastEvent.Broadcast(model.ToastPayload{Text: text, IsError: isError})
}

func (a *HubApp) currentMainWin() *mygo.Window {
	a.winMu.Lock()
	defer a.winMu.Unlock()
	return a.mainWin
}

func (a *HubApp) showSaveDialog(opts mygo.SaveDialogOptions) (string, error) {
	if a.saveDialogFn != nil {
		return a.saveDialogFn(opts)
	}
	if opts.Parent == nil {
		opts.Parent = a.currentMainWin()
	}
	return mygo.Dialog.Save(opts)
}

func joinErrors(errs []string) string {
	if len(errs) == 0 {
		return ""
	}
	out := errs[0]
	for i := 1; i < len(errs); i++ {
		out += "；" + errs[i]
	}
	return out
}
