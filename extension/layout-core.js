export const STORAGE_KEYS = Object.freeze({
  WORKSPACE: 'tiler_workspace_v2',
  BINDINGS: 'slot_bindings_v2',
  CONTROLLER_BOUNDS: 'controller_window_bounds_v2',
  LAST_ACTIVE_NORMAL_WIN: 'last_active_normal_win_v1',
  LAST_ANCHOR_WINDOW_ID: 'lastAnchorWindowId',
  LAST_SELECTED_WINDOW_IDS: 'lastSelectedWindowIds',
  LAST_OPTIONS: 'lastOptions',
  HUB_PROFILE_UID: 'tiler_hub_profile_uid_v1',
  HUB_META: 'tiler_hub_meta_v1',
  HUB_ENABLED: 'tiler_hub_enabled_v1'
});

export const DEFAULT_WORK_AREA = { left: 0, top: 0, width: 1920, height: 1040 };
const CASCADE_STEP_PX = 28;

export function isValidBounds(b) {
  return Boolean(
    b &&
      Number.isFinite(Number(b.left)) &&
      Number.isFinite(Number(b.top)) &&
      Number(b.width) >= 200 &&
      Number(b.height) >= 150
  );
}

export function normalizeRect(rect) {
  return {
    left: Math.round(Number(rect.left ?? 0)),
    top: Math.round(Number(rect.top ?? 0)),
    width: Math.max(200, Math.round(Number(rect.width ?? 640))),
    height: Math.max(150, Math.round(Number(rect.height ?? 520)))
  };
}

export function boundsMatch(actual, target, tol = 4) {
  if (!actual || !target) return false;
  return (
    Math.abs((actual.left ?? 0) - target.left) <= tol &&
    Math.abs((actual.top ?? 0) - target.top) <= tol &&
    Math.abs((actual.width ?? 0) - target.width) <= tol &&
    Math.abs((actual.height ?? 0) - target.height) <= tol
  );
}

export function extractBounds(win) {
  return {
    left: Math.round(win.left ?? 0),
    top: Math.round(win.top ?? 0),
    width: Math.max(200, Math.round(win.width ?? 640)),
    height: Math.max(150, Math.round(win.height ?? 520))
  };
}

/**
 * Find the display workArea best matching the given window bounds.
 * Pure function — safe to run in Node tests without chrome.* globals.
 */
export function findDisplayForBounds(bounds, displays) {
  if (!Array.isArray(displays) || displays.length === 0) {
    return { ...DEFAULT_WORK_AREA };
  }

  const bLeft = Number(bounds?.left ?? 0);
  const bTop = Number(bounds?.top ?? 0);
  const bWidth = Math.max(1, Number(bounds?.width ?? 800));
  const bHeight = Math.max(1, Number(bounds?.height ?? 600));
  const cx = bLeft + bWidth / 2;
  const cy = bTop + bHeight / 2;

  for (const display of displays) {
    const area = display.bounds || display.workArea;
    if (!area) continue;
    if (
      cx >= area.left &&
      cx < area.left + area.width &&
      cy >= area.top &&
      cy < area.top + area.height
    ) {
      return { ...(display.workArea || area) };
    }
  }

  let bestDisplay = null;
  let bestArea = -1;
  for (const display of displays) {
    const area = display.bounds || display.workArea;
    if (!area) continue;
    const ix = Math.max(0, Math.min(bLeft + bWidth, area.left + area.width) - Math.max(bLeft, area.left));
    const iy = Math.max(0, Math.min(bTop + bHeight, area.top + area.height) - Math.max(bTop, area.top));
    const intersect = ix * iy;
    if (intersect > bestArea) {
      bestArea = intersect;
      bestDisplay = display;
    }
  }

  if (bestDisplay && bestArea > 0) {
    return { ...(bestDisplay.workArea || bestDisplay.bounds) };
  }

  const primary = displays.find((d) => d.isPrimary) || displays[0];
  return { ...(primary.workArea || primary.bounds || DEFAULT_WORK_AREA) };
}

/**
 * Compute tile positions anchored to the reference window, wrapping across rows
 * and cascading within the monitor work area when vertical space overflows.
 */
