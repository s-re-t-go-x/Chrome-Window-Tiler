import {
  STORAGE_KEYS,
  FREEFORM_HUB_MESSAGE,
  isValidBounds,
  normalizeRect,
  boundsMatch,
  extractBounds,
  findDisplayForBounds,
  computeAlignedPositions,
  planDefaultRule,
  normalizeZoneRule,
  normalizeUrl,
  isBlankNewTabUrl,
  isSlotUrlDirty,
  buildWorkspaceCarriers,
  createDefaultWorkspace,
  validateAndNormalizeWorkspaceImport,
  autoRebindSlotsByUrl,
  assignExistingHostWindows,
  resolveLayoutPlanSlots
} from './layout-core.js';

export * from './layout-core.js';

let opChain = Promise.resolve();

/**
 * Serialize window/tab mutating operations within a single profile to avoid interleaved Chrome API races.
 */
export function runSerializedWindowOp(fn) {
  const next = opChain.then(fn, fn);
  opChain = next.catch(() => {});
  return next;
}

function delay(ms) {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

/**
 * Safely resize and reposition a Chrome window, normalizing maximized/minimized state first.
 */
export async function setWindowBounds(windowId, rect) {
  const target = normalizeRect(rect);
  const win = await chrome.windows.get(windowId);
  if (win.state && win.state !== 'normal') {
    await chrome.windows.update(windowId, { state: 'normal' });
    await delay(45);
  }
  await chrome.windows.update(windowId, target);
}

async function verifyAndFixBatchBounds(windowIds, rects, skipFirst = false) {
  const waitSchedule = [90, 140];
  const retryCounts = new Map();
  const lastErrors = new Map();

  for (const waitMs of waitSchedule) {
    await delay(waitMs);
    let anyMismatch = false;
    for (let i = 0; i < windowIds.length; i += 1) {
      if (skipFirst && i === 0) continue;
      const winId = windowIds[i];
      const target = rects[i];
      if (winId == null || !target) continue;
      try {
        const win = await chrome.windows.get(winId);
        if ((win.state && win.state !== 'normal') || !boundsMatch(win, target, 4)) {
          anyMismatch = true;
          retryCounts.set(winId, (retryCounts.get(winId) || 0) + 1);
          await setWindowBounds(winId, target);
          lastErrors.delete(winId);
        }
      } catch (err) {
        lastErrors.set(winId, err?.message || String(err));
      }
    }
    if (!anyMismatch) break;
  }

  const byWindowId = new Map();
  for (let i = 0; i < windowIds.length; i += 1) {
    const winId = windowIds[i];
    const rawTarget = rects[i];
    if (winId == null || !rawTarget) continue;
    const targetRect = normalizeRect(rawTarget);
    const retries = retryCounts.get(winId) || 0;
    try {
      const win = await chrome.windows.get(winId);
      const actualRect = extractBounds(win);
      const state = win.state || 'normal';
      const delta = {
        dl: actualRect.left - targetRect.left,
        dt: actualRect.top - targetRect.top,
        dw: actualRect.width - targetRect.width,
        dh: actualRect.height - targetRect.height
      };
      const matched = state === 'normal' && boundsMatch(actualRect, targetRect, 4);
      byWindowId.set(winId, {
        windowId: winId,
        targetRect,
        actualRect,
        state,
        delta,
        matched,
        retries,
        ...(lastErrors.get(winId) ? { error: lastErrors.get(winId) } : {})
      });
    } catch (err) {
      byWindowId.set(winId, {
        windowId: winId,
        targetRect,
        actualRect: null,
        state: 'missing',
        delta: null,
        matched: false,
        retries,
        error: err?.message || lastErrors.get(winId) || 'window unavailable'
      });
    }
  }
  return byWindowId;
}

async function readNormalizedAnchorBounds(windowId) {
  let win = await chrome.windows.get(windowId);
  if (win.state && win.state !== 'normal') {
    await chrome.windows.update(windowId, { state: 'normal' });
    win = await chrome.windows.get(windowId);
  }
  return extractBounds(win);
}

/**
 * Align already-existing windows directly against the anchor window without regrouping tabs.
 */
export async function alignExistingWindows({
  anchorWindowId,
  anchorBoundsOverride = null,
  defaultRule = null,
  windowIds = [],
  options = {},
  includeAnchorInLayout = true,
  allowAllFallback = true
}) {
  const mergedOptions = {
    gap: 0,
    winBorderComp: true,
    wrapMode: 'anchor',
    minimizeUnselected: false,
    ...options
  };

  const rule = defaultRule ? normalizeZoneRule(defaultRule) : null;
  if (rule?.strategy.type === 'freeform') return { ok: false, error: FREEFORM_HUB_MESSAGE };
  if (!allowAllFallback && windowIds.length === 0) {
    return { ok: false, error: '没有已打开且勾选参与排版的窗口可对齐' };
  }

  const liveWindows = await chrome.windows.getAll({ windowTypes: ['normal'] });
  const liveIds = new Set(liveWindows.map((w) => w.id));
  const useOverride = isValidBounds(anchorBoundsOverride);

  let resolvedAnchorId = anchorWindowId;
  if (!resolvedAnchorId || !liveIds.has(resolvedAnchorId)) {
    const focused = await chrome.windows.getLastFocused({ windowTypes: ['normal'] }).catch(() => null);
    resolvedAnchorId = focused?.id && liveIds.has(focused.id) ? focused.id : liveWindows[0]?.id;
  }

  if (!resolvedAnchorId && !useOverride) {
    return { ok: false, error: '当前没有可对齐的普通窗口' };
  }

  const orderedIds = [];
  const seen = new Set();

  if (includeAnchorInLayout && resolvedAnchorId && !useOverride) {
    orderedIds.push(resolvedAnchorId);
    seen.add(resolvedAnchorId);
  }

  const candidateIds =
    windowIds.length > 0
      ? windowIds
      : allowAllFallback
        ? liveWindows.map((w) => w.id)
        : [];
  for (const id of candidateIds) {
    if (liveIds.has(id) && !seen.has(id)) {
      seen.add(id);
      orderedIds.push(id);
    }
  }

  if (orderedIds.length === 0) {
    return { ok: false, error: '没有已打开且勾选参与排版的窗口可对齐' };
  }

  const keepExternalAnchor = rule?.anchor.type === 'followActive' && includeAnchorInLayout &&
    !useOverride && windowIds.length > 0 && !windowIds.includes(resolvedAnchorId);
  const activeWindow = liveWindows.find((win) => win.id === resolvedAnchorId);
  let anchorBounds = null;
  if (useOverride) {
    anchorBounds = normalizeRect(anchorBoundsOverride);
  } else if (!rule || rule.anchor.type === 'followActive') {
    anchorBounds = keepExternalAnchor || !seen.has(resolvedAnchorId)
      ? extractBounds(activeWindow)
      : await readNormalizedAnchorBounds(resolvedAnchorId);
  }
  const displays = await chrome.system.display.getInfo();
  const rects = rule
    ? planDefaultRule({
        rule, displays, activeBounds: anchorBounds, count: orderedIds.length,
        winBorderComp: mergedOptions.winBorderComp,
        keepExternalAnchor
      }).rects
    : computeAlignedPositions({
        anchorBounds, count: orderedIds.length, workArea: findDisplayForBounds(anchorBounds, displays),
        gap: mergedOptions.gap, winBorderComp: mergedOptions.winBorderComp, wrapMode: mergedOptions.wrapMode
      });

  const skipFirst = !useOverride && orderedIds[0] === resolvedAnchorId && boundsMatch(anchorBounds, rects[0], 0);
  for (let i = 0; i < orderedIds.length; i += 1) {
    if (skipFirst && i === 0) continue;
    try {
      await setWindowBounds(orderedIds[i], rects[i]);
    } catch {
      // Ignore closed windows
    }
  }

  await verifyAndFixBatchBounds(orderedIds, rects, skipFirst);

  if (mergedOptions.minimizeUnselected) {
    for (const win of liveWindows) {
      if (!seen.has(win.id) && win.state !== 'minimized') {
        try {
          await chrome.windows.update(win.id, { state: 'minimized' });
        } catch {
          // Ignore
        }
      }
    }
  }

  for (let i = orderedIds.length - 1; i >= 0; i -= 1) {
    if (i === 0 && keepExternalAnchor && activeWindow.state !== 'normal') continue;
    try {
      await chrome.windows.update(orderedIds[i], { focused: i === 0 });
    } catch {
      // Ignore
    }
  }

  await chrome.storage.local.set({
    [STORAGE_KEYS.LAST_ANCHOR_WINDOW_ID]: orderedIds[0],
    [STORAGE_KEYS.LAST_SELECTED_WINDOW_IDS]: orderedIds,
    [STORAGE_KEYS.LAST_OPTIONS]: mergedOptions
  });

  return {
    ok: true,
    alignedCount: orderedIds.length,
    overflowCount: rects.filter((r) => r.overflowed).length,
    anchorWindowId: orderedIds[0]
  };
}

/**
 * Merge all tabs across all normal windows in the current profile into a single target window.
 */
export async function mergeAllWindows({ targetWindowId } = {}) {
  const windows = await chrome.windows.getAll({ populate: true, windowTypes: ['normal'] });
  if (windows.length === 0) {
    return { ok: false, error: '没有找到可合并的窗口' };
  }

  let targetWin = windows.find((w) => w.id === targetWindowId);
  if (!targetWin) {
    const focused = await chrome.windows.getLastFocused({ windowTypes: ['normal'] }).catch(() => null);
    targetWin = windows.find((w) => w.id === focused?.id) || windows[0];
  }

  let movedCount = 0;
  for (const win of windows) {
    if (win.id === targetWin.id) continue;
    const tabs = [...(win.tabs || [])].sort((a, b) => Number(b.pinned) - Number(a.pinned));
    for (const tab of tabs) {
      try {
        const wasPinned = Boolean(tab.pinned);
        await chrome.tabs.move(tab.id, { windowId: targetWin.id, index: -1 });
        if (wasPinned) {
          await chrome.tabs.update(tab.id, { pinned: true });
        }
        movedCount += 1;
      } catch {
        // Ignore closed tabs
      }
    }
  }

  try {
    await chrome.windows.update(targetWin.id, { focused: true });
  } catch {
    // Ignore
  }

  return {
    ok: true,
    mergedTabCount: movedCount,
    targetWindowId: targetWin.id
  };
}

/**
 * Navigate an already-bound slot's live tab immediately to its configured URL.
 */
export async function navigateBoundSlot({ slot, binding, options = {} }) {
  if (!slot || !binding?.tabId) {
    return { ok: false, error: '该分页尚未绑定到已打开的标签页' };
  }

  const urlOpts = { allowExtendedSchemes: Boolean(options?.allowExtendedUrlSchemes) };
  const targetUrl = normalizeUrl(slot.url, urlOpts) || 'about:blank';
  try {
    await chrome.tabs.get(binding.tabId);
  } catch {
    return { ok: false, error: '原标签页已关闭，请执行排版以重新打开' };
  }

  await chrome.tabs.update(binding.tabId, { url: targetUrl });

  const stored = await chrome.storage.local.get(STORAGE_KEYS.BINDINGS);
  const rawBindings = stored?.[STORAGE_KEYS.BINDINGS];
  const bindings = rawBindings && typeof rawBindings === 'object' ? { ...rawBindings } : {};
  bindings[slot.id] = { tabId: binding.tabId, lastAppliedUrl: targetUrl };
  await chrome.storage.local.set({ [STORAGE_KEYS.BINDINGS]: bindings });

  return { ok: true, tabId: binding.tabId, url: targetUrl, bindings };
}

/**
 * Reconcile a single carrier's slots against live Chrome tabs/windows while preserving pinned tabs.
 */
async function realizeCarrierSlots({
  carrier,
  targetRect = null,
  isAnchorCarrier = false,
  anchorWinId = null,
  hostAssignments,
  blankWindowTabMap,
  liveWindowMap,
  liveTabMap,
  nextBindings,
  claimedWindowIds,
  checkHostClaimed = false,
  options = {}
}) {
  const assignedHost = hostAssignments.get(carrier.key) ?? null;
  const assignedHostWinId = assignedHost?.windowId ?? null;
  let blankTabIdForCarrier =
    assignedHost?.mode === 'replaceBlank' && assignedHostWinId != null
      ? blankWindowTabMap.get(assignedHostWinId) ?? null
      : null;

  if (isAnchorCarrier && anchorWinId != null) {
    carrier.targetWindowId = anchorWinId;
    claimedWindowIds.add(anchorWinId);
  } else if (assignedHostWinId != null && (!checkHostClaimed || !claimedWindowIds.has(assignedHostWinId))) {
    carrier.targetWindowId = assignedHostWinId;
    claimedWindowIds.add(assignedHostWinId);
  } else {
    let claimedWinId = null;
    for (const s of carrier.slots) {
      const b = nextBindings[s.id];
      const winId = b ? liveTabMap.get(b.tabId)?.windowId : null;
      if (winId != null && liveWindowMap.has(winId) && !claimedWindowIds.has(winId)) {
        claimedWinId = winId;
        break;
      }
    }
    carrier.targetWindowId = claimedWinId;
    if (claimedWinId != null) claimedWindowIds.add(claimedWinId);
  }

  const boundsArgs = targetRect
    ? {
        left: Math.round(targetRect.left),
        top: Math.round(targetRect.top),
        width: Math.max(200, Math.round(targetRect.width)),
        height: Math.max(150, Math.round(targetRect.height))
      }
    : {};

  const urlOpts = { allowExtendedSchemes: Boolean(options?.allowExtendedUrlSchemes) };
  for (const slot of carrier.slots) {
    const resolvedUrl = normalizeUrl(slot.url, urlOpts) || 'about:blank';
    const existingBind = nextBindings[slot.id];

    if (existingBind && liveTabMap.has(existingBind.tabId)) {
      const liveTab = liveTabMap.get(existingBind.tabId);
      if (isSlotUrlDirty(slot, existingBind, urlOpts)) {
        await chrome.tabs.update(liveTab.id, { url: resolvedUrl }).catch(() => {});
        existingBind.lastAppliedUrl = resolvedUrl;
      }

      const wasPinned = Boolean(liveTab.pinned);
      if (carrier.targetWindowId == null) {
        const created = await chrome.windows
          .create({ tabId: liveTab.id, focused: false, ...boundsArgs })
          .catch(() => null);
        if (created?.id != null) {
          carrier.targetWindowId = created.id;
          claimedWindowIds.add(created.id);
          liveTab.windowId = created.id;
          if (wasPinned) {
            await chrome.tabs.update(liveTab.id, { pinned: true }).catch(() => {});
          }
        }
      } else if (liveTab.windowId !== carrier.targetWindowId) {
        try {
          await chrome.tabs.move(liveTab.id, { windowId: carrier.targetWindowId, index: -1 });
          liveTab.windowId = carrier.targetWindowId;
          if (wasPinned) {
            await chrome.tabs.update(liveTab.id, { pinned: true }).catch(() => {});
          }
        } catch {
          // Ignore tabs closed mid-operation
        }
      }
    } else if (blankTabIdForCarrier != null) {
      await chrome.tabs.update(blankTabIdForCarrier, { url: resolvedUrl }).catch(() => {});
      nextBindings[slot.id] = { tabId: blankTabIdForCarrier, lastAppliedUrl: resolvedUrl };
      blankTabIdForCarrier = null;
    } else if (carrier.targetWindowId == null) {
      const created = await chrome.windows
        .create({ url: resolvedUrl, focused: false, ...boundsArgs })
        .catch(() => null);
      if (created?.id != null) {
        carrier.targetWindowId = created.id;
        claimedWindowIds.add(created.id);
        const firstTabId = created.tabs?.[0]?.id;
        if (firstTabId != null) {
          nextBindings[slot.id] = { tabId: firstTabId, lastAppliedUrl: resolvedUrl };
        }
      }
    } else {
      const createdTab = await chrome.tabs
        .create({ windowId: carrier.targetWindowId, url: resolvedUrl, active: false })
        .catch(() => null);
      if (createdTab?.id != null) {
        nextBindings[slot.id] = { tabId: createdTab.id, lastAppliedUrl: resolvedUrl };
      }
    }
  }

  if (blankTabIdForCarrier != null && carrier.targetWindowId != null) {
    const winAfter = await chrome.windows.get(carrier.targetWindowId, { populate: true }).catch(() => null);
    if ((winAfter?.tabs || []).length > 1) {
      await chrome.tabs.remove(blankTabIdForCarrier).catch(() => {});
    }
  }
}

/**
 * Reconcile decoupled slot containers against live Chrome tabs/windows and tile participating windows.
 */
export async function executeWorkspaceLayout({
  preset,
  bindings = {},
  anchorWindowId = null,
  options = {},
  rectByCarrierId = null,
  scopedCarrierIds = null
} = {}) {
  const mergedOptions = {
    gap: 0,
    winBorderComp: true,
    wrapMode: 'anchor',
    reuseBlankAnchor: true,
    minimizeUnselected: false,
    ...options
  };

  if (!preset) {
    return { ok: false, error: '未找到可用的排版方案' };
  }

  const rawCarriers = buildWorkspaceCarriers(preset);
  if (rawCarriers.length === 0) {
    return { ok: false, error: '当前方案还没有任何分页容器，请先在控制台添加' };
  }

  const hasRectMap = Boolean(rectByCarrierId && typeof rectByCarrierId === 'object');
  const defRule = normalizeZoneRule(preset.defaultRule);
  if (!hasRectMap && defRule.strategy.type === 'freeform') return { ok: false, error: FREEFORM_HUB_MESSAGE };
  const hasScope = Array.isArray(scopedCarrierIds);
  const scopeSet = hasScope ? new Set(scopedCarrierIds) : null;
  const carriers = hasRectMap
    ? rawCarriers.map((c) => ({
        ...c,
        selected: hasScope
          ? scopeSet.has(c.key) && isValidBounds(rectByCarrierId[c.key])
          : isValidBounds(rectByCarrierId[c.key])
      }))
    : hasScope
      ? rawCarriers.map((c) => ({ ...c, selected: c.selected && scopeSet.has(c.key) }))
      : rawCarriers;

  const [liveWindows, displays] = await Promise.all([
    chrome.windows.getAll({ populate: true, windowTypes: ['normal'] }),
    chrome.system.display.getInfo()
  ]);

  const liveWindowMap = new Map();
  const liveTabMap = new Map();
  const liveTabWindowMap = new Map();
  const allLiveTabs = [];
  for (const win of liveWindows) {
    liveWindowMap.set(win.id, win);
    for (const tab of win.tabs || []) {
      liveTabMap.set(tab.id, tab);
      liveTabWindowMap.set(tab.id, win.id);
      allLiveTabs.push(tab);
    }
  }

  const prunedBindings = {};
  for (const [slotId, b] of Object.entries(bindings || {})) {
    if (b && b.tabId != null && liveTabMap.has(b.tabId)) {
      prunedBindings[slotId] = { tabId: b.tabId, lastAppliedUrl: b.lastAppliedUrl || '' };
    }
  }

  let anchorWin = anchorWindowId != null ? liveWindowMap.get(anchorWindowId) : null;
  if (!anchorWin) {
    const focused = await chrome.windows.getLastFocused({ windowTypes: ['normal'] }).catch(() => null);
    anchorWin = (focused?.id != null ? liveWindowMap.get(focused.id) : null) || liveWindows[0] || null;
  }

  const nextBindings = autoRebindSlotsByUrl({
    carriers,
    bindings: prunedBindings,
    liveTabs: allLiveTabs,
    priorityWindowId: anchorWin?.id ?? null
  });

  // Collect single-tab true-blank windows that are NOT already bound to any configured slot
  const boundTabIds = new Set(
    Object.values(nextBindings)
      .map((b) => b?.tabId)
      .filter((id) => id != null)
  );
  const blankWindowTabMap = new Map();
  for (const win of liveWindows) {
    const wTabs = win.tabs || [];
    if (
      wTabs.length === 1 &&
      !boundTabIds.has(wTabs[0].id) &&
      isBlankNewTabUrl(wTabs[0].url || wTabs[0].pendingUrl || '')
    ) {
      blankWindowTabMap.set(win.id, wTabs[0].id);
    }
  }

  const isLockedMode = hasRectMap || defRule.anchor.type !== 'followActive';
  const anchorTabs = anchorWin?.tabs || [];
  const anchorWinInfo = anchorWin
    ? {
        id: anchorWin.id,
        tabCount: anchorTabs.length,
        isBlank: blankWindowTabMap.has(anchorWin.id)
      }
    : null;

  const {
    participating,
    nonParticipating,
    anchorCarrier,
    canReuseBlankAnchor,
    keepExternalAnchor,
    orderedCarriers
  } = resolveLayoutPlanSlots({
    carriers,
    bindings: nextBindings,
    liveTabWindowMap,
    anchorWinInfo,
    reuseBlankAnchor: mergedOptions.reuseBlankAnchor,
    anchorMode: isLockedMode ? 'lockedBounds' : 'followActive'
  });

  let activeBounds = null;
  if (!isLockedMode && anchorWin) {
    activeBounds = anchorCarrier || canReuseBlankAnchor
      ? await readNormalizedAnchorBounds(anchorWin.id)
      : extractBounds(anchorWin);
  }

  const boundCarrierKeys = new Set();
  const occupiedWindowIds = new Set();
  if (keepExternalAnchor && anchorWin) {
    occupiedWindowIds.add(anchorWin.id);
  }
  for (const c of [...orderedCarriers, ...nonParticipating]) {
    let hasBound = false;
    for (const s of c.slots) {
      const b = nextBindings[s.id];
      const liveTab = b ? liveTabMap.get(b.tabId) : null;
      if (liveTab) {
        hasBound = true;
        occupiedWindowIds.add(liveTab.windowId);
      }
    }
    if (hasBound) {
      boundCarrierKeys.add(c.key);
    }
  }

  const hostAssignments = assignExistingHostWindows({
    anchorMode: isLockedMode ? 'lockedBounds' : 'followActive',
    anchorWinId: anchorWin?.id ?? null,
    liveWindowIds: liveWindows.map((w) => w.id),
    blankWindowIds: new Set(blankWindowTabMap.keys()),
    occupiedWindowIds,
    participating: orderedCarriers,
    nonParticipating,
    boundCarrierKeys,
    reuseBlankAnchor: mergedOptions.reuseBlankAnchor
  });

  const slotOffset = keepExternalAnchor ? 1 : 0;
  const computeDefaultRects = (count) => planDefaultRule({
    rule: defRule, activeBounds, displays, count, winBorderComp: mergedOptions.winBorderComp, keepExternalAnchor
  }).rects;
  const rects = hasRectMap
    ? orderedCarriers.map((c) => {
        const raw = rectByCarrierId[c.key];
        return { ...normalizeRect(raw), overflowed: Boolean(raw?.overflowed) };
      })
    : computeDefaultRects(Math.max(1, slotOffset + orderedCarriers.length));

  // Protect external anchor window, unchecked bound windows, and all assigned host windows from cross-claiming
  const claimedWindowIds = new Set(keepExternalAnchor && anchorWin ? [anchorWin.id] : []);
  for (const c of nonParticipating) {
    for (const s of c.slots) {
      const b = nextBindings[s.id];
      const winId = b ? liveTabMap.get(b.tabId)?.windowId : null;
      if (winId != null) claimedWindowIds.add(winId);
    }
  }
  for (const assignment of hostAssignments.values()) {
    claimedWindowIds.add(assignment.windowId);
  }

  // Pass 1: Realize checked participating carriers (which will be tiled)
  for (let cIdx = 0; cIdx < orderedCarriers.length; cIdx += 1) {
    const carrier = orderedCarriers[cIdx];
    await realizeCarrierSlots({
      carrier,
      targetRect: rects[slotOffset + cIdx],
      isAnchorCarrier: carrier === anchorCarrier,
      anchorWinId: anchorWin?.id ?? null,
      hostAssignments,
      blankWindowTabMap,
      liveWindowMap,
      liveTabMap,
      nextBindings,
      claimedWindowIds,
      checkHostClaimed: false,
      options
    });
  }

  const rawWindowOrder = [];
  if (participating.length > 0 && keepExternalAnchor && anchorWin) {
    rawWindowOrder.push(anchorWin.id);
  }
  for (const c of orderedCarriers) {
    if (c.targetWindowId != null) {
      rawWindowOrder.push(c.targetWindowId);
    }
  }

  const orderedWindowIds = [];
  const seenWinIds = new Set();
  for (const id of rawWindowOrder) {
    if (!seenWinIds.has(id)) {
      seenWinIds.add(id);
      orderedWindowIds.push(id);
    }
  }

  // Pass 2: Open / reconcile unchecked (non-participating) carriers WITHOUT tiling them.
  // Skipped when scopedCarrierIds targets a single zone so other zones remain untouched.
  if (!hasScope) {
    const nonPartClaimedIds = new Set(seenWinIds);
    for (const c of orderedCarriers) {
      if (c.targetWindowId != null) nonPartClaimedIds.add(c.targetWindowId);
    }

    for (const carrier of nonParticipating) {
      await realizeCarrierSlots({
        carrier,
        targetRect: null,
        isAnchorCarrier: false,
        anchorWinId: anchorWin?.id ?? null,
        hostAssignments,
        blankWindowTabMap,
        liveWindowMap,
        liveTabMap,
        nextBindings,
        claimedWindowIds: nonPartClaimedIds,
        checkHostClaimed: true,
        options
      });
    }
  }

  let finalRects = [];
  let verificationByWinId = new Map();
  if (orderedWindowIds.length > 0) {
    if (hasRectMap) {
      const rectByWinId = new Map();
      for (const c of orderedCarriers) {
        if (c.targetWindowId != null && isValidBounds(rectByCarrierId[c.key])) {
          const raw = rectByCarrierId[c.key];
          rectByWinId.set(c.targetWindowId, { ...normalizeRect(raw), overflowed: Boolean(raw.overflowed) });
        }
      }
      finalRects = orderedWindowIds.map((id) => rectByWinId.get(id));
    } else {
      finalRects =
        orderedWindowIds.length === rects.length
          ? rects
          : computeDefaultRects(orderedWindowIds.length);
    }

    const skipFirstMove = !isLockedMode && orderedWindowIds[0] === anchorWin?.id && boundsMatch(activeBounds, finalRects[0], 0);
    for (let i = 0; i < orderedWindowIds.length; i += 1) {
      if (skipFirstMove && i === 0) continue;
      await setWindowBounds(orderedWindowIds[i], finalRects[i]).catch(() => {});
    }

    verificationByWinId = await verifyAndFixBatchBounds(orderedWindowIds, finalRects, skipFirstMove);
  }

  if (!hasScope && mergedOptions.minimizeUnselected) {
    const allNow = await chrome.windows.getAll({ windowTypes: ['normal'] });
    for (const win of allNow) {
      if (!seenWinIds.has(win.id) && win.state !== 'minimized') {
        await chrome.windows.update(win.id, { state: 'minimized' }).catch(() => {});
      }
    }
  }

  for (let i = orderedWindowIds.length - 1; i >= 0; i -= 1) {
    if (i === 0 && keepExternalAnchor && anchorWin.state !== 'normal') continue;
    await chrome.windows.update(orderedWindowIds[i], { focused: i === 0 }).catch(() => {});
  }

  const resolvedAnchorId = orderedWindowIds[0] ?? anchorWin?.id ?? null;
  await chrome.storage.local.set({
    [STORAGE_KEYS.BINDINGS]: nextBindings,
    [STORAGE_KEYS.LAST_ANCHOR_WINDOW_ID]: resolvedAnchorId,
    [STORAGE_KEYS.LAST_SELECTED_WINDOW_IDS]: orderedWindowIds,
    [STORAGE_KEYS.LAST_OPTIONS]: mergedOptions
  });

  const verifications = {};
  let matchedCount = 0;
  let mismatchCount = 0;
  for (const c of orderedCarriers) {
    if (c.targetWindowId == null) continue;
    const v = verificationByWinId.get(c.targetWindowId);
    if (!v) continue;
    verifications[c.key] = { carrierId: c.key, ...v };
    if (v.matched) {
      matchedCount += 1;
    } else {
      mismatchCount += 1;
    }
  }

  return {
    ok: true,
    alignedCount: orderedWindowIds.length,
    matchedCount,
    mismatchCount,
    verifications,
    openedUnselectedCount: nonParticipating.length,
    overflowCount: finalRects.filter((r) => r.overflowed).length,
    anchorWindowId: resolvedAnchorId,
    bindings: nextBindings
  };
}

/**
 * Align already-bound carrier windows directly using a pure carrierKey -> Rect geometry map.
 */
export async function alignBoundCarriersByKey({
  preset,
  bindings = {},
  options = {},
  rectByCarrierId = {}
} = {}) {
  if (!preset || !rectByCarrierId || typeof rectByCarrierId !== 'object') {
    return { ok: true, alignedCount: 0, overflowCount: 0 };
  }

  const liveWindows = await chrome.windows.getAll({ populate: true, windowTypes: ['normal'] });
  const liveTabWindowMap = new Map();
  const liveWinIds = new Set();
  for (const win of liveWindows) {
    liveWinIds.add(win.id);
    for (const tab of win.tabs || []) {
      liveTabWindowMap.set(tab.id, win.id);
    }
  }

  const carriers = buildWorkspaceCarriers(preset);
  const orderedIds = [];
  const targetRects = [];
  const seenWinIds = new Set();

  for (const c of carriers) {
    const rawRect = rectByCarrierId[c.key];
    if (!isValidBounds(rawRect)) continue;
    let winId = null;
    for (const s of c.slots) {
      const b = bindings[s.id];
      const mapped = b ? liveTabWindowMap.get(b.tabId) : null;
      if (mapped != null && liveWinIds.has(mapped)) {
        winId = mapped;
        break;
      }
    }
    if (winId != null && !seenWinIds.has(winId)) {
      seenWinIds.add(winId);
      orderedIds.push(winId);
      targetRects.push({ ...normalizeRect(rawRect), overflowed: Boolean(rawRect.overflowed) });
    }
  }

  if (orderedIds.length === 0) {
    return { ok: true, alignedCount: 0, overflowCount: 0 };
  }

  for (let i = 0; i < orderedIds.length; i += 1) {
    await setWindowBounds(orderedIds[i], targetRects[i]).catch(() => {});
  }
  await verifyAndFixBatchBounds(orderedIds, targetRects, false);

  if (options.minimizeUnselected) {
    for (const win of liveWindows) {
      if (!seenWinIds.has(win.id) && win.state !== 'minimized') {
        await chrome.windows.update(win.id, { state: 'minimized' }).catch(() => {});
      }
    }
  }

  for (let i = orderedIds.length - 1; i >= 0; i -= 1) {
    await chrome.windows.update(orderedIds[i], { focused: i === 0 }).catch(() => {});
  }

  return {
    ok: true,
    alignedCount: orderedIds.length,
    overflowCount: targetRects.filter((r) => r.overflowed).length
  };
}

/**
 * Raise bound carrier windows in exact back-to-front order (last item ends on top).
 */
export async function focusCarriers({ preset, bindings = {}, carrierIds = [] } = {}) {
  if (!preset || !Array.isArray(carrierIds) || carrierIds.length === 0) {
    return { ok: true, focusedCount: 0 };
  }

  const liveWindows = await chrome.windows.getAll({ populate: true, windowTypes: ['normal'] });
  const liveTabWindowMap = new Map();
  const winStateMap = new Map();
  for (const win of liveWindows) {
    winStateMap.set(win.id, win.state);
    for (const tab of win.tabs || []) {
      liveTabWindowMap.set(tab.id, win.id);
    }
  }

  const carriers = buildWorkspaceCarriers(preset);
  const carrierMap = new Map(carriers.map((c) => [c.key, c]));

  let focusedCount = 0;
  for (const key of carrierIds) {
    const c = carrierMap.get(key);
    if (!c) continue;
    let winId = null;
    for (const s of c.slots) {
      const b = bindings[s.id];
      const mapped = b ? liveTabWindowMap.get(b.tabId) : null;
      if (mapped != null && winStateMap.has(mapped)) {
        winId = mapped;
        break;
      }
    }
    if (winId == null) continue;
    try {
      if (winStateMap.get(winId) === 'minimized') {
        await chrome.windows.update(winId, { state: 'normal' });
      }
      await chrome.windows.update(winId, { focused: true });
      focusedCount += 1;
    } catch {
      // Ignore closed windows
    }
  }

  return { ok: true, focusedCount };
}

function makeCaptureUid(prefix) {
  return `${prefix}-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 6)}`;
}

/**
 * Capture all currently open normal windows & tabs into the active preset of workspace.
 */
export async function captureCurrentWindowsIntoWorkspace({
  workspace,
  bindings = {},
  anchorWindowId = null
} = {}) {
  const nextWorkspace = validateAndNormalizeWorkspaceImport(workspace || createDefaultWorkspace());
  const nextBindings = bindings && typeof bindings === 'object' ? { ...bindings } : {};
  const windows = await chrome.windows.getAll({ populate: true, windowTypes: ['normal'] });
  const preset =
    nextWorkspace.presets.find((p) => p.id === nextWorkspace.activePresetId) ||
    nextWorkspace.presets[0];

  for (const c of preset.carriers) {
    for (const t of c.tabs || []) delete nextBindings[t.id];
  }

  const newCarriers = [];
  let indCount = 0;
  let grpCount = 0;

  for (const win of windows) {
    const tabs = win.tabs || [];
    if (tabs.length === 0) continue;
    const capturedTabs = [];
    for (const t of tabs) {
      const rawUrl = t.url || t.pendingUrl || '';
      const tabId = makeCaptureUid('tab');
      const cleanUrl = isBlankNewTabUrl(rawUrl) ? '' : rawUrl;
      capturedTabs.push({
        id: tabId,
        name: t.title || `分页 ${capturedTabs.length + 1}`,
        url: cleanUrl
      });
      nextBindings[tabId] = { tabId: t.id, lastAppliedUrl: cleanUrl || 'about:blank' };
    }
    const isGroup = capturedTabs.length > 1;
    if (isGroup) grpCount += 1;
    else indCount += 1;

    newCarriers.push({
      id: makeCaptureUid('car'),
      name: isGroup ? `窗口组 ${grpCount}` : capturedTabs[0].name || `窗口 ${newCarriers.length + 1}`,
      selected: true,
      tabs: capturedTabs
    });
  }

  preset.carriers = newCarriers;

  return {
    workspace: nextWorkspace,
    bindings: nextBindings,
    carrierCount: newCarriers.length,
    independentCount: indCount,
    groupCount: grpCount
  };
}
