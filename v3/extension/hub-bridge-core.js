import {
  STORAGE_KEYS,
  createDefaultWorkspace,
  validateAndNormalizeWorkspaceImport
} from './layout-core.js';

/**
 * Pure patch application helper for SAVE_PROFILE_STATE (Workspace v3).
 * Applies selectionPatch and/or hubMetaPatch directly onto activePreset.carriers[i].ext.hub
 * in a single atomic STORAGE_KEYS.WORKSPACE write (zero dual-write, zero zombie keys).
 */
export function applyProfileStatePatch({ currentWorkspace, currentHubMeta, payload = {} }) {
  const ws =
    currentWorkspace && typeof currentWorkspace === 'object'
      ? JSON.parse(JSON.stringify(currentWorkspace))
      : createDefaultWorkspace();
  const meta =
    currentHubMeta && typeof currentHubMeta === 'object'
      ? JSON.parse(JSON.stringify(currentHubMeta))
      : { alias: '' };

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
  } else {
    const hasSel = payload.selectionPatch && typeof payload.selectionPatch === 'object';
    const hasHub = payload.hubMetaPatch && typeof payload.hubMetaPatch === 'object';
    if (hasSel || hasHub) {
      const presets = Array.isArray(ws.presets) ? ws.presets : [];
      const activePreset = presets.find((p) => p.id === ws.activePresetId) || presets[0] || null;
      if (activePreset && Array.isArray(activePreset.carriers)) {
        for (const carrier of activePreset.carriers) {
          if (hasSel && Object.prototype.hasOwnProperty.call(payload.selectionPatch, carrier.id)) {
            carrier.selected = Boolean(payload.selectionPatch[carrier.id]);
          }
          if (hasHub && Object.prototype.hasOwnProperty.call(payload.hubMetaPatch, carrier.id)) {
            const val = payload.hubMetaPatch[carrier.id];
            const isEmpty =
              val == null ||
              (typeof val === 'object' && !val.rule && !val.rank && !val.freeformRect);
            if (isEmpty) {
              if (carrier.ext && typeof carrier.ext === 'object') {
                delete carrier.ext.hub;
                if (Object.keys(carrier.ext).length === 0) {
                  delete carrier.ext;
                }
              }
            } else {
              if (!carrier.ext || typeof carrier.ext !== 'object') {
                carrier.ext = {};
              }
              carrier.ext.hub = val;
            }
          }
        }
      }
      updates[STORAGE_KEYS.WORKSPACE] = ws;
    }
  }

  if (payload.hubMeta !== undefined) {
    updates[STORAGE_KEYS.HUB_META] =
      payload.hubMeta && typeof payload.hubMeta === 'object'
        ? { alias: String(payload.hubMeta.alias ?? '') }
        : { alias: '' };
  }

  return {
    updates,
    nextWorkspace: updates[STORAGE_KEYS.WORKSPACE] || ws,
    nextHubMeta: updates[STORAGE_KEYS.HUB_META] || meta
  };
}

/**
 * Pure snapshot builder for CAPTURE_DESKTOP_BOUNDS (Workspace v3).
 * Reports raw rounded Chrome window bounds per unified carrier.id.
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

  if (activePreset) {
    for (const c of activePreset.carriers || []) {
      if (!Array.isArray(c.tabs) || c.tabs.length === 0) continue;
      let matchedWin = null;
      for (const s of c.tabs) {
        const b = bindings?.[s.id];
        if (b && b.tabId > 0 && tabToWin.has(b.tabId)) {
          matchedWin = tabToWin.get(b.tabId);
          break;
        }
      }
      if (matchedWin) {
        boundWinIds.add(matchedWin.id);
        carriers.push({
          carrierId: c.id,
          selected: c.selected !== false,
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
          carrierId: c.id,
          selected: c.selected !== false,
          bound: false,
          windowState: ''
        });
      }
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
