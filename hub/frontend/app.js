function readHubPref(key, fallback) {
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

function writeHubPref(key, value) {
  try {
    if (typeof localStorage !== 'undefined' && typeof localStorage.setItem === 'function') {
      localStorage.setItem(key, value);
    }
  } catch {
    // Ignore storage access failures
  }
}

const state = {
  view: null,
  selectedDisplayIndex: 0,
  expandedZoneId: null,
  collapsedZoneIds: new Set(),
  highlightProfileUid: null,
  zoneViewMode: readHubPref('hub_zone_view_mode', 'grid') === 'list' ? 'list' : 'grid',
  drawerProfileUid: null,
  showBatchBox: false,
  batchMode: readHubPref('hub_batch_mode', 'plain') === 'template' ? 'template' : 'plain',
  batchSelectedTemplateId: readHubPref('hub_batch_tpl_id', ''),
  batchWriteMode: 'replace',
  batchTrimExtras: false,
  showTemplateManager: false,
  batchTarget: 'independent',
  lastDeletedTemplate: null,
  showCopyPanel: false,
  showIOPanel: false,
  importedBundleEntries: [],
  dragUnit: null, // { unitId, sourceZoneId }
  dragProfileUid: null,
  dragZoneId: null,
  dragZoneProfile: null, // { profileUid, profileAlias, sourceZoneId, count }
  busy: false
};

const els = {
  onlineSummaryPill: document.getElementById('onlineSummaryPill'),
  btnExportDiagnostics: document.getElementById('btnExportDiagnostics'),
  btnExportAllZip: document.getElementById('btnExportAllZip'),
  btnCaptureDesktop: document.getElementById('btnCaptureDesktop'),
  btnAddZone: document.getElementById('btnAddZone'),
  btnToggleCollapseAll: document.getElementById('btnToggleCollapseAll'),
  btnViewGrid: document.getElementById('btnViewGrid'),
  btnViewList: document.getElementById('btnViewList'),
  toastBanner: document.getElementById('toastBanner'),
  pairBanner: document.getElementById('pairBanner'),

  profilesList: document.getElementById('profilesList'),
  zonesList: document.getElementById('zonesList'),

  previewDisplaySelect: document.getElementById('previewDisplaySelect'),
  minimapCanvas: document.getElementById('minimapCanvas'),
  previewMeta: document.getElementById('previewMeta'),
  optWinBorderComp: document.getElementById('optWinBorderComp'),
  optMinimizeUnselected: document.getElementById('optMinimizeUnselected'),
  btnClearPairedTokens: document.getElementById('btnClearPairedTokens'),
  btnExecuteAll: document.getElementById('btnExecuteAll'),
  btnAlignAll: document.getElementById('btnAlignAll'),
  btnMergeAll: document.getElementById('btnMergeAll'),

  drawerBackdrop: document.getElementById('drawerBackdrop'),
  profileDrawer: document.getElementById('profileDrawer'),
  drawerDot: document.getElementById('drawerDot'),
  drawerAlias: document.getElementById('drawerAlias'),
  btnDrawerClose: document.getElementById('btnDrawerClose'),
  presetViewGroup: document.getElementById('presetViewGroup'),
  presetSelect: document.getElementById('presetSelect'),
  btnPresetNew: document.getElementById('btnPresetNew'),
  btnPresetRename: document.getElementById('btnPresetRename'),
  btnPresetDelete: document.getElementById('btnPresetDelete'),
  presetRenameRow: document.getElementById('presetRenameRow'),
  presetRenameInput: document.getElementById('presetRenameInput'),
  btnPresetRenameSave: document.getElementById('btnPresetRenameSave'),
  btnPresetRenameCancel: document.getElementById('btnPresetRenameCancel'),
  btnDrawerCapture: document.getElementById('btnDrawerCapture'),
  btnDrawerCopyConfig: document.getElementById('btnDrawerCopyConfig'),
  btnDrawerIO: document.getElementById('btnDrawerIO'),

  drawerCopyPanel: document.getElementById('drawerCopyPanel'),
  copyConfigMode: document.getElementById('copyConfigMode'),
  copySelectAll: document.getElementById('copySelectAll'),
  copyTargetList: document.getElementById('copyTargetList'),
  btnCopyCancel: document.getElementById('btnCopyCancel'),
  btnCopyApply: document.getElementById('btnCopyApply'),

  drawerIOPanel: document.getElementById('drawerIOPanel'),
  btnDrawerExportJson: document.getElementById('btnDrawerExportJson'),
  btnDrawerCopyJson: document.getElementById('btnDrawerCopyJson'),
  btnDrawerPickImportFile: document.getElementById('btnDrawerPickImportFile'),
  drawerImportFileInput: document.getElementById('drawerImportFileInput'),
  drawerImportPickRow: document.getElementById('drawerImportPickRow'),
  drawerImportProfileSelect: document.getElementById('drawerImportProfileSelect'),
  drawerIOJsonText: document.getElementById('drawerIOJsonText'),
  btnDrawerIOCancel: document.getElementById('btnDrawerIOCancel'),
  btnDrawerImportApply: document.getElementById('btnDrawerImportApply'),

  drawerIndCount: document.getElementById('drawerIndCount'),
  btnDrawerBatch: document.getElementById('btnDrawerBatch'),
  btnDrawerAddInd: document.getElementById('btnDrawerAddInd'),
  drawerBatchBox: document.getElementById('drawerBatchBox'),
  btnBatchCloseTop: document.getElementById('btnBatchCloseTop'),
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
  batchTemplatePattern: document.getElementById('batchTemplatePattern'),
  batchTemplateNote: document.getElementById('batchTemplateNote'),
  batchTemplateSaveState: document.getElementById('batchTemplateSaveState'),
  batchTemplateUndoBar: document.getElementById('batchTemplateUndoBar'),
  batchTemplateUndoText: document.getElementById('batchTemplateUndoText'),
  btnUndoDeleteTemplate: document.getElementById('btnUndoDeleteTemplate'),
  btnInsertTplId: document.getElementById('btnInsertTplId'),
  batchTemplateLiveTest: document.getElementById('batchTemplateLiveTest'),
  btnNewTemplate: document.getElementById('btnNewTemplate'),
  btnDeleteTemplate: document.getElementById('btnDeleteTemplate'),
  btnBroadcastTemplates: document.getElementById('btnBroadcastTemplates'),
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
  batchPreviewLine: document.getElementById('batchPreviewLine'),
  btnBatchCancel: document.getElementById('btnBatchCancel'),
  btnBatchApply: document.getElementById('btnBatchApply'),
  drawerIndList: document.getElementById('drawerIndList'),

  drawerGrpCount: document.getElementById('drawerGrpCount'),
  btnDrawerAddGroup: document.getElementById('btnDrawerAddGroup'),
  drawerGroupList: document.getElementById('drawerGroupList')
};

let toastTimer = null;
let workspaceSaveTimer = null;

function callHub(method, ...args) {
  return window.mygo.call(`HubService.${method}`, ...args);
}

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
  els.toastBanner.classList.toggle('error', Boolean(isError));
  els.toastBanner.classList.remove('hidden');
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => els.toastBanner.classList.add('hidden'), 3000);
}

function createGripIcon() {
  const svgNS = 'http://www.w3.org/2000/svg';
  const svg = document.createElementNS(svgNS, 'svg');
  svg.setAttribute('width', '12');
  svg.setAttribute('height', '14');
  svg.setAttribute('viewBox', '0 0 12 14');
  svg.setAttribute('fill', 'currentColor');
  for (const [cx, cy] of [[3, 2.5], [9, 2.5], [3, 7], [9, 7], [3, 11.5], [9, 11.5]]) {
    const c = document.createElementNS(svgNS, 'circle');
    c.setAttribute('cx', String(cx));
    c.setAttribute('cy', String(cy));
    c.setAttribute('r', '1.2');
    svg.appendChild(c);
  }
  return svg;
}

function clearAllDragStates() {
  state.dragUnit = null;
  state.dragProfileUid = null;
  state.dragZoneId = null;
  state.dragZoneProfile = null;
  document.querySelectorAll('.dragging, .drop-before, .drop-after, .drag-over, .zone-drop-merge').forEach((el) => {
    el.classList.remove('dragging', 'drop-before', 'drop-after', 'drag-over', 'zone-drop-merge');
  });
}

function attachHandleDrag(card, handle, onDragStart) {
  card.draggable = false;
  handle.addEventListener('mousedown', () => { card.draggable = true; });
  handle.addEventListener('mouseup', () => { card.draggable = false; });
  card.addEventListener('dragstart', (e) => {
    if (e.target !== card) return;
    if (!card.draggable) {
      e.preventDefault();
      return;
    }
    e.stopPropagation();
    onDragStart(e);
    card.classList.add('dragging');
  });
  card.addEventListener('dragend', (e) => {
    if (e.target !== card) return;
    e.stopPropagation();
    card.draggable = false;
    clearAllDragStates();
  });
}

const {
  normalizeUrl,
  normCompareUrl,
  labelForUrl,
  expandBatchEntriesDetailed,
  expandBatchEntries,
  resolveBatchReplacementName,
  isLegacyPlainTemplate,
  getEditableTemplates
} = globalThis.TilerUrlBatch;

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

function formatCompactUrl(rawUrl) {
  const s = String(rawUrl ?? '').trim();
  if (!s) return '空白页';
  try {
    const u = new URL(s);
    const host = u.hostname.replace(/^www\./i, '');
    const rest = `${u.pathname}${u.search}${u.hash}`;
    if (rest === '/' || !rest) return host;
    if (rest.length <= 34) return `${host}${rest}`;
    return `${host}/…/${rest.slice(-24)}`;
  } catch {
    return s;
  }
}

async function runBusyAction(btn, fn) {
  if (state.busy) return;
  state.busy = true;
  if (btn) btn.disabled = true;
  try {
    return await fn();
  } catch (err) {
    showToast(err?.message || String(err), true);
  } finally {
    state.busy = false;
    if (btn) btn.disabled = false;
  }
}

function isEditingDrawerInput() {
  const active = document.activeElement;
  if (!active || !els.profileDrawer.contains(active)) return false;
  return active.tagName === 'INPUT' || active.tagName === 'TEXTAREA' || active.tagName === 'SELECT';
}

function isEditingZoneInput() {
  const active = document.activeElement;
  if (!active || !els.zonesList.contains(active)) return false;
  return active.tagName === 'INPUT' || active.tagName === 'SELECT';
}

function isEditingProfileInput() {
  const active = document.activeElement;
  if (!active || !els.profilesList.contains(active)) return false;
  return active.tagName === 'INPUT';
}

function getDrawerProfile() {
  if (!state.drawerProfileUid) return null;
  return (state.view?.profiles || []).find((p) => p.uid === state.drawerProfileUid) || null;
}

function getActivePreset(profile) {
  const presets = profile?.workspace?.presets || [];
  return presets.find((p) => p.id === profile.workspace.activePresetId) || presets[0] || null;
}

function isSlotBound(profile, slot) {
  const b = profile?.bindings?.[slot.id];
  if (!b || !b.tabId) return false;
  return Array.isArray(profile.liveTabIds) && profile.liveTabIds.includes(b.tabId);
}

function isSlotDirty(profile, slot) {
  const b = profile?.bindings?.[slot.id];
  if (!b || !b.tabId) return false;
  const target = normalizeUrl(slot.url);
  if (!target) return false;
  return normCompareUrl(target) !== normCompareUrl(b.lastAppliedUrl || '');
}

function formatZoneRuleSummary(zone, displayIndex = null) {
  const a = zone.anchor || { type: 'monitorArea' };
  const s = zone.strategy || { type: 'grid' };
  const dispIdx = Number.isInteger(displayIndex) && displayIndex >= 0
    ? displayIndex
    : (a.monitorArea?.display?.fallbackIndex || 0);
  if (s.type === 'freeform') {
    return `屏${dispIdx + 1} · 自由坐标`;
  }
  let anchorText = '';
  if (a.type === 'monitorArea') {
    const areaMap = { full: '整屏', leftHalf: '左半屏', rightHalf: '右半屏' };
    anchorText = `屏${dispIdx + 1}${areaMap[a.monitorArea?.areaPreset] || '整屏'}`;
  } else if (a.type === 'fixedRect' && a.fixedRect) {
    anchorText = `固定(${a.fixedRect.left},${a.fixedRect.top} ${a.fixedRect.width}×${a.fixedRect.height})`;
  } else {
    anchorText = '跟随活跃窗';
  }

  let stratText = s.type;
  if (s.type === 'grid') {
    stratText = `网格 ${s.grid?.cols || 3}×${s.grid?.rows || 2}`;
  } else if (s.type === 'tile') {
    const extras = [];
    if (s.tile?.breakByProfile) extras.push('按号换行');
    if (s.tile?.maxPerRow > 0) extras.push(`每行≤${s.tile.maxPerRow}`);
    stratText = extras.length > 0 ? `平铺(${extras.join('·')})` : '左对齐平铺';
  } else if (s.type === 'cascade') {
    stratText = `阶梯叠放 +${s.cascade?.offsetX || 28}px`;
  } else if (s.type === 'stack') {
    stratText = '同位叠放';
  }
  return `${anchorText} · ${stratText}`;
}

function applyIncomingView(view, preserveEditing = false) {
  if (!view) return;
  state.view = view;
  if (state.drawerProfileUid && !getDrawerProfile()) {
    state.drawerProfileUid = null;
    state.showBatchBox = false;
    showToast('当前编辑的 Profile 已离线', true);
  }
  renderHeader();
  renderPairBanner();
  if (!preserveEditing || !isEditingProfileInput()) {
    renderProfiles();
  }
  if (!preserveEditing || !isEditingZoneInput()) {
    renderZones();
  }
  renderPreview();
  if (!preserveEditing || !isEditingDrawerInput()) {
    renderDrawer();
  }
}

function renderHeader() {
  const profiles = state.view?.profiles || [];
  const activeCount = profiles.filter((p) => !p.paused).length;
  const unitCount =
    (state.view?.zoneProjections || []).reduce((acc, zp) => acc + (zp.units?.length || 0), 0) +
    (state.view?.unassignedUnits?.length || 0);

  els.onlineSummaryPill.textContent = `在线 ${activeCount} 个号 · ${unitCount} 个窗口`;
}

