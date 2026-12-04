import {
  STORAGE_KEYS,
  createDefaultWorkspace,
  validateAndNormalizeWorkspaceImport,
  buildWorkspaceCarriers,
  normalizeZoneRule,
  extractBounds,
  planDefaultRule
} from '../core/layout-core.js';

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
  } else if (payload.activePresetId !== undefined || payload.urlTemplates !== undefined) {
    const current = validateAndNormalizeWorkspaceImport(ws);
    if (payload.activePresetId !== undefined) {
      if (!current.presets.some((preset) => preset.id === payload.activePresetId)) {
        throw new Error('该方案已不存在，请重新选择');
      }
      ws.activePresetId = payload.activePresetId;
    }
    if (payload.urlTemplates !== undefined) {
      ws.urlTemplates = validateAndNormalizeWorkspaceImport({ ...current, urlTemplates: payload.urlTemplates }).urlTemplates;
    }
    updates[STORAGE_KEYS.WORKSPACE] = ws;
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


/**
 * Pure read-only diagnostic snapshot builder for INSPECT_LAYOUT (zero URLs).
 * Combines live Chrome window bounds, carrier-to-window bindings, and extension local planDefaultRule() geometry.
 */
export function buildLayoutInspectionSnapshot({
  workspace,
  bindings = {},
  windows = [],
  displays = [],
  anchorWindowId = null,
  options = {}
} = {}) {
  const ws = workspace && typeof workspace === 'object' ? workspace : createDefaultWorkspace();
  const presets = Array.isArray(ws.presets) ? ws.presets : [];
  const activePreset = presets.find((p) => p.id === ws.activePresetId) || presets[0] || null;
  const mergedOptions = {
    winBorderComp: true,
    reuseBlankAnchor: true,
    minimizeUnselected: false,
    ...(ws.options || {}),
    ...(options || {})
  };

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

  const anchorWin =
    normalWindows.find((w) => w.id === anchorWindowId) ||
    normalWindows.find((w) => w.focused) ||
    normalWindows[0] ||
    null;
  const activeBounds = anchorWin ? extractBounds(anchorWin) : null;

  const defRule = normalizeZoneRule(activePreset?.defaultRule);
  const builtCarriers = activePreset ? buildWorkspaceCarriers(activePreset) : [];

  const carrierWinMap = new Map();
  const boundCarriersByWinId = new Map();
  for (const c of builtCarriers) {
    let matchedWin = null;
    for (const s of c.slots) {
      const b = bindings?.[s.id];
      if (b && b.tabId > 0 && tabToWin.has(b.tabId)) {
        matchedWin = tabToWin.get(b.tabId);
        break;
      }
    }
    if (matchedWin) {
      carrierWinMap.set(c.key, matchedWin);
      const list = boundCarriersByWinId.get(matchedWin.id) || [];
      list.push(c.key);
      boundCarriersByWinId.set(matchedWin.id, list);
    }
  }

  const participating = builtCarriers.filter((c) => c.selected !== false);
  const anchorCarrier =
    anchorWin != null
      ? participating.find((c) => carrierWinMap.get(c.key)?.id === anchorWin.id) || null
      : null;
  const isLockedMode = defRule.anchor.type !== 'followActive';
  const keepExternalAnchor = !isLockedMode && Boolean(anchorWin) && !anchorCarrier;
  const orderedParticipating =
    !isLockedMode && anchorCarrier
      ? [anchorCarrier, ...participating.filter((c) => c !== anchorCarrier)]
      : participating;

  const localRectByCarrier = new Map();
  let localPlanError = '';
  if (defRule.strategy.type === 'freeform') {
    localPlanError = 'freeform strategy requires Hub coordinates';
  } else if (orderedParticipating.length > 0) {
    const slotOffset = keepExternalAnchor ? 1 : 0;
    try {
      const planned = planDefaultRule({
        rule: defRule,
        activeBounds,
        displays: Array.isArray(displays) ? displays : [],
        count: Math.max(1, slotOffset + orderedParticipating.length),
        winBorderComp: mergedOptions.winBorderComp !== false,
        keepExternalAnchor
      });
      const rects = Array.isArray(planned?.rects) ? planned.rects : [];
      for (let i = 0; i < orderedParticipating.length; i += 1) {
        const r = rects[slotOffset + i];
        if (r) {
          localRectByCarrier.set(orderedParticipating[i].key, {
            left: Math.round(r.left ?? 0),
            top: Math.round(r.top ?? 0),
            width: Math.round(r.width ?? 0),
            height: Math.round(r.height ?? 0),
            overflowed: Boolean(r.overflowed)
          });
        }
      }
    } catch (err) {
      localPlanError = err?.message || String(err);
    }
  }

  const rawCarriers = Array.isArray(activePreset?.carriers) ? activePreset.carriers : [];
  const rawById = new Map(rawCarriers.map((c) => [c.id, c]));

  const carriers = builtCarriers.map((c, idx) => {
    const raw = rawById.get(c.key);
    const win = carrierWinMap.get(c.key) || null;
    const localRect = localRectByCarrier.get(c.key) || null;
    const title = (raw?.name && String(raw.name).trim()) || `窗口${idx + 1}`;
    return {
      carrierId: c.key,
      title,
      selected: c.selected !== false,
      tabCount: c.slots.length,
      bound: Boolean(win),
      ...(win
        ? {
            windowId: win.id,
            windowState: win.state || 'normal',
            actualBounds: extractBounds(win)
          }
        : {}),
      ...(localRect
        ? {
            localPlanRect: {
              left: localRect.left,
              top: localRect.top,
              width: localRect.width,
              height: localRect.height
            },
            localOverflowed: localRect.overflowed
          }
        : {})
    };
  });

  const liveWindows = normalWindows.map((win) => ({
    windowId: win.id,
    state: win.state || 'normal',
    focused: Boolean(win.focused),
    tabCount: Array.isArray(win.tabs) ? win.tabs.length : 0,
    bounds: extractBounds(win),
    boundCarrierIds: boundCarriersByWinId.get(win.id) || []
  }));

  return {
    activePresetId: activePreset?.id || '',
    defaultRule: defRule,
    options: {
      winBorderComp: mergedOptions.winBorderComp !== false,
      reuseBlankAnchor: mergedOptions.reuseBlankAnchor !== false,
      minimizeUnselected: Boolean(mergedOptions.minimizeUnselected)
    },
    ...(anchorWin ? { anchorWindowId: anchorWin.id } : {}),
    ...(activeBounds ? { activeBounds } : {}),
    displays: Array.isArray(displays) ? displays : [],
    ...(localPlanError ? { localPlanError } : {}),
    carriers,
    liveWindows
  };
}