export function computeAlignedPositions({
  anchorBounds,
  count,
  workArea = DEFAULT_WORK_AREA,
  gap = 0,
  winBorderComp = true,
  wrapMode = 'anchor'
}) {
  if (!count || count <= 0) return [];

  const anchor = {
    left: Math.round(Number(anchorBounds?.left ?? workArea.left)),
    top: Math.round(Number(anchorBounds?.top ?? workArea.top)),
    width: Math.max(200, Math.round(Number(anchorBounds?.width ?? 640))),
    height: Math.max(150, Math.round(Number(anchorBounds?.height ?? 520)))
  };

  const results = [{ ...anchor, overflowed: false }];
  if (count === 1) return results;

  const numericGap = Math.round(Number(gap) || 0);
  const compX = winBorderComp ? 14 : 0;
  const compY = winBorderComp ? 7 : 0;
  const edgeTolX = winBorderComp ? 7 : 0;
  const edgeTolY = winBorderComp ? 7 : 0;

  const stepX = Math.max(40, anchor.width + numericGap - compX);
  const stepY = Math.max(40, anchor.height + numericGap - compY);

  const waLeft = Math.round(workArea.left ?? 0);
  const waTop = Math.round(workArea.top ?? 0);
  const waWidth = Math.max(200, Math.round(workArea.width ?? 1920));
  const waHeight = Math.max(150, Math.round(workArea.height ?? 1040));

  const rightLimit = waLeft + waWidth + edgeTolX;
  const bottomLimit = waTop + waHeight + edgeTolY;
  const minLeft = waLeft - edgeTolX;
  const minTop = waTop;

  const rowStartX = wrapMode === 'screenLeft' ? minLeft : anchor.left;

  let curLeft = anchor.left;
  let curTop = anchor.top;
  let inOverflow = false;
  let cascadeIndex = 0;

  for (let i = 1; i < count; i += 1) {
    if (!inOverflow) {
      let nextLeft = curLeft + stepX;
      let nextTop = curTop;

      if (nextLeft + anchor.width > rightLimit) {
        nextLeft = rowStartX;
        nextTop = curTop + stepY;
      }

      if (nextTop + anchor.height > bottomLimit) {
        inOverflow = true;
      } else {
        results.push({
          left: nextLeft,
          top: nextTop,
          width: anchor.width,
          height: anchor.height,
          overflowed: false
        });
        curLeft = nextLeft;
        curTop = nextTop;
        continue;
      }
    }

    cascadeIndex += 1;
    const availXFromAnchor = Math.max(0, rightLimit - anchor.width - anchor.left);
    const availYFromAnchor = Math.max(0, bottomLimit - anchor.height - anchor.top);
    const anchorFitSteps = Math.floor(Math.min(availXFromAnchor, availYFromAnchor) / CASCADE_STEP_PX);

    let left;
    let top;
    if (anchorFitSteps >= 1) {
      const stepIdx = ((cascadeIndex - 1) % anchorFitSteps) + 1;
      const offset = CASCADE_STEP_PX * stepIdx;
      left = anchor.left + offset;
      top = anchor.top + offset;
    } else {
      const availXFromMin = Math.max(0, rightLimit - anchor.width - minLeft);
      const availYFromMin = Math.max(0, bottomLimit - anchor.height - minTop);
      const screenFitSteps = Math.max(1, Math.floor(Math.min(availXFromMin, availYFromMin) / CASCADE_STEP_PX));
      const stepIdx = ((cascadeIndex - 1) % screenFitSteps) + 1;
      const offset = CASCADE_STEP_PX * stepIdx;
      left = Math.min(rightLimit - anchor.width, Math.max(minLeft, minLeft + offset));
      top = Math.min(bottomLimit - anchor.height, Math.max(minTop, minTop + offset));
    }

    results.push({
      left,
      top,
      width: anchor.width,
      height: anchor.height,
      overflowed: true
    });
  }

  return results;
}

/**
 * Normalize a user-entered URL line; returns null for blank or # comment lines.
 */
