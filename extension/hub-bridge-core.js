import {
  STORAGE_KEYS,
  createDefaultWorkspace,
  validateAndNormalizeWorkspaceImport
} from './layout-core.js';

/**
 * Pure patch application helper for SAVE_PROFILE_STATE.
 * Reads latest workspace/hubMeta snapshots, enforces expectedActivePresetId,
 * applies selectionPatch and/or placementsPatch without clobbering unrelated fields,
 * and returns updates suitable for a single atomic chrome.storage.local.set call.
 */
export function applyProfileStatePatch({ currentWorkspace, currentHubMeta, payload = {} }) {
  const ws =
    currentWorkspace && typeof currentWorkspace === 'object'
      ? JSON.parse(JSON.stringify(currentWorkspace))
      : createDefaultWorkspace();
  const meta =
    currentHubMeta && typeof currentHubMeta === 'object'
      ? JSON.parse(JSON.stringify(currentHubMeta))
      : { alias: '', placements: {} };

  if (
    typeof payload.expectedActivePresetId === 'string' &&
    payload.expectedActivePresetId.trim() !== '' &&
    ws.activePresetId !== payload.expectedActivePresetId
  ) {
    throw new Error('扩展当前方案已切换，已取消写回');
  }

  const updates = {};

  if (payload.workspace !== undefined) {
    updates[STORAGE_KEYS.WORKSPACE] = validateAndNormalizeWorkspaceImport(payload.workspace);
  } else if (payload.selectionPatch && typeof payload.selectionPatch === 'object') {
    const presets = Array.isArray(ws.presets) ? ws.presets : [];
    const activePreset = presets.find((p) => p.id === ws.activePresetId) || presets[0] || null;
    if (activePreset) {
      for (const slot of activePreset.independentSlots || []) {
        const key = `ind-${slot.id}`;
        if (Object.prototype.hasOwnProperty.call(payload.selectionPatch, key)) {
          slot.selected = Boolean(payload.selectionPatch[key]);
        }
      }
      for (const grp of activePreset.groups || []) {
        const key = `grp-${grp.id}`;
        if (Object.prototype.hasOwnProperty.call(payload.selectionPatch, key)) {
          grp.selected = Boolean(payload.selectionPatch[key]);
        }
      }
    }
    updates[STORAGE_KEYS.WORKSPACE] = ws;
  }

  if (payload.hubMeta !== undefined) {
    updates[STORAGE_KEYS.HUB_META] =
      payload.hubMeta && typeof payload.hubMeta === 'object' ? payload.hubMeta : { alias: '', placements: {} };
  } else if (payload.placementsPatch && typeof payload.placementsPatch === 'object') {
    if (!meta.placements || typeof meta.placements !== 'object') {
      meta.placements = {};
    }
    for (const [key, val] of Object.entries(payload.placementsPatch)) {
      if (val == null) {
        delete meta.placements[key];
      } else {
        meta.placements[key] = val;
      }
    }
    updates[STORAGE_KEYS.HUB_META] = meta;
  }

  return {
    updates,
    nextWorkspace: updates[STORAGE_KEYS.WORKSPACE] || ws,
    nextHubMeta: updates[STORAGE_KEYS.HUB_META] || meta
  };
}

/**
 * Pure snapshot builder for CAPTURE_DESKTOP_BOUNDS.
 * Reports raw rounded Chrome window bounds without pre-clamping to 200x150.
 */
export function buildDesktopBoundsSnapshot({ workspace, bindings = {}, windows = [] }) {
  const ws = workspace && typeof workspace === 'object' ? workspace : createDefaultWorkspace();
  const presets = Array.isArray(ws.presets) ? ws.presets : [];
  const activePreset = presets.find((p) => p.id === ws.activePresetId) || presets[0] || null;

  const tabToWin = new Map();
  const normalWindows = [];
  for (const win of windows || []) {
    if (!win || (win.type && win.type !== 'normal')) continue;
    normalWindows.push(win);
    for (const tab of win.tabs || []) {
      if (tab && tab.id != null) {
        tabToWin.set(tab.id, win);
      }
    }
  }

  const boundWinIds = new Set();
  const carriers = [];

  const inspectCarrier = (carrierKey, slots, selected) => {
    let matchedWin = null;
    for (const s of slots || []) {
      const b = bindings?.[s.id];
      if (b && b.tabId > 0 && tabToWin.has(b.tabId)) {
        matchedWin = tabToWin.get(b.tabId);
        break;
      }
    }
    if (matchedWin) {
      boundWinIds.add(matchedWin.id);
      carriers.push({
        carrierKey,
        selected: Boolean(selected),
        bound: true,
        windowState: matchedWin.state || 'normal',
        windowId: matchedWin.id,
        bounds: {
          left: Math.round(Number(matchedWin.left) || 0),
          top: Math.round(Number(matchedWin.top) || 0),
          width: Math.round(Number(matchedWin.width) || 0),
          height: Math.round(Number(matchedWin.height) || 0)
        }
      });
    } else {
      carriers.push({
        carrierKey,
        selected: Boolean(selected),
        bound: false,
        windowState: ''
      });
    }
  };

  if (activePreset) {
    for (const slot of activePreset.independentSlots || []) {
      inspectCarrier(`ind-${slot.id}`, [slot], slot.selected !== false);
    }
    for (const grp of activePreset.groups || []) {
      if (!Array.isArray(grp.slots) || grp.slots.length === 0) continue;
      inspectCarrier(`grp-${grp.id}`, grp.slots, Boolean(grp.selected));
    }
  }

  let unboundWindowCount = 0;
  for (const win of normalWindows) {
    if (win.state !== 'minimized' && !boundWinIds.has(win.id)) {
      unboundWindowCount++;
    }
  }

  return {
    activePresetId: activePreset?.id || '',
    carriers,
    unboundWindowCount
  };
}
