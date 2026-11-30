export const STORAGE_KEYS = Object.freeze({
  WORKSPACE: 'tiler_workspace_v3',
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
  wrapMode = 'anchor',
  maxPerRow = 0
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
  let colInRow = 1;
  let inOverflow = false;
  let cascadeIndex = 0;

  for (let i = 1; i < count; i += 1) {
    if (!inOverflow) {
      let nextLeft = curLeft + stepX;
      let nextTop = curTop;

      if (nextLeft + anchor.width > rightLimit || (maxPerRow > 0 && colInRow >= maxPerRow)) {
        nextLeft = rowStartX;
        nextTop = curTop + stepY;
        colInRow = 1;
      } else {
        colInRow += 1;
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
export function createDefaultPresetRule() {
  return {
    name: '',
    anchor: { type: 'followActive' },
    strategy: {
      type: 'tile',
      tile: { gap: 0, wrapMode: 'anchor' }
    }
  };
}

export function normalizeZoneRule(raw) {
  const r = raw && typeof raw === 'object' ? raw : createDefaultPresetRule();
  const name = String(r.name ?? '').trim();
  const validStrat = new Set(['tile', 'grid', 'cascade', 'stack', 'freeform']);
  const sType = validStrat.has(r.strategy?.type) ? r.strategy.type : 'tile';

  if (sType === 'freeform') {
    const d = r.anchor?.monitorArea?.display || {};
    return {
      name,
      anchor: {
        type: 'monitorArea',
        monitorArea: {
          display: {
            primary: Boolean(d.primary),
            label: String(d.label ?? '').trim(),
            width: Math.max(0, Math.round(Number(d.width) || 0)),
            height: Math.max(0, Math.round(Number(d.height) || 0)),
            fallbackIndex: Math.max(0, Math.round(Number(d.fallbackIndex) || 0))
          },
          areaPreset: 'full'
        }
      },
      strategy: { type: 'freeform' }
    };
  }

  const validAnchor = new Set(['monitorArea', 'fixedRect', 'followActive']);
  const aType = validAnchor.has(r.anchor?.type) ? r.anchor.type : 'followActive';
  let anchor;
  if (aType === 'monitorArea') {
    const ma = r.anchor?.monitorArea || {};
    const d = ma.display || {};
    const areaPreset =
      ma.areaPreset === 'leftHalf' || ma.areaPreset === 'rightHalf' ? ma.areaPreset : 'full';
    anchor = {
      type: 'monitorArea',
      monitorArea: {
        display: {
          primary: Boolean(d.primary),
          label: String(d.label ?? '').trim(),
          width: Math.max(0, Math.round(Number(d.width) || 0)),
          height: Math.max(0, Math.round(Number(d.height) || 0)),
          fallbackIndex: Math.max(0, Math.round(Number(d.fallbackIndex) || 0))
        },
        areaPreset
      }
    };
  } else if (aType === 'fixedRect') {
    anchor = {
      type: 'fixedRect',
      fixedRect: normalizeRect(r.anchor?.fixedRect || {})
    };
  } else {
    anchor = { type: 'followActive' };
  }

  const strategy = { type: sType };
  if (sType === 'grid') {
    const g = r.strategy?.grid || {};
    strategy.grid = {
      cols: Math.max(1, Math.min(12, Math.round(Number(g.cols) || 3))),
      rows: Math.max(1, Math.min(12, Math.round(Number(g.rows) || 2))),
      gap: Math.max(-20, Math.min(60, Math.round(Number(g.gap) || 0)))
    };
  } else if (sType === 'tile') {
    const t = r.strategy?.tile || {};
    const tile = {
      gap: Math.max(-20, Math.min(60, Math.round(Number(t.gap) || 0))),
      wrapMode: t.wrapMode === 'screenLeft' ? 'screenLeft' : 'anchor'
    };
    if (anchor.type === 'monitorArea') {
      if (Number(t.width) > 0) tile.width = Math.max(200, Math.min(3840, Math.round(Number(t.width))));
      if (Number(t.height) > 0) tile.height = Math.max(150, Math.min(2160, Math.round(Number(t.height))));
    }
    if (Number(t.maxPerRow) > 0) tile.maxPerRow = Math.min(24, Math.round(Number(t.maxPerRow)));
    if (t.breakByProfile) tile.breakByProfile = true;
    strategy.tile = tile;
  } else if (sType === 'cascade') {
    const c = r.strategy?.cascade || {};
    strategy.cascade = {
      offsetX: Math.max(8, Math.min(120, Math.round(Number(c.offsetX) || 28))),
      offsetY: Math.max(8, Math.min(120, Math.round(Number(c.offsetY) || 28)))
    };
  }

  return { name, anchor, strategy };
}

// HubApp.displaysSnapshot puts the primary first and stores cleanDisplayLabel
// in the fingerprint. Other displays keep their Chrome enumeration order.
function stripDisplaySizeSuffix(label) {
  return String(label ?? '').trim().replace(/\s+\(\d+[×x]\d+\)$/, '').trim();
}

function displayAreaForRef(displays, ref) {
  const ordered = [...displays].sort((a, b) => Number(!!b.isPrimary) - Number(!!a.isPrimary));
  const primary = ordered.find((d) => d.isPrimary);
  let display = ref.primary ? primary : null;
  if (!display && ref.label) {
    const refBase = stripDisplaySizeSuffix(ref.label);
    display = ordered.find((d, idx) => {
      const area = d.workArea || d.bounds;
      if (!area) return false;
      const name = String(d.name || '').trim();
      const device = /^\\\\\.\\DISPLAY(.*)$/i.exec(name);
      const base = device ? '显示器 ' + (device[1].trim() || idx + 1) : name || '显示器 ' + (idx + 1);
      const hubBase = base + (d.isPrimary ? ' [主屏]' : '');
      const hubLabel = hubBase + ' (' + area.width + '×' + area.height + ')';
      const labelMatches =
        ref.label === hubLabel ||
        ref.label === name ||
        refBase === hubBase ||
        (name && refBase === name);
      if (!labelMatches) return false;
      if (!ref.width || !ref.height) return true;
      return [area, d.bounds].some(
        (r) => r && r.width === ref.width && (r.height === ref.height || Math.abs(r.height - ref.height) <= 120)
      );
    });
  }
  display ||= ordered[ref.fallbackIndex] || primary || ordered[0];
  return display?.workArea || display?.bounds || DEFAULT_WORK_AREA;
}

function rectsOverlapArea(rect, area) {
  if (!rect || !area) return false;
  const rW = Math.max(1, Number(rect.width ?? 0));
  const rH = Math.max(1, Number(rect.height ?? 0));
  const aW = Math.max(1, Number(area.width ?? 0));
  const aH = Math.max(1, Number(area.height ?? 0));
  const ix = Math.max(0, Math.min(rect.left + rW, area.left + aW) - Math.max(rect.left, area.left));
  const iy = Math.max(0, Math.min(rect.top + rH, area.top + aH) - Math.max(rect.top, area.top));
  return ix > 0 && iy > 0;
}

export const FREEFORM_HUB_MESSAGE = '自由布局需要通过 Hub 执行';

// All coordinates are in Chrome logical pixels. Keep the full display for the
// minimap even when the rule uses a smaller area to place windows.
export function planDefaultRule({ rule, displays = [], activeBounds, count, winBorderComp = true, keepExternalAnchor = false, restoreActiveWindow = false }) {
  const { anchor, strategy } = normalizeZoneRule(rule);
  const border = winBorderComp ? 7 : 0;
  let start = anchor.type === 'fixedRect' ? anchor.fixedRect : activeBounds;
  const monitor = anchor.monitorArea;
  const workArea = monitor
    ? displayAreaForRef(displays, monitor.display)
    : start ? findDisplayForBounds(start, displays) : displayAreaForRef(displays, { primary: true });
  let area = { ...workArea };
  if (strategy.type === 'freeform') return { workArea, rects: [], error: FREEFORM_HUB_MESSAGE };

  if (anchor.type === 'followActive' && restoreActiveWindow && activeBounds?.state && activeBounds.state !== 'normal') {
    return { workArea, rects: [], error: '基准窗口还原后可预览布局' };
  }

  if (monitor) {
    const half = Math.floor(area.width / 2);
    if (monitor.areaPreset === 'leftHalf') area.width = Math.max(200, half);
    if (monitor.areaPreset === 'rightHalf') {
      area.left += half;
      area.width = Math.max(200, area.width - half);
    }
    let width = strategy.tile?.width || 654;
    let height = strategy.tile?.height || 520;
    if (strategy.type === 'stack') {
      width = area.width + 2 * border;
      height = area.height + border;
    } else if (strategy.type === 'cascade') {
      width = Math.max(360, area.width - 140);
      height = Math.max(300, area.height - 140);
      width = (width > 820 ? 720 : width) + 2 * border;
      height = (height > 820 ? 720 : height) + border;
    }
    start = {
      left: area.left - border, top: area.top,
      width: Math.min(width, area.width + 2 * border), height: Math.min(height, area.height + border)
    };
  } else if (!start) {
    start = {
      left: area.left - border, top: area.top,
      width: Math.min(640, area.width), height: Math.min(520, area.height)
    };
  } else {
    start = normalizeRect(start);
    if (anchor.type === 'followActive') {
      const hasAnyDisplayOverlap = displays.length === 0
        ? rectsOverlapArea(start, workArea)
        : displays.some((d) => rectsOverlapArea(start, d.bounds || d.workArea));
      if (!hasAnyDisplayOverlap) {
        start = {
          left: area.left - border,
          top: area.top,
          width: Math.min(start.width, area.width + 2 * border),
          height: Math.min(start.height, area.height + border)
        };
      }
    }
  }

  let rects;
  switch (strategy.type) {
    case 'grid': {
      const bounds = monitor ? area : {
        left: start.left + border, top: start.top,
        width: Math.max(200, start.width - 2 * border), height: Math.max(150, start.height - border)
      };
      rects = computeGridPositions({ bounds, count, winBorderComp, ...strategy.grid });
      break;
    }
    case 'stack':
      rects = Array.from({ length: count }, () => ({ ...start, overflowed: false }));
      break;
    case 'cascade': {
      const { offsetX, offsetY } = strategy.cascade;
      const maxLeft = area.left + area.width + border - start.width;
      const maxTop = area.top + area.height + border - start.height;
      const fit = 1 + Math.max(0, Math.floor(Math.min(
        (maxLeft - start.left) / offsetX, (maxTop - start.top) / offsetY
      )));
      rects = Array.from({ length: count }, (_, i) => ({
        ...start,
        left: Math.min(maxLeft, start.left + (i % fit) * offsetX),
        top: Math.min(maxTop, start.top + (i % fit) * offsetY),
        overflowed: i >= fit
      }));
      break;
    }
    default:
      rects = computeAlignedPositions({ anchorBounds: start, workArea: area, count, winBorderComp, ...strategy.tile });
  }
  if (keepExternalAnchor && activeBounds && rects.length) {
    rects[0] = { ...normalizeRect(activeBounds), overflowed: false };
  }
  return { workArea, rects };
}

/**
 * Compute grid positions directly for standalone single-extension mode.
 */
export function computeGridPositions({ bounds = DEFAULT_WORK_AREA, cols = 3, rows = 2, count = 0, gap = 0, winBorderComp = true }) {
  if (!count || count <= 0) return [];
  const c = Math.max(1, Math.round(cols));
  const r = Math.max(1, Math.round(rows));
  const waWidth = Math.max(200, Math.round(bounds.width ?? 1920));
  const waHeight = Math.max(150, Math.round(bounds.height ?? 1040));
  const compX = winBorderComp ? 14 : 0;
  const compY = winBorderComp ? 7 : 0;
  const edgeTolX = winBorderComp ? 7 : 0;
  const edgeTolY = winBorderComp ? 7 : 0;
  const minVisW = Math.max(180, 200 - compX);
  const minVisH = Math.max(140, 150 - compY);
  const visW = Math.max(minVisW, Math.floor((waWidth - gap * (c - 1)) / c));
  const visH = Math.max(minVisH, Math.floor((waHeight - gap * (r - 1)) / r));
  const cellW = visW + compX;
  const cellH = visH + compY;
  const startX = Math.round(bounds.left ?? 0) - edgeTolX;
  const startY = Math.round(bounds.top ?? 0);
  const rightLimit = Math.round(bounds.left ?? 0) + waWidth + edgeTolX;
  const bottomLimit = Math.round(bounds.top ?? 0) + waHeight + edgeTolY;
  const cap = c * r;
  const out = [];
  for (let i = 0; i < count; i += 1) {
    if (i < cap) {
      out.push({
        left: startX + (i % c) * (visW + gap),
        top: startY + Math.floor(i / c) * (visH + gap),
        width: cellW,
        height: cellH,
        overflowed: false
      });
    } else {
      const k = i - cap + 1;
      const fit = Math.max(1, Math.floor(Math.min(Math.max(0, rightLimit - cellW - startX), Math.max(0, bottomLimit - cellH - startY)) / CASCADE_STEP_PX));
      const off = CASCADE_STEP_PX * (((k - 1) % fit) + 1);
      out.push({
        left: Math.min(rightLimit - cellW, Math.max(startX, startX + off)),
        top: Math.min(bottomLimit - cellH, Math.max(startY, startY + off)),
        width: cellW,
        height: cellH,
        overflowed: true
      });
    }
  }
  return out;
}

/**
 * Convert a v3 preset's unified Carriers[] into ordered window carriers.
 */
export function buildWorkspaceCarriers(preset) {
  return (preset?.carriers || [])
    .filter((c) => Array.isArray(c.tabs) && c.tabs.length > 0)
    .map((c, idx) => ({
      id: c.id,
      key: c.id,
      kind: c.tabs.length > 1 ? 'group' : 'independent',
      label: c.name || c.tabs[0]?.name || labelForUrl(c.tabs[0]?.url) || `窗口 ${idx + 1}`,
      selected: c.selected !== false,
      slots: [...c.tabs],
      ext: c.ext
    }));
}

/**
 * Create a clean default v3 workspace configuration.
 */
export function createDefaultWorkspace() {
  return {
    version: 3,
    presets: [
      {
        id: 'preset-default',
        name: '默认方案',
        defaultRule: createDefaultPresetRule(),
        carriers: []
      }
    ],
    activePresetId: 'preset-default',
    urlTemplates: [
      { id: 'tpl-messenger', name: 'Messenger 小组', pattern: 'https://www.messenger.com/t/{id}', note: '' },
      { id: 'tpl-plain', name: '纯网址（无模板）', pattern: '', note: '' }
    ],
    options: {
      winBorderComp: true,
      reuseBlankAnchor: true,
      minimizeUnselected: false
    }
  };
}

/**
 * Validate and normalize an imported v3 workspace JSON config, preserving opaque carrier.ext.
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

  if (data.version !== 3) {
    if (Number.isInteger(data.version)) {
      throw new Error('不支持导入 v' + data.version + ' 配置，当前版本仅支持 v3 备份');
    }
    throw new Error('配置缺少有效的版本号，当前版本仅支持 v3 备份');
  }

  const defaults = createDefaultWorkspace();
  const presets = data.presets.map((p, pIdx) => {
    const carriers = Array.isArray(p?.carriers)
      ? p.carriers.map((c, cIdx) => {
          const tabs = Array.isArray(c?.tabs)
            ? c.tabs.map((s, sIdx) => ({
                id: typeof s?.id === 'string' && s.id.trim() ? s.id.trim() : makeUid(`tab-${pIdx}-${cIdx}-${sIdx}`),
                name: String(s?.name ?? '').trim() || `分页 ${sIdx + 1}`,
                url: String(s?.url ?? '').trim()
              }))
            : [];
          const out = {
            id: typeof c?.id === 'string' && c.id.trim() ? c.id.trim() : makeUid(`car-${pIdx}-${cIdx}`),
            name: String(c?.name ?? '').trim() || tabs[0]?.name || `窗口 ${cIdx + 1}`,
            selected: c?.selected !== false,
            tabs
          };
          if (c?.ext && typeof c.ext === 'object' && !Array.isArray(c.ext) && Object.keys(c.ext).length > 0) {
            out.ext = JSON.parse(JSON.stringify(c.ext));
          }
          return out;
        })
      : [];

    const defaultRule =
      p?.defaultRule && typeof p.defaultRule === 'object'
        ? normalizeZoneRule(p.defaultRule)
        : createDefaultPresetRule();

    return {
      id: typeof p?.id === 'string' && p.id.trim() ? p.id.trim() : makeUid(`preset-${pIdx}`),
      name: String(p?.name ?? '').trim() || `导入方案 ${pIdx + 1}`,
      defaultRule,
      carriers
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
    winBorderComp: rawOpts.winBorderComp !== false,
    reuseBlankAnchor: rawOpts.reuseBlankAnchor !== false,
    minimizeUnselected: Boolean(rawOpts.minimizeUnselected)
  };

  return {
    version: 3,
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
  anchorWindowId = null
}) {
  const carriers = buildWorkspaceCarriers(preset);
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

  const defAnchor = preset?.defaultRule?.anchor;
  const isLockedMode = Boolean(
    defAnchor?.type === 'monitorArea' || (defAnchor?.type === 'fixedRect' && isValidBounds(defAnchor.fixedRect))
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
    anchorBoundsOverride: defAnchor?.type === 'fixedRect' && isLockedMode ? normalizeRect(defAnchor.fixedRect) : null,
    selectedWindowIds,
    includeAnchorInLayout
  };
}