function renderPairBanner() {
  if (!els.pairBanner) return;
  const pending = state.view?.pendingPairs || [];
  const openUntil = Number(state.view?.pairOpenUntil || 0);
  const openLeftSec = openUntil > Date.now() ? Math.ceil((openUntil - Date.now()) / 1000) : 0;

  if (pending.length === 0 && openLeftSec <= 0) {
    els.pairBanner.classList.add('hidden');
    els.pairBanner.innerHTML = '';
    return;
  }

  els.pairBanner.classList.remove('hidden');
  els.pairBanner.innerHTML = '';

  if (pending.length > 0) {
    const repairCount = pending.filter((item) => Boolean(item.alreadyPaired)).length;
    const titleText =
      repairCount === 0
        ? (pending.length === 1 ? '新浏览器请求接入' : `${pending.length} 个新浏览器请求接入`)
        : repairCount === pending.length
          ? (pending.length === 1 ? '浏览器请求重新配对' : `${pending.length} 个浏览器请求重新配对`)
          : `${pending.length} 个浏览器请求接入 / 重配`;

    const hiddenHasRepair = pending.slice(3).some((item) => Boolean(item.alreadyPaired));
    const chips = el(
      'div',
      { className: 'pair-banner-chips' },
      pending.slice(0, 3).map((item) =>
        el(
          'span',
          {
            className: item.alreadyPaired ? 'pair-chip is-repair' : 'pair-chip',
            title: item.alreadyPaired ? '该 Profile 已配对过，允许接入将覆盖旧凭据' : undefined
          },
          item.alias || item.uid.slice(-6),
          item.alreadyPaired && el('span', { className: 'pair-chip-tag' }, '重配')
        )
      ),
      pending.length > 3 &&
        el(
          'span',
          {
            className: hiddenHasRepair ? 'pair-chip is-repair' : 'pair-chip',
            title: hiddenHasRepair ? '折叠项中包含已配对 Profile 的重新配对请求，允许接入将覆盖旧凭据' : undefined
          },
          hiddenHasRepair ? `+${pending.length - 3}（含重配）` : `+${pending.length - 3}`
        )
    );

    const actions = el(
      'div',
      { className: 'pair-card-actions' },
      el(
        'button',
        {
          type: 'button',
          className: 'btn btn-primary btn-xs',
          onClick: async () => {
            try {
              applyIncomingView(await callHub('ApproveAllPendingPairs'));
              showToast(pending.length === 1 ? '已允许该浏览器接入并记住凭据' : `已允许 ${pending.length} 个浏览器接入`);
            } catch (err) {
              showToast(err?.message || String(err), true);
            }
          }
        },
        pending.length === 1 ? '允许接入' : `全部允许 (${pending.length})`
      ),
      el(
        'button',
        {
          type: 'button',
          className: 'btn btn-primary-soft btn-xs',
          title: '允许当前新号请求，并在接下来 5 分钟内自动放行新打开的浏览器 Profile',
          onClick: async () => {
            try {
              applyIncomingView(await callHub('SetPairOpenWindow', 300));
              showToast('已开放 5 分钟自动接入窗口');
            } catch (err) {
              showToast(err?.message || String(err), true);
            }
          }
        },
        '开放 5 分钟'
      ),
      el(
        'button',
        {
          type: 'button',
          className: 'btn btn-subtle btn-xs btn-danger-hover',
          onClick: async () => {
            try {
              applyIncomingView(await callHub('RejectAllPendingPairs'));
            } catch (err) {
              showToast(err?.message || String(err), true);
            }
          }
        },
        '拒绝'
      )
    );

    els.pairBanner.append(el('div', { className: 'pair-card-head' }, titleText), chips, actions);
  } else {
    const mins = Math.max(1, Math.ceil(openLeftSec / 60));
    els.pairBanner.append(
      el('div', { className: 'pair-card-head' }, `自动接入已开启（约 ${mins} 分钟）`),
      el('div', { className: 'pair-card-sub' }, '期间新打开的浏览器将自动签发凭据并连入'),
      el(
        'div',
        { className: 'pair-card-actions' },
        el(
          'button',
          {
            type: 'button',
            className: 'btn btn-subtle btn-xs',
            onClick: async () => {
              try {
                applyIncomingView(await callHub('SetPairOpenWindow', 0));
                showToast('已关闭自动接入窗口');
              } catch (err) {
                showToast(err?.message || String(err), true);
              }
            }
          },
          '立即关闭'
        )
      )
    );
  }
}

function renderProfiles() {
  const all = state.view?.profiles || [];

  if (
    state.highlightProfileUid &&
    !all.some((p) => !p.paused && p.uid === state.highlightProfileUid)
  ) {
    state.highlightProfileUid = null;
  }

  els.profilesList.innerHTML = '';

  if (all.length === 0) {
    const empty = document.createElement('div');
    empty.className = 'empty-hint';
    empty.textContent = '暂无在线的 Chrome Profile。在浏览器加载 extension/ 并保持开启后，会实时出现在这里。';
    els.profilesList.appendChild(empty);
    return;
  }

  for (const p of all) {
    const isDisconnected = Boolean(p.paused);
    const isHighlighted = !isDisconnected && state.highlightProfileUid === p.uid;
    const card = document.createElement('div');
    card.className = `profile-card${isDisconnected ? ' is-disconnected' : ''}${isHighlighted ? ' is-highlighted' : ''}`;

    const head = document.createElement('div');
    head.className = 'profile-head';

    const titleRow = document.createElement('div');
    titleRow.className = 'profile-title-row';

    if (!isDisconnected || all.length >= 2) {
      const handle = document.createElement('span');
      handle.className = 'drag-handle';
      handle.title = isDisconnected
        ? '拖拽调整 Profile 顺序'
        : '拖拽调整账号顺序，或拖入中栏排版区整号并入';
      handle.appendChild(createGripIcon());
      attachHandleDrag(card, handle, (e) => {
        clearAllDragStates();
        state.dragProfileUid = p.uid;
        e.dataTransfer.effectAllowed = 'move';
        e.dataTransfer.setData('text/plain', p.uid);
      });
      titleRow.appendChild(handle);
    }

    if (all.length >= 2) {
      card.addEventListener('dragover', (e) => {
        if (!state.dragProfileUid || state.dragProfileUid === p.uid) return;
        e.preventDefault();
        const rect = card.getBoundingClientRect();
        const isBefore = e.clientY < rect.top + rect.height / 2;
        card.classList.toggle('drop-before', isBefore);
        card.classList.toggle('drop-after', !isBefore);
      });
      card.addEventListener('dragleave', (e) => {
        if (!card.contains(e.relatedTarget)) {
          card.classList.remove('drop-before', 'drop-after');
        }
      });
      card.addEventListener('drop', async (e) => {
        if (!state.dragProfileUid) return;
        e.preventDefault();
        e.stopPropagation();
        const isBefore = card.classList.contains('drop-before');
        card.classList.remove('drop-before', 'drop-after');

        const draggedUid = state.dragProfileUid;
        if (draggedUid === p.uid) return;

        const uids = all.map((item) => item.uid).filter((id) => id !== draggedUid);
        const targetIdx = uids.indexOf(p.uid);
        const insertIdx = isBefore ? Math.max(0, targetIdx) : targetIdx + 1;
        uids.splice(insertIdx, 0, draggedUid);

        try {
          const view = await callHub('ReorderProfiles', uids);
          applyIncomingView(view);
          showToast('已更新 Profile 顺序并同步同区排序');
        } catch (err) {
          showToast(err?.message || String(err), true);
          renderProfiles();
        }
      });
    }

    const dot = document.createElement('span');
    dot.className = 'color-dot';
    dot.style.background = p.color;

    const aliasIn = document.createElement('input');
    aliasIn.type = 'text';
    aliasIn.className = 'profile-alias-input';
    aliasIn.value = p.alias;
    aliasIn.title = '修改该 Profile 备注名（保存在各自浏览器扩展中）';
    const syncAliasWidth = () => {
      const text = String(aliasIn.value || '');
      let units = 0;
      for (const ch of text) {
        units += ch.charCodeAt(0) > 0xff ? 1.9 : 1;
      }
      const widthCh = Math.max(4.5, Math.min(16, units + 1.4));
      aliasIn.style.width = `${widthCh}ch`;
    };
    syncAliasWidth();
    aliasIn.addEventListener('input', syncAliasWidth);
    aliasIn.addEventListener('change', async () => {
      try {
        const view = await callHub('RenameProfile', p.uid, aliasIn.value);
        applyIncomingView(view);
      } catch (err) {
        showToast(err?.message || String(err), true);
        renderProfiles();
      }
    });

    const spacer = document.createElement('span');
    spacer.className = 'profile-title-spacer';

    const preset = getActivePreset(p);
    const unitCount =
      (preset?.carriers || []).filter((c) => (c.tabs?.length || 0) > 0).length;

    let statusPill;
    if (isDisconnected) {
      statusPill = document.createElement('span');
      statusPill.className = 'profile-win-count is-disconnected';
      statusPill.textContent = '已断开';
      statusPill.title = '当前已断开总控编排';
    } else {
      statusPill = document.createElement('button');
      statusPill.type = 'button';
      statusPill.className = `profile-win-count${isHighlighted ? ' is-active' : ''}`;
      statusPill.textContent = `${unitCount}窗`;
      statusPill.title = isHighlighted ? '点击取消凸显该账号窗口' : '点击在中栏与预览中凸显该账号窗口';
      statusPill.addEventListener('click', () => {
        const activating = state.highlightProfileUid !== p.uid;
        state.highlightProfileUid = activating ? p.uid : null;
        renderProfiles();
        renderZones();
        renderPreview();
        if (activating) {
          const firstHit = els.zonesList.querySelector('.is-emphasized');
          if (firstHit) {
            firstHit.scrollIntoView({ block: 'nearest', behavior: 'smooth' });
          }
        }
      });
    }

    const focusBtn = document.createElement('button');
    focusBtn.type = 'button';
    focusBtn.className = 'btn btn-subtle profile-focus-btn';
    focusBtn.textContent = '↗';
    focusBtn.title = '把此 Chrome 窗口提到桌面最前';
    focusBtn.addEventListener('click', async () => {
      try {
        await callHub('FocusProfileWindow', p.uid);
        showToast(`已唤起「${p.alias}」`);
      } catch (err) {
        showToast(err?.message || String(err), true);
      }
    });

    titleRow.append(dot, aliasIn, spacer, statusPill, focusBtn);

    const ctrlRow = document.createElement('div');
    ctrlRow.className = 'profile-ctrl-row';

    const editBtn = document.createElement('button');
    editBtn.type = 'button';
    editBtn.className = 'btn btn-primary-soft btn-xs btn-edit-config';
    editBtn.textContent = '编辑配置';
    editBtn.addEventListener('click', () => openDrawer(p.uid));

    const connBtn = document.createElement('button');
    connBtn.type = 'button';
    if (isDisconnected) {
      connBtn.className = 'btn btn-success-soft btn-xs profile-conn-btn';
      connBtn.textContent = '连接';
      connBtn.title = '重新连接此 Profile 参与排版与预览';
      connBtn.addEventListener('click', async () => {
        const view = await callHub('SetProfilePaused', p.uid, false);
        applyIncomingView(view);
      });
    } else {
      connBtn.className = 'btn btn-danger-soft btn-xs profile-conn-btn';
      connBtn.textContent = '断开';
      connBtn.title = '断开此 Profile（原位保留，不参与总控排版与预览）';
      connBtn.addEventListener('click', async () => {
        if (state.drawerProfileUid === p.uid) {
          state.drawerProfileUid = null;
        }
        const view = await callHub('SetProfilePaused', p.uid, true);
        applyIncomingView(view);
      });
    }

    ctrlRow.append(editBtn, connBtn);
    head.append(titleRow, ctrlRow);
    card.appendChild(head);
    els.profilesList.appendChild(card);
  }
}

