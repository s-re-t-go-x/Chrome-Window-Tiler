import {
  STORAGE_KEYS,
  planDefaultRule,
  isBlankNewTabUrl,
  normalizeUrl,
  expandBatchEntriesDetailed,
  resolveBatchReplacementName,
  isLegacyPlainTemplate,
  getEditableTemplates,
  isSlotUrlDirty,
  buildWorkspaceCarriers,
  autoRebindSlotsByUrl,
  resolveLayoutPlanSlots,
  resolveAlignOnlyParams,
  createDefaultPresetRule,
  normalizeZoneRule,
  createDefaultWorkspace,
  validateAndNormalizeWorkspaceImport
} from '../core/layout-engine.js';
import { requestWorkspaceUpdate, workspaceFingerprint } from '../core/workspace-store.js';

function el(tag, props, ...children) {
  const node = document.createElement(tag);
  if (props) {
    for (const [k, v] of Object.entries(props)) {
      if (v == null || v === false) continue;
      if (k === 'dataset' && typeof v === 'object') Object.assign(node.dataset, v);
      else if (k === 'style' && typeof v === 'object') Object.assign(node.style, v);
      else if (k.startsWith('on') && typeof v === 'function') node.addEventListener(k.slice(2).toLowerCase(), v);
      else if (k in node) node[k] = v;
      else node.setAttribute(k, String(v));
    }
  }
  for (const child of children.flat()) {
    if (child == null || child === false) continue;
    node.appendChild(typeof child === 'string' || typeof child === 'number' ? document.createTextNode(String(child)) : child);
  }
  return node;
}

function readBatchPref(key, fallback) {
  try {
    if (typeof localStorage !== 'undefined' && typeof localStorage.getItem === 'function') {
      const val = localStorage.getItem(key);
      if (val !== null) return val;
    }
  } catch {
    // Ignore storage access failures
  }
  return fallback;
}

function writeBatchPref(key, value) {
  try {
    if (typeof localStorage !== 'undefined' && typeof localStorage.setItem === 'function') {
      localStorage.setItem(key, value);
    }
  } catch {
    // Ignore storage access failures
  }
}

const state = {
  workspace: createDefaultWorkspace(),
  bindings: {},                // { [slotId]: { tabId, lastAppliedUrl } }
  liveTabMap: new Map(),       // tabId -> tab
  windowSummaryMap: new Map(), // windowId -> { left, top, width, height, state, tabCount, activeTitle, isBlank }
  displays: [],
  lastActiveNormalWindowId: null,
  controllerWindowId: null,
  dragPayload: null,
  busy: false,
  pendingRenderAfterEdit: false,
  batchMode: readBatchPref('cwt_batch_mode', 'plain') === 'template' ? 'template' : 'plain',
  batchSelectedTemplateId: readBatchPref('cwt_batch_tpl_id', ''),
  batchWriteMode: 'replace',
  batchTrimExtras: false,
  showTemplateManager: false,
  lastDeletedTemplate: null
};

const els = {
  presetViewGroup: document.getElementById('presetViewGroup'),
  presetSelect: document.getElementById('presetSelect'),
  btnPresetNew: document.getElementById('btnPresetNew'),
  btnPresetRename: document.getElementById('btnPresetRename'),
  btnPresetDelete: document.getElementById('btnPresetDelete'),
  btnPresetCapture: document.getElementById('btnPresetCapture'),
  btnOpenIo: document.getElementById('btnOpenIo'),
  presetRenameRow: document.getElementById('presetRenameRow'),
  presetRenameInput: document.getElementById('presetRenameInput'),
  btnPresetRenameSave: document.getElementById('btnPresetRenameSave'),
  btnPresetRenameCancel: document.getElementById('btnPresetRenameCancel'),

  anchorLabel: document.getElementById('anchorLabel'),
  anchorMetrics: document.getElementById('anchorMetrics'),
  btnReread: document.getElementById('btnReread'),
  btnAnchorModeFollow: document.getElementById('btnAnchorModeFollow'),
  btnAnchorModeLocked: document.getElementById('btnAnchorModeLocked'),
  anchorFollowBox: document.getElementById('anchorFollowBox'),
  anchorLockedBox: document.getElementById('anchorLockedBox'),
  btnLockAnchorBounds: document.getElementById('btnLockAnchorBounds'),
  btnUpdateLockedFromActive: document.getElementById('btnUpdateLockedFromActive'),
  lockX: document.getElementById('lockX'),
  lockY: document.getElementById('lockY'),
  lockW: document.getElementById('lockW'),
  lockH: document.getElementById('lockH'),

  optGap: document.getElementById('optGap'),
  optWrapMode: document.getElementById('optWrapMode'),
  optWinBorderComp: document.getElementById('optWinBorderComp'),
  optReuseBlankAnchor: document.getElementById('optReuseBlankAnchor'),
  optMinimizeUnselected: document.getElementById('optMinimizeUnselected'),
  optAllowExtendedUrlSchemes: document.getElementById('optAllowExtendedUrlSchemes'),

  toastBanner: document.getElementById('toastBanner'),

  batchModal: document.getElementById('batchModal'),
  btnBatchClose: document.getElementById('btnBatchClose'),
  btnBatchCancel: document.getElementById('btnBatchCancel'),
  btnBatchModePlain: document.getElementById('btnBatchModePlain'),
  btnBatchModeTemplate: document.getElementById('btnBatchModeTemplate'),
  batchTemplateSection: document.getElementById('batchTemplateSection'),
  batchTemplateSelect: document.getElementById('batchTemplateSelect'),
  batchTemplateSummary: document.getElementById('batchTemplateSummary'),
  btnToggleTemplateMgr: document.getElementById('btnToggleTemplateMgr'),
  batchTemplateManager: document.getElementById('batchTemplateManager'),
  batchTemplateEditorFields: document.getElementById('batchTemplateEditorFields'),
  batchTemplateEmptyHint: document.getElementById('batchTemplateEmptyHint'),
  batchTemplateName: document.getElementById('batchTemplateName'),
  batchTemplateInput: document.getElementById('batchTemplateInput'),
  batchTemplateNote: document.getElementById('batchTemplateNote'),
  batchTemplateSaveState: document.getElementById('batchTemplateSaveState'),
  batchTemplateUndoBar: document.getElementById('batchTemplateUndoBar'),
  batchTemplateUndoText: document.getElementById('batchTemplateUndoText'),
  btnUndoDeleteTemplate: document.getElementById('btnUndoDeleteTemplate'),
  btnInsertTplId: document.getElementById('btnInsertTplId'),
  batchTemplateLiveTest: document.getElementById('batchTemplateLiveTest'),
  btnNewTemplate: document.getElementById('btnNewTemplate'),
  btnDeleteTemplate: document.getElementById('btnDeleteTemplate'),
  batchTargetSelect: document.getElementById('batchTargetSelect'),
  btnBatchWriteReplace: document.getElementById('btnBatchWriteReplace'),
  btnBatchWriteAppend: document.getElementById('btnBatchWriteAppend'),
  batchInputCaption: document.getElementById('batchInputCaption'),
  batchInputCount: document.getElementById('batchInputCount'),
  btnBatchClear: document.getElementById('btnBatchClear'),
  batchInputText: document.getElementById('batchInputText'),
  batchTrimRow: document.getElementById('batchTrimRow'),
  batchTrimExtras: document.getElementById('batchTrimExtras'),
  batchTrimHint: document.getElementById('batchTrimHint'),
  batchPreview: document.getElementById('batchPreview'),
  btnBatchApply: document.getElementById('btnBatchApply'),

  ioModal: document.getElementById('ioModal'),
  btnIoClose: document.getElementById('btnIoClose'),
  btnIoCancel: document.getElementById('btnIoCancel'),
  btnIoCopy: document.getElementById('btnIoCopy'),
  btnIoDownload: document.getElementById('btnIoDownload'),
  ioFileInput: document.getElementById('ioFileInput'),
  ioJsonText: document.getElementById('ioJsonText'),
  btnIoApply: document.getElementById('btnIoApply'),

  indCount: document.getElementById('indCount'),
  btnIndSelectAll: document.getElementById('btnIndSelectAll'),
  btnIndSelectNone: document.getElementById('btnIndSelectNone'),
  btnIndBatch: document.getElementById('btnIndBatch'),
  btnAddIndSlot: document.getElementById('btnAddIndSlot'),
  independentList: document.getElementById('independentList'),

  groupCount: document.getElementById('groupCount'),
  btnNewGroup: document.getElementById('btnNewGroup'),
  btnAllIndependent: document.getElementById('btnAllIndependent'),
  groupsList: document.getElementById('groupsList'),

  monitorMeta: document.getElementById('monitorMeta'),
  overflowBadge: document.getElementById('overflowBadge'),
  minimapCanvas: document.getElementById('minimapCanvas'),

  btnExecuteLayout: document.getElementById('btnExecuteLayout'),
  btnAlignOnly: document.getElementById('btnAlignOnly'),
  btnMergeAll: document.getElementById('btnMergeAll')
};

let toastTimer = null;
let saveWorkspaceTimer = null;
let workspaceBaseline = null;

function makeId(prefix) {
  return `${prefix}-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 6)}`;
}

const confirmArmTimers = new WeakMap();

function resetDangerArm(btn) {
  if (!btn || btn.dataset.confirmArmed !== '1') return;
  const timer = confirmArmTimers.get(btn);
  if (timer) {
    clearTimeout(timer);
    confirmArmTimers.delete(btn);
  }
  btn.textContent = btn.dataset.confirmOrigText || btn.textContent;
  btn.classList.remove('btn-danger');
  delete btn.dataset.confirmArmed;
  delete btn.dataset.confirmOrigText;
}

function confirmDangerClick(btn, confirmLabel) {
  if (!btn) return true;
  if (btn.dataset.confirmArmed === '1') {
    resetDangerArm(btn);
    return true;
  }
  btn.dataset.confirmArmed = '1';
  btn.dataset.confirmOrigText = btn.textContent;
  btn.textContent = confirmLabel;
  btn.classList.add('btn-danger');
  const timer = setTimeout(() => resetDangerArm(btn), 4000);
  confirmArmTimers.set(btn, timer);
  return false;
}

function showToast(text, isError = false) {
  els.toastBanner.textContent = text;
  els.toastBanner.classList.toggle('error', isError);
  els.toastBanner.classList.remove('hidden');
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => {
    els.toastBanner.classList.add('hidden');
  }, 3200);
}

function createGripIcon() {
  const svgNS = 'http://www.w3.org/2000/svg';
  const svg = document.createElementNS(svgNS, 'svg');
  svg.setAttribute('width', '12');
  svg.setAttribute('height', '14');
  svg.setAttribute('viewBox', '0 0 12 14');
  svg.setAttribute('fill', 'currentColor');
  const coords = [
    [3, 2.5], [9, 2.5],
    [3, 7],   [9, 7],
    [3, 11.5],[9, 11.5]
  ];
  for (const [cx, cy] of coords) {
    const c = document.createElementNS(svgNS, 'circle');
    c.setAttribute('cx', String(cx));
    c.setAttribute('cy', String(cy));
    c.setAttribute('r', '1.2');
    svg.appendChild(c);
  }
  return svg;
}

function attachHandleDrag(card, handle, onDragStart) {
  card.draggable = false;
  handle.addEventListener('mousedown', () => {
    card.draggable = true;
  });
  handle.addEventListener('mouseup', () => {
    card.draggable = false;
  });
  card.addEventListener('dragstart', (e) => {
    if (!card.draggable) {
      e.preventDefault();
      return;
    }
    onDragStart(e);
    card.classList.add('dragging');
  });
  card.addEventListener('dragend', () => {
    card.draggable = false;
    card.classList.remove('dragging');
    state.dragPayload = null;
  });
}

