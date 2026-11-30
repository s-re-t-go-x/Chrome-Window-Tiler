import { STORAGE_KEYS, createDefaultWorkspace } from './layout-engine.js';

const els = {
  hubBanner: document.getElementById('hubBanner'),
  hubStatusText: document.getElementById('hubStatusText'),
  btnOpenHub: document.getElementById('btnOpenHub'),
  btnToggleHubConn: document.getElementById('btnToggleHubConn'),
  presetSelect: document.getElementById('popupPresetSelect'),
  anchorMeta: document.getElementById('popupAnchorMeta'),
  btnLockCurrent: document.getElementById('btnLockCurrentAsAnchor'),
  status: document.getElementById('popupStatus'),
  btnRunLayout: document.getElementById('btnRunLayout'),
  btnOpenConsole: document.getElementById('btnOpenConsole'),
  btnQuickMerge: document.getElementById('btnQuickMerge')
};

let currentNormalWindow = null;
let workspace = null;

function showNotice(msg, isError = true) {
  els.status.textContent = msg;
  els.status.style.color = isError ? '' : '#10b981';
  els.status.style.borderColor = isError ? '' : 'rgba(16, 185, 129, 0.35)';
  els.status.style.background = isError ? '' : 'rgba(16, 185, 129, 0.12)';
  els.status.classList.remove('hidden');
}

function getActivePreset() {
  return (
    (workspace?.presets || []).find((p) => p.id === workspace.activePresetId) ||
    workspace?.presets?.[0]
  );
}

function updateAnchorMetaText() {
  const preset = getActivePreset();
  if (preset?.defaultRule?.anchor?.type === 'fixedRect' && preset?.defaultRule?.anchor?.fixedRect) {
    const b = preset.defaultRule.anchor.fixedRect;
    els.anchorMeta.textContent = `已锁定基准：${b.width}×${b.height} (${b.left},${b.top})`;
    els.btnLockCurrent.textContent = '📌 更新锁定';
  } else if (preset?.defaultRule?.anchor?.type === 'monitorArea') {
    const monitor = preset.defaultRule.anchor.monitorArea;
    const half = { leftHalf: '左半屏', rightHalf: '右半屏' }[monitor?.areaPreset] || '全屏';
    els.anchorMeta.textContent = [monitor?.display?.label || '指定显示器', half].join(' · ');
    els.btnLockCurrent.textContent = '📌 锁定';
  } else if (currentNormalWindow) {
    const activeTab =
      (currentNormalWindow.tabs || []).find((t) => t.active) || currentNormalWindow.tabs?.[0];
    const title = activeTab?.title || '当前窗口';
    const shortTitle = title.length > 10 ? `${title.slice(0, 10)}…` : title;
    els.anchorMeta.textContent = `当前窗口：${shortTitle} (${currentNormalWindow.width}×${currentNormalWindow.height})`;
    els.btnLockCurrent.textContent = '📌 锁定';
  } else {
    els.anchorMeta.textContent = '基准：将使用主屏默认尺寸';
    els.btnLockCurrent.textContent = '📌 锁定';
  }
  els.btnLockCurrent.disabled = !currentNormalWindow;
}

let hubEnabledState = true;

function applyHubBanner(res) {
  if (!res?.ok || !res.hubRunning) {
    els.hubBanner.classList.add('hidden');
    return;
  }
  hubEnabledState = Boolean(res.enabled);
  els.hubBanner.classList.remove('hidden');
  els.hubBanner.classList.toggle('is-disconnected', !hubEnabledState);
  if (hubEnabledState) {
    els.hubStatusText.textContent = res.connected ? '🟢 已连总控台' : '🟡 正在连接总控…';
    els.btnOpenHub.classList.remove('hidden');
    els.btnToggleHubConn.textContent = '断开';
  } else {
    els.hubStatusText.textContent = '⚪ 已断开总控';
    els.btnOpenHub.classList.add('hidden');
    els.btnToggleHubConn.textContent = '连接';
  }
}

async function refreshHubBanner() {
  const res = await chrome.runtime.sendMessage({ type: 'GET_HUB_STATUS' }).catch(() => null);
  applyHubBanner(res);
}