function buildZoneSettingsPanel(zone, displays, unitCount = 0, displayIndex = null) {
  const panel = document.createElement('div');
  panel.className = 'zone-settings-panel';

  const draft = JSON.parse(JSON.stringify(zone));
  const saveDraft = async (rerenderAfter = false) => {
    try {
      const res = await callHub('UpdateZoneRule', zone.id, {
        name: draft.name,
        anchor: draft.anchor,
        strategy: draft.strategy
      });
      if (res?.activeZoneKey && state.expandedZoneId === zone.id) {
        state.expandedZoneId = res.activeZoneKey;
      }
      const view = res?.state;
      if (rerenderAfter) {
        applyIncomingView(view, false);
      } else if (view) {
        state.view = view;
        renderPreview();
        const activeKey = res?.activeZoneKey || zone.id;
        const matchedZP = (view.zoneProjections || []).find((item) => item.zone?.id === activeKey);
        const cardHeaderPill = document.querySelector(`[data-zone-pill="${activeKey}"]`);
        if (cardHeaderPill) cardHeaderPill.textContent = formatZoneRuleSummary(draft, matchedZP?.displayIndex ?? displayIndex);
        const cardHeaderName = document.querySelector(`[data-zone-name="${activeKey}"]`);
        if (cardHeaderName) cardHeaderName.textContent = draft.name || zone.displayName || zone.name;
      }
    } catch (err) {
      showToast(err?.message || String(err), true);
      if (String(err?.message || err).includes('已变化')) {
        state.expandedZoneId = null;
      }
      renderZones();
    }
  };

  const topGrid = document.createElement('div');
  topGrid.className = 'zone-settings-grid';

  // Zone Name
  const fName = document.createElement('label');
  fName.className = 'zone-field';
  fName.innerHTML = '<span>排版区名称（留空则自动命名）</span>';
  const nameIn = document.createElement('input');
  nameIn.type = 'text';
  nameIn.className = 'input-control';
  nameIn.value = draft.name || '';
  nameIn.placeholder = zone.displayName || '自动命名';
  nameIn.addEventListener('change', () => {
    draft.name = nameIn.value.trim();
    saveDraft(true);
  });
  fName.appendChild(nameIn);

  // Anchor Type (hidden when strategy is freeform)
  const fAnchor = document.createElement('label');
  fAnchor.className = 'zone-field';
  fAnchor.innerHTML = '<span>空间基准 (Anchor)</span>';
  const anchorSel = document.createElement('select');
  anchorSel.className = 'select-control';
  anchorSel.innerHTML = `
    <option value="monitorArea">显示器区域</option>
    <option value="fixedRect">固定坐标</option>
    <option value="followActive">跟随最后活跃窗口</option>
  `;
  anchorSel.value = draft.anchor.type;
  const ensureAnchorShape = () => {
    if (draft.anchor.type === 'monitorArea') {
      if (!draft.anchor.monitorArea) {
        const d0 = displays[0];
        draft.anchor.monitorArea = {
          display: d0
            ? { primary: Boolean(d0.primary), label: d0.label || '', width: d0.workArea?.width || 0, height: d0.workArea?.height || 0, fallbackIndex: 0 }
            : { fallbackIndex: 0 },
          areaPreset: 'full'
        };
      }
      delete draft.anchor.fixedRect;
    } else if (draft.anchor.type === 'fixedRect') {
      if (!draft.anchor.fixedRect) {
        draft.anchor.fixedRect = { left: 0, top: 0, width: 640, height: 520 };
      }
      delete draft.anchor.monitorArea;
    } else {
      delete draft.anchor.monitorArea;
      delete draft.anchor.fixedRect;
    }
  };
  const ensureStrategyShape = () => {
    if (draft.strategy.type === 'grid' && !draft.strategy.grid) {
      draft.strategy.grid = { cols: 3, rows: 2, gap: 0 };
    } else if (draft.strategy.type === 'tile' && !draft.strategy.tile) {
      draft.strategy.tile = { gap: 0, wrapMode: 'anchor' };
    } else if (draft.strategy.type === 'cascade' && !draft.strategy.cascade) {
      draft.strategy.cascade = { offsetX: 28, offsetY: 28 };
    }
  };
  ensureAnchorShape();
  ensureStrategyShape();
  anchorSel.addEventListener('change', () => {
    draft.anchor.type = anchorSel.value;
    ensureAnchorShape();
    saveDraft(true);
  });
  fAnchor.appendChild(anchorSel);
  if (draft.strategy.type === 'freeform') {
    fAnchor.style.display = 'none';
  }

  // Strategy Type (freeform option is rendered ONLY if the zone is already freeform)
  const fStrat = document.createElement('label');
  fStrat.className = 'zone-field';
  fStrat.innerHTML = '<span>排列效果 (Strategy)</span>';
  const stratSel = document.createElement('select');
  stratSel.className = 'select-control';
  stratSel.innerHTML = `
    <option value="grid">网格均分</option>
    <option value="tile">左对齐接龙平铺</option>
    <option value="cascade">阶梯叠放</option>
    <option value="stack">同位叠放</option>
    ${zone.strategy.type === 'freeform' ? '<option value="freeform">自由坐标 (快照)</option>' : ''}
  `;
  stratSel.value = draft.strategy.type;
  stratSel.addEventListener('change', () => {
    draft.strategy.type = stratSel.value;
    ensureStrategyShape();
    saveDraft(true);
  });
  fStrat.appendChild(stratSel);

  // Delete / Remove Zone
  const fDel = document.createElement('div');
  fDel.className = 'zone-field';
  fDel.innerHTML = '<span>操作</span>';
  const delBtn = document.createElement('button');
  delBtn.type = 'button';
  delBtn.className = 'btn btn-subtle btn-danger-hover';
  const isDraft = zone.id.startsWith('draft-');
  delBtn.textContent = isDraft ? '删除草稿区' : '移出此区窗口';
  delBtn.title = isDraft
    ? '移除未使用的草稿区'
    : '将此区窗口移入「不参与排版」（会同步取消单扩展勾选，但保留原区规则与自由坐标）';
  delBtn.addEventListener('click', async () => {
    if (!isDraft && !confirmDangerClick(delBtn, '确认移出？')) return;
    try {
      const view = await callHub('DeleteZone', zone.id);
      if (state.expandedZoneId === zone.id) state.expandedZoneId = null;
      applyIncomingView(view);
    } catch (err) {
      showToast(err?.message || String(err), true);
    }
  });
  fDel.appendChild(delBtn);

  topGrid.append(fName, fAnchor, fStrat, fDel);
  panel.appendChild(topGrid);

  const buildDisplayRef = (idx) => {
    const d = displays[idx];
    if (!d) return { fallbackIndex: Math.max(0, idx) };
    return {
      primary: Boolean(d.primary),
      label: d.label || '',
      width: d.bounds?.width || d.workArea?.width || 0,
      height: d.bounds?.height || d.workArea?.height || 0,
      fallbackIndex: idx
    };
  };

  // Anchor Sub-controls (v3 nested monitorArea / fixedRect)
  const anchorRow = document.createElement('div');
  anchorRow.className = 'zone-inline-row';
  if (draft.strategy.type === 'freeform' || draft.anchor.type === 'monitorArea') {
    const curDispIdx = Number.isInteger(displayIndex) && displayIndex >= 0 && displayIndex < displays.length
      ? displayIndex
      : (draft.anchor.monitorArea?.display?.fallbackIndex || 0);
    const dispSel = document.createElement('select');
    dispSel.className = 'select-control';
    displays.forEach((d, idx) => {
      const opt = document.createElement('option');
      opt.value = String(idx);
      opt.textContent = d.label;
      if (idx === curDispIdx) opt.selected = true;
      dispSel.appendChild(opt);
    });
    dispSel.addEventListener('change', () => {
      const idx = Number(dispSel.value) || 0;
      if (!draft.anchor.monitorArea) draft.anchor.monitorArea = { display: buildDisplayRef(idx), areaPreset: 'full' };
      else draft.anchor.monitorArea.display = buildDisplayRef(idx);
      saveDraft(true);
    });
    if (draft.strategy.type === 'freeform') {
      anchorRow.append('目标显示器', dispSel);
    } else {
      const areaSel = document.createElement('select');
      areaSel.className = 'select-control';
      areaSel.innerHTML = `
        <option value="full">整屏</option>
        <option value="leftHalf">左半屏</option>
        <option value="rightHalf">右半屏</option>
      `;
      areaSel.value = draft.anchor.monitorArea?.areaPreset || 'full';
      areaSel.addEventListener('change', () => {
        draft.anchor.monitorArea.areaPreset = areaSel.value;
        saveDraft(true);
      });
      anchorRow.append(dispSel, areaSel);
    }
  } else if (draft.anchor.type === 'fixedRect') {
    const mkNum = (lbl, val, minVal, setter) => {
      const wrap = document.createElement('label');
      wrap.className = 'zone-inline-row';
      wrap.innerHTML = `<span>${lbl}</span>`;
      const inp = document.createElement('input');
      inp.type = 'number';
      inp.className = 'input-control input-num';
      if (minVal != null) inp.min = String(minVal);
      inp.value = String(val);
      inp.addEventListener('change', () => {
        setter(Math.round(Number(inp.value) || 0));
        saveDraft(true);
      });
      wrap.appendChild(inp);
      return wrap;
    };
    const r = draft.anchor.fixedRect;
    const readBtn = document.createElement('button');
    readBtn.type = 'button';
    readBtn.className = 'btn btn-primary-soft btn-xs';
    readBtn.textContent = '读取当前活跃窗';
    readBtn.addEventListener('click', async () => {
      try {
        const rect = await callHub('ReadActiveWindowRect');
        draft.anchor.fixedRect = rect;
        saveDraft(true);
        showToast(`已读取 (${rect.width}×${rect.height})`);
      } catch (err) {
        showToast(err?.message || String(err), true);
      }
    });
    anchorRow.append(
      mkNum('X', r.left, null, (v) => { draft.anchor.fixedRect.left = v; }),
      mkNum('Y', r.top, null, (v) => { draft.anchor.fixedRect.top = v; }),
      mkNum('宽', r.width, 200, (v) => { draft.anchor.fixedRect.width = Math.max(200, v); }),
      mkNum('高', r.height, 150, (v) => { draft.anchor.fixedRect.height = Math.max(150, v); }),
      readBtn
    );
  }
  if (anchorRow.childNodes.length > 0) panel.appendChild(anchorRow);

  // Strategy Sub-controls (v3 nested grid / tile / cascade)
  const stratRow = document.createElement('div');
  stratRow.className = 'zone-inline-row';
  if (draft.strategy.type === 'grid') {
    const g = draft.strategy.grid;
    const colsIn = document.createElement('input');
    colsIn.type = 'number'; colsIn.min = '1'; colsIn.max = '12';
    colsIn.className = 'input-control input-num';
    colsIn.value = String(g.cols);
    colsIn.addEventListener('change', () => { g.cols = Math.max(1, Math.min(12, Number(colsIn.value) || 3)); saveDraft(true); });

    const rowsIn = document.createElement('input');
    rowsIn.type = 'number'; rowsIn.min = '1'; rowsIn.max = '12';
    rowsIn.className = 'input-control input-num';
    rowsIn.value = String(g.rows);
    rowsIn.addEventListener('change', () => { g.rows = Math.max(1, Math.min(12, Number(rowsIn.value) || 2)); saveDraft(true); });

    const gapIn = document.createElement('input');
    gapIn.type = 'number'; gapIn.min = '-20'; gapIn.max = '60';
    gapIn.className = 'input-control input-num';
    gapIn.value = String(g.gap);
    gapIn.addEventListener('change', () => { g.gap = Number(gapIn.value) || 0; saveDraft(true); });

    stratRow.append('列数', colsIn, '行数', rowsIn, '间距(px)', gapIn);
  } else if (draft.strategy.type === 'tile') {
    const t = draft.strategy.tile;
    const gapIn = document.createElement('input');
    gapIn.type = 'number'; gapIn.className = 'input-control input-num';
    gapIn.value = String(t.gap || 0);
    gapIn.addEventListener('change', () => { t.gap = Number(gapIn.value) || 0; saveDraft(true); });

    const wrapSel = document.createElement('select');
    wrapSel.className = 'select-control';
    wrapSel.innerHTML = '<option value="anchor">换行对齐起点左缘</option><option value="screenLeft">换行贴工作区左缘</option>';
    wrapSel.value = t.wrapMode || 'anchor';
    wrapSel.addEventListener('change', () => { t.wrapMode = wrapSel.value; saveDraft(true); });

    const maxIn = document.createElement('input');
    maxIn.type = 'number'; maxIn.min = '0'; maxIn.max = '24'; maxIn.placeholder = '自动';
    maxIn.className = 'input-control input-num';
    maxIn.value = t.maxPerRow > 0 ? String(t.maxPerRow) : '';
    maxIn.addEventListener('change', () => { t.maxPerRow = Math.max(0, Math.min(24, Math.round(Number(maxIn.value) || 0))); saveDraft(true); });

    const brkLbl = document.createElement('label');
    brkLbl.className = 'zone-inline-row';
    const brkChk = document.createElement('input');
    brkChk.type = 'checkbox';
    brkChk.checked = Boolean(t.breakByProfile);
    brkChk.addEventListener('change', () => { t.breakByProfile = brkChk.checked; saveDraft(true); });
    brkLbl.append(brkChk, '按号换行');

    if (draft.anchor.type === 'monitorArea') {
      const twIn = document.createElement('input');
      twIn.type = 'number'; twIn.min = '200'; twIn.max = '3840'; twIn.placeholder = '654';
      twIn.className = 'input-control input-num';
      twIn.value = t.width > 0 ? String(t.width) : '';
      twIn.addEventListener('change', () => { const v = Number(twIn.value); t.width = v > 0 ? Math.max(200, Math.min(3840, Math.round(v))) : 0; saveDraft(true); });

      const thIn = document.createElement('input');
      thIn.type = 'number'; thIn.min = '150'; thIn.max = '2160'; thIn.placeholder = '520';
      thIn.className = 'input-control input-num';
      thIn.value = t.height > 0 ? String(t.height) : '';
      thIn.addEventListener('change', () => { const v = Number(thIn.value); t.height = v > 0 ? Math.max(150, Math.min(2160, Math.round(v))) : 0; saveDraft(true); });

      stratRow.append('间距', gapIn, '宽', twIn, '高', thIn, '每行≤', maxIn, brkLbl, wrapSel);
    } else {
      stratRow.append('间距', gapIn, '每行≤', maxIn, brkLbl, wrapSel);
    }
  } else if (draft.strategy.type === 'cascade') {
    const c = draft.strategy.cascade;
    const dxIn = document.createElement('input');
    dxIn.type = 'number'; dxIn.min = '8'; dxIn.max = '120';
    dxIn.className = 'input-control input-num';
    dxIn.value = String(c.offsetX || 28);
    dxIn.addEventListener('change', () => { c.offsetX = Math.max(8, Number(dxIn.value) || 28); saveDraft(true); });
    const dyIn = document.createElement('input');
    dyIn.type = 'number'; dyIn.min = '8'; dyIn.max = '120';
    dyIn.className = 'input-control input-num';
    dyIn.value = String(c.offsetY || 28);
    dyIn.addEventListener('change', () => { c.offsetY = Math.max(8, Number(dyIn.value) || 28); saveDraft(true); });
    stratRow.append('横向步进(px)', dxIn, '纵向步进(px)', dyIn);
  } else if (draft.strategy.type === 'freeform') {
    const info = document.createElement('span');
    info.className = 'freeform-summary';
    info.textContent = `已记录 ${unitCount} 个独立窗口坐标 · 切换上方策略可覆盖重排`;
    stratRow.appendChild(info);
  }
  if (stratRow.childNodes.length > 0) panel.appendChild(stratRow);

  return panel;
}

function bindUnitDropHandlers(el, unit, currentZoneId, isGrid) {
  if (currentZoneId === 'none') return;
  el.addEventListener('dragover', (e) => {
    if (!state.dragUnit || state.dragUnit.unitId === unit.id) return;
    e.preventDefault();
    const rect = el.getBoundingClientRect();
    const isBefore = isGrid
      ? e.clientX < rect.left + rect.width / 2
      : e.clientY < rect.top + rect.height / 2;
    el.classList.toggle('drop-before', isBefore);
    el.classList.toggle('drop-after', !isBefore);
  });
  el.addEventListener('dragleave', () => {
    el.classList.remove('drop-before', 'drop-after');
  });
  el.addEventListener('drop', async (e) => {
    if (!state.dragUnit) return;
    e.preventDefault();
    e.stopPropagation();
    const isBefore = el.classList.contains('drop-before');
    const draggedId = state.dragUnit.unitId;
    clearAllDragStates();
    if (draggedId === unit.id) return;

    try {
      const view = await callHub('ReorderZoneUnits', currentZoneId, draggedId, unit.id, isBefore);
      applyIncomingView(view);
    } catch (err) {
      showToast(err?.message || String(err), true);
      renderZones();
    }
  });
}

function createBoundPill(unit) {
  const boundPill = document.createElement(unit.bound && unit.firstTabId ? 'button' : 'span');
  if (boundPill.tagName === 'BUTTON') boundPill.type = 'button';
  boundPill.className = `unit-bound-pill${unit.bound ? ' is-bound' : ''}`;
  boundPill.textContent = unit.bound ? '● 已开' : '未开';
  boundPill.title = unit.bound ? '已打开（点击前置对应窗口，不切换当前分页）' : '当前未绑定打开的标签页';
  if (unit.bound && unit.firstTabId) {
    boundPill.addEventListener('click', (e) => {
      e.stopPropagation();
      callHub('FocusCarrierWindow', unit.profileUid, unit.firstTabId).catch((err) => {
        showToast(err?.message || String(err), true);
      });
    });
  }
  return boundPill;
}

function createZoneUnitGridCard(unit, idx, currentZoneId) {
  const card = document.createElement('div');
  const isEmphasized = Boolean(state.highlightProfileUid && unit.profileUid === state.highlightProfileUid);
  card.className = `zone-unit-card${isEmphasized ? ' is-emphasized' : ''}`;
  card.style.setProperty('--unit-color', unit.profileColor);
  card.draggable = true;

  card.addEventListener('dragstart', (e) => {
    e.stopPropagation();
    clearAllDragStates();
    state.dragUnit = { unitId: unit.id, sourceZoneId: currentZoneId };
    e.dataTransfer.effectAllowed = 'move';
    e.dataTransfer.setData('text/plain', unit.id);
    card.classList.add('dragging');
  });
  card.addEventListener('dragend', (e) => {
    e.stopPropagation();
    clearAllDragStates();
  });

  bindUnitDropHandlers(card, unit, currentZoneId, true);

  const topRow = document.createElement('div');
  topRow.className = 'unit-card-top';

  const meta = document.createElement('div');
  meta.className = 'unit-card-meta';
  if (currentZoneId !== 'none') {
    const idxEl = document.createElement('span');
    idxEl.className = 'unit-index';
    idxEl.textContent = `#${idx + 1}`;
    meta.appendChild(idxEl);
  }
  const aliasEl = document.createElement('span');
  aliasEl.className = 'unit-profile-alias';
  aliasEl.textContent = unit.profileAlias;
  meta.appendChild(aliasEl);

  const actions = document.createElement('div');
  actions.className = 'unit-card-actions';
  actions.appendChild(createBoundPill(unit));

  if (currentZoneId !== 'none') {
    if (unit.hasRuleOverride) {
      const resetBtn = document.createElement('button');
      resetBtn.type = 'button';
      resetBtn.className = 'btn btn-subtle btn-card-mini';
      resetBtn.textContent = '↺';
      resetBtn.title = '恢复跟随单扩展默认规则（清空 Hub 覆写规则）';
      resetBtn.addEventListener('click', async (e) => {
        e.stopPropagation();
        try {
          const view = await callHub('ResetUnitRuleToDefault', unit.profileUid, unit.carrierId);
          applyIncomingView(view);
          showToast('已恢复跟随默认规则');
        } catch (err) {
          showToast(err?.message || String(err), true);
        }
      });
      actions.appendChild(resetBtn);
    }
    const outBtn = document.createElement('button');
    outBtn.type = 'button';
    outBtn.className = 'btn btn-subtle btn-card-mini btn-danger-hover';
    outBtn.textContent = '×';
    outBtn.title = '移出到「不参与排版」（会同步取消单扩展勾选，但保留原区规则与自由坐标）';
    outBtn.addEventListener('click', async (e) => {
      e.stopPropagation();
      try {
        const view = await callHub('AssignUnitZone', unit.profileUid, unit.carrierId, 'none');
        applyIncomingView(view);
      } catch (err) {
        showToast(err?.message || String(err), true);
        renderZones();
      }
    });
    actions.appendChild(outBtn);
  } else {
    const zones = (state.view?.zoneProjections || []).map((zp) => zp.zone);
    if (zones.length > 0) {
      const targetName = zones[0].displayName || zones[0].name || '排版区';
      const inBtn = document.createElement('button');
      inBtn.type = 'button';
      inBtn.className = 'btn btn-primary-soft btn-card-mini';
      inBtn.textContent = '+';
      inBtn.title = `放入 ${targetName}`;
      inBtn.addEventListener('click', async (e) => {
        e.stopPropagation();
        try {
          const view = await callHub('AssignUnitZone', unit.profileUid, unit.carrierId, zones[0].id);
          applyIncomingView(view);
        } catch (err) {
          showToast(err?.message || String(err), true);
          renderZones();
        }
      });
      actions.appendChild(inBtn);
    }
  }

  topRow.append(meta, actions);

  const title = document.createElement('div');
  title.className = 'unit-card-title';
  title.textContent = unit.title;
  title.title = unit.title;

  const sub = document.createElement('div');
  sub.className = 'unit-card-sub';
  sub.textContent = unit.tabCount > 1 ? `${unit.tabCount}页 · ${unit.sub}` : formatCompactUrl(unit.sub);
  sub.title = unit.sub || '';

  card.append(topRow, title, sub);
  return card;
}