function getActivePreset() {
  const preset =
    state.workspace.presets.find((p) => p.id === state.workspace.activePresetId) ||
    state.workspace.presets[0];
  if (preset) {
    if (!preset.defaultRule) preset.defaultRule = createDefaultPresetRule();
    if (!Array.isArray(preset.carriers)) preset.carriers = [];
  }
  return preset;
}

function getPresetTileOpts(preset) {
  const tile = preset?.defaultRule?.strategy?.tile;
  return {
    gap: Number(tile?.gap) || 0,
    wrapMode: tile?.wrapMode === 'screenLeft' ? 'screenLeft' : 'anchor'
  };
}

function setPresetTileOpts(preset, { gap, wrapMode }) {
  preset.defaultRule = normalizeZoneRule(preset.defaultRule || createDefaultPresetRule());
  if (preset.defaultRule.strategy?.type !== 'tile') {
    return;
  }
  preset.defaultRule.strategy.tile = {
    ...(preset.defaultRule.strategy.tile || {}),
    gap: Math.max(-20, Math.min(60, Math.round(Number(gap) || 0))),
    wrapMode: wrapMode === 'screenLeft' ? 'screenLeft' : 'anchor'
  };
}

function isGroupCarrier(carrier) {
  if (!carrier) return false;
  const tabCount = Array.isArray(carrier.tabs) ? carrier.tabs.length : 0;
  return tabCount !== 1 || carrier.ext?.ui?.group === true;
}

function markGroupCarrier(carrier) {
  carrier.ext = { ...carrier.ext, ui: { ...carrier.ext?.ui, group: true } };
}

function getSingleTabCarriers(preset) {
  return (preset?.carriers || []).filter((c) => !isGroupCarrier(c));
}

function getGroupCarriers(preset) {
  return (preset?.carriers || []).filter((c) => isGroupCarrier(c));
}

const pendingSelfWrites = {
  workspace: new Set(),
  bindings: new Set()
};

function recordSelfWrite(bucket, value) {
  try {
    const serialized = bucket === 'workspace' ? workspaceFingerprint(value) : JSON.stringify(value);
    pendingSelfWrites[bucket].add(serialized);
    setTimeout(() => pendingSelfWrites[bucket].delete(serialized), 2000);
  } catch {
    // Ignore non-serializable payloads
  }
}

function isEditingCanvasInput() {
  const active = document.activeElement;
  if (!active || active.tagName !== 'INPUT') return false;
  return Boolean(els.independentList.contains(active) || els.groupsList.contains(active));
}

async function saveWorkspaceNow() {
  clearTimeout(saveWorkspaceTimer);
  saveWorkspaceTimer = null;
  const baseWorkspace = workspaceBaseline;
  let workspace;
  try {
    workspace = validateAndNormalizeWorkspaceImport(state.workspace);
  } catch (err) {
    showToast(err.message, true);
    return false;
  }
  if (workspaceFingerprint(workspace) === workspaceFingerprint(baseWorkspace)) return true;
  workspaceBaseline = workspace;
  recordSelfWrite('workspace', workspace);
  try {
    const saved = await requestWorkspaceUpdate({ kind: 'edit', baseWorkspace, workspace });
    if (workspaceBaseline === workspace) workspaceBaseline = saved;
    return true;
  } catch (err) {
    pendingSelfWrites.workspace.delete(workspaceFingerprint(workspace));
    if (workspaceBaseline === workspace) workspaceBaseline = baseWorkspace;
    showToast(err.message, true);
    return false;
  }
}

function scheduleSaveWorkspace() {
  clearTimeout(saveWorkspaceTimer);
  saveWorkspaceTimer = setTimeout(saveWorkspaceNow, 150);
}

function saveBindingsNow() {
  recordSelfWrite('bindings', state.bindings);
  chrome.storage.local.set({ [STORAGE_KEYS.BINDINGS]: state.bindings }).catch(() => {});
}

function syncOptionInputsFromState() {
  const opts = state.workspace.options;
  const preset = getActivePreset();
  const tileOpts = getPresetTileOpts(preset);
  const usesTile = preset?.defaultRule?.strategy?.type === 'tile';
  els.optGap.disabled = !usesTile;
  els.optWrapMode.disabled = !usesTile;
  els.optGap.value = String(tileOpts.gap);
  els.optWrapMode.value = tileOpts.wrapMode;
  els.optWinBorderComp.checked = opts.winBorderComp !== false;
  els.optReuseBlankAnchor.checked = opts.reuseBlankAnchor !== false;
  els.optMinimizeUnselected.checked = Boolean(opts.minimizeUnselected);
  if (els.optAllowExtendedUrlSchemes) {
    els.optAllowExtendedUrlSchemes.checked = Boolean(opts.allowExtendedUrlSchemes);
  }
}

async function loadFromStorage() {
  const stored = await chrome.storage.local.get([STORAGE_KEYS.WORKSPACE, STORAGE_KEYS.BINDINGS]);
  try {
    const exists = Object.hasOwn(stored, STORAGE_KEYS.WORKSPACE);
    const rawWorkspace = stored[STORAGE_KEYS.WORKSPACE];
    const workspace = exists
      ? validateAndNormalizeWorkspaceImport(rawWorkspace)
      : await requestWorkspaceUpdate({ kind: 'initialize' });
    workspaceBaseline = exists ? rawWorkspace : workspace;
    state.workspace = structuredClone(workspace);
  } catch {
    workspaceBaseline = null;
    state.workspace = createDefaultWorkspace();
    showToast('本地配置无法读取，已临时使用默认配置，可通过导入恢复', true);
  }
  state.bindings =
    stored?.[STORAGE_KEYS.BINDINGS] && typeof stored[STORAGE_KEYS.BINDINGS] === 'object'
      ? { ...stored[STORAGE_KEYS.BINDINGS] }
      : {};
  syncOptionInputsFromState();
}

function summarizeWindow(win) {
  const tabs = win.tabs || [];
  const activeTab = tabs.find((t) => t.active) || tabs[0];
  const activeUrl = activeTab ? activeTab.url || activeTab.pendingUrl || '' : '';
  return {
    left: Math.round(win.left ?? 0),
    top: Math.round(win.top ?? 0),
    width: Math.round(win.width ?? 640),
    height: Math.round(win.height ?? 520),
    state: win.state || 'normal',
    tabCount: tabs.length,
    activeTitle: activeTab?.title || activeUrl || '浏览器窗口',
    isBlank: tabs.length === 1 && isBlankNewTabUrl(activeUrl)
  };
}

async function refreshLiveBrowserState() {
  const [windows, displays] = await Promise.all([
    chrome.windows.getAll({ populate: true, windowTypes: ['normal'] }),
    chrome.system.display.getInfo()
  ]);

  state.displays = displays || [];
  state.windowSummaryMap.clear();
  state.liveTabMap.clear();

  const allLiveTabs = [];
  for (const win of windows) {
    state.windowSummaryMap.set(win.id, summarizeWindow(win));
    for (const tab of win.tabs || []) {
      state.liveTabMap.set(tab.id, tab);
      allLiveTabs.push(tab);
    }
  }

  let bindingsChanged = false;
  for (const [slotId, binding] of Object.entries(state.bindings)) {
    if (!binding || !state.liveTabMap.has(binding.tabId)) {
      delete state.bindings[slotId];
      bindingsChanged = true;
    }
  }

  const activePreset = getActivePreset();
  if (activePreset && allLiveTabs.length > 0) {
    const carriers = buildWorkspaceCarriers(activePreset);
    const rebound = autoRebindSlotsByUrl({
      carriers,
      bindings: state.bindings,
      liveTabs: allLiveTabs,
      priorityWindowId: state.lastActiveNormalWindowId
    });
    if (Object.keys(rebound).length !== Object.keys(state.bindings).length) {
      state.bindings = rebound;
      bindingsChanged = true;
    }
  }

  if (bindingsChanged) saveBindingsNow();
}

async function refreshLastActiveNormalWindowId() {
  try {
    const res = await chrome.runtime.sendMessage({ type: 'GET_LAST_ACTIVE_NORMAL_WINDOW' });
    if (res?.ok && res.windowId != null) {
      state.lastActiveNormalWindowId = res.windowId;
      return;
    }
  } catch {
    // Fallback
  }
  const focused = await chrome.windows.getLastFocused({ windowTypes: ['normal'] }).catch(() => null);
  state.lastActiveNormalWindowId = focused?.id ?? null;
}

function getAnchorSummary() {
  if (state.lastActiveNormalWindowId != null && state.windowSummaryMap.has(state.lastActiveNormalWindowId)) {
    return { id: state.lastActiveNormalWindowId, ...state.windowSummaryMap.get(state.lastActiveNormalWindowId) };
  }
  const first = state.windowSummaryMap.entries().next();
  if (first.done) return null;
  return { id: first.value[0], ...first.value[1] };
}

function isSlotBound(slot) {
  const b = state.bindings[slot.id];
  return Boolean(b && state.liveTabMap.has(b.tabId));
}

function focusBoundSlot(slot) {
  const b = state.bindings[slot.id];
  const liveTab = b ? state.liveTabMap.get(b.tabId) : null;
  if (!liveTab) return;
  chrome.tabs.update(liveTab.id, { active: true }).catch(() => {});
  chrome.windows.update(liveTab.windowId, { focused: true }).catch(() => {});
}