export function normalizeUrl(raw) {
  const trimmed = String(raw ?? '').trim();
  if (!trimmed || trimmed.startsWith('#')) return null;
  if (/^[a-zA-Z][a-zA-Z0-9+.-]*:\/\//.test(trimmed) || trimmed.startsWith('about:')) {
    return trimmed;
  }
  if (/^(localhost|\d{1,3}(\.\d{1,3}){3})(:\d+)?(\/|$)/i.test(trimmed)) {
    return `http://${trimmed}`;
  }
  return `https://${trimmed}`;
}

/**
 * Parse multiline text into normalized URLs.
 */
export function parseUrlLines(text) {
  return String(text ?? '')
    .split(/\r?\n/)
    .map((line) => normalizeUrl(line))
    .filter((u) => u !== null);
}

/**
 * Check whether a URL represents a blank or browser new-tab page.
 */
export function isBlankNewTabUrl(url) {
  const s = String(url ?? '').trim().toLowerCase();
  return (
    s === '' ||
    s === 'about:blank' ||
    s.startsWith('chrome://newtab') ||
    s.startsWith('chrome://new-tab-page') ||
    s.startsWith('edge://newtab') ||
    s.startsWith('chrome-search://')
  );
}

function labelForUrl(url) {
  try {
    const u = new URL(url);
    return u.hostname || url;
  } catch {
    return url;
  }
}

export function normCompareUrl(url) {
  const trimmed = String(url ?? '').trim();
  if (!trimmed) return '';
  try {
    const u = new URL(trimmed);
    const proto = u.protocol.toLowerCase();
    const host = u.hostname.toLowerCase();
    let port = u.port;
    if ((proto === 'http:' && port === '80') || (proto === 'https:' && port === '443')) {
      port = '';
    }
    const portPart = port ? `:${port}` : '';
    const cleanPath = u.pathname.replace(/\/+$/, '') || '/';
    return `${proto}//${host}${portPart}${cleanPath}${u.search}${u.hash}`;
  } catch {
    return trimmed.replace(/\/+$/, '');
  }
}

function makeUid(prefix) {
  return `${prefix}-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 7)}`;
}

/**
 * Expand pasted IDs / URLs (optionally with tab/comma names) using a URL template.
 */
export function expandBatchEntries(rawText, templatePattern = '') {
  const lines = String(rawText ?? '').split(/\r?\n/);
  const trimmedTemplate = String(templatePattern ?? '').trim();
  const normalizedTemplate = trimmedTemplate ? normalizeUrl(trimmedTemplate) : '';
  const results = [];

  for (const rawLine of lines) {
    const line = rawLine.trim();
    if (!line || line.startsWith('#')) continue;

    let name = '';
    let token = line;

    const tabIdx = line.indexOf('\t');
    if (tabIdx !== -1) {
      const left = line.slice(0, tabIdx).trim();
      const right = line.slice(tabIdx + 1).trim();
      if (left && right) {
        name = left;
        token = right;
      }
    } else if (!line.includes('://')) {
      const commaParts = line.split(/[,，]/).map((s) => s.trim()).filter(Boolean);
      if (commaParts.length === 2) {
        name = commaParts[0];
        token = commaParts[1];
      }
    }

    if (!token) continue;

    const hasExplicitScheme =
      /^[a-zA-Z][a-zA-Z0-9+.-]*:\/\//.test(token) || token.startsWith('about:');

    let url;
    let usedTemplate = false;
    if (hasExplicitScheme) {
      url = token;
    } else if (normalizedTemplate) {
      usedTemplate = true;
      if (/\{id\}/i.test(normalizedTemplate)) {
        url = normalizedTemplate.replace(/\{id\}/gi, token);
      } else {
        url = normalizedTemplate + token;
      }
    } else {
      url = normalizeUrl(token);
    }

    if (!url) continue;

    if (!name) {
      if (usedTemplate && !hasExplicitScheme) {
        name = token;
      } else {
        name = labelForUrl(url);
      }
    }

    results.push({ name, url });
  }

  return results;
}

/**
 * Check whether a bound slot's configured URL differs from its last applied URL.
 */
export function isSlotUrlDirty(slot, binding) {
  if (!binding || binding.tabId == null) return false;
  const target = normalizeUrl(slot?.url);
  if (!target) return false;
  return normCompareUrl(target) !== normCompareUrl(binding.lastAppliedUrl || '');
}

/**
 * Convert a decoupled workspace preset into ordered window carriers.
 */