function createZoneUnitRow(unit, currentZoneId) {
  const row = document.createElement('div');
  const isEmphasized = Boolean(state.highlightProfileUid && unit.profileUid === state.highlightProfileUid);
  row.className = `zone-unit-row${isEmphasized ? ' is-emphasized' : ''}`;
  row.style.setProperty('--unit-color', unit.profileColor);

  const handle = document.createElement('span');
  handle.className = 'drag-handle';
  handle.title = '拖拽调整顺序或拖入其他排版区';
  handle.appendChild(createGripIcon());

  attachHandleDrag(row, handle, (e) => {
    clearAllDragStates();
    state.dragUnit = { unitId: unit.id, sourceZoneId: currentZoneId };
    e.dataTransfer.effectAllowed = 'move';
    e.dataTransfer.setData('text/plain', unit.id);
  });

  bindUnitDropHandlers(row, unit, currentZoneId, false);

  const profTag = document.createElement('span');
  profTag.className = 'unit-profile-tag';
  const dot = document.createElement('span');
  dot.className = 'color-dot';
  dot.style.background = unit.profileColor;
  profTag.append(dot, document.createTextNode(unit.profileAlias));

  const main = document.createElement('div');
  main.className = 'unit-main';
  const title = document.createElement('span');
  title.className = 'unit-title';
  title.textContent = unit.title;
  title.title = unit.title;
  const sub = document.createElement('span');
  sub.className = 'unit-sub';
  const rawSub = unit.tabCount > 1 ? `${unit.tabCount}页 · ${unit.sub}` : formatCompactUrl(unit.sub);
  sub.textContent = rawSub;
  sub.title = unit.sub || '';
  main.append(title, sub);

  row.append(handle, profTag, main, createBoundPill(unit));

  if (currentZoneId !== 'none') {
    if (unit.hasRuleOverride) {
      const resetBtn = document.createElement('button');
      resetBtn.type = 'button';
      resetBtn.className = 'btn btn-subtle btn-xs';
      resetBtn.textContent = '↺';
      resetBtn.title = '恢复跟随单扩展默认规则（清空 Hub 覆写规则）';
      resetBtn.addEventListener('click', async () => {
        try {
          const view = await callHub('ResetUnitRuleToDefault', unit.profileUid, unit.carrierId);
          applyIncomingView(view);
          showToast('已恢复跟随默认规则');
        } catch (err) {
          showToast(err?.message || String(err), true);
        }
      });
      row.appendChild(resetBtn);
    }
    const outBtn = document.createElement('button');
    outBtn.type = 'button';
    outBtn.className = 'btn btn-subtle btn-xs';
    outBtn.textContent = '移出';
    outBtn.title = '设为不参与排版（同步取消单扩展勾选，但保留原区规则与自由坐标）';
    outBtn.addEventListener('click', async () => {
      try {
        const view = await callHub('AssignUnitZone', unit.profileUid, unit.carrierId, 'none');
        applyIncomingView(view);
      } catch (err) {
        showToast(err?.message || String(err), true);
        renderZones();
      }
    });
    row.appendChild(outBtn);
  } else {
    const zones = (state.view?.zoneProjections || []).map((zp) => zp.zone);
    if (zones.length > 0) {
      const targetName = zones[0].displayName || zones[0].name || '排版区';
      const inBtn = document.createElement('button');
      inBtn.type = 'button';
      inBtn.className = 'btn btn-primary-soft btn-xs';
      inBtn.textContent = `放入 ${targetName}`;
      inBtn.addEventListener('click', async () => {
        try {
          const view = await callHub('AssignUnitZone', unit.profileUid, unit.carrierId, zones[0].id);
          applyIncomingView(view);
        } catch (err) {
          showToast(err?.message || String(err), true);
          renderZones();
        }
      });
      row.appendChild(inBtn);
    }
  }

  return row;
}

function createZoneUnitItem(unit, idx, currentZoneId) {
  if (state.zoneViewMode === 'list') {
    return createZoneUnitRow(unit, currentZoneId);
  }
  return createZoneUnitGridCard(unit, idx, currentZoneId);
}

function summarizeZoneProfiles(units) {
  const map = new Map();
  for (const u of units || []) {
    let item = map.get(u.profileUid);
    if (!item) {
      item = {
        uid: u.profileUid,
        alias: u.profileAlias || u.profileUid,
        color: u.profileColor || '#2457d6',
        count: 0
      };
      map.set(u.profileUid, item);
    }
    item.count++;
  }
  return Array.from(map.values());
}

function formatZoneMergeOptionLabel(zp) {
  const baseName = zp.zone.displayName || zp.zone.name || zp.zone.id;
  const summary = summarizeZoneProfiles(zp.units);
  if (summary.length === 0) {
    return `${baseName} · (空)`;
  }
  const parts = summary.map((s) => `${s.alias}×${s.count}`);
  return `${baseName} · [${parts.join('、')}]`;
}

function syncCollapseAllButton(projections) {
  if (!els.btnToggleCollapseAll) return;
  const list = projections || [];
  els.btnToggleCollapseAll.disabled = list.length === 0;
  const allCollapsed = list.length > 0 && list.every((zp) => state.collapsedZoneIds.has(zp.zone.id));
  els.btnToggleCollapseAll.textContent = allCollapsed ? '全部展开' : '全部折叠';
}

function renderZones() {
  const projections = state.view?.zoneProjections || [];
  const unassigned = state.view?.unassignedUnits || [];
  const displays = state.view?.displays || [];

  // Prune stale collapsed IDs
  const liveZoneIds = new Set(projections.map((zp) => zp.zone.id));
  for (const cid of Array.from(state.collapsedZoneIds)) {
    if (!liveZoneIds.has(cid)) state.collapsedZoneIds.delete(cid);
  }
  syncCollapseAllButton(projections);

  els.zonesList.innerHTML = '';

  // Render read-only geometric merge suggestions with one-click batch merge
  const suggestions = state.view?.mergeSuggestions || [];
  for (const ms of suggestions) {
    const banner = document.createElement('div');
    banner.className = 'merge-suggestion-banner';
    const text = document.createElement('span');
    text.textContent = ms.reason || `发现 ${ms.zoneKeys.length} 个同尺寸平铺区，可一键合并`;
    const ctrl = document.createElement('div');
    ctrl.className = 'merge-suggestion-ctrl';
    const brkLbl = document.createElement('label');
    brkLbl.className = 'merge-suggestion-check';
    const brkChk = document.createElement('input');
    brkChk.type = 'checkbox';
    brkChk.checked = Boolean(ms.recommendedBreakByProfile);
    brkLbl.append(brkChk, '按号换行');
    const mergeBtn = document.createElement('button');
    mergeBtn.type = 'button';
    mergeBtn.className = 'btn btn-primary btn-xs';
    mergeBtn.textContent = '一键合并';
    mergeBtn.addEventListener('click', async () => {
      try {
        const res = await callHub('MergeZoneGroup', ms.zoneKeys, brkChk.checked);
        applyIncomingView(res.state);
        showToast(`已合并 ${ms.zoneKeys.length} 个相似区`);
      } catch (err) {
        showToast(err?.message || String(err), true);
      }
    });
    ctrl.append(brkLbl, mergeBtn);
    banner.append(text, ctrl);
    els.zonesList.appendChild(banner);
  }

  for (const zp of projections) {
    const z = zp.zone;
    const isCollapsed = state.collapsedZoneIds.has(z.id);
    const profSummary = summarizeZoneProfiles(zp.units);
    const card = document.createElement('div');
    card.className = `zone-card${isCollapsed ? ' is-collapsed' : ''}`;

    const header = document.createElement('div');
    header.className = 'zone-header';

    const titleWrap = document.createElement('div');
    titleWrap.className = 'zone-title-wrap';

    const collapseBtn = document.createElement('button');
    collapseBtn.type = 'button';
    collapseBtn.className = 'zone-collapse-btn';
    collapseBtn.textContent = isCollapsed ? '▸' : '▾';
    collapseBtn.title = isCollapsed ? '展开该区窗口列表' : '折叠该区窗口列表（便于一览全区并拖拽合并）';
    collapseBtn.addEventListener('click', (e) => {
      e.stopPropagation();
      if (state.collapsedZoneIds.has(z.id)) state.collapsedZoneIds.delete(z.id);
      else state.collapsedZoneIds.add(z.id);
      renderZones();
    });
    titleWrap.appendChild(collapseBtn);

    if (projections.length >= 2) {
      const zHandle = document.createElement('span');
      zHandle.className = 'drag-handle';
      zHandle.title = '拖拽此排版区到另一个区以整区合并';
      zHandle.appendChild(createGripIcon());
      attachHandleDrag(card, zHandle, (e) => {
        clearAllDragStates();
        state.dragZoneId = z.id;
        e.dataTransfer.effectAllowed = 'move';
        e.dataTransfer.setData('text/plain', z.id);
      });
      titleWrap.appendChild(zHandle);
    }

    const zName = document.createElement('span');
    zName.className = 'zone-name';
    zName.dataset.zoneName = z.id;
    zName.textContent = z.displayName || z.name;

    const pill = document.createElement('span');
    pill.className = 'zone-rule-pill';
    pill.dataset.zonePill = z.id;
    pill.textContent = formatZoneRuleSummary(z, zp.displayIndex);

    const cnt = document.createElement('span');
    cnt.className = 'count-pill';
    cnt.textContent = `${zp.units?.length || 0} 窗`;

    titleWrap.append(zName, pill, cnt);
    if (zp.displayMissing) {
      const missPill = document.createElement('span');
      missPill.className = 'zone-missing-pill';
      missPill.textContent = '原屏离线';
      missPill.title = '原显示器当前未连接，已暂时回退到当前屏';
      titleWrap.appendChild(missPill);
    }
    if (zp.overflowCount > 0) {
      const ovPill = document.createElement('span');
      ovPill.className = 'zone-overflow-pill';
      ovPill.textContent = `溢出 ${zp.overflowCount}`;
      titleWrap.appendChild(ovPill);
    }

    const actions = document.createElement('div');
    actions.className = 'zone-actions';

    const runBtn = document.createElement('button');
    runBtn.type = 'button';
    runBtn.className = 'btn btn-primary-soft btn-xs';
    runBtn.textContent = '▶ 排版此区';
    runBtn.addEventListener('click', () => {
      runBusyAction(runBtn, async () => {
        const res = await callHub('ExecuteZone', z.id);
        showToast(res.message, !res.ok);
      });
    });

    if (projections.length >= 2) {
      const mergeSel = document.createElement('select');
      mergeSel.className = 'select-control select-xs zone-merge-select';
      mergeSel.title = '将该区全部窗口合并到另一个排版区';
      const defaultOpt = document.createElement('option');
      defaultOpt.value = '';
      defaultOpt.textContent = '合并到…';
      mergeSel.appendChild(defaultOpt);
      for (const otherZp of projections) {
        if (otherZp.zone.id === z.id) continue;
        const opt = document.createElement('option');
        opt.value = otherZp.zone.id;
        opt.textContent = formatZoneMergeOptionLabel(otherZp);
        mergeSel.appendChild(opt);
      }
      mergeSel.addEventListener('change', async () => {
        const targetId = mergeSel.value;
        if (!targetId) return;
        try {
          const res = await callHub('MergeZoneInto', z.id, targetId);
          if (res?.activeZoneKey && (state.expandedZoneId === z.id || state.expandedZoneId === targetId)) {
            state.expandedZoneId = res.activeZoneKey;
          }
          applyIncomingView(res.state);
          showToast('已合并排版区');
        } catch (err) {
          showToast(err?.message || String(err), true);
          renderZones();
        }
      });
      actions.appendChild(mergeSel);
    }

    const cfgBtn = document.createElement('button');
    cfgBtn.type = 'button';
    cfgBtn.className = 'btn btn-subtle btn-xs';
    cfgBtn.textContent = state.expandedZoneId === z.id ? '收起规则' : '⚙ 规则';
    cfgBtn.addEventListener('click', () => {
      state.expandedZoneId = state.expandedZoneId === z.id ? null : z.id;
      renderZones();
    });

    actions.append(runBtn, cfgBtn);
    header.append(titleWrap, actions);
    card.appendChild(header);

    // Per-zone profile chips (always visible; draggable when >= 2 zones for single-zone single-profile move)
    if (profSummary.length > 0) {
      const chipsRow = document.createElement('div');
      chipsRow.className = 'zone-profile-chips';
      for (const ps of profSummary) {
        const chip = document.createElement('span');
        chip.className = `zone-profile-chip${projections.length >= 2 ? ' is-draggable' : ''}`;
        const dot = document.createElement('span');
        dot.className = 'color-dot';
        dot.style.background = ps.color;
        chip.append(dot, document.createTextNode(`${ps.alias}×${ps.count}`));
        if (projections.length >= 2) {
          chip.draggable = true;
          chip.title = `拖拽仅将「${ps.alias}」在此区的 ${ps.count} 个窗口移到其他排版区`;
          chip.addEventListener('dragstart', (e) => {
            e.stopPropagation();
            clearAllDragStates();
            state.dragZoneProfile = {
              profileUid: ps.uid,
              profileAlias: ps.alias,
              sourceZoneId: z.id,
              count: ps.count
            };
            e.dataTransfer.effectAllowed = 'move';
            e.dataTransfer.setData('text/plain', `${ps.uid}@${z.id}`);
            chip.classList.add('dragging');
          });
          chip.addEventListener('dragend', (e) => {
            e.stopPropagation();
            clearAllDragStates();
          });
        } else {
          chip.title = `${ps.alias} 在此区共有 ${ps.count} 个窗口`;
        }
        chipsRow.appendChild(chip);
      }
      card.appendChild(chipsRow);
    }

    // Zone-level drop target: whole-zone merge / zone-profile-chip move / left-column whole-profile move / unit drop onto header or collapsed card
    const canAcceptZoneDrop = (e) => {
      if (state.dragZoneId && state.dragZoneId !== z.id) return true;
      if (state.dragZoneProfile && state.dragZoneProfile.sourceZoneId !== z.id) return true;
      if (state.dragProfileUid) return true;
      if (state.dragUnit && state.dragUnit.sourceZoneId !== z.id && (isCollapsed || !e?.target?.closest?.('.zone-unit-list'))) return true;
      return false;
    };

    card.addEventListener('dragover', (e) => {
      if (!canAcceptZoneDrop(e)) {
        card.classList.remove('zone-drop-merge');
        return;
      }
      e.preventDefault();
      card.classList.add('zone-drop-merge');
    });
    card.addEventListener('dragleave', (e) => {
      if (!card.contains(e.relatedTarget)) {
        card.classList.remove('zone-drop-merge');
      }
    });
    card.addEventListener('drop', async (e) => {
      if (!canAcceptZoneDrop(e)) return;
      e.preventDefault();
      e.stopPropagation();
      card.classList.remove('zone-drop-merge');

      if (state.dragZoneId && state.dragZoneId !== z.id) {
        const srcId = state.dragZoneId;
        clearAllDragStates();
        try {
          const res = await callHub('MergeZoneInto', srcId, z.id);
          if (res?.activeZoneKey && (state.expandedZoneId === srcId || state.expandedZoneId === z.id)) {
            state.expandedZoneId = res.activeZoneKey;
          }
          applyIncomingView(res.state);
          showToast('已合并排版区');
        } catch (err) {
          showToast(err?.message || String(err), true);
          renderZones();
        }
        return;
      }

      if (state.dragZoneProfile && state.dragZoneProfile.sourceZoneId !== z.id) {
        const dzp = state.dragZoneProfile;
        clearAllDragStates();
        try {
          const res = await callHub('MoveProfileUnitsToZone', dzp.profileUid, dzp.sourceZoneId, z.id);
          if (res?.activeZoneKey && state.expandedZoneId === z.id) {
            state.expandedZoneId = res.activeZoneKey;
          }
          applyIncomingView(res.state);
          showToast(`已将「${dzp.profileAlias}」在此区的 ${dzp.count} 个窗口移入目标区`);
        } catch (err) {
          showToast(err?.message || String(err), true);
          renderZones();
        }
        return;
      }

      if (state.dragProfileUid) {
        const uid = state.dragProfileUid;
        clearAllDragStates();
        const profObj = (state.view?.profiles || []).find((item) => item.uid === uid);
        const alias = profObj?.alias || uid;
        const activeBreakdown = [];
        for (const pzp of projections) {
          if (pzp.zone.id.startsWith('draft-')) continue;
          const cntInZone = (pzp.units || []).filter((u) => u.profileUid === uid).length;
          if (cntInZone > 0) {
            activeBreakdown.push({
              zoneId: pzp.zone.id,
              name: pzp.zone.displayName || pzp.zone.name || pzp.zone.id,
              count: cntInZone
            });
          }
        }
        if (activeBreakdown.length === 0) {
          showToast(`「${alias}」当前没有参与排版的窗口，可从「不参与排版」拖入`, true);
          return;
        }
        if (activeBreakdown.length === 1 && activeBreakdown[0].zoneId === z.id) {
          showToast(`「${alias}」的参与排版窗口已全部在此区`);
          return;
        }
        if (activeBreakdown.length >= 2) {
          const detail = activeBreakdown.map((item) => `· ${item.name}（${item.count} 窗）`).join('\n');
          const ok = window.confirm(
            `「${alias}」当前分布在 ${activeBreakdown.length} 个排版区：\n${detail}\n\n确定要将以上全部窗口整号并入「${z.displayName || z.name}」吗？\n（如只需搬其中某个区，请改拖该区标题下的「${alias}×N」胶囊）`
          );
          if (!ok) return;
        }
        try {
          const res = await callHub('MoveProfileUnitsToZone', uid, '', z.id);
          if (res?.activeZoneKey && state.expandedZoneId === z.id) {
            state.expandedZoneId = res.activeZoneKey;
          }
          applyIncomingView(res.state);
          showToast(`已将「${alias}」整号并入「${z.displayName || z.name}」`);
        } catch (err) {
          showToast(err?.message || String(err), true);
          renderZones();
        }
        return;
      }

      if (state.dragUnit && state.dragUnit.sourceZoneId !== z.id) {
        const draggedId = state.dragUnit.unitId;
        clearAllDragStates();
        try {
          const view = await callHub('ReorderZoneUnits', z.id, draggedId, '', false);
          applyIncomingView(view);
        } catch (err) {
          showToast(err?.message || String(err), true);
          renderZones();
        }
      }
    });

    if (!isCollapsed && zp.overflowCount > 0) {
      const n = zp.units?.length || 1;
      const wa = zp.workArea || { width: 1920, height: 1040 };
      const fitCols = Math.max(1, Math.min(12, Math.ceil(Math.sqrt(n * (wa.width / Math.max(1, wa.height))))));
      const fitRows = Math.max(1, Math.min(12, Math.ceil(n / fitCols)));

      const capBanner = document.createElement('div');
      capBanner.className = 'zone-capacity-banner';
      const capMsg = document.createElement('span');
      capMsg.textContent = `当前尺寸超出屏幕，${zp.overflowCount} 个窗口将叠放`;
      const fitBtn = document.createElement('button');
      fitBtn.type = 'button';
      fitBtn.className = 'btn btn-primary-soft btn-xs';
      fitBtn.textContent = `一键适配 ${fitCols}×${fitRows} 网格`;
      fitBtn.addEventListener('click', async () => {
        try {
          const res = await callHub('UpdateZoneRule', z.id, {
            name: z.name,
            anchor: z.anchor,
            strategy: {
              type: 'grid',
              grid: { cols: fitCols, rows: fitRows, gap: z.strategy?.grid?.gap ?? 0 }
            }
          });
          if (res?.activeZoneKey && state.expandedZoneId === z.id) {
            state.expandedZoneId = res.activeZoneKey;
          }
          applyIncomingView(res.state);
          showToast(`已切换为 ${fitCols}×${fitRows} 网格`);
        } catch (err) {
          showToast(err?.message || String(err), true);
        }
      });
      capBanner.append(capMsg, fitBtn);
      card.appendChild(capBanner);
    }

    if (state.expandedZoneId === z.id) {
      card.appendChild(buildZoneSettingsPanel(z, displays, zp.units?.length || 0, zp.displayIndex));
    }

    if (!isCollapsed) {
      const list = document.createElement('div');
      list.className = `zone-unit-list ${state.zoneViewMode === 'grid' ? 'is-grid' : 'is-list'}`;
      list.addEventListener('dragover', (e) => {
        if (state.dragUnit) {
          e.preventDefault();
          list.classList.add('drag-over');
        }
      });
      list.addEventListener('dragleave', (e) => {
        if (!list.contains(e.relatedTarget)) list.classList.remove('drag-over');
      });
      list.addEventListener('drop', async (e) => {
        list.classList.remove('drag-over');
        if (!state.dragUnit) return;
        e.preventDefault();
        e.stopPropagation();
        const draggedId = state.dragUnit.unitId;
        clearAllDragStates();
        try {
          const view = await callHub('ReorderZoneUnits', z.id, draggedId, '', false);
          applyIncomingView(view);
        } catch (err) {
          showToast(err?.message || String(err), true);
          renderZones();
        }
      });

      if (!zp.units || zp.units.length === 0) {
        const empty = document.createElement('div');
        empty.className = 'empty-hint';
        empty.textContent = '拖入窗口或左侧账号到这里，或在各号「编辑配置」中添加并勾选参与排版';
        list.appendChild(empty);
      } else {
        zp.units.forEach((u, idx) => {
          list.appendChild(createZoneUnitItem(u, idx, z.id));
        });
      }

      card.appendChild(list);
    }
    els.zonesList.appendChild(card);
  }

  // Unassigned / Excluded card
  const noneCard = document.createElement('div');
  noneCard.className = 'zone-card is-unassigned';
  const noneHeader = document.createElement('div');
  noneHeader.className = 'zone-header';
  noneHeader.innerHTML = `
    <div class="zone-title-wrap">
      <span class="zone-name">不参与排版</span>
      <span class="count-pill">${unassigned.length} 窗</span>
    </div>
    <span class="col-hint">仅补开/保留窗口，不调整位置</span>
  `;
  noneCard.appendChild(noneHeader);

  const noneList = document.createElement('div');
  noneList.className = `zone-unit-list ${state.zoneViewMode === 'grid' ? 'is-grid' : 'is-list'}`;
  noneList.addEventListener('dragover', (e) => {
    if (state.dragUnit) {
      e.preventDefault();
      noneList.classList.add('drag-over');
    }
  });
  noneList.addEventListener('dragleave', (e) => {
    if (!noneList.contains(e.relatedTarget)) noneList.classList.remove('drag-over');
  });
  noneList.addEventListener('drop', async (e) => {
    noneList.classList.remove('drag-over');
    if (!state.dragUnit) return;
    e.preventDefault();
    const parts = state.dragUnit.unitId.split('::');
    if (parts.length === 2) {
      try {
        const view = await callHub('AssignUnitZone', parts[0], parts[1], 'none');
        applyIncomingView(view);
      } catch (err) {
        showToast(err?.message || String(err), true);
        renderZones();
      }
    }
  });

  if (unassigned.length === 0) {
    const empty = document.createElement('div');
    empty.className = 'empty-hint';
    empty.textContent = '把不排版的窗口拖到这里或点击「×」移出（同步取消单扩展勾选，但保留原区规则与自由坐标）';
    noneList.appendChild(empty);
  } else {
    unassigned.forEach((u, idx) => {
      noneList.appendChild(createZoneUnitItem(u, idx, 'none'));
    });
  }
  noneCard.appendChild(noneList);
  els.zonesList.appendChild(noneCard);
}