function renderAnchorAndPreview() {
  const preset = getActivePreset();
  const opts = state.workspace.options;
  const carriers = buildWorkspaceCarriers(preset);
  const anchorSummary = getAnchorSummary();

  const defAnchor = preset.defaultRule?.anchor;
  const lockedBounds = defAnchor?.type === 'fixedRect' ? defAnchor.fixedRect : null;
  const isLockedMode = Boolean(
    lockedBounds &&
      lockedBounds.width >= 200 &&
      lockedBounds.height >= 150
  );

  const isMonitor = defAnchor?.type === 'monitorArea';
  els.btnAnchorModeFollow.classList.toggle('active', !isLockedMode && !isMonitor);
  els.btnAnchorModeLocked.classList.toggle('active', isLockedMode);
  els.anchorFollowBox.classList.toggle('hidden', isLockedMode);
  els.anchorLockedBox.classList.toggle('hidden', !isLockedMode);

  if (isLockedMode) {
    if (document.activeElement !== els.lockX) els.lockX.value = String(lockedBounds.left);
    if (document.activeElement !== els.lockY) els.lockY.value = String(lockedBounds.top);
    if (document.activeElement !== els.lockW) els.lockW.value = String(lockedBounds.width);
    if (document.activeElement !== els.lockH) els.lockH.value = String(lockedBounds.height);
  } else {
    els.anchorMetrics.innerHTML = '';
    if (isMonitor) {
      const monitor = defAnchor.monitorArea;
      const half = { leftHalf: '左半屏', rightHalf: '右半屏' }[monitor.areaPreset] || '全屏';
      els.anchorLabel.textContent = [monitor.display.label || '指定显示器', half].join(' · ');
    } else if (anchorSummary) {
      const blankNote = anchorSummary.isBlank ? ' [空白页]' : '';
      const stateTag = anchorSummary.state !== 'normal' ? ` (${anchorSummary.state})` : '';
      els.anchorLabel.textContent = `${anchorSummary.activeTitle}${blankNote}`;

      const posPill = document.createElement('span');
      posPill.className = 'metric-pill';
      posPill.textContent = `位置 ${anchorSummary.left}, ${anchorSummary.top}`;

      const sizePill = document.createElement('span');
      sizePill.className = 'metric-pill';
      sizePill.textContent = `尺寸 ${anchorSummary.width} × ${anchorSummary.height}${stateTag}`;

      els.anchorMetrics.append(posPill, sizePill);
    } else {
      els.anchorLabel.textContent = '未检测到普通窗口（将使用主屏默认区域）';
      const defPill = document.createElement('span');
      defPill.className = 'metric-pill';
      defPill.textContent = '默认 640 × 520';
      els.anchorMetrics.appendChild(defPill);
    }
    els.btnLockAnchorBounds.disabled = !anchorSummary;
  }

  const liveTabWindowMap = new Map();
  for (const [tabId, tab] of state.liveTabMap.entries()) {
    liveTabWindowMap.set(tabId, tab.windowId);
  }

  const {
    keepExternalAnchor,
    anchorCarrier,
    canReuseBlankAnchor,
    orderedCarriers
  } = resolveLayoutPlanSlots({
    carriers,
    bindings: state.bindings,
    liveTabWindowMap,
    anchorWinInfo: anchorSummary,
    reuseBlankAnchor: opts.reuseBlankAnchor,
    anchorMode: isLockedMode || isMonitor ? 'lockedBounds' : 'followActive'
  });

  const totalSlots = Math.max(1, (keepExternalAnchor ? 1 : 0) + orderedCarriers.length);

  const { rects, workArea, error } = planDefaultRule({
    rule: preset.defaultRule, displays: state.displays, activeBounds: anchorSummary,
    count: totalSlots, winBorderComp: opts.winBorderComp, keepExternalAnchor,
    restoreActiveWindow: Boolean(anchorCarrier || canReuseBlankAnchor)
  });
  els.monitorMeta.textContent = `(${workArea.width}×${workArea.height})`;
  const overflowCount = rects.filter((r) => r.overflowed).length;
  if (error || overflowCount > 0) {
    els.overflowBadge.textContent = error || `超出叠放 ${overflowCount} 个`;
    els.overflowBadge.classList.remove('hidden');
  } else {
    els.overflowBadge.classList.add('hidden');
  }

  const labels = [];
  if (keepExternalAnchor) {
    labels.push({ short: '★基准', full: anchorSummary.activeTitle || '上一激活窗口' });
    orderedCarriers.forEach((c, idx) => {
      labels.push({ short: String(idx + 2), full: c.label });
    });
  } else if (orderedCarriers.length > 0) {
    orderedCarriers.forEach((c, idx) => {
      labels.push({ short: idx === 0 ? '★1' : String(idx + 1), full: c.label });
    });
  } else {
    labels.push({ short: '★基准', full: '等待添加容器' });
  }

  const canvas = els.minimapCanvas;
  canvas.innerHTML = '';
  const canvasW = canvas.clientWidth || 268;
  const canvasH = canvas.clientHeight || 148;
  const scale = Math.min(canvasW / workArea.width, canvasH / workArea.height);
  const drawW = workArea.width * scale;
  const drawH = workArea.height * scale;
  const offsetX = (canvasW - drawW) / 2;
  const offsetY = (canvasH - drawH) / 2;

  rects.forEach((rect, idx) => {
    const tile = document.createElement('div');
    tile.className = 'minimap-tile';
    if (idx === 0) tile.classList.add('is-anchor');
    else if (rect.overflowed) tile.classList.add('is-overflow');

    tile.style.left = `${Math.round(offsetX + (rect.left - workArea.left) * scale)}px`;
    tile.style.top = `${Math.round(offsetY + (rect.top - workArea.top) * scale)}px`;
    tile.style.width = `${Math.max(12, Math.round(rect.width * scale))}px`;
    tile.style.height = `${Math.max(12, Math.round(rect.height * scale))}px`;
    tile.textContent = labels[idx]?.short || String(idx + 1);
    tile.title = `${labels[idx]?.full || ''}\n${rect.width}×${rect.height} @ (${rect.left}, ${rect.top})`;
    canvas.appendChild(tile);
  });

  const orderMap = new Map();
  let seq = 0;
  for (const c of orderedCarriers) {
    seq += 1;
    orderMap.set(c.key, `#${seq}`);
  }
  for (const c of carriers) {
    if (!orderMap.has(c.key)) orderMap.set(c.key, '—');
  }
  return orderMap;
}

function renderPresetSelect() {
  const preset = getActivePreset();
  els.presetSelect.innerHTML = '';
  for (const p of state.workspace.presets) {
    const opt = document.createElement('option');
    opt.value = p.id;
    opt.textContent = p.name;
    if (p.id === preset.id) opt.selected = true;
    els.presetSelect.appendChild(opt);
  }
  els.btnPresetDelete.disabled = state.workspace.presets.length <= 1;
}

function moveSlotToIndependent(slotId, sourceGroupId, { deferCommit = false } = {}) {
  const preset = getActivePreset();
  const srcGroup = preset.carriers.find((c) => c.id === sourceGroupId);
  if (!srcGroup || !Array.isArray(srcGroup.tabs)) return;
  const idx = srcGroup.tabs.findIndex((s) => s.id === slotId);
  if (idx < 0) return;
  markGroupCarrier(srcGroup);
  const [slot] = srcGroup.tabs.splice(idx, 1);
  preset.carriers.push({
    id: makeId('car'),
    name: slot.name || '',
    selected: true,
    tabs: [
      {
        id: slot.id,
        name: slot.name,
        url: slot.url
      }
    ]
  });
  if (!deferCommit) {
    saveWorkspaceNow();
    render();
  }
}

function moveSlotToGroup(slotId, targetGroupId, sourceGroupId = null) {
  const preset = getActivePreset();
  let targetGroup = preset.carriers.find((c) => c.id === targetGroupId);
  if (!targetGroup) {
    targetGroup = {
      id: makeId('car'),
      name: `窗口组 ${getGroupCarriers(preset).length + 1}`,
      selected: true,
      tabs: []
    };
    preset.carriers.push(targetGroup);
  }
  markGroupCarrier(targetGroup);

  let movedSlot = null;
  if (sourceGroupId) {
    const srcGroup = preset.carriers.find((c) => c.id === sourceGroupId);
    if (srcGroup && Array.isArray(srcGroup.tabs)) {
      const gIdx = srcGroup.tabs.findIndex((s) => s.id === slotId);
      if (gIdx >= 0) {
        markGroupCarrier(srcGroup);
        [movedSlot] = srcGroup.tabs.splice(gIdx, 1);
      }
    }
  } else {
    const singleIdx = preset.carriers.findIndex(
      (c) => !isGroupCarrier(c) && c.tabs.length === 1 && c.tabs[0].id === slotId
    );
    if (singleIdx >= 0) {
      const [removedCarrier] = preset.carriers.splice(singleIdx, 1);
      movedSlot = removedCarrier.tabs[0];
    }
  }

  if (!movedSlot) return;
  targetGroup.tabs.push({
    id: movedSlot.id,
    name: movedSlot.name,
    url: movedSlot.url
  });
  saveWorkspaceNow();
  render();
}

function reorderCarrier(dragCarrierId, targetCarrierId) {
  if (dragCarrierId === targetCarrierId) return;
  const carriers = getActivePreset().carriers;
  const fromIdx = carriers.findIndex((c) => c.id === dragCarrierId);
  const toIdx = carriers.findIndex((c) => c.id === targetCarrierId);
  if (fromIdx < 0 || toIdx < 0) return;
  const [moved] = carriers.splice(fromIdx, 1);
  carriers.splice(toIdx, 0, moved);
  saveWorkspaceNow();
  render();
}

function reorderGroupSlot(groupId, dragSlotId, targetSlotId) {
  if (dragSlotId === targetSlotId) return;
  const grp = getActivePreset().carriers.find((c) => c.id === groupId);
  if (!grp || !Array.isArray(grp.tabs)) return;
  const fromIdx = grp.tabs.findIndex((s) => s.id === dragSlotId);
  const toIdx = grp.tabs.findIndex((s) => s.id === targetSlotId);
  if (fromIdx < 0 || toIdx < 0) return;
  const [moved] = grp.tabs.splice(fromIdx, 1);
  grp.tabs.splice(toIdx, 0, moved);
  saveWorkspaceNow();
  render();
}

function createStatusDotAndNav(slot, urlInput) {
  const bound = isSlotBound(slot);
  const binding = state.bindings[slot.id];

  const dot = document.createElement('button');
  dot.type = 'button';
  dot.className = `status-dot${bound ? ' is-bound' : ''}`;
  dot.title = bound
    ? '已打开（点击定位到该标签页）'
    : '未打开（执行排版时自动打开）';
  if (bound) {
    dot.addEventListener('click', () => focusBoundSlot(slot));
  }

  const navBtn = document.createElement('button');
  navBtn.type = 'button';
  navBtn.className = 'btn nav-btn';
  navBtn.textContent = '↻ 跳转';
  navBtn.title = '地址已修改，点击立即让已绑定的标签页跳转到此新地址';
  const updateDirtyUi = () => {
    const dirty = bound && isSlotUrlDirty(slot, binding);
    navBtn.classList.toggle('hidden', !dirty);
    urlInput.classList.toggle('is-dirty', dirty);
  };
  updateDirtyUi();

  navBtn.addEventListener('click', async () => {
    const res = await chrome.runtime.sendMessage({
      type: 'NAVIGATE_SLOT',
      payload: { slot, binding: state.bindings[slot.id] }
    });
    if (!res?.ok) {
      showToast(res?.error || '跳转失败', true);
      return;
    }
    state.bindings = res.bindings || state.bindings;
    await refreshLiveBrowserState();
    render();
    showToast(`已跳转到 ${res.url}`);
  });

  return { dot, navBtn, updateDirtyUi };
}