export function buildWorkspaceCarriers(preset, orderPriority = 'groupsFirst') {
  const indCarriers = (preset?.independentSlots || []).map((slot, idx) => ({
    key: `ind-${slot.id}`,
    kind: 'independent',
    label: slot.name || labelForUrl(slot.url) || `独立容器 ${idx + 1}`,
    selected: slot.selected !== false,
    slots: [slot]
  }));

  const grpCarriers = (preset?.groups || [])
    .filter((g) => Array.isArray(g.slots) && g.slots.length > 0)
    .map((g) => ({
      key: `grp-${g.id}`,
      kind: 'group',
      label: g.name || '窗口组',
      selected: g.selected !== false,
      slots: [...g.slots]
    }));

  return orderPriority === 'independentFirst'
    ? [...indCarriers, ...grpCarriers]
    : [...grpCarriers, ...indCarriers];
}

/**
 * Create a clean default v2 workspace configuration.
 */
export function createDefaultWorkspace() {
  return {
    version: 2,
    presets: [
      {
        id: 'preset-default',
        name: '默认方案',
        anchorMode: 'followActive',
        lockedAnchorBounds: null,
        independentSlots: [],
        groups: []
      }
    ],
    activePresetId: 'preset-default',
    urlTemplates: [
      { id: 'tpl-messenger', name: 'Messenger 小组', pattern: 'https://www.messenger.com/t/{id}', note: '' },
      { id: 'tpl-plain', name: '纯网址（无模板）', pattern: '', note: '' }
    ],
    options: {
      gap: 0,
      wrapMode: 'anchor',
      orderPriority: 'groupsFirst',
      winBorderComp: true,
      reuseBlankAnchor: true,
      minimizeUnselected: false
    }
  };
}

/**
 * Validate and normalize an imported workspace JSON config, stripping runtime bindings.
 */
export function validateAndNormalizeWorkspaceImport(rawJson) {
  let data = rawJson;
  if (typeof rawJson === 'string') {
    try {
      data = JSON.parse(rawJson);
    } catch {
      throw new Error('JSON 格式无效，请检查内容是否完整');
    }
  }

  if (!data || typeof data !== 'object' || !Array.isArray(data.presets) || data.presets.length === 0) {
    throw new Error('配置中缺少有效的方案列表（presets）');
  }

  const defaults = createDefaultWorkspace();
  const presets = data.presets.map((p, pIdx) => {
    const indSlots = Array.isArray(p?.independentSlots)
      ? p.independentSlots.map((s, sIdx) => ({
          id: typeof s?.id === 'string' && s.id.trim() ? s.id.trim() : makeUid(`slot-${pIdx}-${sIdx}`),
          name: String(s?.name ?? '').trim() || `分页 ${sIdx + 1}`,
          url: String(s?.url ?? '').trim(),
          selected: s?.selected !== false
        }))
      : [];

    const groups = Array.isArray(p?.groups)
      ? p.groups.map((g, gIdx) => ({
          id: typeof g?.id === 'string' && g.id.trim() ? g.id.trim() : makeUid(`grp-${pIdx}-${gIdx}`),
          name: String(g?.name ?? '').trim() || `窗口组 ${gIdx + 1}`,
          selected: g?.selected !== false,
          slots: Array.isArray(g?.slots)
            ? g.slots.map((s, sIdx) => ({
                id: typeof s?.id === 'string' && s.id.trim() ? s.id.trim() : makeUid(`gslot-${gIdx}-${sIdx}`),
                name: String(s?.name ?? '').trim() || `分页 ${sIdx + 1}`,
                url: String(s?.url ?? '').trim()
              }))
            : []
        }))
      : [];

    const rawBounds = p?.lockedAnchorBounds;
    const lockedAnchorBounds = isValidBounds(rawBounds) ? normalizeRect(rawBounds) : null;
    const anchorMode =
      p?.anchorMode === 'lockedBounds' && lockedAnchorBounds ? 'lockedBounds' : 'followActive';

    return {
      id: typeof p?.id === 'string' && p.id.trim() ? p.id.trim() : makeUid(`preset-${pIdx}`),
      name: String(p?.name ?? '').trim() || `导入方案 ${pIdx + 1}`,
      anchorMode,
      lockedAnchorBounds,
      independentSlots: indSlots,
      groups
    };
  });

  const activePresetId =
    presets.find((p) => p.id === data.activePresetId)?.id || presets[0].id;

  const urlTemplates =
    Array.isArray(data.urlTemplates) && data.urlTemplates.length > 0
      ? data.urlTemplates.map((t, idx) => ({
          id: typeof t?.id === 'string' && t.id.trim() ? t.id.trim() : makeUid(`tpl-${idx}`),
          name: String(t?.name ?? '').trim() || `模板 ${idx + 1}`,
          pattern: String(t?.pattern ?? '').trim(),
          note: String(t?.note ?? '').trim()
        }))
      : defaults.urlTemplates;

  const rawOpts = data.options && typeof data.options === 'object' ? data.options : {};
  const options = {
    gap: Number.isFinite(Number(rawOpts.gap)) ? Number(rawOpts.gap) : 0,
    wrapMode: rawOpts.wrapMode === 'screenLeft' ? 'screenLeft' : 'anchor',
    orderPriority: rawOpts.orderPriority === 'independentFirst' ? 'independentFirst' : 'groupsFirst',
    winBorderComp: rawOpts.winBorderComp !== false,
    reuseBlankAnchor: rawOpts.reuseBlankAnchor !== false,
    minimizeUnselected: Boolean(rawOpts.minimizeUnselected)
  };

  return {
    version: 2,
    presets,
    activePresetId,
    urlTemplates,
    options
  };
}

