import {
  STORAGE_KEYS,
  findDisplayForBounds,
  executeWorkspaceLayout,
  navigateBoundSlot,
  alignExistingWindows,
  mergeAllWindows,
  createDefaultWorkspace,
  resolveAlignOnlyParams,
  runSerializedWindowOp
} from '../core/layout-engine.js';
import { initHubBridge, handleHubMessage, notifyWindowFocused } from '../bridge/hub-bridge.js';
import { updateWorkspaceFromUI } from '../core/workspace-store.js';

let lastActiveNormalWindowId = null;

async function recordActiveNormalWindow(windowId) {
  if (windowId == null || windowId === chrome.windows.WINDOW_ID_NONE) return;
  try {
    const win = await chrome.windows.get(windowId);
    if (win && win.type === 'normal') {
      lastActiveNormalWindowId = win.id;
      await chrome.storage.local.set({ [STORAGE_KEYS.LAST_ACTIVE_NORMAL_WIN]: win.id });
      notifyWindowFocused();
    }
  } catch {
    // Window may have been closed
  }
}

async function resolveLastActiveNormalWindowId() {
  const liveWindows = await chrome.windows.getAll({ windowTypes: ['normal'] });
  const liveSet = new Set(liveWindows.map((w) => w.id));

  if (lastActiveNormalWindowId != null && liveSet.has(lastActiveNormalWindowId)) {
    return lastActiveNormalWindowId;
  }

  const stored = await chrome.storage.local.get(STORAGE_KEYS.LAST_ACTIVE_NORMAL_WIN);
  const storedId = stored?.[STORAGE_KEYS.LAST_ACTIVE_NORMAL_WIN];
  if (storedId != null && liveSet.has(storedId)) {
    lastActiveNormalWindowId = storedId;
    return storedId;
  }

  const focused = await chrome.windows.getLastFocused({ windowTypes: ['normal'] }).catch(() => null);
  if (focused?.id && liveSet.has(focused.id)) {
    lastActiveNormalWindowId = focused.id;
    return focused.id;
  }

  return liveWindows[0]?.id ?? null;
}

chrome.windows.onFocusChanged.addListener((windowId) => {
  recordActiveNormalWindow(windowId).catch(() => {});
});

if (chrome.windows.onBoundsChanged) {
  chrome.windows.onBoundsChanged.addListener((win) => {
    if (win?.type === 'normal' && win.id === lastActiveNormalWindowId) {
      notifyWindowFocused();
    }
  });
}

function clampRectToWorkArea(rect, workArea) {
  const width = Math.min(workArea.width, Math.max(640, Math.round(rect.width)));
  const height = Math.min(workArea.height, Math.max(500, Math.round(rect.height)));
  const maxLeft = workArea.left + Math.max(0, workArea.width - width);
  const maxTop = workArea.top + Math.max(0, workArea.height - height);
  const left = Math.min(maxLeft, Math.max(workArea.left, Math.round(rect.left)));
  const top = Math.min(maxTop, Math.max(workArea.top, Math.round(rect.top)));
  return { left, top, width, height };
}

function hasOverlap(rect, area) {
  const ix = Math.max(0, Math.min(rect.left + rect.width, area.left + area.width) - Math.max(rect.left, area.left));
  const iy = Math.max(0, Math.min(rect.top + rect.height, area.top + area.height) - Math.max(rect.top, area.top));
  return ix > 0 && iy > 0;
}

async function openOrFocusControllerWindow(sourceNormalWindowId = null) {
  if (sourceNormalWindowId != null) {
    await recordActiveNormalWindow(sourceNormalWindowId);
  }

  const controllerUrl = chrome.runtime.getURL('ui/sidepanel.html');
  const popupWindows = await chrome.windows.getAll({ populate: true, windowTypes: ['popup'] });
  const existing = popupWindows.find((win) =>
    (win.tabs || []).some((tab) => typeof tab.url === 'string' && tab.url.startsWith(controllerUrl))
  );

  if (existing) {
    if (existing.state === 'minimized') {
      await chrome.windows.update(existing.id, { state: 'normal' });
    }
    await chrome.windows.update(existing.id, { focused: true });
    return;
  }

  const [displays, stored] = await Promise.all([
    chrome.system.display.getInfo(),
    chrome.storage.local.get(STORAGE_KEYS.CONTROLLER_BOUNDS)
  ]);

  const saved = stored?.[STORAGE_KEYS.CONTROLLER_BOUNDS];
  let bounds = null;

  if (saved && Number(saved.width) >= 640 && Number(saved.height) >= 500) {
    const workArea = findDisplayForBounds(saved, displays);
    if (hasOverlap(saved, workArea)) {
      bounds = clampRectToWorkArea(saved, workArea);
    }
  }

  if (!bounds) {
    const anchorId = await resolveLastActiveNormalWindowId();
    const anchorWin = anchorId != null ? await chrome.windows.get(anchorId).catch(() => null) : null;
    const workArea = findDisplayForBounds(anchorWin || { left: 0, top: 0, width: 800, height: 600 }, displays);
    const width = Math.min(940, Math.max(640, workArea.width - 48));
    const height = Math.min(700, Math.max(500, workArea.height - 64));
    bounds = clampRectToWorkArea(
      {
        left: workArea.left + Math.round((workArea.width - width) / 2),
        top: workArea.top + Math.round((workArea.height - height) / 2),
        width,
        height
      },
      workArea
    );
  }

  await chrome.windows.create({
    url: controllerUrl,
    type: 'popup',
    left: bounds.left,
    top: bounds.top,
    width: bounds.width,
    height: bounds.height,
    focused: true
  });
}