function renderIndependentSlots(orderMap) {
  const preset = getActivePreset();
  const singleCarriers = getSingleTabCarriers(preset);
  const groupCarriers = getGroupCarriers(preset);
  els.indCount.textContent = String(singleCarriers.length);

  const container = els.independentList;
  container.innerHTML = '';

  if (singleCarriers.length === 0) {
    const empty = document.createElement('div');
    empty.className = 'empty-hint';
    empty.textContent = '暂无独立窗口分页，点击右上角「+ 添加分页」或「批量贴入」';
    container.appendChild(empty);
    return;
  }

  for (const carrier of singleCarriers) {
    const slot = carrier.tabs[0];
    const row = document.createElement('div');
    row.className = `slot-row${carrier.selected === false ? ' is-excluded' : ''}`;

    const handle = document.createElement('span');
    handle.className = 'drag-handle';
    handle.title = '拖拽调整顺序或拖入下方窗口组';
    handle.appendChild(createGripIcon());

    attachHandleDrag(row, handle, (e) => {
      state.dragPayload = { kind: 'ind-slot', slotId: slot.id, carrierId: carrier.id };
      e.dataTransfer.effectAllowed = 'move';
      e.dataTransfer.setData('text/plain', carrier.id);
    });

    row.addEventListener('dragover', (e) => {
      if (state.dragPayload?.kind === 'ind-slot') e.preventDefault();
    });
    row.addEventListener('drop', (e) => {
      if (state.dragPayload?.kind === 'ind-slot') {
        e.preventDefault();
        e.stopPropagation();
        reorderCarrier(state.dragPayload.carrierId, carrier.id);
      }
    });

    const check = document.createElement('input');
    check.type = 'checkbox';
    check.className = 'row-check';
    check.checked = carrier.selected !== false;
    check.title = '是否参与排版';
    check.addEventListener('change', () => {
      carrier.selected = check.checked;
      saveWorkspaceNow();
      render();
    });

    const badge = document.createElement('span');
    badge.className = `order-badge${carrier.selected !== false ? ' is-active' : ''}`;
    badge.textContent = orderMap.get(carrier.id) || '—';

    const urlInput = document.createElement('input');
    urlInput.type = 'text';
    urlInput.className = 'slot-url-input';
    urlInput.value = slot.url || '';
    urlInput.placeholder = '输入网址（留空则开空白页占位）';

    const { dot, navBtn, updateDirtyUi } = createStatusDotAndNav(slot, urlInput);

    urlInput.addEventListener('input', () => {
      slot.url = urlInput.value;
      updateDirtyUi();
      scheduleSaveWorkspace();
    });

    const nameInput = document.createElement('input');
    nameInput.type = 'text';
    nameInput.className = 'slot-name-input';
    nameInput.value = slot.name || carrier.name || '';
    nameInput.placeholder = '分页名称';
    nameInput.addEventListener('input', () => {
      slot.name = nameInput.value;
      carrier.name = nameInput.value;
      scheduleSaveWorkspace();
    });

    row.append(handle, check, badge, dot, nameInput, urlInput, navBtn);

    if (groupCarriers.length > 1) {
      const sel = document.createElement('select');
      sel.className = 'select-control target-group-select';
      for (const g of groupCarriers) {
        const opt = document.createElement('option');
        opt.value = g.id;
        opt.textContent = g.name || '窗口组';
        sel.appendChild(opt);
      }
      const mergeBtn = document.createElement('button');
      mergeBtn.type = 'button';
      mergeBtn.className = 'btn btn-subtle btn-xs';
      mergeBtn.textContent = '归入';
      mergeBtn.addEventListener('click', () => moveSlotToGroup(slot.id, sel.value));
      row.append(sel, mergeBtn);
    } else {
      const mergeBtn = document.createElement('button');
      mergeBtn.type = 'button';
      mergeBtn.className = 'btn btn-subtle btn-xs';
      mergeBtn.textContent = '归入组';
      mergeBtn.title = groupCarriers.length === 1 ? `归入 ${groupCarriers[0].name || '窗口组'}` : '新建组并归入';
      mergeBtn.addEventListener('click', () => moveSlotToGroup(slot.id, groupCarriers[0]?.id || null));
      row.append(mergeBtn);
    }

    const delBtn = document.createElement('button');
    delBtn.type = 'button';
    delBtn.className = 'btn btn-icon btn-danger-hover';
    delBtn.textContent = '×';
    delBtn.title = '删除分页';
    delBtn.addEventListener('click', () => {
      preset.carriers = preset.carriers.filter((c) => c.id !== carrier.id);
      delete state.bindings[slot.id];
      saveWorkspaceNow();
      saveBindingsNow();
      render();
    });
    row.appendChild(delBtn);

    container.appendChild(row);
  }
}

function renderGroups(orderMap) {
  const preset = getActivePreset();
  const groups = getGroupCarriers(preset);
  els.groupCount.textContent = `${groups.length}组`;

  const container = els.groupsList;
  container.innerHTML = '';

  if (groups.length === 0) {
    const empty = document.createElement('div');
    empty.className = 'empty-hint';
    empty.textContent = '暂无非独立窗口组，点右上角「+ 新建组」把多个分页放入同一窗口';
    container.appendChild(empty);
    return;
  }

  for (const grp of groups) {
    const card = document.createElement('div');
    card.className = `group-card${grp.selected === false ? ' is-excluded' : ''}`;

    card.addEventListener('dragover', (e) => {
      if (state.dragPayload) {
        e.preventDefault();
        card.classList.add('drag-over');
      }
    });
    card.addEventListener('dragleave', (e) => {
      if (!card.contains(e.relatedTarget)) card.classList.remove('drag-over');
    });
    card.addEventListener('drop', (e) => {
      e.preventDefault();
      card.classList.remove('drag-over');
      const p = state.dragPayload;
      if (!p) return;
      if (p.kind === 'ind-slot') {
        moveSlotToGroup(p.slotId, grp.id);
      } else if (p.kind === 'grp-slot' && p.groupId !== grp.id) {
        moveSlotToGroup(p.slotId, grp.id, p.groupId);
      } else if (p.kind === 'grp-card') {
        reorderCarrier(p.groupId, grp.id);
      }
    });

    const header = document.createElement('div');
    header.className = 'group-header';

    const handle = document.createElement('span');
    handle.className = 'drag-handle';
    handle.title = '拖拽调整窗口组顺序';
    handle.appendChild(createGripIcon());

    attachHandleDrag(card, handle, (e) => {
      state.dragPayload = { kind: 'grp-card', groupId: grp.id };
      e.dataTransfer.effectAllowed = 'move';
      e.dataTransfer.setData('text/plain', grp.id);
    });

    const check = document.createElement('input');
    check.type = 'checkbox';
    check.className = 'row-check';
    check.checked = grp.selected !== false;
    check.title = '勾选则整组参与排版，取消勾选则整组不参与';
    check.addEventListener('change', () => {
      grp.selected = check.checked;
      saveWorkspaceNow();
      render();
    });

    const badge = document.createElement('span');
    badge.className = `order-badge${grp.selected !== false ? ' is-active' : ''}`;
    badge.textContent = orderMap.get(grp.id) || '—';

    const nameInput = document.createElement('input');
    nameInput.type = 'text';
    nameInput.className = 'group-name-input';
    nameInput.value = grp.name || '';
    nameInput.placeholder = '窗口组名称';
    nameInput.addEventListener('input', () => {
      grp.name = nameInput.value;
      scheduleSaveWorkspace();
    });

    const countPill = document.createElement('span');
    countPill.className = 'count-pill';
    countPill.textContent = `${grp.tabs.length}页`;

    const addSlotBtn = document.createElement('button');
    addSlotBtn.type = 'button';
    addSlotBtn.className = 'btn btn-primary-soft btn-xs';
    addSlotBtn.textContent = '+ 添加分页';
    addSlotBtn.addEventListener('click', () => {
      markGroupCarrier(grp);
      grp.tabs.push({
        id: makeId('tab'),
        name: `分页 ${grp.tabs.length + 1}`,
        url: ''
      });
      saveWorkspaceNow();
      render();
    });

    const batchBtn = document.createElement('button');
    batchBtn.type = 'button';
    batchBtn.className = 'btn btn-subtle btn-xs';
    batchBtn.textContent = '批量贴入';
    batchBtn.addEventListener('click', () => openBatchModal(`group:${grp.id}`));

    const splitAllBtn = document.createElement('button');
    splitAllBtn.type = 'button';
    splitAllBtn.className = 'btn btn-ghost btn-xs';
    splitAllBtn.textContent = '整组独立';
    splitAllBtn.addEventListener('click', () => {
      const ids = grp.tabs.map((s) => s.id);
      for (const id of ids) moveSlotToIndependent(id, grp.id, { deferCommit: true });
      saveWorkspaceNow();
      render();
    });

    const delGrpBtn = document.createElement('button');
    delGrpBtn.type = 'button';
    delGrpBtn.className = 'btn btn-icon btn-danger-hover';
    delGrpBtn.textContent = '×';
    delGrpBtn.title = '删除窗口组';
    delGrpBtn.addEventListener('click', () => {
      for (const s of grp.tabs) delete state.bindings[s.id];
      preset.carriers = preset.carriers.filter((c) => c.id !== grp.id);
      saveWorkspaceNow();
      saveBindingsNow();
      render();
    });

    header.append(handle, check, badge, nameInput, countPill, addSlotBtn, batchBtn, splitAllBtn, delGrpBtn);
    card.appendChild(header);

    const slotsWrap = document.createElement('div');
    slotsWrap.className = 'group-slots';

    if (grp.tabs.length === 0) {
      const emptyGrp = document.createElement('div');
      emptyGrp.className = 'empty-hint';
      emptyGrp.textContent = '空窗口组：可从上方拖入分页，或点「+ 添加分页」「批量贴入」';
      slotsWrap.appendChild(emptyGrp);
    } else {
      for (const slot of grp.tabs) {
        const row = document.createElement('div');
        row.className = 'slot-row';

        const sHandle = document.createElement('span');
        sHandle.className = 'drag-handle';
        sHandle.title = '拖拽调整分页顺序或移到其他组/独立区';
        sHandle.appendChild(createGripIcon());

        attachHandleDrag(row, sHandle, (e) => {
          e.stopPropagation();
          state.dragPayload = { kind: 'grp-slot', slotId: slot.id, groupId: grp.id };
          e.dataTransfer.effectAllowed = 'move';
          e.dataTransfer.setData('text/plain', slot.id);
        });

        row.addEventListener('dragover', (e) => {
          if (state.dragPayload?.kind === 'grp-slot' && state.dragPayload.groupId === grp.id) {
            e.preventDefault();
          }
        });
        row.addEventListener('drop', (e) => {
          if (state.dragPayload?.kind === 'grp-slot' && state.dragPayload.groupId === grp.id) {
            e.preventDefault();
            e.stopPropagation();
            reorderGroupSlot(grp.id, state.dragPayload.slotId, slot.id);
          }
        });

        const urlInput = document.createElement('input');
        urlInput.type = 'text';
        urlInput.className = 'slot-url-input';
        urlInput.value = slot.url || '';
        urlInput.placeholder = '输入网址（留空则开空白页占位）';

        const { dot, navBtn, updateDirtyUi } = createStatusDotAndNav(slot, urlInput);
        urlInput.addEventListener('input', () => {
          slot.url = urlInput.value;
          updateDirtyUi();
          scheduleSaveWorkspace();
        });

        const nameIn = document.createElement('input');
        nameIn.type = 'text';
        nameIn.className = 'slot-name-input';
        nameIn.value = slot.name || '';
        nameIn.placeholder = '分页名称';
        nameIn.addEventListener('input', () => {
          slot.name = nameIn.value;
          scheduleSaveWorkspace();
        });

        const splitBtn = document.createElement('button');
        splitBtn.type = 'button';
        splitBtn.className = 'btn btn-subtle btn-xs';
        splitBtn.textContent = '↗ 独立';
        splitBtn.addEventListener('click', () => moveSlotToIndependent(slot.id, grp.id));

        const delSlotBtn = document.createElement('button');
        delSlotBtn.type = 'button';
        delSlotBtn.className = 'btn btn-icon btn-danger-hover';
        delSlotBtn.textContent = '×';
        delSlotBtn.title = '删除分页';
        delSlotBtn.addEventListener('click', () => {
          markGroupCarrier(grp);
          grp.tabs = grp.tabs.filter((s) => s.id !== slot.id);
          delete state.bindings[slot.id];
          saveWorkspaceNow();
          saveBindingsNow();
          render();
        });

        row.append(sHandle, dot, nameIn, urlInput, navBtn, splitBtn, delSlotBtn);
        slotsWrap.appendChild(row);
      }
    }

    card.appendChild(slotsWrap);
    container.appendChild(card);
  }
}

function populateBatchTargets(preferredTarget = null) {
  const preset = getActivePreset();
  const prev = preferredTarget || els.batchTargetSelect.value || 'independent';
  els.batchTargetSelect.innerHTML = '';

  const indOpt = document.createElement('option');
  indOpt.value = 'independent';
  indOpt.textContent = '独立窗口';
  els.batchTargetSelect.appendChild(indOpt);

  for (const g of getGroupCarriers(preset)) {
    const opt = document.createElement('option');
    opt.value = `group:${g.id}`;
    opt.textContent = `窗口组：${g.name || '未命名'}`;
    els.batchTargetSelect.appendChild(opt);
  }

  const opts = Array.from(els.batchTargetSelect.options || els.batchTargetSelect.children || []);
  const hasPrev = opts.some((o) => o.value === prev);
  els.batchTargetSelect.value = hasPrev ? prev : 'independent';
}

function formatTemplateOptionLabel(t) {
  const name = (t.name || '').trim() || '未命名模板';
  const note = (t.note || '').trim();
  return note ? `${name} (${note})` : name;
}