async function init() {
  const [win, stored] = await Promise.all([
    chrome.windows.getCurrent({ populate: true }).catch(() => null),
    chrome.storage.local.get(STORAGE_KEYS.WORKSPACE)
  ]);

  if (win && win.type === 'normal') {
    currentNormalWindow = win;
  } else {
    currentNormalWindow = await chrome.windows.getLastFocused({ windowTypes: ['normal'] }).catch(() => null);
  }

  workspace = stored?.[STORAGE_KEYS.WORKSPACE] || createDefaultWorkspace();
  if (!stored?.[STORAGE_KEYS.WORKSPACE]) {
    await chrome.storage.local.set({ [STORAGE_KEYS.WORKSPACE]: workspace });
  }

  els.presetSelect.innerHTML = '';
  for (const p of workspace.presets || []) {
    const opt = document.createElement('option');
    opt.value = p.id;
    opt.textContent = p.name;
    if (p.id === workspace.activePresetId) opt.selected = true;
    els.presetSelect.appendChild(opt);
  }

  updateAnchorMetaText();
  refreshHubBanner().catch(() => {});
}

els.presetSelect.addEventListener('change', async () => {
  if (!workspace) return;
  workspace.activePresetId = els.presetSelect.value;
  await chrome.storage.local.set({ [STORAGE_KEYS.WORKSPACE]: workspace }).catch(() => {});
  updateAnchorMetaText();
});

els.btnLockCurrent.addEventListener('click', async () => {
  if (!workspace || !currentNormalWindow) return;
  let win = currentNormalWindow;
  if (win.state && win.state !== 'normal') {
    await chrome.windows.update(win.id, { state: 'normal' }).catch(() => {});
    win = await chrome.windows.get(win.id).catch(() => win);
  }
  const preset = getActivePreset();
  if (!preset) return;
  const fixedRect = {
    left: Math.round(win.left ?? 0),
    top: Math.round(win.top ?? 0),
    width: Math.max(200, Math.round(win.width ?? 640)),
    height: Math.max(150, Math.round(win.height ?? 520))
  };
  preset.defaultRule = {
    ...(preset.defaultRule || { name: '', strategy: { type: 'tile', tile: { gap: 0, wrapMode: 'anchor' } } }),
    anchor: { type: 'fixedRect', fixedRect }
  };
  await chrome.storage.local.set({ [STORAGE_KEYS.WORKSPACE]: workspace }).catch(() => {});
  updateAnchorMetaText();
  showNotice(`已锁定基准 (${fixedRect.width}×${fixedRect.height})`, false);
});

els.btnRunLayout.addEventListener('click', async () => {
  els.status.classList.add('hidden');
  els.btnRunLayout.disabled = true;
  try {
    const res = await chrome.runtime.sendMessage({
      type: 'EXECUTE_WORKSPACE_LAYOUT',
      payload: {
        presetId: els.presetSelect.value,
        anchorWindowId: currentNormalWindow?.id ?? null
      }
    });
    if (!res?.ok) {
      showNotice(res?.error || '执行排版失败', true);
      els.btnRunLayout.disabled = false;
      return;
    }
    window.close();
  } catch (err) {
    showNotice(err?.message || '通信失败', true);
    els.btnRunLayout.disabled = false;
  }
});

els.btnOpenConsole.addEventListener('click', async () => {
  await chrome.runtime.sendMessage({
    type: 'OPEN_CONTROLLER',
    anchorWindowId: currentNormalWindow?.id ?? null
  }).catch(() => {});
  window.close();
});

els.btnQuickMerge.addEventListener('click', async () => {
  await chrome.runtime.sendMessage({
    type: 'MERGE_ALL',
    payload: { targetWindowId: currentNormalWindow?.id ?? null }
  }).catch(() => {});
  window.close();
});

els.btnOpenHub.addEventListener('click', async () => {
  const res = await chrome.runtime.sendMessage({ type: 'HUB_OPEN_WINDOW' }).catch(() => null);
  if (!res?.ok) {
    showNotice(res?.error || '未连接到桌面总控', true);
    return;
  }
  window.close();
});

els.btnToggleHubConn.addEventListener('click', async () => {
  els.btnToggleHubConn.disabled = true;
  const res = await chrome.runtime
    .sendMessage({ type: 'SET_HUB_ENABLED', enabled: !hubEnabledState })
    .catch(() => null);
  els.btnToggleHubConn.disabled = false;
  if (res) {
    applyHubBanner(res);
  }
});

chrome.runtime.onMessage.addListener((msg) => {
  if (msg?.type !== 'HUB_STATUS_CHANGED') return;
  if (msg.connected) {
    applyHubBanner({
      ok: true,
      hubRunning: true,
      enabled: msg.enabled,
      connected: true
    });
  } else {
    refreshHubBanner().catch(() => {});
  }
});

init();