async function runWorkspaceLayoutFromStorage(payload = {}) {
  const stored = await chrome.storage.local.get([STORAGE_KEYS.WORKSPACE, STORAGE_KEYS.BINDINGS]);
  const workspace = stored?.[STORAGE_KEYS.WORKSPACE] || createDefaultWorkspace();
  const presets = Array.isArray(workspace.presets) ? workspace.presets : [];

  const preset =
    payload.preset ||
    presets.find((p) => p.id === (payload.presetId || workspace.activePresetId)) ||
    presets[0];

  const bindings = payload.bindings || stored?.[STORAGE_KEYS.BINDINGS] || {};
  const options = payload.options || workspace.options || {};
  const anchorWindowId =
    payload.anchorWindowId ?? (await resolveLastActiveNormalWindowId());

  return await executeWorkspaceLayout({
    preset,
    bindings,
    anchorWindowId,
    options
  });
}

chrome.runtime.onMessage.addListener((message, sender, sendResponse) => {
  if (chrome?.runtime?.id && sender?.id !== chrome.runtime.id) return false;
  if (!message || !message.type) return false;

  (async () => {
    const hubRes = await handleHubMessage(message);
    if (hubRes !== null) return hubRes;

    switch (message.type) {
      case 'UPDATE_WORKSPACE': {
        const result = await updateWorkspaceFromUI(message.action);
        return { ok: true, workspace: result };
      }
      case 'OPEN_CONTROLLER':
        await openOrFocusControllerWindow(message.anchorWindowId ?? null);
        return { ok: true };
      case 'EXECUTE_WORKSPACE_LAYOUT':
        return await runSerializedWindowOp(() => runWorkspaceLayoutFromStorage(message.payload || {}));
      case 'NAVIGATE_SLOT':
        return await runSerializedWindowOp(async () => {
          const stored = await chrome.storage.local.get(STORAGE_KEYS.WORKSPACE);
          const wsObj = stored?.[STORAGE_KEYS.WORKSPACE] || createDefaultWorkspace();
          return await navigateBoundSlot({ ...(message.payload || {}), options: wsObj.options || {} });
        });
      case 'ALIGN_ONLY':
        return await runSerializedWindowOp(() => alignExistingWindows(message.payload || {}));
      case 'MERGE_ALL':
        return await runSerializedWindowOp(() => mergeAllWindows(message.payload || {}));
      case 'GET_LAST_ACTIVE_NORMAL_WINDOW':
        return { ok: true, windowId: await resolveLastActiveNormalWindowId() };
      default:
        return { ok: false, error: `未知操作: ${message.type}` };
    }
  })()
    .then((result) => sendResponse(result))
    .catch((err) => sendResponse({ ok: false, error: err?.message || String(err) }));

  return true;
});

chrome.commands.onCommand.addListener(async (command) => {
  if (command === 'launch-preset') {
    try {
      await runSerializedWindowOp(() => runWorkspaceLayoutFromStorage({}));
    } catch {
      // Ignore transient errors
    }
    return;
  }

  if (command !== 'align-windows') return;

  try {
    await runSerializedWindowOp(async () => {
      const stored = await chrome.storage.local.get([
        STORAGE_KEYS.WORKSPACE,
        STORAGE_KEYS.BINDINGS,
        STORAGE_KEYS.LAST_ANCHOR_WINDOW_ID,
        STORAGE_KEYS.LAST_SELECTED_WINDOW_IDS,
        STORAGE_KEYS.LAST_OPTIONS
      ]);

      const liveWindows = await chrome.windows.getAll({ populate: true, windowTypes: ['normal'] });
      const liveSet = new Set(liveWindows.map((w) => w.id));
      const liveTabWindowMap = new Map();
      for (const win of liveWindows) {
        for (const tab of win.tabs || []) {
          liveTabWindowMap.set(tab.id, win.id);
        }
      }

      const workspace = stored?.[STORAGE_KEYS.WORKSPACE];
      const presets = Array.isArray(workspace?.presets) ? workspace.presets : [];
      const preset = presets.find((p) => p.id === workspace?.activePresetId) || presets[0] || null;
      const options = workspace?.options || stored?.[STORAGE_KEYS.LAST_OPTIONS] || {};

      let anchorWindowId = await resolveLastActiveNormalWindowId();
      if ((!anchorWindowId || !liveSet.has(anchorWindowId)) && liveSet.has(stored?.[STORAGE_KEYS.LAST_ANCHOR_WINDOW_ID])) {
        anchorWindowId = stored[STORAGE_KEYS.LAST_ANCHOR_WINDOW_ID];
      }

      const alignParams = preset
        ? resolveAlignOnlyParams({
            preset,
            bindings: stored?.[STORAGE_KEYS.BINDINGS] || {},
            liveTabWindowMap,
            anchorWindowId
          })
        : null;

      const storedIds = Array.isArray(stored?.[STORAGE_KEYS.LAST_SELECTED_WINDOW_IDS])
        ? stored[STORAGE_KEYS.LAST_SELECTED_WINDOW_IDS].filter((id) => liveSet.has(id))
        : [];

      const windowIds =
        alignParams?.selectedWindowIds.length > 0
          ? alignParams.selectedWindowIds
          : storedIds.length > 0
            ? storedIds
            : liveWindows.map((w) => w.id);

      const includeAnchorInLayout =
        alignParams?.selectedWindowIds.length > 0
          ? alignParams.includeAnchorInLayout
          : !alignParams?.isLockedMode;

      await alignExistingWindows({
        anchorWindowId,
        anchorBoundsOverride: alignParams?.anchorBoundsOverride ?? null,
        defaultRule: preset?.defaultRule,
        windowIds,
        options,
        includeAnchorInLayout,
        allowAllFallback: true
      });
    });
  } catch {
    // Ignore errors when invoked without normal windows
  }
});

initHubBridge({ resolveLastActiveNormalWindowId });