const TRACKING_QUERY_PARAMS = new Set([
  'fbclid',
  'gclid',
  'ref',
  'notif_t',
  'notif_id',
  '_rdr'
]);

function urlTrackingStrippedKey(url) {
  try {
    const u = new URL(String(url ?? '').trim());
    const proto = u.protocol.toLowerCase();
    const host = u.hostname.toLowerCase();
    let port = u.port;
    if ((proto === 'http:' && port === '80') || (proto === 'https:' && port === '443')) {
      port = '';
    }
    const portPart = port ? `:${port}` : '';
    const cleanPath = u.pathname.replace(/\/+$/, '') || '/';
    const kept = [];
    for (const [k, v] of u.searchParams.entries()) {
      const kl = k.toLowerCase();
      if (kl.startsWith('utm_') || TRACKING_QUERY_PARAMS.has(kl)) continue;
      kept.push([k, v]);
    }
    kept.sort((a, b) => {
      if (a[0] !== b[0]) return a[0] < b[0] ? -1 : 1;
      if (a[1] !== b[1]) return a[1] < b[1] ? -1 : 1;
      return 0;
    });
    const query =
      kept.length > 0
        ? `?${kept.map(([k, v]) => `${encodeURIComponent(k)}=${encodeURIComponent(v)}`).join('&')}`
        : '';
    return `${proto}//${host}${portPart}${cleanPath}${query}${u.hash}`;
  } catch {
    return null;
  }
}

/**
 * Match unbound slot containers to already-open browser tabs by exact URL or URL minus tracking params.
 * Pure function — preserves business query params (?project=A vs ?project=B) and path case.
 */