function getSelectedTemplate() {
  const templates = getEditableTemplates(state.workspace.urlTemplates);
  const targetId = els.batchTemplateSelect.value || state.batchSelectedTemplateId;
  return templates.find((t) => t.id === targetId) || templates[0] || null;
}

function getActiveBatchPattern() {
  if (state.batchMode !== 'template') return '';
  return getSelectedTemplate()?.pattern || '';
}

function getTargetExistingCount(targetVal) {
  const preset = getActivePreset();
  if (!preset) return 0;
  if (targetVal === 'independent') {
    return getSingleTabCarriers(preset).length;
  }
  if (String(targetVal || '').startsWith('group:')) {
    const grpId = targetVal.slice('group:'.length);
    const grp = preset.carriers.find((c) => c.id === grpId);
    return Array.isArray(grp?.tabs) ? grp.tabs.length : 0;
  }
  return 0;
}

function syncTemplateInputsFromSelected() {
  const templates = getEditableTemplates(state.workspace.urlTemplates);
  const tpl = getSelectedTemplate();
  const hasTemplate = Boolean(tpl);

  els.batchTemplateEditorFields.classList.toggle('hidden', !hasTemplate);
  els.batchTemplateEmptyHint.classList.toggle('hidden', hasTemplate);
  els.btnDeleteTemplate.disabled = templates.length === 0;

  if (tpl) {
    state.batchSelectedTemplateId = tpl.id;
    writeBatchPref('cwt_batch_tpl_id', tpl.id);
    els.batchTemplateName.value = tpl.name || '';
    els.batchTemplateInput.value = tpl.pattern || '';
    els.batchTemplateNote.value = tpl.note || '';
    const patternText = (tpl.pattern || '').trim();
    const noteText = (tpl.note || '').trim();
    const baseText = patternText || '未填写规则';
    els.batchTemplateSummary.textContent = noteText ? `${baseText} · ${noteText}` : baseText;
    els.batchTemplateSummary.title = els.batchTemplateSummary.textContent;
    updateTemplateLiveTest(patternText);
  } else {
    els.batchTemplateName.value = '';
    els.batchTemplateInput.value = '';
    els.batchTemplateNote.value = '';
    els.batchTemplateSummary.textContent = '暂无可用模板，请先新建';
    els.batchTemplateSummary.title = '';
    updateTemplateLiveTest('');
  }
  syncTemplateUndoBar();
}

function populateTemplateSelect(selectedId = null) {
  const templates = getEditableTemplates(state.workspace.urlTemplates);
  const prev = selectedId || state.batchSelectedTemplateId || els.batchTemplateSelect.value;
  els.batchTemplateSelect.innerHTML = '';

  if (templates.length === 0) {
    const emptyOpt = document.createElement('option');
    emptyOpt.value = '';
    emptyOpt.textContent = '暂无模板';
    els.batchTemplateSelect.appendChild(emptyOpt);
    els.batchTemplateSelect.value = '';
    els.batchTemplateSelect.disabled = true;
  } else {
    els.batchTemplateSelect.disabled = false;
    for (const t of templates) {
      const opt = document.createElement('option');
      opt.value = t.id;
      opt.textContent = formatTemplateOptionLabel(t);
      els.batchTemplateSelect.appendChild(opt);
    }
    if (templates.some((t) => t.id === prev)) {
      els.batchTemplateSelect.value = prev;
    } else {
      els.batchTemplateSelect.value = templates[0].id;
    }
  }
  syncTemplateInputsFromSelected();
}

function hasBareTokenLines(rawText) {
  const lines = String(rawText ?? '').split(/\r?\n/);
  for (const rawLine of lines) {
    const line = rawLine.trim();
    if (!line || line.startsWith('#')) continue;
    let token = line;
    const tabIdx = line.indexOf('\t');
    if (tabIdx !== -1) {
      const left = line.slice(0, tabIdx).trim();
      const right = line.slice(tabIdx + 1).trim();
      if (left && right) token = right;
    } else if (!line.includes('://')) {
      const parts = line.split(/[,，]/).map((s) => s.trim()).filter(Boolean);
      if (parts.length === 2) token = parts[1];
    }
    if (token && !/^[a-zA-Z][a-zA-Z0-9+.-]*:\/\//.test(token) && !token.startsWith('about:')) {
      return true;
    }
  }
  return false;
}

function updateTemplateLiveTest(patternText) {
  if (!els.batchTemplateLiveTest) return;
  const trimmed = String(patternText || '').trim();
  if (!trimmed) {
    els.batchTemplateLiveTest.textContent = '未填写规则：粘贴纯 ID 时将按普通网址解析';
    els.batchTemplateLiveTest.classList.add('is-warn');
    return;
  }
  const sample = expandBatchEntriesDetailed('100012345678', trimmed)[0];
  const hasPlaceholder = /\{id\}/i.test(trimmed);
  els.batchTemplateLiveTest.classList.remove('is-warn');
  els.batchTemplateLiveTest.textContent = hasPlaceholder
    ? `试拼：100012345678 → ${sample?.url || ''}`
    : `试拼（末尾追加）：100012345678 → ${sample?.url || ''}`;
}

function syncTemplateUndoBar() {
  if (!els.batchTemplateUndoBar) return;
  const deleted = state.lastDeletedTemplate;
  els.batchTemplateUndoBar.classList.toggle('hidden', !deleted);
  if (deleted && els.batchTemplateUndoText) {
    els.batchTemplateUndoText.textContent = `已删除模板「${deleted.name || '未命名模板'}」`;
  }
}

function renderStructuredBatchPreview(container, { entries, warnMsg, isReplace, existingCount, willDeleteCount }) {
  container.innerHTML = '';
  container.classList.toggle('is-warn', Boolean(warnMsg));

  if (warnMsg) {
    const warnEl = document.createElement('div');
    warnEl.textContent = warnMsg;
    container.appendChild(warnEl);
  }

  if (entries.length === 0) {
    if (!warnMsg) {
      container.textContent = '粘贴内容后这里会实时预览解析结果';
    }
    return;
  }

  const replaceCount = isReplace ? Math.min(entries.length, existingCount) : 0;
  const addCount = isReplace ? Math.max(0, entries.length - existingCount) : entries.length;

  const headRow = document.createElement('div');
  headRow.className = 'batch-preview-head';

  const addPill = (text, cls) => {
    const pill = document.createElement('span');
    pill.className = `preview-stat-pill ${cls}`;
    pill.textContent = text;
    headRow.appendChild(pill);
  };
  addPill(`识别 ${entries.length} 条`, '');
  if (replaceCount > 0) addPill(`替换 ${replaceCount}`, 'is-replace');
  if (addCount > 0) addPill(`新增 ${addCount}`, 'is-add');
  if (willDeleteCount > 0) addPill(`删除多余 ${willDeleteCount}`, 'is-del');
  container.appendChild(headRow);

  const list = document.createElement('div');
  list.className = 'batch-preview-list';
  const maxShow = 4;
  entries.slice(0, maxShow).forEach((entry, i) => {
    const row = document.createElement('div');
    row.className = 'batch-preview-item';

    const idxEl = document.createElement('span');
    idxEl.className = 'preview-idx';
    idxEl.textContent = `${i + 1}.`;

    const opEl = document.createElement('span');
    const rowIsReplace = isReplace && i < existingCount;
    opEl.className = `preview-op-tag ${rowIsReplace ? 'is-replace' : 'is-add'}`;
    opEl.textContent = rowIsReplace ? '替换' : '新增';

    const nameEl = document.createElement('span');
    nameEl.className = 'preview-name';
    nameEl.textContent = entry.name;
    nameEl.title = entry.name;

    const arrowEl = document.createElement('span');
    arrowEl.className = 'preview-arrow';
    arrowEl.textContent = '→';

    const urlEl = document.createElement('span');
    urlEl.className = 'preview-url mono';
    urlEl.textContent = entry.url;
    urlEl.title = entry.url;

    row.appendChild(idxEl);
    row.appendChild(opEl);
    row.appendChild(nameEl);
    row.appendChild(arrowEl);
    row.appendChild(urlEl);
    list.appendChild(row);
  });
  container.appendChild(list);

  if (entries.length > maxShow) {
    container.appendChild(el('div', { className: 'batch-preview-more' }, `… 其余 ${entries.length - maxShow} 条将在写入时一并处理`));
  }
}

function updateBatchPreview() {
  const isTemplateMode = state.batchMode === 'template';
  const pattern = getActiveBatchPattern();
  const rawVal = els.batchInputText.value || '';
  const allowExtendedSchemes = Boolean(state.workspace?.options?.allowExtendedUrlSchemes);
  const entries = expandBatchEntriesDetailed(rawVal, pattern, { allowExtendedSchemes });
  const blockedExtendedCount = allowExtendedSchemes
    ? 0
    : Math.max(0, expandBatchEntriesDetailed(rawVal, pattern, { allowExtendedSchemes: true }).length - entries.length);
  const targetVal = els.batchTargetSelect.value || 'independent';
  const existingCount = getTargetExistingCount(targetVal);
  const isReplace = state.batchWriteMode === 'replace';

  if (els.batchInputCount) {
    els.batchInputCount.classList.toggle('hidden', entries.length === 0);
    els.batchInputCount.textContent = `已识别 ${entries.length} 条`;
  }
  if (els.btnBatchClear) {
    els.btnBatchClear.classList.toggle('hidden', rawVal.trim().length === 0);
  }

  // Trim row & apply button copy + danger guardrail
  const showTrim = isReplace && existingCount > 0;
  const willDeleteCount = showTrim && state.batchTrimExtras && entries.length > 0 && entries.length < existingCount
    ? existingCount - entries.length
    : 0;
  els.batchTrimRow.classList.toggle('hidden', !showTrim);
  els.batchTrimRow.classList.toggle('is-danger', willDeleteCount > 0);
  if (showTrim) {
    if (entries.length === 0) {
      els.batchTrimHint.textContent = `目标当前已有 ${existingCount} 项`;
    } else if (entries.length < existingCount) {
      const extraCount = existingCount - entries.length;
      els.batchTrimHint.textContent = state.batchTrimExtras
        ? `将替换前 ${entries.length} 项，并删除后 ${extraCount} 项`
        : `将替换前 ${entries.length} 项，保留后 ${extraCount} 项`;
    } else if (entries.length === existingCount) {
      els.batchTrimHint.textContent = `将全部逐项替换（共 ${existingCount} 项）`;
    } else {
      els.batchTrimHint.textContent = `替换前 ${existingCount} 项，额外新增 ${entries.length - existingCount} 项`;
    }
  }

  els.btnBatchApply.classList.toggle('btn-danger', willDeleteCount > 0);
  els.btnBatchApply.classList.toggle('btn-primary', willDeleteCount === 0);

  if (entries.length > 0) {
    if (isReplace) {
      els.btnBatchApply.textContent =
        willDeleteCount > 0
          ? `替换并删除 ${willDeleteCount} 项 (${entries.length})`
          : `替换写入 (${entries.length})`;
    } else {
      els.btnBatchApply.textContent = `追加写入 (${entries.length})`;
    }
  } else {
    els.btnBatchApply.textContent = isReplace ? '替换写入' : '追加写入';
  }

  const editableTemplates = getEditableTemplates(state.workspace.urlTemplates);
  let warnMsg = '';
  if (isTemplateMode && editableTemplates.length === 0) {
    warnMsg = '当前还没有可用模板，请点击上方「管理模板 → + 新建」创建一个模板';
  } else if (isTemplateMode && !pattern.trim() && entries.length > 0 && hasBareTokenLines(rawVal)) {
    warnMsg = '当前模板规则为空，纯 ID 会被按普通网址解析；请在「管理模板」中填写规则';
  } else if (blockedExtendedCount > 0) {
    warnMsg = `已拦截 ${blockedExtendedCount} 条非常规协议链接（如需使用，可在「排版参数 → 高级选项」中放行）`;
  }

  renderStructuredBatchPreview(els.batchPreview, {
    entries,
    warnMsg,
    isReplace,
    existingCount,
    willDeleteCount
  });
}