function renderPreview() {
  const displays = state.view?.displays || [];
  if (state.selectedDisplayIndex >= displays.length) {
    state.selectedDisplayIndex = 0;
  }

  els.previewDisplaySelect.innerHTML = '';
  displays.forEach((d, idx) => {
    const opt = document.createElement('option');
    opt.value = String(idx);
    opt.textContent = d.label;
    if (idx === state.selectedDisplayIndex) opt.selected = true;
    els.previewDisplaySelect.appendChild(opt);
  });

  const disp = displays[state.selectedDisplayIndex] || {
    workArea: { left: 0, top: 0, width: 1920, height: 1040 }
  };
  const wa = disp.workArea;
  const tiles = state.view?.previewTilesByDisplay?.[String(state.selectedDisplayIndex)] || [];

  const canvas = els.minimapCanvas;
  canvas.innerHTML = '';
  const cw = canvas.clientWidth || 272;
  const ch = canvas.clientHeight || 162;
  const scale = Math.min(cw / Math.max(1, wa.width), ch / Math.max(1, wa.height));
  const offX = (cw - wa.width * scale) / 2;
  const offY = (ch - wa.height * scale) / 2;

  let overflow = 0;
  for (const t of tiles) {
    if (t.overflowed) overflow++;
    const el = document.createElement('div');
    const isEmphasized = Boolean(state.highlightProfileUid && t.profileUid === state.highlightProfileUid);
    el.className = `minimap-tile${t.overflowed ? ' is-overflow' : ''}${isEmphasized ? ' is-emphasized' : ''}`;
    el.style.background = t.color;
    el.style.left = `${Math.round(offX + (t.rect.left - wa.left) * scale)}px`;
    el.style.top = `${Math.round(offY + (t.rect.top - wa.top) * scale)}px`;
    el.style.width = `${Math.max(14, Math.round(t.rect.width * scale))}px`;
    el.style.height = `${Math.max(14, Math.round(t.rect.height * scale))}px`;
    el.textContent = t.shortLabel;
    el.title = `${t.label}\n${t.rect.width}×${t.rect.height} @ (${t.rect.left}, ${t.rect.top})`;
    canvas.appendChild(el);
  }

  const source = state.view?.displaySource || 'system';
  const hasProfiles = (state.view?.profiles?.length || 0) > 0;
  els.previewMeta.title = `工作区 (${wa.left}, ${wa.top}) ${wa.width}×${wa.height} · 坐标来源: ${source === 'chrome' ? 'Chrome' : '系统回退'}`;
  if (hasProfiles && source !== 'chrome') {
    els.previewMeta.className = 'preview-meta is-warn';
    els.previewMeta.textContent = '⚠ 未收到 Chrome 屏幕坐标，请在 chrome://extensions 重新加载扩展';
  } else {
    els.previewMeta.className = 'preview-meta';
    els.previewMeta.textContent = `当前屏共 ${tiles.length} 窗${overflow > 0 ? ` · 溢出 ${overflow} 个` : ''}`;
  }

  const g = state.view?.settings?.global;
  if (g) {
    els.optWinBorderComp.checked = Boolean(g.winBorderComp);
    els.optMinimizeUnselected.checked = Boolean(g.minimizeUnselected);
  }
}

// ---------------- Right Slide-over Drawer (Single Profile URL Editor) ----------------