export function autoRebindSlotsByUrl({
  carriers = [],
  bindings = {},
  liveTabs = [],
  priorityWindowId = null
}) {
  const nextBindings = { ...bindings };
  const usedTabIds = new Set(
    Object.values(nextBindings)
      .filter((b) => b && b.tabId != null)
      .map((b) => b.tabId)
  );

  const orderedTabs =
    priorityWindowId != null
      ? [
          ...liveTabs.filter((t) => t.windowId === priorityWindowId),
          ...liveTabs.filter((t) => t.windowId !== priorityWindowId)
        ]
      : [...liveTabs];

  const unboundSlots = [];
  for (const c of carriers) {
    for (const s of c.slots || []) {
      if (nextBindings[s.id]?.tabId != null) continue;
      const targetUrl = normalizeUrl(s.url);
      if (!targetUrl) continue;
      unboundSlots.push({ slot: s, targetUrl });
    }
  }

  // Pass 1: exact normalized URL match
  for (const item of unboundSlots) {
    if (nextBindings[item.slot.id]) continue;
    const targetNorm = normCompareUrl(item.targetUrl);
    const match = orderedTabs.find((t) => {
      if (usedTabIds.has(t.id)) return false;
      const tabUrl = t.url || t.pendingUrl || '';
      return tabUrl && normCompareUrl(tabUrl) === targetNorm;
    });
    if (match) {
      usedTabIds.add(match.id);
      nextBindings[item.slot.id] = { tabId: match.id, lastAppliedUrl: item.targetUrl };
    }
  }

  // Pass 2: URL match ignoring only known tracking/notification query parameters
  for (const item of unboundSlots) {
    if (nextBindings[item.slot.id]) continue;
    const targetKey = urlTrackingStrippedKey(item.targetUrl);
    if (!targetKey) continue;
    const match = orderedTabs.find((t) => {
      if (usedTabIds.has(t.id)) return false;
      const tabUrl = t.url || t.pendingUrl || '';
      return tabUrl && urlTrackingStrippedKey(tabUrl) === targetKey;
    });
    if (match) {
      usedTabIds.add(match.id);
      nextBindings[item.slot.id] = { tabId: match.id, lastAppliedUrl: item.targetUrl };
    }
  }

  return nextBindings;
}

/**
 * Assign existing normal windows to unbound carriers:
 * - Unbound non-participating groups append directly into any unoccupied normal window without overwriting tabs.
 * - True blank new-tab windows may be replaced for participating or non-group slots when reuseBlankAnchor is enabled.
 * Pure function — zero chrome.* dependency.
 */
export function assignExistingHostWindows({
  anchorMode = 'followActive',
  anchorWinId = null,
  liveWindowIds = [],
  blankWindowIds = new Set(),
  occupiedWindowIds = new Set(),
  participating = [],
  nonParticipating = [],
  boundCarrierKeys = new Set(),
  reuseBlankAnchor = true
}) {
  const assignments = new Map();
  const taken = new Set(occupiedWindowIds);

  const orderedLiveIds = [
    ...liveWindowIds.filter((id) => id !== anchorWinId),
    ...(anchorWinId != null && liveWindowIds.includes(anchorWinId) ? [anchorWinId] : [])
  ];
  const nextFreeWindow = () => orderedLiveIds.find((id) => !taken.has(id)) ?? null;
  const nextFreeBlankWindow = () =>
    orderedLiveIds.find((id) => blankWindowIds.has(id) && !taken.has(id)) ?? null;

  const unboundNonPartGroups = nonParticipating.filter(
    (c) => c.kind === 'group' && !boundCarrierKeys.has(c.key)
  );
  const unboundNonPartOthers = nonParticipating.filter(
    (c) => c.kind !== 'group' && !boundCarrierKeys.has(c.key)
  );
  const unboundPart = participating.filter((c) => !boundCarrierKeys.has(c.key));

  if (
    anchorMode === 'followActive' &&
    reuseBlankAnchor &&
    anchorWinId != null &&
    blankWindowIds.has(anchorWinId) &&
    !taken.has(anchorWinId) &&
    participating.length > 0
  ) {
    assignments.set(participating[0].key, { windowId: anchorWinId, mode: 'replaceBlank' });
    taken.add(anchorWinId);
  }

  for (const c of unboundNonPartGroups) {
    const winId = nextFreeWindow();
    if (winId == null) break;
    assignments.set(c.key, { windowId: winId, mode: 'append' });
    taken.add(winId);
  }

  if (!reuseBlankAnchor) {
    return assignments;
  }

  for (const c of unboundNonPartOthers) {
    const winId = nextFreeBlankWindow();
    if (winId == null) break;
    assignments.set(c.key, { windowId: winId, mode: 'replaceBlank' });
    taken.add(winId);
  }

  for (const c of unboundPart) {
    if (assignments.has(c.key)) continue;
    const winId = nextFreeBlankWindow();
    if (winId == null) break;
    assignments.set(c.key, { windowId: winId, mode: 'replaceBlank' });
    taken.add(winId);
  }

  return assignments;
}

/**
 * Resolve which carriers participate in layout and how the anchor window is handled.
 * Pure function — shared between layout execution and UI minimap preview.
 */