function syncBatchUi() {
  const isTemplate = state.batchMode === 'template';
  const isReplace = state.batchWriteMode === 'replace';

  els.btnBatchModePlain.classList.toggle('active', !isTemplate);
  els.btnBatchModePlain.setAttribute('aria-pressed', String(!isTemplate));
  els.btnBatchModeTemplate.classList.toggle('active', isTemplate);
  els.btnBatchModeTemplate.setAttribute('aria-pressed', String(isTemplate));

  els.batchTemplateSection.classList.toggle('hidden', !isTemplate);
  els.batchTemplateManager.classList.toggle('hidden', !isTemplate || !state.showTemplateManager);
  els.btnToggleTemplateMgr.classList.toggle('is-active', isTemplate && state.showTemplateManager);
  els.btnToggleTemplateMgr.textContent = state.showTemplateManager ? '完成' : '管理模板';

  els.btnBatchWriteReplace.classList.toggle('active', isReplace);
  els.btnBatchWriteReplace.setAttribute('aria-pressed', String(isReplace));
  els.btnBatchWriteAppend.classList.toggle('active', !isReplace);
  els.btnBatchWriteAppend.setAttribute('aria-pressed', String(!isReplace));

  if (isTemplate) {
    els.batchInputCaption.innerHTML =
      '每行一个 ID（或完整网址；支持表格复制 <code>名称 + ID</code> 两列，<code>#</code> 开头为注释）';
    els.batchInputText.placeholder = '例如：\n100012345678\n客户A组\t100087654321\nhttps://example.com';
  } else {
    els.batchInputCaption.innerHTML =
      '每行一个网址，直接粘贴即可（支持表格复制 <code>名称 + 网址</code> 两列，<code>#</code> 开头为注释）';
    els.batchInputText.placeholder = '例如：\nhttps://example.com\n客户A组\thttps://example.com/a\ngithub.com';
  }

  updateBatchPreview();
}

function openBatchModal(targetValue = 'independent') {
  els.ioModal.classList.add('hidden');
  els.batchModal.classList.remove('hidden');
  state.batchWriteMode = 'replace';
  state.batchTrimExtras = false;
  state.showTemplateManager = false;
  state.lastDeletedTemplate = null;
  els.batchTrimExtras.checked = false;
  populateTemplateSelect();
  populateBatchTargets(targetValue);
  syncBatchUi();
  els.batchInputText.focus?.();
}

function openIoModal() {
  els.batchModal.classList.add('hidden');
  els.ioJsonText.value = JSON.stringify(state.workspace, null, 2);
  els.ioModal.classList.remove('hidden');
}

function closeAllModals() {
  els.batchModal.classList.add('hidden');
  els.ioModal.classList.add('hidden');
}

function render() {
  renderPresetSelect();
  const orderMap = renderAnchorAndPreview();
  renderIndependentSlots(orderMap);
  renderGroups(orderMap);
}

function setBusy(busy) {
  state.busy = busy;
  els.btnExecuteLayout.disabled = busy;
  els.btnAlignOnly.disabled = busy;
  els.btnMergeAll.disabled = busy;
}