function downloadBlob(blob, fileName) {
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url;
  a.download = fileName;
  document.body.appendChild(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

function base64ToBlob(base64, mimeType) {
  const binary = atob(base64);
  const bytes = new Uint8Array(binary.length);
  for (let i = 0; i < binary.length; i++) {
    bytes[i] = binary.charCodeAt(i);
  }
  return new Blob([bytes], { type: mimeType });
}

function arrayBufferToBase64(buf) {
  const bytes = new Uint8Array(buf);
  const chunks = [];
  const chunkSize = 0x8000;
  for (let i = 0; i < bytes.length; i += chunkSize) {
    chunks.push(String.fromCharCode(...bytes.subarray(i, i + chunkSize)));
  }
  return btoa(chunks.join(''));
}

function sanitizeFileName(name, fallback = 'profile') {
  const cleaned = String(name || '')
    .trim()
    .replace(/[\\/:*?"<>|\x00-\x1f]/g, '_')
    .replace(/^[.\s]+|[.\s]+$/g, '');
  return cleaned || fallback;
}

function isDrawerGroupCarrier(carrier) {
  if (!carrier) return false;
  const tabCount = Array.isArray(carrier.tabs) ? carrier.tabs.length : 0;
  return tabCount !== 1 || carrier.ext?.ui?.group === true;
}

function markDrawerGroup(carrier) {
  carrier.ext = { ...carrier.ext, ui: { ...carrier.ext?.ui, group: true } };
}

function openDrawer(profileUid) {
  state.drawerProfileUid = profileUid;
  state.showBatchBox = false;
  state.showTemplateManager = false;
  state.batchTrimExtras = false;
  state.batchTarget = 'independent';
  state.lastDeletedTemplate = null;
  state.showCopyPanel = false;
  state.showIOPanel = false;
  state.importedBundleEntries = [];
  renderDrawer();
}

function closeDrawer() {
  state.drawerProfileUid = null;
  state.showBatchBox = false;
  state.showTemplateManager = false;
  state.batchTrimExtras = false;
  state.batchTarget = 'independent';
  state.lastDeletedTemplate = null;
  state.showCopyPanel = false;
  state.showIOPanel = false;
  state.importedBundleEntries = [];
  renderDrawer();
}

function saveDrawerWorkspaceNow(profile) {
  clearTimeout(workspaceSaveTimer);
  return callHub('SaveProfileWorkspace', profile.uid, profile.workspace)
    .then((view) => applyIncomingView(view, true))
    .catch((err) => {
      showToast(err?.message || String(err), true);
      if (state.view) applyIncomingView(state.view, false);
    });
}

function scheduleDrawerWorkspaceSave(profile) {
  clearTimeout(workspaceSaveTimer);
  workspaceSaveTimer = setTimeout(() => {
    saveDrawerWorkspaceNow(profile);
  }, 240);
}

function formatDrawerTemplateLabel(t) {
  const name = (t.name || '').trim() || '未命名模板';
  const note = (t.note || '').trim();
  return note ? `${name} (${note})` : name;
}

function getSelectedDrawerTemplate(profile) {
  const tpls = getEditableTemplates(profile?.workspace?.urlTemplates);
  const targetId = els.batchTemplateSelect.value || state.batchSelectedTemplateId;
  return tpls.find((t) => t.id === targetId) || tpls[0] || null;
}

function syncDrawerTemplateSummaryAndFields(profile) {
  const tpls = getEditableTemplates(profile?.workspace?.urlTemplates);
  const active = getSelectedDrawerTemplate(profile);
  const hasTpl = Boolean(active);

  els.batchTemplateEditorFields.classList.toggle('hidden', !hasTpl);
  els.batchTemplateEmptyHint.classList.toggle('hidden', hasTpl);
  els.btnDeleteTemplate.disabled = tpls.length === 0;

  if (active) {
    state.batchSelectedTemplateId = active.id;
    writeHubPref('hub_batch_tpl_id', active.id);
    els.batchTemplateName.value = active.name || '';
    els.batchTemplatePattern.value = active.pattern || '';
    els.batchTemplateNote.value = active.note || '';
    const patternText = (active.pattern || '').trim();
    const noteText = (active.note || '').trim();
    const baseText = patternText || '未填写规则';
    els.batchTemplateSummary.textContent = noteText ? `${baseText} · ${noteText}` : baseText;
    els.batchTemplateSummary.title = els.batchTemplateSummary.textContent;
    updateDrawerTemplateLiveTest(patternText);
  } else {
    els.batchTemplateName.value = '';
    els.batchTemplatePattern.value = '';
    els.batchTemplateNote.value = '';
    els.batchTemplateSummary.textContent = '暂无可用模板，请先新建';
    els.batchTemplateSummary.title = '';
    updateDrawerTemplateLiveTest('');
  }
  syncDrawerTemplateUndoBar();
}

function populateDrawerTemplates(profile, selectedId = null) {
  const tpls = getEditableTemplates(profile?.workspace?.urlTemplates);
  const prev = selectedId || state.batchSelectedTemplateId || els.batchTemplateSelect.value;
  els.batchTemplateSelect.innerHTML = '';
  if (tpls.length === 0) {
    const emptyOpt = document.createElement('option');
    emptyOpt.value = '';
    emptyOpt.textContent = '暂无模板';
    els.batchTemplateSelect.appendChild(emptyOpt);
    els.batchTemplateSelect.value = '';
    els.batchTemplateSelect.disabled = true;
  } else {
    els.batchTemplateSelect.disabled = false;
    for (const t of tpls) {
      const opt = document.createElement('option');
      opt.value = t.id;
      opt.textContent = formatDrawerTemplateLabel(t);
      els.batchTemplateSelect.appendChild(opt);
    }
    if (tpls.some((t) => t.id === prev)) {
      els.batchTemplateSelect.value = prev;
    } else {
      els.batchTemplateSelect.value = tpls[0].id;
    }
  }
  syncDrawerTemplateSummaryAndFields(profile);
}

function renderDrawerCopyPanel(profile) {
  const prevChecked = new Set(
    Array.from(els.copyTargetList.querySelectorAll('input[type="checkbox"]:checked')).map((el) => el.value)
  );
  const others = (state.view?.profiles || []).filter((p) => p.uid !== profile.uid);
  els.copyTargetList.innerHTML = '';

  if (others.length === 0) {
    const empty = document.createElement('span');
    empty.className = 'drawer-subbar-hint';
    empty.textContent = '当前没有其他在线 Profile';
    els.copyTargetList.appendChild(empty);
    els.copySelectAll.checked = false;
    els.copySelectAll.disabled = true;
    els.btnCopyApply.disabled = true;
    return;
  }

  els.copySelectAll.disabled = false;
  els.btnCopyApply.disabled = false;
  for (const p of others) {
    const lbl = document.createElement('label');
    lbl.className = 'copy-target-item';
    const cb = document.createElement('input');
    cb.type = 'checkbox';
    cb.value = p.uid;
    cb.checked = prevChecked.has(p.uid);
    cb.addEventListener('change', () => {
      const boxes = Array.from(els.copyTargetList.querySelectorAll('input[type="checkbox"]'));
      els.copySelectAll.checked = boxes.length > 0 && boxes.every((b) => b.checked);
    });
    const dot = document.createElement('span');
    dot.className = 'color-dot';
    dot.style.background = p.color;
    const text = document.createElement('span');
    text.textContent = p.paused ? `${p.alias} (已断开)` : p.alias;
    lbl.append(cb, dot, text);
    els.copyTargetList.appendChild(lbl);
  }
  const boxes = Array.from(els.copyTargetList.querySelectorAll('input[type="checkbox"]'));
  els.copySelectAll.checked = boxes.length > 0 && boxes.every((b) => b.checked);
  const isOverwrite = els.copyConfigMode.value === 'overwriteAll';
  els.btnCopyApply.textContent = isOverwrite ? '确认全量覆盖' : '确认复制';
  els.btnCopyApply.classList.toggle('btn-danger-hover', isOverwrite);
}

function populateImportBundlePicker(entries) {
  state.importedBundleEntries = Array.isArray(entries) ? entries : [];
  els.drawerImportProfileSelect.innerHTML = '';
  if (state.importedBundleEntries.length === 0) {
    els.drawerImportPickRow.classList.add('hidden');
    return;
  }
  state.importedBundleEntries.forEach((entry, idx) => {
    const opt = document.createElement('option');
    opt.value = String(idx);
    const presetCount = entry.workspace?.presets?.length || 0;
    opt.textContent = `${entry.alias || `配置 ${idx + 1}`} (${presetCount} 个方案)`;
    els.drawerImportProfileSelect.appendChild(opt);
  });
  els.drawerImportPickRow.classList.remove('hidden');
  els.drawerIOJsonText.value = JSON.stringify(state.importedBundleEntries[0].workspace, null, 2);
}

function getActiveDrawerBatchPattern(profile) {
  if (state.batchMode !== 'template') return '';
  return getSelectedDrawerTemplate(profile)?.pattern || '';
}

function getDrawerTargetExistingCount(preset, targetVal) {
  if (!preset) return 0;
  if (targetVal === 'independent') {
    return (preset.carriers || []).filter((c) => !isDrawerGroupCarrier(c)).length;
  }
  if (String(targetVal || '').startsWith('group:')) {
    const grp = (preset.carriers || []).find((c) => c.id === targetVal.slice(6));
    return Array.isArray(grp?.tabs) ? grp.tabs.length : 0;
  }
  return 0;
}

function hasDrawerBareTokenLines(rawText) {
  const lines = String(rawText ?? '').split(/\r?\n/);
  for (const rawLine of lines) {
    const line = rawLine.trim();
    if (!line || line.startsWith('#')) continue;
    let token = line;
    const tabIdx = line.indexOf('\t');
    if (tabIdx !== -1) {
      const l = line.slice(0, tabIdx).trim();
      const r = line.slice(tabIdx + 1).trim();
      if (l && r) token = r;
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

function updateDrawerTemplateLiveTest(patternText) {
  if (!els.batchTemplateLiveTest) return;
  const trimmed = String(patternText || '').trim();
  if (!trimmed) {
    els.batchTemplateLiveTest.textContent = '未填写规则：纯 ID 将按普通网址解析';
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

function syncDrawerTemplateUndoBar() {
  if (!els.batchTemplateUndoBar) return;
  const deleted = state.lastDeletedTemplate;
  els.batchTemplateUndoBar.classList.toggle('hidden', !deleted);
  if (deleted && els.batchTemplateUndoText) {
    els.batchTemplateUndoText.textContent = `已删除模板「${deleted.name || '未命名模板'}」`;
  }
}

function renderDrawerStructuredPreview(container, { entries, warnMsg, isReplace, existingCount, willDeleteCount }) {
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
  const maxShow = 3;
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
    const more = document.createElement('div');
    more.className = 'batch-preview-more';
    more.textContent = `… 其余 ${entries.length - maxShow} 条将一并写入`;
    container.appendChild(more);
  }
}

function updateDrawerBatchPreview() {
  const profile = getDrawerProfile();
  const preset = getActivePreset(profile);
  const isTemplateMode = state.batchMode === 'template';
  const pattern = getActiveDrawerBatchPattern(profile);
  const rawVal = els.batchInputText.value || '';
  const allowExtendedSchemes = Boolean(profile?.workspace?.options?.allowExtendedUrlSchemes);
  const entries = expandBatchEntriesDetailed(rawVal, pattern, { allowExtendedSchemes });
  const blockedExtendedCount = allowExtendedSchemes
    ? 0
    : Math.max(0, expandBatchEntriesDetailed(rawVal, pattern, { allowExtendedSchemes: true }).length - entries.length);
  const targetVal = els.batchTargetSelect.value || state.batchTarget || 'independent';
  const existingCount = getDrawerTargetExistingCount(preset, targetVal);
  const isReplace = state.batchWriteMode === 'replace';

  if (els.batchInputCount) {
    els.batchInputCount.classList.toggle('hidden', entries.length === 0);
    els.batchInputCount.textContent = `已识别 ${entries.length} 条`;
  }
  if (els.btnBatchClear) {
    els.btnBatchClear.classList.toggle('hidden', rawVal.trim().length === 0);
  }

  const showTrim = isReplace && existingCount > 0;
  const willDeleteCount = showTrim && state.batchTrimExtras && entries.length > 0 && entries.length < existingCount
    ? existingCount - entries.length
    : 0;
  els.batchTrimRow.classList.toggle('hidden', !showTrim);
  els.batchTrimRow.classList.toggle('is-danger', willDeleteCount > 0);
  if (showTrim) {
    if (entries.length === 0) {
      els.batchTrimHint.textContent = `目标已有 ${existingCount} 项`;
    } else if (entries.length < existingCount) {
      const extra = existingCount - entries.length;
      els.batchTrimHint.textContent = state.batchTrimExtras
        ? `替换前 ${entries.length}，删除后 ${extra}`
        : `替换前 ${entries.length}，保留后 ${extra}`;
    } else if (entries.length === existingCount) {
      els.batchTrimHint.textContent = `全部替换 ${existingCount} 项`;
    } else {
      els.batchTrimHint.textContent = `替换 ${existingCount}，追加 ${entries.length - existingCount}`;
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

  const editableTpls = getEditableTemplates(profile?.workspace?.urlTemplates);
  let warnMsg = '';
  if (isTemplateMode && editableTpls.length === 0) {
    warnMsg = '暂无模板，请点上方「管理模板 → + 新建」';
  } else if (isTemplateMode && !pattern.trim() && entries.length > 0 && hasDrawerBareTokenLines(rawVal)) {
    warnMsg = '当前模板规则为空，纯 ID 会按普通网址解析';
  } else if (blockedExtendedCount > 0) {
    warnMsg = `已拦截 ${blockedExtendedCount} 条非常规协议链接（可在该账号扩展「高级选项」中放行）`;
  }

  renderDrawerStructuredPreview(els.batchPreviewLine, {
    entries,
    warnMsg,
    isReplace,
    existingCount,
    willDeleteCount
  });
}

function syncDrawerBatchUi() {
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
  if (els.batchInputCaption) {
    els.batchInputCaption.innerHTML = isTemplate
      ? '每行一个 ID 或网址（<code>#</code> 开头为注释）'
      : '每行一个网址（<code>#</code> 开头为注释）';
  }

  els.btnBatchWriteReplace.classList.toggle('active', isReplace);
  els.btnBatchWriteReplace.setAttribute('aria-pressed', String(isReplace));
  els.btnBatchWriteAppend.classList.toggle('active', !isReplace);
  els.btnBatchWriteAppend.setAttribute('aria-pressed', String(!isReplace));

  els.batchInputText.placeholder = isTemplate
    ? '每行一个 ID（或完整网址；支持表格复制「名称 + ID」两列）'
    : '每行一个网址，直接粘贴即可（支持表格复制「名称 + 网址」两列）';

  updateDrawerBatchPreview();
}

function renderDrawer() {
  const profile = getDrawerProfile();
  if (!profile) {
    els.drawerBackdrop.classList.add('hidden');
    els.profileDrawer.classList.add('hidden');
    return;
  }

  els.drawerBackdrop.classList.remove('hidden');
  els.profileDrawer.classList.remove('hidden');
  els.drawerDot.style.background = profile.color;
  els.drawerAlias.textContent = profile.alias;

  els.btnDrawerCopyConfig.classList.toggle('is-active', Boolean(state.showCopyPanel));
  els.btnDrawerIO.classList.toggle('is-active', Boolean(state.showIOPanel));

  els.drawerCopyPanel.classList.toggle('hidden', !state.showCopyPanel);
  if (state.showCopyPanel) {
    renderDrawerCopyPanel(profile);
  }
  els.drawerIOPanel.classList.toggle('hidden', !state.showIOPanel);
  if (state.showIOPanel) {
    els.drawerImportPickRow.classList.toggle('hidden', state.importedBundleEntries.length === 0);
  }

  const presets = profile.workspace.presets || [];
  const preset = getActivePreset(profile);

  els.presetSelect.innerHTML = '';
  for (const pr of presets) {
    const opt = document.createElement('option');
    opt.value = pr.id;
    opt.textContent = pr.name;
    if (pr.id === preset.id) opt.selected = true;
    els.presetSelect.appendChild(opt);
  }
  els.btnPresetDelete.disabled = presets.length <= 1;

  els.drawerBatchBox.classList.toggle('hidden', !state.showBatchBox);
  if (!Array.isArray(preset.carriers)) preset.carriers = [];
  const singleCarriers = preset.carriers.filter((c) => !isDrawerGroupCarrier(c));
  const groupCarriers = preset.carriers.filter((c) => isDrawerGroupCarrier(c));

  if (state.showBatchBox) {
    populateDrawerTemplates(profile);
    const prevTarget = state.batchTarget || els.batchTargetSelect.value || 'independent';
    els.batchTargetSelect.innerHTML = '';
    const indOpt = document.createElement('option');
    indOpt.value = 'independent';
    indOpt.textContent = '写入独立窗口';
    els.batchTargetSelect.appendChild(indOpt);
    for (const g of groupCarriers) {
      const opt = document.createElement('option');
      opt.value = `group:${g.id}`;
      opt.textContent = `写入窗口组：${g.name}`;
      els.batchTargetSelect.appendChild(opt);
    }
    const opts = Array.from(els.batchTargetSelect.options || els.batchTargetSelect.children || []);
    const hasPrev = opts.some((o) => o.value === prevTarget);
    state.batchTarget = hasPrev ? prevTarget : 'independent';
    els.batchTargetSelect.value = state.batchTarget;
    syncDrawerBatchUi();
  }

  // Single-tab carriers
  els.drawerIndCount.textContent = String(singleCarriers.length);
  els.drawerIndList.innerHTML = '';
  if (singleCarriers.length === 0) {
    const empty = document.createElement('div');
    empty.className = 'empty-hint';
    empty.textContent = '暂无单页窗口，点击「+ 添加分页」或「批量贴入」';
    els.drawerIndList.appendChild(empty);
  } else {
    for (const carrier of singleCarriers) {
      const slot = carrier.tabs[0];
      const row = document.createElement('div');
      row.className = 'slot-row';

      const chk = document.createElement('input');
      chk.type = 'checkbox';
      chk.className = 'row-check';
      chk.checked = carrier.selected !== false;
      chk.addEventListener('change', () => {
        carrier.selected = chk.checked;
        saveDrawerWorkspaceNow(profile);
        renderDrawer();
      });

      const bound = isSlotBound(profile, slot);
      const dot = document.createElement('button');
      dot.type = 'button';
      dot.className = `status-dot${bound ? ' is-bound' : ''}`;
      if (bound) {
        dot.addEventListener('click', () => {
          callHub('FocusTab', profile.uid, profile.bindings[slot.id].tabId).catch(() => {});
        });
      }

      const nameIn = document.createElement('input');
      nameIn.type = 'text';
      nameIn.className = 'slot-name-input';
      nameIn.value = carrier.name || slot.name || '';
      nameIn.addEventListener('input', () => {
        carrier.name = nameIn.value;
        slot.name = nameIn.value;
        scheduleDrawerWorkspaceSave(profile);
      });

      const urlIn = document.createElement('input');
      urlIn.type = 'text';
      urlIn.className = 'slot-url-input mono';
      urlIn.value = slot.url || '';

      const navBtn = document.createElement('button');
      navBtn.type = 'button';
      navBtn.className = 'btn btn-subtle btn-xs';
      navBtn.textContent = '↻';
      navBtn.title = '立即跳转到新地址';
      const syncDirty = () => {
        const dirty = bound && isSlotDirty(profile, slot);
        urlIn.classList.toggle('is-dirty', dirty);
        navBtn.classList.toggle('hidden', !dirty);
      };
      syncDirty();

      urlIn.addEventListener('input', () => {
        slot.url = urlIn.value;
        syncDirty();
        scheduleDrawerWorkspaceSave(profile);
      });

      navBtn.addEventListener('click', async () => {
        await saveDrawerWorkspaceNow(profile);
        await callHub('NavigateSlot', profile.uid, slot);
        showToast('已跳转标签页');
      });

      const toGrpBtn = document.createElement('button');
      toGrpBtn.type = 'button';
      toGrpBtn.className = 'btn btn-subtle btn-xs';
      toGrpBtn.textContent = '归入组';
      toGrpBtn.addEventListener('click', () => {
        preset.carriers = preset.carriers.filter((c) => c.id !== carrier.id);
        let targetGrp = preset.carriers.find((c) => isDrawerGroupCarrier(c));
        if (!targetGrp) {
          targetGrp = { id: makeId('car'), name: '窗口组 1', selected: true, tabs: [] };
          preset.carriers.push(targetGrp);
        }
        markDrawerGroup(targetGrp);
        targetGrp.tabs.push({ id: slot.id, name: slot.name, url: slot.url });
        saveDrawerWorkspaceNow(profile);
        renderDrawer();
      });

      const delBtn = document.createElement('button');
      delBtn.type = 'button';
      delBtn.className = 'btn btn-icon btn-danger-hover';
      delBtn.textContent = '×';
      delBtn.addEventListener('click', () => {
        preset.carriers = preset.carriers.filter((c) => c.id !== carrier.id);
        saveDrawerWorkspaceNow(profile);
        renderDrawer();
      });

      row.append(chk, dot, nameIn, urlIn, navBtn, toGrpBtn, delBtn);
      els.drawerIndList.appendChild(row);
    }
  }

  // Multi-tab carriers
  els.drawerGrpCount.textContent = `${groupCarriers.length}组`;
  els.drawerGroupList.innerHTML = '';
  if (groupCarriers.length === 0) {
    const empty = document.createElement('div');
    empty.className = 'empty-hint';
    empty.textContent = '暂无多标签窗口组';
    els.drawerGroupList.appendChild(empty);
  } else {
    for (const grp of groupCarriers) {
      const card = document.createElement('div');
      card.className = 'group-card';

      const head = document.createElement('div');
      head.className = 'group-head';

      const chk = document.createElement('input');
      chk.type = 'checkbox';
      chk.className = 'row-check';
      chk.checked = grp.selected !== false;
      chk.addEventListener('change', () => {
        grp.selected = chk.checked;
        saveDrawerWorkspaceNow(profile);
        renderDrawer();
      });

      const gNameIn = document.createElement('input');
      gNameIn.type = 'text';
      gNameIn.className = 'group-name-input';
      gNameIn.value = grp.name || '';
      gNameIn.addEventListener('input', () => {
        grp.name = gNameIn.value;
        scheduleDrawerWorkspaceSave(profile);
      });

      const addPageBtn = document.createElement('button');
      addPageBtn.type = 'button';
      addPageBtn.className = 'btn btn-primary-soft btn-xs';
      addPageBtn.textContent = '+ 分页';
      addPageBtn.addEventListener('click', () => {
        markDrawerGroup(grp);
        grp.tabs.push({ id: makeId('tab'), name: `分页 ${grp.tabs.length + 1}`, url: '' });
        saveDrawerWorkspaceNow(profile);
        renderDrawer();
      });

      const delGrpBtn = document.createElement('button');
      delGrpBtn.type = 'button';
      delGrpBtn.className = 'btn btn-icon btn-danger-hover';
      delGrpBtn.textContent = '×';
      delGrpBtn.addEventListener('click', () => {
        preset.carriers = preset.carriers.filter((c) => c.id !== grp.id);
        saveDrawerWorkspaceNow(profile);
        renderDrawer();
      });

      head.append(chk, gNameIn, addPageBtn, delGrpBtn);
      card.appendChild(head);

      for (const gs of grp.tabs || []) {
        const sRow = document.createElement('div');
        sRow.className = 'slot-row';
        const bound = isSlotBound(profile, gs);
        const dot = document.createElement('button');
        dot.type = 'button';
        dot.className = `status-dot${bound ? ' is-bound' : ''}`;
        if (bound) {
          dot.addEventListener('click', () => {
            callHub('FocusTab', profile.uid, profile.bindings[gs.id].tabId).catch(() => {});
          });
        }
        const nIn = document.createElement('input');
        nIn.type = 'text';
        nIn.className = 'slot-name-input';
        nIn.value = gs.name || '';
        nIn.addEventListener('input', () => {
          gs.name = nIn.value;
          scheduleDrawerWorkspaceSave(profile);
        });
        const uIn = document.createElement('input');
        uIn.type = 'text';
        uIn.className = 'slot-url-input mono';
        uIn.value = gs.url || '';
        uIn.addEventListener('input', () => {
          gs.url = uIn.value;
          scheduleDrawerWorkspaceSave(profile);
        });
        const splitBtn = document.createElement('button');
        splitBtn.type = 'button';
        splitBtn.className = 'btn btn-subtle btn-xs';
        splitBtn.textContent = '↗ 独立';
        splitBtn.addEventListener('click', () => {
          markDrawerGroup(grp);
          grp.tabs = grp.tabs.filter((s) => s.id !== gs.id);
          preset.carriers.push({ id: makeId('car'), name: gs.name || '窗口', selected: true, tabs: [{ id: gs.id, name: gs.name, url: gs.url }] });
          saveDrawerWorkspaceNow(profile);
          renderDrawer();
        });
        const dBtn = document.createElement('button');
        dBtn.type = 'button';
        dBtn.className = 'btn btn-icon btn-danger-hover';
        dBtn.textContent = '×';
        dBtn.addEventListener('click', () => {
          markDrawerGroup(grp);
          grp.tabs = grp.tabs.filter((s) => s.id !== gs.id);
          saveDrawerWorkspaceNow(profile);
          renderDrawer();
        });
        sRow.append(dot, nIn, uIn, splitBtn, dBtn);
        card.appendChild(sRow);
      }

      els.drawerGroupList.appendChild(card);
    }
  }
}

function syncViewToggleButtons() {
  const isGrid = state.zoneViewMode !== 'list';
  els.btnViewGrid?.classList.toggle('is-active', isGrid);
  els.btnViewList?.classList.toggle('is-active', !isGrid);
}

function bindEvents() {
  syncViewToggleButtons();
  const setZoneViewMode = (mode) => {
    state.zoneViewMode = mode === 'list' ? 'list' : 'grid';
    localStorage.setItem('hub_zone_view_mode', state.zoneViewMode);
    syncViewToggleButtons();
    renderZones();
  };
  els.btnViewGrid?.addEventListener('click', () => setZoneViewMode('grid'));
  els.btnViewList?.addEventListener('click', () => setZoneViewMode('list'));

  els.btnToggleCollapseAll?.addEventListener('click', () => {
    const projections = state.view?.zoneProjections || [];
    if (projections.length === 0) return;
    const allCollapsed = projections.every((zp) => state.collapsedZoneIds.has(zp.zone.id));
    if (allCollapsed) {
      state.collapsedZoneIds.clear();
    } else {
      for (const zp of projections) {
        state.collapsedZoneIds.add(zp.zone.id);
      }
    }
    renderZones();
  });

  const closeExportMenu = () => {
    const menu = document.getElementById('headerExportMenu');
    if (menu) menu.removeAttribute('open');
  };
  document.addEventListener('click', (e) => {
    const menu = document.getElementById('headerExportMenu');
    if (menu && menu.hasAttribute('open') && !menu.contains(e.target)) {
      menu.removeAttribute('open');
    }
  });

  els.btnExportDiagnostics?.addEventListener('click', () => {
    closeExportMenu();
    runBusyAction(els.btnExportDiagnostics, async () => {
      const res = await callHub('ExportDiagnosticsJSONToFile');
      if (res?.canceled) return;
      showToast(`已导出诊断数据（${res.profileCount} 个在线号）到 ${res.fileName}`);
    });
  });

  els.btnExportAllZip.addEventListener('click', () => {
    closeExportMenu();
    runBusyAction(els.btnExportAllZip, async () => {
      const res = await callHub('ExportAllProfilesZipToFile');
      if (res?.canceled) return;
      showToast(`已导出 ${res.profileCount} 个 Profile 到 ${res.fileName}`);
    });
  });

  els.btnCaptureDesktop.addEventListener('click', () => {
    runBusyAction(els.btnCaptureDesktop, async () => {
      const res = await callHub('CaptureDesktopLayout');
      showToast(res.message, !res.ok);
    });
  });

  els.btnAddZone.addEventListener('click', async () => {
    const view = await callHub('CreateDraftZone');
    const drafts = (view?.zoneProjections || []).filter((zp) => zp.zone.id.startsWith('draft-'));
    if (drafts.length > 0) {
      state.expandedZoneId = drafts[drafts.length - 1].zone.id;
    }
    applyIncomingView(view);
  });

  els.previewDisplaySelect.addEventListener('change', () => {
    state.selectedDisplayIndex = Number(els.previewDisplaySelect.value) || 0;
    renderPreview();
  });

  const saveGlobal = async () => {
    const g = {
      ...state.view.settings.global,
      winBorderComp: els.optWinBorderComp.checked,
      minimizeUnselected: els.optMinimizeUnselected.checked
    };
    const view = await callHub('UpdateGlobalSettings', g);
    applyIncomingView(view, true);
  };
  els.optWinBorderComp.addEventListener('change', saveGlobal);
  els.optMinimizeUnselected.addEventListener('change', saveGlobal);

  if (els.btnClearPairedTokens) {
    els.btnClearPairedTokens.addEventListener('click', async () => {
      if (!confirmDangerClick(els.btnClearPairedTokens, '确认清空？')) return;
      try {
        const view = await callHub('ClearAllPairedTokens');
        applyIncomingView(view, true);
        showToast('已清空所有已配对凭据并断开在线会话');
      } catch (err) {
        showToast(err?.message || String(err), true);
      }
    });
  }

  els.btnExecuteAll.addEventListener('click', () => {
    runBusyAction(els.btnExecuteAll, async () => {
      const res = await callHub('ExecuteAllZones');
      showToast(res.message, !res.ok);
    });
  });
  els.btnAlignAll.addEventListener('click', () => {
    runBusyAction(els.btnAlignAll, async () => {
      const res = await callHub('AlignAllZones');
      showToast(res.message, !res.ok);
    });
  });
  els.btnMergeAll.addEventListener('click', () => {
    runBusyAction(els.btnMergeAll, async () => {
      const res = await callHub('MergeAllProfiles');
      showToast(res.message, !res.ok);
    });
  });

  // Drawer controls
  els.drawerBackdrop.addEventListener('click', closeDrawer);
  els.btnDrawerClose.addEventListener('click', closeDrawer);
  document.addEventListener('keydown', (e) => {
    if (e.key !== 'Escape' || !state.drawerProfileUid) return;
    if (!els.presetRenameRow.classList.contains('hidden')) {
      finishRename(false);
      return;
    }
    if (state.showBatchBox) {
      state.showBatchBox = false;
      renderDrawer();
      return;
    }
    if (state.showCopyPanel) {
      state.showCopyPanel = false;
      renderDrawer();
      return;
    }
    if (state.showIOPanel) {
      state.showIOPanel = false;
      renderDrawer();
      return;
    }
    closeDrawer();
  });

  els.presetSelect.addEventListener('change', () => {
    const profile = getDrawerProfile();
    if (!profile) return;
    callHub('SwitchProfilePreset', profile.uid, els.presetSelect.value)
      .then((v) => applyIncomingView(v))
      .catch((err) => {
        showToast(err?.message || String(err), true);
        renderDrawer();
      });
  });

  els.btnPresetNew.addEventListener('click', () => {
    const profile = getDrawerProfile();
    if (!profile) return;
    const p = {
      id: makeId('preset'),
      name: `方案 ${profile.workspace.presets.length + 1}`,
      defaultRule: { name: '', anchor: { type: 'followActive' }, strategy: { type: 'tile', tile: { gap: 0, wrapMode: 'anchor' } } },
      carriers: []
    };
    profile.workspace.presets.push(p);
    profile.workspace.activePresetId = p.id;
    saveDrawerWorkspaceNow(profile);
    renderDrawer();
  });

  els.btnPresetRename.addEventListener('click', () => {
    const preset = getActivePreset(getDrawerProfile());
    if (!preset) return;
    els.presetRenameInput.value = preset.name;
    els.presetViewGroup.classList.add('hidden');
    els.presetRenameRow.classList.remove('hidden');
    els.presetRenameInput.focus();
  });

  const finishRename = (commit) => {
    const profile = getDrawerProfile();
    const preset = getActivePreset(profile);
    if (commit && profile && preset) {
      const val = els.presetRenameInput.value.trim();
      if (val) {
        preset.name = val;
        saveDrawerWorkspaceNow(profile);
      }
    }
    els.presetRenameRow.classList.add('hidden');
    els.presetViewGroup.classList.remove('hidden');
    renderDrawer();
  };
  els.btnPresetRenameSave.addEventListener('click', () => finishRename(true));
  els.btnPresetRenameCancel.addEventListener('click', () => finishRename(false));
  els.presetRenameInput.addEventListener('keydown', (e) => {
    if (e.key === 'Enter') {
      e.preventDefault();
      finishRename(true);
    } else if (e.key === 'Escape') {
      e.preventDefault();
      e.stopPropagation();
      finishRename(false);
    }
  });

  els.btnPresetDelete.addEventListener('click', () => {
    const profile = getDrawerProfile();
    if (!profile || profile.workspace.presets.length <= 1) return;
    if (!confirmDangerClick(els.btnPresetDelete, '确认删除？')) return;
    const cur = getActivePreset(profile);
    profile.workspace.presets = profile.workspace.presets.filter((p) => p.id !== cur.id);
    profile.workspace.activePresetId = profile.workspace.presets[0].id;
    saveDrawerWorkspaceNow(profile);
    renderDrawer();
    showToast(`已删除方案「${cur.name}」`);
  });

  els.btnDrawerCapture.addEventListener('click', async () => {
    const profile = getDrawerProfile();
    if (!profile) return;
    try {
      const view = await callHub('CaptureProfile', profile.uid);
      applyIncomingView(view);
      showToast(`已捕获「${profile.alias}」当前窗口`);
    } catch (err) {
      showToast(err?.message || String(err), true);
    }
  });

  // Cross-profile config copy panel
  els.btnDrawerCopyConfig.addEventListener('click', () => {
    state.showCopyPanel = !state.showCopyPanel;
    if (state.showCopyPanel) state.showIOPanel = false;
    renderDrawer();
  });
  els.btnCopyCancel.addEventListener('click', () => {
    state.showCopyPanel = false;
    renderDrawer();
  });
  els.copyConfigMode.addEventListener('change', () => {
    const profile = getDrawerProfile();
    if (profile) renderDrawerCopyPanel(profile);
  });
  els.copySelectAll.addEventListener('change', () => {
    const checked = els.copySelectAll.checked;
    els.copyTargetList.querySelectorAll('input[type="checkbox"]').forEach((cb) => {
      cb.checked = checked;
    });
  });
  els.btnCopyApply.addEventListener('click', async () => {
    const profile = getDrawerProfile();
    if (!profile) return;
    const targetUIDs = Array.from(
      els.copyTargetList.querySelectorAll('input[type="checkbox"]:checked')
    ).map((cb) => cb.value);
    if (targetUIDs.length === 0) {
      showToast('请先勾选至少一个目标 Profile', true);
      return;
    }
    const mode = els.copyConfigMode.value;
    if (
      mode === 'overwriteAll' &&
      !window.confirm(`确定要用「${profile.alias}」的整套配置覆盖所选 ${targetUIDs.length} 个 Profile 的全部方案与网址吗？`)
    ) {
      return;
    }
    try {
      const res = await callHub('CopyProfileConfig', profile.uid, targetUIDs, mode);
      showToast(res.message, !res.ok);
      state.showCopyPanel = false;
      renderDrawer();
    } catch (err) {
      showToast(err?.message || String(err), true);
    }
  });

  // Single-profile JSON / ZIP import & export panel
  els.btnDrawerIO.addEventListener('click', () => {
    const profile = getDrawerProfile();
    state.showIOPanel = !state.showIOPanel;
    if (state.showIOPanel) {
      state.showCopyPanel = false;
      state.importedBundleEntries = [];
      els.drawerImportPickRow.classList.add('hidden');
      if (profile) {
        els.drawerIOJsonText.value = JSON.stringify(profile.workspace, null, 2);
      }
    }
    renderDrawer();
  });
  els.btnDrawerIOCancel.addEventListener('click', () => {
    state.showIOPanel = false;
    state.importedBundleEntries = [];
    renderDrawer();
  });
  els.btnDrawerExportJson.addEventListener('click', () => {
    const profile = getDrawerProfile();
    if (!profile) return;
    runBusyAction(els.btnDrawerExportJson, async () => {
      const res = await callHub('ExportProfileJSONToFile', profile.uid);
      if (res?.canceled) return;
      showToast(`已导出「${profile.alias}」到 ${res.fileName}`);
    });
  });
  els.btnDrawerCopyJson.addEventListener('click', async () => {
    const profile = getDrawerProfile();
    if (!profile) return;
    const jsonText = JSON.stringify(profile.workspace, null, 2);
    els.drawerIOJsonText.value = jsonText;
    try {
      await navigator.clipboard.writeText(jsonText);
      showToast('已复制单号 JSON 配置到剪贴板');
    } catch {
      els.drawerIOJsonText.select();
      document.execCommand('copy');
      showToast('已复制单号 JSON 配置到剪贴板');
    }
  });
  els.btnDrawerPickImportFile.addEventListener('click', () => {
    els.drawerImportFileInput.value = '';
    els.drawerImportFileInput.click();
  });
  els.drawerImportFileInput.addEventListener('change', async () => {
    const file = els.drawerImportFileInput.files?.[0];
    if (!file) return;
    try {
      if (file.name.toLowerCase().endsWith('.zip')) {
        if (file.size > 20 * 1024 * 1024) {
          throw new Error('ZIP 备份文件过大（超过 20MB 限制）');
        }
        const buf = await file.arrayBuffer();
        const b64 = arrayBufferToBase64(buf);
        const entries = await callHub('ParseBackupZip', b64);
        populateImportBundlePicker(entries);
        showToast(`已读取 ZIP 备份中的 ${entries.length} 个 Profile，请选择后覆盖导入`);
      } else {
        if (file.size > 4 * 1024 * 1024) {
          throw new Error('JSON 配置文件过大（超过 4MB 限制）');
        }
        const text = await file.text();
        const parsed = JSON.parse(text);
        if (parsed?.format === 'tiler-hub-backup' && Array.isArray(parsed.profiles) && parsed.profiles.length > 0) {
          populateImportBundlePicker(parsed.profiles);
          showToast(`已读取备份合集中的 ${parsed.profiles.length} 个 Profile`);
        } else {
          state.importedBundleEntries = [];
          els.drawerImportPickRow.classList.add('hidden');
          els.drawerIOJsonText.value = text;
          showToast('已读取单号 JSON，点击「覆盖导入到此号」即可应用');
        }
      }
    } catch (err) {
      showToast(err?.message || String(err), true);
    }
  });
  els.drawerImportProfileSelect.addEventListener('change', () => {
    const idx = Number(els.drawerImportProfileSelect.value);
    const entry = state.importedBundleEntries[idx];
    if (entry?.workspace) {
      els.drawerIOJsonText.value = JSON.stringify(entry.workspace, null, 2);
    }
  });
  els.btnDrawerImportApply.addEventListener('click', async () => {
    const profile = getDrawerProfile();
    if (!profile) return;
    const raw = els.drawerIOJsonText.value.trim();
    if (!raw) {
      showToast('请先粘贴或读取配置文件内容', true);
      return;
    }
    if (!window.confirm(`确定要用当前 JSON 覆盖导入到「${profile.alias}」吗？（保留备注名，方案、网址及分区以 JSON 内容为准）`)) {
      return;
    }
    try {
      const view = await callHub('ImportProfileWorkspaceJSON', profile.uid, raw);
      state.showIOPanel = false;
      state.importedBundleEntries = [];
      applyIncomingView(view);
      showToast(`已成功导入配置到「${profile.alias}」`);
    } catch (err) {
      showToast(err?.message || String(err), true);
    }
  });

  els.btnDrawerAddInd.addEventListener('click', () => {
    const profile = getDrawerProfile();
    const preset = getActivePreset(profile);
    if (!profile || !preset) return;
    if (!Array.isArray(preset.carriers)) preset.carriers = [];
    const idx = preset.carriers.length + 1;
    preset.carriers.push({
      id: makeId('car'),
      name: `窗口 ${idx}`,
      selected: true,
      tabs: [{ id: makeId('tab'), name: `分页 ${idx}`, url: '' }]
    });
    saveDrawerWorkspaceNow(profile);
    renderDrawer();
  });

  els.btnDrawerAddGroup.addEventListener('click', () => {
    const profile = getDrawerProfile();
    const preset = getActivePreset(profile);
    if (!profile || !preset) return;
    if (!Array.isArray(preset.carriers)) preset.carriers = [];
    const idx = preset.carriers.length + 1;
    const id = makeId('car');
    const group = { id, name: `窗口组 ${idx}`, selected: true, tabs: [] };
    markDrawerGroup(group);
    preset.carriers.push(group);
    saveDrawerWorkspaceNow(profile);
    renderDrawer();
  });

  // Batch box in Drawer
  els.btnDrawerBatch.addEventListener('click', () => {
    state.showBatchBox = !state.showBatchBox;
    if (state.showBatchBox) {
      state.batchWriteMode = 'replace';
      state.batchTrimExtras = false;
      state.showTemplateManager = false;
      state.batchTarget = 'independent';
      els.batchTrimExtras.checked = false;
    }
    renderDrawer();
    if (state.showBatchBox) {
      els.batchInputText.focus?.();
    }
  });
  const closeBatchBox = () => {
    state.showBatchBox = false;
    state.showTemplateManager = false;
    state.lastDeletedTemplate = null;
    renderDrawer();
  };
  els.btnBatchCancel.addEventListener('click', closeBatchBox);
  els.btnBatchCloseTop?.addEventListener('click', closeBatchBox);

  els.btnBatchModePlain.addEventListener('click', () => {
    state.batchMode = 'plain';
    writeHubPref('hub_batch_mode', 'plain');
    syncDrawerBatchUi();
    els.batchInputText.focus?.();
  });
  els.btnBatchModeTemplate.addEventListener('click', () => {
    const profile = getDrawerProfile();
    state.batchMode = 'template';
    writeHubPref('hub_batch_mode', 'template');
    if (profile) populateDrawerTemplates(profile);
    syncDrawerBatchUi();
    els.batchInputText.focus?.();
  });
  els.btnToggleTemplateMgr.addEventListener('click', () => {
    state.showTemplateManager = !state.showTemplateManager;
    syncDrawerBatchUi();
    const profile = getDrawerProfile();
    if (state.showTemplateManager && profile && getSelectedDrawerTemplate(profile)) {
      els.batchTemplatePattern.focus?.();
    }
  });

  els.btnBatchWriteReplace.addEventListener('click', () => {
    state.batchWriteMode = 'replace';
    syncDrawerBatchUi();
  });
  els.btnBatchWriteAppend.addEventListener('click', () => {
    state.batchWriteMode = 'append';
    syncDrawerBatchUi();
  });
  els.batchTargetSelect.addEventListener('change', () => {
    state.batchTarget = els.batchTargetSelect.value || 'independent';
    updateDrawerBatchPreview();
  });
  els.batchTrimExtras.addEventListener('change', () => {
    state.batchTrimExtras = Boolean(els.batchTrimExtras.checked);
    updateDrawerBatchPreview();
  });

  els.batchTemplateSelect.addEventListener('change', () => {
    const profile = getDrawerProfile();
    if (profile) syncDrawerTemplateSummaryAndFields(profile);
    updateDrawerBatchPreview();
  });

  const updateTemplateField = () => {
    const profile = getDrawerProfile();
    const tpl = profile ? getSelectedDrawerTemplate(profile) : null;
    if (!profile || !tpl) return;
    tpl.name = els.batchTemplateName.value;
    tpl.pattern = els.batchTemplatePattern.value;
    tpl.note = els.batchTemplateNote.value;
    const opts = Array.from(els.batchTemplateSelect.options || els.batchTemplateSelect.children || []);
    const activeOpt = opts.find((o) => o.value === tpl.id);
    if (activeOpt) {
      activeOpt.textContent = formatDrawerTemplateLabel(tpl);
    }
    const patternText = (tpl.pattern || '').trim();
    const noteText = (tpl.note || '').trim();
    const baseText = patternText || '未填写规则';
    els.batchTemplateSummary.textContent = noteText ? `${baseText} · ${noteText}` : baseText;
    els.batchTemplateSummary.title = els.batchTemplateSummary.textContent;
    updateDrawerTemplateLiveTest(patternText);
    if (els.batchTemplateSaveState) els.batchTemplateSaveState.textContent = '已自动保存';
    scheduleDrawerWorkspaceSave(profile);
    updateDrawerBatchPreview();
  };
  els.batchTemplateName.addEventListener('input', updateTemplateField);
  els.batchTemplatePattern.addEventListener('input', updateTemplateField);
  els.batchTemplateNote.addEventListener('input', updateTemplateField);
  els.btnInsertTplId?.addEventListener('click', () => {
    const input = els.batchTemplatePattern;
    if (!input) return;
    const val = input.value || '';
    const start = typeof input.selectionStart === 'number' ? input.selectionStart : val.length;
    const end = typeof input.selectionEnd === 'number' ? input.selectionEnd : val.length;
    input.value = val.slice(0, start) + '{id}' + val.slice(end);
    updateTemplateField();
    input.focus?.();
    if (typeof input.setSelectionRange === 'function') {
      input.setSelectionRange(start + 4, start + 4);
    }
  });
  els.btnBatchClear?.addEventListener('click', () => {
    els.batchInputText.value = '';
    updateDrawerBatchPreview();
    els.batchInputText.focus?.();
  });
  els.batchInputText.addEventListener('input', updateDrawerBatchPreview);
  els.batchInputText.addEventListener('keydown', (e) => {
    if ((e.ctrlKey || e.metaKey) && e.key === 'Enter') {
      e.preventDefault?.();
      els.btnBatchApply.click?.();
    }
  });

  els.btnNewTemplate.addEventListener('click', () => {
    const profile = getDrawerProfile();
    if (!profile) return;
    const tpls = profile.workspace.urlTemplates || [];
    const editableCount = getEditableTemplates(tpls).length;
    const newTpl = { id: makeId('tpl'), name: `模板 ${editableCount + 1}`, pattern: '', note: '' };
    tpls.push(newTpl);
    profile.workspace.urlTemplates = tpls;
    state.batchSelectedTemplateId = newTpl.id;
    state.showTemplateManager = true;
    state.lastDeletedTemplate = null;
    saveDrawerWorkspaceNow(profile);
    populateDrawerTemplates(profile, newTpl.id);
    syncDrawerBatchUi();
    els.batchTemplateName.focus?.();
    els.batchTemplateName.select?.();
  });

  els.btnDeleteTemplate.addEventListener('click', () => {
    const profile = getDrawerProfile();
    if (!profile) return;
    const tpl = getSelectedDrawerTemplate(profile);
    if (!tpl) return;
    state.lastDeletedTemplate = { ...tpl };
    profile.workspace.urlTemplates = (profile.workspace.urlTemplates || []).filter((t) => t.id !== tpl.id);
    if (profile.workspace.urlTemplates.length === 0) {
      profile.workspace.urlTemplates.push({
        id: 'tpl-plain',
        name: '纯网址（无模板）',
        pattern: '',
        note: ''
      });
    }
    state.batchSelectedTemplateId = '';
    saveDrawerWorkspaceNow(profile);
    populateDrawerTemplates(profile);
    syncDrawerBatchUi();
    showToast('已删除该模板，可在编辑区撤销');
  });

  els.btnUndoDeleteTemplate?.addEventListener('click', () => {
    const profile = getDrawerProfile();
    const restored = state.lastDeletedTemplate;
    if (!profile || !restored) return;
    const list = (profile.workspace.urlTemplates || []).filter((t) => !isLegacyPlainTemplate(t));
    list.push({ ...restored });
    profile.workspace.urlTemplates = list;
    state.batchSelectedTemplateId = restored.id;
    state.lastDeletedTemplate = null;
    saveDrawerWorkspaceNow(profile);
    populateDrawerTemplates(profile, restored.id);
    syncDrawerBatchUi();
    showToast(`已恢复模板「${restored.name || '未命名模板'}」`);
  });

  els.btnBroadcastTemplates.addEventListener('click', async () => {
    const profile = getDrawerProfile();
    if (!profile) return;
    const res = await callHub('BroadcastTemplates', profile.workspace.urlTemplates || []);
    showToast(res.message, !res.ok);
  });

  els.btnBatchApply.addEventListener('click', () => {
    const profile = getDrawerProfile();
    const preset = getActivePreset(profile);
    if (!profile || !preset) return;
    const allowExtendedSchemes = Boolean(profile?.workspace?.options?.allowExtendedUrlSchemes);
    const entries = expandBatchEntriesDetailed(els.batchInputText.value, getActiveDrawerBatchPattern(profile), { allowExtendedSchemes });
    if (entries.length === 0) {
      showToast(state.batchMode === 'template' ? '没有识别到有效 ID 或网址' : '没有识别到有效网址', true);
      return;
    }
    const targetVal = els.batchTargetSelect.value || state.batchTarget || 'independent';
    const mode = state.batchWriteMode;
    let removedCount = 0;
    if (!Array.isArray(preset.carriers)) preset.carriers = [];
    if (targetVal === 'independent') {
      const singles = preset.carriers.filter((c) => !isDrawerGroupCarrier(c));
      if (mode === 'replace') {
        entries.forEach((e, idx) => {
          if (idx < singles.length) {
            const carrier = singles[idx];
            const slot = carrier.tabs[0];
            const nextName = resolveBatchReplacementName(slot.name || carrier.name, slot.url, e);
            slot.url = e.url;
            slot.name = nextName;
            carrier.name = nextName;
          } else {
            preset.carriers.push({ id: makeId('car'), name: e.name, selected: true, tabs: [{ id: makeId('tab'), name: e.name, url: e.url }] });
          }
        });
        if (state.batchTrimExtras && entries.length < singles.length) {
          const removeIds = new Set(singles.slice(entries.length).map((c) => c.id));
          preset.carriers = preset.carriers.filter((c) => !removeIds.has(c.id));
          removedCount = removeIds.size;
        }
      } else {
        for (const e of entries) {
          preset.carriers.push({ id: makeId('car'), name: e.name, selected: true, tabs: [{ id: makeId('tab'), name: e.name, url: e.url }] });
        }
      }
    } else if (targetVal.startsWith('group:')) {
      const grp = preset.carriers.find((c) => c.id === targetVal.slice(6));
      if (!grp) return;
      markDrawerGroup(grp);
      if (!Array.isArray(grp.tabs)) grp.tabs = [];
      if (mode === 'replace') {
        entries.forEach((e, idx) => {
          if (idx < grp.tabs.length) {
            grp.tabs[idx].name = resolveBatchReplacementName(grp.tabs[idx].name, grp.tabs[idx].url, e);
            grp.tabs[idx].url = e.url;
          } else {
            grp.tabs.push({ id: makeId('tab'), name: e.name, url: e.url });
          }
        });
        if (state.batchTrimExtras && entries.length < grp.tabs.length) {
          removedCount = grp.tabs.length - entries.length;
          grp.tabs = grp.tabs.slice(0, entries.length);
        }
      } else {
        for (const e of entries) grp.tabs.push({ id: makeId('tab'), name: e.name, url: e.url });
      }
    }
    els.batchInputText.value = '';
    state.showBatchBox = false;
    state.showTemplateManager = false;
    saveDrawerWorkspaceNow(profile);
    renderDrawer();
    if (mode === 'replace') {
      showToast(
        removedCount > 0
          ? `已替换写入 ${entries.length} 条，删除 ${removedCount} 条多余旧窗口`
          : `已替换写入 ${entries.length} 条网址`
      );
    } else {
      showToast(`已追加写入 ${entries.length} 条网址`);
    }
  });
}

async function init() {
  bindEvents();
  window.mygo.on('hub:state', (view) => applyIncomingView(view, true));
  window.mygo.on('hub:toast', (msg) => {
    if (msg?.text) showToast(msg.text, Boolean(msg.isError));
  });
  const view = await callHub('GetState');
  applyIncomingView(view);
}

init();