export function resolveLayoutPlanSlots({
  carriers = [],
  bindings = {},
  liveTabWindowMap = new Map(),
  anchorWinInfo = null,
  reuseBlankAnchor = true,
  anchorMode = 'followActive'
}) {
  const participating = carriers.filter((c) => c.selected);
  const nonParticipating = carriers.filter((c) => !c.selected);

  const isCarrierBound = (carrier) =>
    carrier.slots.some((s) => {
      const b = bindings[s.id];
      return b && liveTabWindowMap.has(b.tabId);
    });

  const isAnchorBlank = Boolean(
    anchorWinInfo && anchorWinInfo.tabCount === 1 && anchorWinInfo.isBlank
  );

  if (anchorMode === 'lockedBounds') {
    const hasUnboundNonPartGroup = nonParticipating.some(
      (c) => c.kind === 'group' && !isCarrierBound(c)
    );
    const canReuseBlankAnchor = Boolean(
      !hasUnboundNonPartGroup &&
        isAnchorBlank &&
        reuseBlankAnchor &&
        participating.length > 0
    );
    return {
      participating,
      nonParticipating,
      anchorCarrier: null,
      uncheckedAnchorCarrier: null,
      canReuseBlankAnchor,
      keepExternalAnchor: false,
      orderedCarriers: [...participating]
    };
  }

  const anchorWinId = anchorWinInfo?.id ?? null;

  const carrierMatchesWindow = (carrier, winId) =>
    winId != null &&
    carrier.slots.some((s) => {
      const b = bindings[s.id];
      return b && liveTabWindowMap.get(b.tabId) === winId;
    });

  const anchorCarrier =
    participating.find((c) => carrierMatchesWindow(c, anchorWinId)) || null;
  const uncheckedAnchorCarrier = !anchorCarrier
    ? nonParticipating.find((c) => carrierMatchesWindow(c, anchorWinId)) || null
    : null;

  const canReuseBlankAnchor = Boolean(
    !anchorCarrier &&
      !uncheckedAnchorCarrier &&
      isAnchorBlank &&
      reuseBlankAnchor &&
      participating.length > 0
  );

  const keepExternalAnchor = Boolean(
    anchorWinInfo &&
      !anchorCarrier &&
      !uncheckedAnchorCarrier &&
      !canReuseBlankAnchor
  );

  const orderedCarriers = anchorCarrier
    ? [anchorCarrier, ...participating.filter((c) => c !== anchorCarrier)]
    : [...participating];

  return {
    participating,
    nonParticipating,
    anchorCarrier,
    uncheckedAnchorCarrier,
    canReuseBlankAnchor,
    keepExternalAnchor,
    orderedCarriers
  };
}

/**
 * Compute parameters for align-only operations across both UI and global shortcut triggers.
 * Pure function — zero chrome.* dependency.
 */
export function resolveAlignOnlyParams({
  preset,
  bindings = {},
  liveTabWindowMap = new Map(),
  anchorWindowId = null,
  orderPriority = 'groupsFirst'
}) {
  const carriers = buildWorkspaceCarriers(preset, orderPriority);
  const selectedWindowIds = [];
  const seenWinIds = new Set();

  for (const c of carriers) {
    if (!c.selected) continue;
    for (const s of c.slots) {
      const b = bindings[s.id];
      const winId = b ? liveTabWindowMap.get(b.tabId) : null;
      if (winId != null && !seenWinIds.has(winId)) {
        seenWinIds.add(winId);
        selectedWindowIds.push(winId);
        break;
      }
    }
  }

  const isLockedMode = Boolean(
    preset?.anchorMode === 'lockedBounds' && isValidBounds(preset?.lockedAnchorBounds)
  );

  const uncheckedAnchor = carriers.some(
    (c) =>
      !c.selected &&
      anchorWindowId != null &&
      c.slots.some((s) => {
        const b = bindings[s.id];
        return b && liveTabWindowMap.get(b.tabId) === anchorWindowId;
      })
  );

  const includeAnchorInLayout = isLockedMode
    ? false
    : !uncheckedAnchor || selectedWindowIds.includes(anchorWindowId);

  return {
    isLockedMode,
    anchorBoundsOverride: isLockedMode ? normalizeRect(preset.lockedAnchorBounds) : null,
    selectedWindowIds,
    includeAnchorInLayout
  };
}