function bindEvents() {
  // Preset controls
  els.presetSelect.addEventListener('change', async () => {
    const presetId = els.presetSelect.value;
    try {
      if (saveWorkspaceTimer !== null && !(await saveWorkspaceNow())) {
        els.presetSelect.value = state.workspace.activePresetId;
        return;
      }
      const workspace = await requestWorkspaceUpdate({ kind: 'select', presetId });
      workspaceBaseline = workspace;
      state.workspace = structuredClone(workspace);
      syncOptionInputsFromState();
      render();
    } catch (err) {
      els.presetSelect.value = state.workspace.activePresetId;
      showToast(err.message, true);
    }
  });

  els.btnPresetNew.addEventListener('click', () => {
    const newPreset = {
      id: makeId('preset'),
      name: `方案 ${state.workspace.presets.length + 1}`,
      defaultRule: createDefaultPresetRule(),
      carriers: []
    };
    state.workspace.presets.push(newPreset);
    state.workspace.activePresetId = newPreset.id;
    syncOptionInputsFromState();
    saveWorkspaceNow();
    render();
    showToast(`已新建方案「${newPreset.name}」`);
  });

  els.btnPresetRename.addEventListener('click', () => {
    const preset = getActivePreset();
    els.presetRenameInput.value = preset.name;
    els.presetViewGroup.classList.add('hidden');
    els.presetRenameRow.classList.remove('hidden');
    els.presetRenameInput.focus();
    els.presetRenameInput.select();
  });

  const finishRename = (commit) => {
    if (commit) {
      const val = els.presetRenameInput.value.trim();
      if (val) {
        getActivePreset().name = val;
        saveWorkspaceNow();
        render();
      }
    }
    els.presetRenameRow.classList.add('hidden');
    els.presetViewGroup.classList.remove('hidden');
  };
  els.btnPresetRenameSave.addEventListener('click', () => finishRename(true));
  els.btnPresetRenameCancel.addEventListener('click', () => finishRename(false));
  els.presetRenameInput.addEventListener('keydown', (e) => {
    if (e.key === 'Enter') finishRename(true);
    if (e.key === 'Escape') finishRename(false);
  });

  els.btnPresetDelete.addEventListener('click', () => {
    if (state.workspace.presets.length <= 1) return;
    if (!confirmDangerClick(els.btnPresetDelete, '确认删除？')) return;
    const removed = getActivePreset();
    for (const c of removed.carriers || []) {
      for (const s of c.tabs || []) delete state.bindings[s.id];
    }
    state.workspace.presets = state.workspace.presets.filter((p) => p.id !== removed.id);
    state.workspace.activePresetId = state.workspace.presets[0].id;
    syncOptionInputsFromState();
    saveWorkspaceNow();
    saveBindingsNow();
    render();
    showToast(`已删除方案「${removed.name}」`);
  });

  els.btnPresetCapture.addEventListener('click', async () => {
    const expectedActivePresetId = state.workspace.activePresetId;
    try {
      if (saveWorkspaceTimer !== null && !(await saveWorkspaceNow())) return;
      await refreshLastActiveNormalWindowId();
      const captured = await requestWorkspaceUpdate({
        kind: 'capture', expectedActivePresetId, anchorWindowId: state.lastActiveNormalWindowId
      });
      await loadFromStorage();
      await refreshLiveBrowserState();
      render();
      showToast(`已捕获 ${captured.independentCount} 个独立分页和 ${captured.groupCount} 个窗口组`);
    } catch (err) {
      showToast(err.message, true);
    }
  });

  // Modal triggers & close handlers
  els.btnIndBatch.addEventListener('click', () => openBatchModal('independent'));
  els.btnBatchClose.addEventListener('click', closeAllModals);
  els.btnBatchCancel.addEventListener('click', closeAllModals);

  els.btnOpenIo.addEventListener('click', openIoModal);
  els.btnIoClose.addEventListener('click', closeAllModals);
  els.btnIoCancel.addEventListener('click', closeAllModals);

  els.batchModal.addEventListener('click', (e) => {
    if (e.target === els.batchModal) closeAllModals();
  });
  els.ioModal.addEventListener('click', (e) => {
    if (e.target === els.ioModal) closeAllModals();
  });
  document.addEventListener('keydown', (e) => {
    if (e.key === 'Escape') closeAllModals();
  });

  // IO modal actions
  els.btnIoCopy.addEventListener('click', async () => {
    const txt = JSON.stringify(state.workspace, null, 2);
    els.ioJsonText.value = txt;
    try {
      await navigator.clipboard.writeText(txt);
      showToast('已复制 JSON 配置到剪贴板');
    } catch {
      els.ioJsonText.select();
      showToast('请按 Ctrl+C 复制选中文本');
    }
  });

  els.btnIoDownload.addEventListener('click', () => {
    const txt = JSON.stringify(state.workspace, null, 2);
    const blob = new Blob([txt], { type: 'application/json' });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = 'chrome-window-tiler-config.json';
    a.click();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
    showToast('已导出 JSON 配置文件');
  });

  els.ioFileInput.addEventListener('change', async () => {
    const file = els.ioFileInput.files?.[0];
    if (!file) return;
    try {
      if (file.size > 4 * 1024 * 1024) {
        showToast('JSON 配置文件过大（超过 4MB 限制）', true);
        return;
      }
      els.ioJsonText.value = await file.text();
      showToast('已读取文件，点击「覆盖导入配置」即可应用');
    } catch {
      showToast('读取文件失败', true);
    } finally {
      els.ioFileInput.value = '';
    }
  });

  els.btnIoApply.addEventListener('click', async () => {
    try {
      const normalized = validateAndNormalizeWorkspaceImport(els.ioJsonText.value);
      const resetExtendedSchemes = Boolean(normalized.options?.allowExtendedUrlSchemes);
      if (normalized.options) {
        normalized.options.allowExtendedUrlSchemes = false;
      }
      if (!confirmDangerClick(els.btnIoApply, '确认覆盖导入？')) return;
      clearTimeout(saveWorkspaceTimer);
      saveWorkspaceTimer = null;
      const workspace = await requestWorkspaceUpdate({ kind: 'replace', workspace: normalized });
      workspaceBaseline = workspace;
      state.workspace = structuredClone(workspace);
      state.bindings = {};
      syncOptionInputsFromState();
      saveBindingsNow();
      closeAllModals();
      render();
      showToast(
        resetExtendedSchemes
          ? `已成功导入 ${normalized.presets.length} 个方案配置（出于安全考虑，已将「允许非常规协议链接」重置为关闭）`
          : `已成功导入 ${normalized.presets.length} 个方案配置`
      );
    } catch (err) {
      showToast(err?.message || '导入失败', true);
    }
  });

  // Options & anchor
  els.btnReread.addEventListener('click', async () => {
    await refreshLastActiveNormalWindowId();
    await refreshLiveBrowserState();
    render();
    showToast('已刷新上一激活窗口尺寸与位置');
  });

  els.btnAnchorModeFollow.addEventListener('click', () => {
    const preset = getActivePreset();
    preset.defaultRule = normalizeZoneRule({
      ...preset.defaultRule,
      anchor: { type: 'followActive' }
    });
    saveWorkspaceNow();
    render();
  });

  els.btnAnchorModeLocked.addEventListener('click', () => {
    const preset = getActivePreset();
    const existing = preset.defaultRule?.anchor?.fixedRect;
    const summary = getAnchorSummary();
    const fixedRect =
      existing && existing.width >= 200 && existing.height >= 150
        ? existing
        : summary
          ? {
              left: summary.left,
              top: summary.top,
              width: Math.max(200, summary.width),
              height: Math.max(150, summary.height)
            }
          : { left: 0, top: 0, width: 640, height: 520 };
    preset.defaultRule = normalizeZoneRule({
      ...preset.defaultRule,
      anchor: { type: 'fixedRect', fixedRect }
    });
    saveWorkspaceNow();
    render();
  });

  const lockFromActiveWindow = async () => {
    await refreshLastActiveNormalWindowId();
    await refreshLiveBrowserState();
    const summary = getAnchorSummary();
    if (!summary) {
      showToast('当前没有检测到普通窗口', true);
      return;
    }
    const preset = getActivePreset();
    const fixedRect = {
      left: summary.left,
      top: summary.top,
      width: Math.max(200, summary.width),
      height: Math.max(150, summary.height)
    };
    preset.defaultRule = normalizeZoneRule({
      ...preset.defaultRule,
      anchor: { type: 'fixedRect', fixedRect }
    });
    saveWorkspaceNow();
    render();
    showToast(`已锁定固定基准 (${fixedRect.width}×${fixedRect.height})`);
  };

  els.btnLockAnchorBounds.addEventListener('click', lockFromActiveWindow);
  els.btnUpdateLockedFromActive.addEventListener('click', lockFromActiveWindow);

  const handleLockedInput = () => {
    const preset = getActivePreset();
    const fixedRect = {
      left: Math.round(Number(els.lockX.value) || 0),
      top: Math.round(Number(els.lockY.value) || 0),
      width: Math.max(200, Math.round(Number(els.lockW.value) || 640)),
      height: Math.max(150, Math.round(Number(els.lockH.value) || 520))
    };
    preset.defaultRule = normalizeZoneRule({
      ...preset.defaultRule,
      anchor: { type: 'fixedRect', fixedRect }
    });
    scheduleSaveWorkspace();
    renderAnchorAndPreview();
  };

  els.lockX.addEventListener('input', handleLockedInput);
  els.lockY.addEventListener('input', handleLockedInput);
  els.lockW.addEventListener('input', handleLockedInput);
  els.lockH.addEventListener('input', handleLockedInput);

  const handleTileChange = () => {
    setPresetTileOpts(getActivePreset(), {
      gap: Number(els.optGap.value) || 0,
      wrapMode: els.optWrapMode.value
    });
    saveWorkspaceNow();
    render();
  };

  const handleOptionChange = () => {
    state.workspace.options.winBorderComp = els.optWinBorderComp.checked;
    state.workspace.options.reuseBlankAnchor = els.optReuseBlankAnchor.checked;
    state.workspace.options.minimizeUnselected = els.optMinimizeUnselected.checked;
    if (els.optAllowExtendedUrlSchemes) {
      state.workspace.options.allowExtendedUrlSchemes = els.optAllowExtendedUrlSchemes.checked;
    }
    saveWorkspaceNow();
    render();
  };

  els.optGap.addEventListener('input', handleTileChange);
  els.optWrapMode.addEventListener('change', handleTileChange);
  els.optWinBorderComp.addEventListener('change', handleOptionChange);
  els.optReuseBlankAnchor.addEventListener('change', handleOptionChange);
  els.optMinimizeUnselected.addEventListener('change', handleOptionChange);
  els.optAllowExtendedUrlSchemes?.addEventListener('change', handleOptionChange);

  // Batch modal actions
  els.btnBatchModePlain.addEventListener('click', () => {
    state.batchMode = 'plain';
    writeBatchPref('cwt_batch_mode', 'plain');
    syncBatchUi();
    els.batchInputText.focus?.();
  });

  els.btnBatchModeTemplate.addEventListener('click', () => {
    state.batchMode = 'template';
    writeBatchPref('cwt_batch_mode', 'template');
    populateTemplateSelect();
    syncBatchUi();
    els.batchInputText.focus?.();
  });

  els.btnToggleTemplateMgr.addEventListener('click', () => {
    state.showTemplateManager = !state.showTemplateManager;
    syncBatchUi();
    if (state.showTemplateManager && getSelectedTemplate()) {
      els.batchTemplateInput.focus?.();
    }
  });

  els.btnBatchWriteReplace.addEventListener('click', () => {
    state.batchWriteMode = 'replace';
    syncBatchUi();
  });

  els.btnBatchWriteAppend.addEventListener('click', () => {
    state.batchWriteMode = 'append';
    syncBatchUi();
  });

  els.batchTargetSelect.addEventListener('change', updateBatchPreview);

  els.batchTrimExtras.addEventListener('change', () => {
    state.batchTrimExtras = Boolean(els.batchTrimExtras.checked);
    updateBatchPreview();
  });

  els.batchTemplateSelect.addEventListener('change', () => {
    syncTemplateInputsFromSelected();
    updateBatchPreview();
  });

  const updateCurrentTemplateField = () => {
    const tpl = getSelectedTemplate();
    if (!tpl) return;
    tpl.name = els.batchTemplateName.value;
    tpl.pattern = els.batchTemplateInput.value;
    tpl.note = els.batchTemplateNote.value;
    const opts = Array.from(els.batchTemplateSelect.options || els.batchTemplateSelect.children || []);
    const activeOpt = opts.find((o) => o.value === tpl.id);
    if (activeOpt) {
      activeOpt.textContent = formatTemplateOptionLabel(tpl);
    }
    const patternText = (tpl.pattern || '').trim();
    const noteText = (tpl.note || '').trim();
    const baseText = patternText || '未填写规则';
    els.batchTemplateSummary.textContent = noteText ? `${baseText} · ${noteText}` : baseText;
    els.batchTemplateSummary.title = els.batchTemplateSummary.textContent;
    updateTemplateLiveTest(patternText);
    if (els.batchTemplateSaveState) els.batchTemplateSaveState.textContent = '已自动保存';
    scheduleSaveWorkspace();
    updateBatchPreview();
  };

  els.batchTemplateName.addEventListener('input', updateCurrentTemplateField);
  els.batchTemplateInput.addEventListener('input', updateCurrentTemplateField);
  els.batchTemplateNote.addEventListener('input', updateCurrentTemplateField);
  els.btnInsertTplId?.addEventListener('click', () => {
    const input = els.batchTemplateInput;
    if (!input) return;
    const val = input.value || '';
    const start = typeof input.selectionStart === 'number' ? input.selectionStart : val.length;
    const end = typeof input.selectionEnd === 'number' ? input.selectionEnd : val.length;
    input.value = val.slice(0, start) + '{id}' + val.slice(end);
    updateCurrentTemplateField();
    input.focus?.();
    if (typeof input.setSelectionRange === 'function') {
      input.setSelectionRange(start + 4, start + 4);
    }
  });
  els.btnBatchClear?.addEventListener('click', () => {
    els.batchInputText.value = '';
    updateBatchPreview();
    els.batchInputText.focus?.();
  });
  els.batchInputText.addEventListener('input', updateBatchPreview);
  els.batchInputText.addEventListener('keydown', (e) => {
    if ((e.ctrlKey || e.metaKey) && e.key === 'Enter') {
      e.preventDefault?.();
      els.btnBatchApply.click?.();
    }
  });

  els.btnNewTemplate.addEventListener('click', () => {
    const templates = state.workspace.urlTemplates || [];
    const editableCount = getEditableTemplates(templates).length;
    const newTpl = {
      id: makeId('tpl'),
      name: `模板 ${editableCount + 1}`,
      pattern: '',
      note: ''
    };
    templates.push(newTpl);
    state.workspace.urlTemplates = templates;
    state.batchSelectedTemplateId = newTpl.id;
    state.showTemplateManager = true;
    state.lastDeletedTemplate = null;
    saveWorkspaceNow();
    populateTemplateSelect(newTpl.id);
    syncBatchUi();
    els.batchTemplateName.focus?.();
    els.batchTemplateName.select?.();
    showToast(`已新建模板「${newTpl.name}」`);
  });

  els.btnDeleteTemplate.addEventListener('click', () => {
    const tpl = getSelectedTemplate();
    if (!tpl) return;
    state.lastDeletedTemplate = { ...tpl };
    state.workspace.urlTemplates = (state.workspace.urlTemplates || []).filter((t) => t.id !== tpl.id);
    if (state.workspace.urlTemplates.length === 0) {
      state.workspace.urlTemplates.push({
        id: 'tpl-plain',
        name: '纯网址（无模板）',
        pattern: '',
        note: ''
      });
    }
    state.batchSelectedTemplateId = '';
    saveWorkspaceNow();
    populateTemplateSelect();
    syncBatchUi();
    showToast('已删除该模板，可在编辑区撤销');
  });

  els.btnUndoDeleteTemplate?.addEventListener('click', () => {
    const restored = state.lastDeletedTemplate;
    if (!restored) return;
    const list = (state.workspace.urlTemplates || []).filter((t) => !isLegacyPlainTemplate(t));
    list.push({ ...restored });
    state.workspace.urlTemplates = list;
    state.batchSelectedTemplateId = restored.id;
    state.lastDeletedTemplate = null;
    saveWorkspaceNow();
    populateTemplateSelect(restored.id);
    syncBatchUi();
    showToast(`已恢复模板「${restored.name || '未命名模板'}」`);
  });

  const applyBatchPaste = () => {
    const allowExtendedSchemes = Boolean(state.workspace?.options?.allowExtendedUrlSchemes);
    const entries = expandBatchEntriesDetailed(els.batchInputText.value, getActiveBatchPattern(), { allowExtendedSchemes });
    if (entries.length === 0) {
      showToast(state.batchMode === 'template' ? '没有识别到有效 ID 或网址' : '没有识别到有效网址', true);
      return;
    }

    const preset = getActivePreset();
    const targetVal = els.batchTargetSelect.value || 'independent';
    const mode = state.batchWriteMode;
    let removedCount = 0;
    let bindingsChanged = false;

    if (targetVal === 'independent') {
      const singleCarriers = getSingleTabCarriers(preset);
      if (mode === 'replace') {
        entries.forEach((entry, idx) => {
          if (idx < singleCarriers.length) {
            const carrier = singleCarriers[idx];
            const slot = carrier.tabs[0];
            const nextName = resolveBatchReplacementName(slot.name || carrier.name, slot.url, entry);
            slot.url = entry.url;
            slot.name = nextName;
            carrier.name = nextName;
          } else {
            preset.carriers.push({
              id: makeId('car'),
              name: entry.name,
              selected: true,
              tabs: [{ id: makeId('tab'), name: entry.name, url: entry.url }]
            });
          }
        });
        if (state.batchTrimExtras && entries.length < singleCarriers.length) {
          const extras = singleCarriers.slice(entries.length);
          const removeIds = new Set(extras.map((c) => c.id));
          for (const c of extras) {
            for (const t of c.tabs || []) {
              if (Object.hasOwn(state.bindings, t.id)) {
                delete state.bindings[t.id];
                bindingsChanged = true;
              }
            }
          }
          preset.carriers = preset.carriers.filter((c) => !removeIds.has(c.id));
          removedCount = extras.length;
        }
      } else {
        for (const entry of entries) {
          preset.carriers.push({
            id: makeId('car'),
            name: entry.name,
            selected: true,
            tabs: [{ id: makeId('tab'), name: entry.name, url: entry.url }]
          });
        }
      }
    } else if (targetVal.startsWith('group:')) {
      const grpId = targetVal.slice('group:'.length);
      const grp = preset.carriers.find((c) => c.id === grpId);
      if (!grp) {
        showToast('目标窗口组不存在', true);
        return;
      }
      markGroupCarrier(grp);
      if (!Array.isArray(grp.tabs)) grp.tabs = [];
      if (mode === 'replace') {
        entries.forEach((entry, idx) => {
          if (idx < grp.tabs.length) {
            const tab = grp.tabs[idx];
            tab.name = resolveBatchReplacementName(tab.name, tab.url, entry);
            tab.url = entry.url;
          } else {
            grp.tabs.push({
              id: makeId('tab'),
              name: entry.name,
              url: entry.url
            });
          }
        });
        if (state.batchTrimExtras && entries.length < grp.tabs.length) {
          const extras = grp.tabs.slice(entries.length);
          for (const t of extras) {
            if (Object.hasOwn(state.bindings, t.id)) {
              delete state.bindings[t.id];
              bindingsChanged = true;
            }
          }
          grp.tabs = grp.tabs.slice(0, entries.length);
          removedCount = extras.length;
        }
      } else {
        for (const entry of entries) {
          grp.tabs.push({
            id: makeId('tab'),
            name: entry.name,
            url: entry.url
          });
        }
      }
    }

    saveWorkspaceNow();
    if (bindingsChanged) saveBindingsNow();
    els.batchInputText.value = '';
    closeAllModals();
    render();
    if (mode === 'replace') {
      showToast(
        removedCount > 0
          ? `已替换写入 ${entries.length} 条，清除 ${removedCount} 条多余旧窗口`
          : `已替换写入 ${entries.length} 条网址配置`
      );
    } else {
      showToast(`已追加写入 ${entries.length} 条网址配置`);
    }
  };

  els.btnBatchApply.addEventListener('click', applyBatchPaste);

  // Independent list actions
  els.btnIndSelectAll.addEventListener('click', () => {
    for (const c of getSingleTabCarriers(getActivePreset())) c.selected = true;
    saveWorkspaceNow();
    render();
  });

  els.btnIndSelectNone.addEventListener('click', () => {
    for (const c of getSingleTabCarriers(getActivePreset())) c.selected = false;
    saveWorkspaceNow();
    render();
  });

  els.btnAddIndSlot.addEventListener('click', () => {
    const preset = getActivePreset();
    const count = getSingleTabCarriers(preset).length + 1;
    preset.carriers.push({
      id: makeId('car'),
      name: `分页 ${count}`,
      selected: true,
      tabs: [{ id: makeId('tab'), name: `分页 ${count}`, url: '' }]
    });
    saveWorkspaceNow();
    render();
  });

  els.independentList.addEventListener('dragover', (e) => {
    if (state.dragPayload?.kind === 'grp-slot') {
      e.preventDefault();
      els.independentList.classList.add('drag-over');
    }
  });
  els.independentList.addEventListener('dragleave', (e) => {
    if (!els.independentList.contains(e.relatedTarget)) {
      els.independentList.classList.remove('drag-over');
    }
  });
  els.independentList.addEventListener('drop', (e) => {
    els.independentList.classList.remove('drag-over');
    if (state.dragPayload?.kind === 'grp-slot') {
      e.preventDefault();
      moveSlotToIndependent(state.dragPayload.slotId, state.dragPayload.groupId);
    }
  });

  // Group actions
  els.btnNewGroup.addEventListener('click', () => {
    const preset = getActivePreset();
    preset.carriers.push({
      id: makeId('car'),
      ext: { ui: { group: true } },
      name: `窗口组 ${getGroupCarriers(preset).length + 1}`,
      selected: true,
      tabs: []
    });
    saveWorkspaceNow();
    render();
  });

  els.btnAllIndependent.addEventListener('click', () => {
    const preset = getActivePreset();
    const pairs = [];
    for (const g of getGroupCarriers(preset)) {
      for (const s of g.tabs) pairs.push({ slotId: s.id, groupId: g.id });
    }
    if (pairs.length === 0) return;
    if (!confirmDangerClick(els.btnAllIndependent, '确认全独立？')) return;
    for (const p of pairs) moveSlotToIndependent(p.slotId, p.groupId, { deferCommit: true });
    saveWorkspaceNow();
    render();
  });

  // Execute / Align / Merge
  els.btnExecuteLayout.addEventListener('click', async () => {
    if (state.busy) return;
    saveWorkspaceNow();
    setBusy(true);
    try {
      await refreshLastActiveNormalWindowId();
      const res = await chrome.runtime.sendMessage({
        type: 'EXECUTE_WORKSPACE_LAYOUT',
        payload: {
          preset: getActivePreset(),
          bindings: state.bindings,
          anchorWindowId: state.lastActiveNormalWindowId,
          options: { ...state.workspace.options }
        }
      });

      if (!res?.ok) {
        showToast(res?.error || '执行排版失败', true);
        return;
      }

      state.bindings = res.bindings || state.bindings;
      await refreshLiveBrowserState();
      await refreshLastActiveNormalWindowId();
      render();
      let msg =
        res.alignedCount > 0
          ? res.overflowCount > 0
            ? `已排版 ${res.alignedCount} 个窗口（${res.overflowCount} 个超出叠放）`
            : `已成功完成 ${res.alignedCount} 个窗口的打开与排版`
          : `已打开 ${res.openedUnselectedCount || 0} 个未参与排版的窗口`;
      if (res.alignedCount > 0 && res.openedUnselectedCount > 0) {
        msg += `，另打开 ${res.openedUnselectedCount} 个不排版窗口`;
      }
      showToast(msg);
    } catch (err) {
      showToast(err?.message || '通信失败', true);
    } finally {
      setBusy(false);
    }
  });

  els.btnAlignOnly.addEventListener('click', async () => {
    if (state.busy) return;
    setBusy(true);
    try {
      await refreshLastActiveNormalWindowId();
      await refreshLiveBrowserState();

      const preset = getActivePreset();
      const anchorWinId = state.lastActiveNormalWindowId;
      const liveTabWindowMap = new Map();
      for (const [tabId, tab] of state.liveTabMap.entries()) {
        liveTabWindowMap.set(tabId, tab.windowId);
      }
      const {
        anchorBoundsOverride,
        selectedWindowIds,
        includeAnchorInLayout
      } = resolveAlignOnlyParams({
        preset,
        bindings: state.bindings,
        liveTabWindowMap,
        anchorWindowId: anchorWinId
      });

      const res = await chrome.runtime.sendMessage({
        type: 'ALIGN_ONLY',
        payload: {
          anchorWindowId: anchorWinId,
          anchorBoundsOverride,
          windowIds: selectedWindowIds,
          options: state.workspace.options,
          defaultRule: preset.defaultRule,
          includeAnchorInLayout,
          allowAllFallback: false
        }
      });

      if (!res?.ok) {
        showToast(res?.error || '对齐失败', true);
        return;
      }

      await refreshLiveBrowserState();
      render();
      showToast(`已将 ${res.alignedCount} 个窗口对齐基准窗口`);
    } catch (err) {
      showToast(err?.message || '对齐失败', true);
    } finally {
      setBusy(false);
    }
  });

  els.btnMergeAll.addEventListener('click', async () => {
    if (state.busy) return;
    setBusy(true);
    try {
      await refreshLastActiveNormalWindowId();
      const res = await chrome.runtime.sendMessage({
        type: 'MERGE_ALL',
        payload: { targetWindowId: state.lastActiveNormalWindowId }
      });
      if (!res?.ok) {
        showToast(res?.error || '合并失败', true);
        return;
      }
      await refreshLiveBrowserState();
      render();
      showToast(`已合回单窗口（移动 ${res.mergedTabCount} 个标签页）`);
    } catch (err) {
      showToast(err?.message || '合并失败', true);
    } finally {
      setBusy(false);
    }
  });

  // Live Chrome events
  let tabSyncTimer = null;
  const scheduleLiveRefresh = () => {
    clearTimeout(tabSyncTimer);
    tabSyncTimer = setTimeout(async () => {
      if (state.busy) return;
      await refreshLiveBrowserState();
      if (isEditingCanvasInput()) {
        renderAnchorAndPreview();
        state.pendingRenderAfterEdit = true;
        return;
      }
      state.pendingRenderAfterEdit = false;
      render();
    }, 200);
  };

  document.addEventListener('focusout', () => {
    if (!state.pendingRenderAfterEdit) return;
    setTimeout(() => {
      if (state.pendingRenderAfterEdit && !isEditingCanvasInput()) {
        state.pendingRenderAfterEdit = false;
        render();
      }
    }, 0);
  });

  chrome.tabs.onRemoved.addListener(scheduleLiveRefresh);
  chrome.tabs.onAttached.addListener(scheduleLiveRefresh);
  chrome.tabs.onUpdated.addListener((_tabId, info) => {
    if (info.title || info.url) scheduleLiveRefresh();
  });

  chrome.windows.onFocusChanged.addListener(async (windowId) => {
    if (state.busy || windowId == null || windowId === chrome.windows.WINDOW_ID_NONE) return;
    if (windowId === state.controllerWindowId) return;
    try {
      const win = await chrome.windows.get(windowId, { populate: true });
      if (win && win.type === 'normal') {
        state.lastActiveNormalWindowId = win.id;
        state.windowSummaryMap.set(win.id, summarizeWindow(win));
        renderAnchorAndPreview();
      }
    } catch {
      // Ignore closed window
    }
  });

  let saveBoundsTimer = null;
  if (chrome.windows.onBoundsChanged) {
    chrome.windows.onBoundsChanged.addListener((win) => {
      if (!win) return;
      if (win.id === state.controllerWindowId) {
        if (win.state === 'normal') {
          const rect = {
            left: Math.round(win.left ?? 0),
            top: Math.round(win.top ?? 0),
            width: Math.round(win.width ?? 940),
            height: Math.round(win.height ?? 700)
          };
          clearTimeout(saveBoundsTimer);
          saveBoundsTimer = setTimeout(() => {
            chrome.storage.local.set({ [STORAGE_KEYS.CONTROLLER_BOUNDS]: rect }).catch(() => {});
          }, 250);
        }
        return;
      }
      if (state.busy) return;
      const prev = state.windowSummaryMap.get(win.id) || {};
      state.windowSummaryMap.set(win.id, {
        ...prev,
        left: Math.round(win.left ?? 0),
        top: Math.round(win.top ?? 0),
        width: Math.round(win.width ?? 640),
        height: Math.round(win.height ?? 520),
        state: win.state || 'normal'
      });
      if (win.id === getAnchorSummary()?.id) {
        renderAnchorAndPreview();
      }
    });
  }

  chrome.storage.onChanged.addListener(async (changes, areaName) => {
    if (areaName !== 'local') return;
    let shouldRender = false;
    if (changes[STORAGE_KEYS.BINDINGS] && !state.busy) {
      const nextBindings = changes[STORAGE_KEYS.BINDINGS].newValue || {};
      const rawBindings = JSON.stringify(nextBindings);
      if (pendingSelfWrites.bindings.has(rawBindings)) {
        pendingSelfWrites.bindings.delete(rawBindings);
      } else if (rawBindings !== JSON.stringify(state.bindings)) {
        state.bindings = nextBindings;
        await refreshLiveBrowserState();
        shouldRender = true;
      }
    }
    if (Object.hasOwn(changes, STORAGE_KEYS.WORKSPACE)) {
      try {
        const rawWorkspace = changes[STORAGE_KEYS.WORKSPACE].newValue;
        const incoming = validateAndNormalizeWorkspaceImport(rawWorkspace);
        if (!pendingSelfWrites.workspace.delete(workspaceFingerprint(rawWorkspace))) {
          workspaceBaseline = rawWorkspace;
          if (JSON.stringify(incoming) !== JSON.stringify(state.workspace)) {
            state.workspace = structuredClone(incoming);
            syncOptionInputsFromState();
            shouldRender = true;
          }
        }
      } catch {
        showToast('收到无效的本地配置更新，已保留当前配置', true);
      }
    }
    if (shouldRender) {
      if (!els.batchModal.classList.contains('hidden')) {
        const active = document.activeElement;
        const editingTemplate = active && els.batchTemplateManager.contains(active);
        if (!editingTemplate) {
          populateTemplateSelect();
        }
        populateBatchTargets();
        updateBatchPreview();
      }
      if (isEditingCanvasInput()) {
        renderAnchorAndPreview();
        state.pendingRenderAfterEdit = true;
      } else {
        state.pendingRenderAfterEdit = false;
        render();
      }
    }
  });
}

async function init() {
  const selfWin = await chrome.windows.getCurrent().catch(() => null);
  state.controllerWindowId = selfWin?.id ?? null;
  await loadFromStorage();
  await refreshLastActiveNormalWindowId();
  await refreshLiveBrowserState();
  bindEvents();
  render();
}

init();
