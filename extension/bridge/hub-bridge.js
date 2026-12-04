import {
  STORAGE_KEYS,
  executeWorkspaceLayout,
  alignBoundCarriersByKey,
  focusCarriers,
  navigateBoundSlot,
  mergeAllWindows,
  createDefaultWorkspace,
  validateAndNormalizeWorkspaceImport,
  runSerializedWindowOp
} from '../core/layout-engine.js';
import { applyProfileStatePatch, buildDesktopBoundsSnapshot, buildLayoutInspectionSnapshot } from './hub-bridge-core.js';
import { captureWorkspace, runWorkspaceWrite } from '../core/workspace-store.js';

const HUB_BASE_URL = 'http://127.0.0.1:17890';
const HUB_WS_URL = 'ws://127.0.0.1:17890/api/ext/ws';
const RECONNECT_ALARM = 'tiler-hub-reconnect';

let resolveAnchorWinFn = async () => null;
let cachedProfileUid = null;
let cachedAuthToken = '';
let hubEnabled = true;
let hubConnected = false;
let pairingPending = false;
let pairingRejected = false;
let pairingResetRequired = false;
let lastFocusedAt = 0;
let activeWs = null;
let activeConnGen = 0;
let connectingGen = 0;
let reconnectTimer = null;
let reconnectDelayMs = 1500;
let reportTimer = null;
let focusTimer = null;
let lastSentStateHash = '';
let lastSentFocusKey = '';

function logBridge(event, detail = '') {
  if (detail) {
    console.info(`[hub-bridge] ${event}: ${detail}`);
  } else {
    console.info(`[hub-bridge] ${event}`);
  }
}

function makeUid(prefix) {
  if (typeof globalThis.crypto?.randomUUID === 'function') {
    return `${prefix}-${globalThis.crypto.randomUUID()}`;
  }
  return `${prefix}-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 8)}`;
}

function generateNonceHex(byteLen = 16) {
  const bytes = new Uint8Array(byteLen);
  globalThis.crypto.getRandomValues(bytes);
  return Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('');
}

async function hmacSha256Hex(secret, message) {
  const enc = new TextEncoder();
  const key = await globalThis.crypto.subtle.importKey(
    'raw',
    enc.encode(secret),
    { name: 'HMAC', hash: 'SHA-256' },
    false,
    ['sign']
  );
  const sig = await globalThis.crypto.subtle.sign('HMAC', key, enc.encode(message));
  return Array.from(new Uint8Array(sig), (b) => b.toString(16).padStart(2, '0')).join('');
}

function constantTimeEqual(a, b) {
  if (typeof a !== 'string' || typeof b !== 'string' || a.length !== b.length) {
    return false;
  }
  let diff = 0;
  for (let i = 0; i < a.length; i += 1) {
    diff |= a.charCodeAt(i) ^ b.charCodeAt(i);
  }
  return diff === 0;
}

async function loadAuthToken() {
  if (cachedAuthToken) return cachedAuthToken;
  const stored = await chrome.storage.local.get(STORAGE_KEYS.HUB_AUTH_TOKEN);
  const tok = stored?.[STORAGE_KEYS.HUB_AUTH_TOKEN];
  if (typeof tok === 'string' && tok.trim().length >= 32) {
    cachedAuthToken = tok.trim();
    return cachedAuthToken;
  }
  return '';
}

async function saveAuthToken(token) {
  cachedAuthToken = String(token || '').trim();
  await chrome.storage.local.set({ [STORAGE_KEYS.HUB_AUTH_TOKEN]: cachedAuthToken }).catch(() => {});
}

async function clearAuthToken() {
  cachedAuthToken = '';
  await chrome.storage.local.remove(STORAGE_KEYS.HUB_AUTH_TOKEN).catch(() => {});
}

async function getStoredProfileAlias() {
  const stored = await chrome.storage.local.get(STORAGE_KEYS.HUB_META);
  const alias = stored?.[STORAGE_KEYS.HUB_META]?.alias;
  return typeof alias === 'string' ? alias.trim() : '';
}

async function getOrCreateProfileUid() {
  if (cachedProfileUid) return cachedProfileUid;
  const stored = await chrome.storage.local.get(STORAGE_KEYS.HUB_PROFILE_UID);
  const existing = stored?.[STORAGE_KEYS.HUB_PROFILE_UID];
  if (typeof existing === 'string' && existing.trim()) {
    cachedProfileUid = existing.trim();
    return cachedProfileUid;
  }
  cachedProfileUid = makeUid('prof');
  await chrome.storage.local.set({ [STORAGE_KEYS.HUB_PROFILE_UID]: cachedProfileUid }).catch(() => {});
  return cachedProfileUid;
}

async function loadHubEnabled() {
  const stored = await chrome.storage.local.get(STORAGE_KEYS.HUB_ENABLED);
  if (stored && typeof stored[STORAGE_KEYS.HUB_ENABLED] === 'boolean') {
    hubEnabled = stored[STORAGE_KEYS.HUB_ENABLED];
  } else {
    hubEnabled = true;
  }
  return hubEnabled;
}

function notifyPopupStatus() {
  chrome.runtime
    .sendMessage({
      type: 'HUB_STATUS_CHANGED',
      enabled: hubEnabled,
      connected: hubEnabled && hubConnected,
      pairingPending: hubEnabled && pairingPending,
      pairingResetRequired: hubEnabled && pairingResetRequired
    })
    .catch(() => {});
}

async function postHubJson(path, body, timeoutMs = 4000) {
  const token = await loadAuthToken();
  if (!token) {
    throw new Error('请先在总控台顶部点击「允许接入」完成首次配对');
  }
  const ac = new AbortController();
  const timer = setTimeout(() => ac.abort(), timeoutMs);
  try {
    const res = await fetch(`${HUB_BASE_URL}${path}`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'X-Hub-Token': token },
      body: JSON.stringify(body ?? {}),
      signal: ac.signal
    });
    if (res.status === 401) {
      pairingResetRequired = true;
      notifyPopupStatus();
      throw new Error('总控凭据已失效，请在扩展弹窗点击「重新配对」后再在总控台允许接入');
    }
    if (!res.ok) {
      const text = await res.text().catch(() => '');
      throw new Error(text || `HTTP ${res.status}`);
    }
    return await res.json().catch(() => ({ ok: true }));
  } finally {
    clearTimeout(timer);
  }
}

async function probeHubHealth(timeoutMs = 450) {
  const ac = new AbortController();
  const timer = setTimeout(() => ac.abort(), timeoutMs);
  try {
    const res = await fetch(`${HUB_BASE_URL}/api/health`, { signal: ac.signal });
    if (!res.ok) return false;
    const data = await res.json().catch(() => null);
    return Boolean(data?.ok);
  } catch {
    return false;
  } finally {
    clearTimeout(timer);
  }
}

async function collectDisplays() {
  if (!chrome.system?.display?.getInfo) return [];
  const raw = await chrome.system.display.getInfo().catch(() => []);
  return raw.map((d, idx) => {
    const bounds = d.bounds || d.workArea || { left: 0, top: 0, width: 1920, height: 1080 };
    const work = d.workArea || bounds;
    const parsedId = Number(d.id);
    return {
      id: Number.isSafeInteger(parsedId) && parsedId >= 0 ? parsedId : idx + 1,
      label: String(d.name || ''),
      primary: Boolean(d.isPrimary),
      bounds: {
        left: Math.round(bounds.left ?? 0),
        top: Math.round(bounds.top ?? 0),
        width: Math.max(1, Math.round(bounds.width ?? 1920)),
        height: Math.max(1, Math.round(bounds.height ?? 1080))
      },
      workArea: {
        left: Math.round(work.left ?? 0),
        top: Math.round(work.top ?? 0),
        width: Math.max(1, Math.round(work.width ?? 1920)),
        height: Math.max(1, Math.round(work.height ?? 1040))
      }
    };
  });
}

async function collectProfileSnapshot() {
  const [uid, stored, liveWindows, anchorId, displays] = await Promise.all([
    getOrCreateProfileUid(),
    chrome.storage.local.get([STORAGE_KEYS.WORKSPACE, STORAGE_KEYS.BINDINGS, STORAGE_KEYS.HUB_META]),
    chrome.windows.getAll({ populate: true, windowTypes: ['normal'] }),
    resolveAnchorWinFn(),
    collectDisplays()
  ]);

  const workspace = stored?.[STORAGE_KEYS.WORKSPACE] || createDefaultWorkspace();
  const bindings = stored?.[STORAGE_KEYS.BINDINGS] || {};
  const hubMeta =
    stored?.[STORAGE_KEYS.HUB_META] && typeof stored[STORAGE_KEYS.HUB_META] === 'object'
      ? stored[STORAGE_KEYS.HUB_META]
      : { alias: '' };

  const liveTabIds = [];
  for (const win of liveWindows) {
    for (const tab of win.tabs || []) {
      liveTabIds.push(tab.id);
    }
  }

  const anchorWin = liveWindows.find((w) => w.id === anchorId) || liveWindows[0] || null;
  const activeWindowBounds = anchorWin
    ? {
        left: Math.round(anchorWin.left ?? 0),
        top: Math.round(anchorWin.top ?? 0),
        width: Math.max(200, Math.round(anchorWin.width ?? 640)),
        height: Math.max(150, Math.round(anchorWin.height ?? 520))
      }
    : null;

  return {
    profileUid: uid,
    workspace,
    bindings,
    hubMeta,
    liveTabIds,
    windowCount: liveWindows.length,
    activeWindowBounds,
    lastFocusedAt,
    displays
  };
}

function computeSnapshotDigest(snap) {
  return JSON.stringify({
    workspace: snap.workspace,
    bindings: snap.bindings,
    hubMeta: snap.hubMeta,
    liveTabIds: snap.liveTabIds,
    windowCount: snap.windowCount,
    displays: snap.displays
  });
}

async function syncLocalSnapshotDigest() {
  const snap = await collectProfileSnapshot().catch(() => null);
  if (snap) {
    lastSentStateHash = computeSnapshotDigest(snap);
  }
}

function sendWsJson(ws, payload) {
  if (!ws || ws.readyState !== WebSocket.OPEN) return false;
  try {
    ws.send(JSON.stringify(payload));
    return true;
  } catch {
    return false;
  }
}

async function reportProfileState(force = false) {
  if (!hubEnabled || !hubConnected || !activeWs || activeWs.readyState !== WebSocket.OPEN) return;
  const snap = await collectProfileSnapshot();
  const digest = computeSnapshotDigest(snap);
  if (!force && digest === lastSentStateHash) {
    return;
  }
  if (sendWsJson(activeWs, { type: 'report', ...snap })) {
    lastSentStateHash = digest;
  }
}

function scheduleReportProfileState() {
  if (!hubEnabled || !hubConnected) return;
  clearTimeout(reportTimer);
  reportTimer = setTimeout(() => {
    reportProfileState(false).catch(() => {});
  }, 220);
}

async function sendFocusUpdate() {
  if (!hubEnabled) return;
  if (!hubConnected || !activeWs || activeWs.readyState !== WebSocket.OPEN) {
    ensureHubConnected();
    return;
  }
  const anchorId = await resolveAnchorWinFn();
  if (anchorId == null) return;
  const anchorWin = await chrome.windows.get(anchorId).catch(() => null);
  if (!anchorWin || anchorWin.type !== 'normal') return;
  const bounds = {
    left: Math.round(anchorWin.left ?? 0),
    top: Math.round(anchorWin.top ?? 0),
    width: Math.max(200, Math.round(anchorWin.width ?? 640)),
    height: Math.max(150, Math.round(anchorWin.height ?? 520))
  };
  const focusKey = `${bounds.left},${bounds.top},${bounds.width},${bounds.height}`;
  if (focusKey === lastSentFocusKey) return;
  if (
    sendWsJson(activeWs, {
      type: 'focus',
      activeWindowBounds: bounds,
      lastFocusedAt
    })
  ) {
    lastSentFocusKey = focusKey;
  }
}

function disconnectStream(sendBye = true) {
  activeConnGen += 1;
  connectingGen = 0;
  clearTimeout(reconnectTimer);
  clearTimeout(reportTimer);
  clearTimeout(focusTimer);
  reconnectTimer = null;

  const ws = activeWs;
  activeWs = null;
  hubConnected = false;
  lastSentStateHash = '';
  lastSentFocusKey = '';

  if (ws) {
    if (sendBye && ws.readyState === WebSocket.OPEN) {
      sendWsJson(ws, { type: 'bye', reason: 'user-disconnect' });
    }
    try {
      ws.close(1000, 'disconnect');
    } catch {
      // Ignore already closed socket
    }
  }
  notifyPopupStatus();
}

function scheduleReconnect() {
  if (!hubEnabled) return;
  clearTimeout(reconnectTimer);
  const wait = reconnectDelayMs;
  reconnectDelayMs = Math.min(10000, Math.round(reconnectDelayMs * 1.6));
  reconnectTimer = setTimeout(() => {
    ensureHubConnected();
  }, wait);
}

async function handleHubCommand(msg, ws, gen) {
  if (!msg || !msg.commandId || !msg.commandType) return;
  const uid = await getOrCreateProfileUid();
  let ok = true;
  let data = null;
  let error = '';

  try {
    const payload = msg.payload || {};
    switch (msg.commandType) {
      case 'SAVE_PROFILE_STATE': {
        await runWorkspaceWrite(async () => {
          const stored = await chrome.storage.local.get([STORAGE_KEYS.WORKSPACE, STORAGE_KEYS.HUB_META]);
          const { updates } = applyProfileStatePatch({
            currentWorkspace: stored?.[STORAGE_KEYS.WORKSPACE],
            currentHubMeta: stored?.[STORAGE_KEYS.HUB_META],
            payload
          });
          if (Object.keys(updates).length > 0) {
            await chrome.storage.local.set(updates);
            await syncLocalSnapshotDigest();
          }
        });
        data = { ok: true };
        break;
      }
      case 'CAPTURE_DESKTOP_BOUNDS': {
        const [stored, windows] = await Promise.all([
          chrome.storage.local.get([STORAGE_KEYS.WORKSPACE, STORAGE_KEYS.BINDINGS]),
          chrome.windows.getAll({ populate: true, windowTypes: ['normal'] })
        ]);
        data = buildDesktopBoundsSnapshot({
          workspace: stored?.[STORAGE_KEYS.WORKSPACE] || createDefaultWorkspace(),
          bindings: stored?.[STORAGE_KEYS.BINDINGS] || {},
          windows
        });
        break;
      }
      case 'SAVE_WORKSPACE': {
        if (!payload.workspace) throw new Error('missing workspace');
        const normalized = validateAndNormalizeWorkspaceImport(payload.workspace);
        await runWorkspaceWrite(async () => {
          await chrome.storage.local.set({ [STORAGE_KEYS.WORKSPACE]: normalized });
          await syncLocalSnapshotDigest();
        });
        data = { ok: true };
        break;
      }
      case 'SAVE_HUB_META': {
        await runWorkspaceWrite(async () => {
          await chrome.storage.local.set({ [STORAGE_KEYS.HUB_META]: payload.hubMeta || {} });
          await syncLocalSnapshotDigest();
        });
        data = { ok: true };
        break;
      }
      case 'EXECUTE_BY_KEY': {
        data = await runSerializedWindowOp(async () => {
          const stored = await chrome.storage.local.get([STORAGE_KEYS.WORKSPACE, STORAGE_KEYS.BINDINGS]);
          // The layout command carries a planning snapshot, not a configuration change.
          const current = stored?.[STORAGE_KEYS.WORKSPACE] || createDefaultWorkspace();
          const wsObj = payload.workspace ? validateAndNormalizeWorkspaceImport(payload.workspace) : current;
          if (wsObj.activePresetId !== current.activePresetId) throw new Error('扩展当前方案已切换，请重新排版');
          const preset = wsObj.presets.find((p) => p.id === wsObj.activePresetId) || wsObj.presets[0];
          const anchorWindowId = await resolveAnchorWinFn();
          const res = await executeWorkspaceLayout({
            preset,
            bindings: stored?.[STORAGE_KEYS.BINDINGS] || {},
            anchorWindowId,
            options: { ...wsObj.options, ...(payload.options || {}) },
            rectByCarrierId: payload.rectByCarrierId || {},
            scopedCarrierIds: Array.isArray(payload.scopedCarrierIds) ? payload.scopedCarrierIds : null
          });
          if (!res?.ok) throw new Error(res?.error || '执行排版失败');
          await reportProfileState(true).catch(() => {});
          return res;
        });
        break;
      }
      case 'ALIGN_BY_KEY': {
        data = await runSerializedWindowOp(async () => {
          const stored = await chrome.storage.local.get([STORAGE_KEYS.WORKSPACE, STORAGE_KEYS.BINDINGS]);
          const wsObj = stored?.[STORAGE_KEYS.WORKSPACE] || createDefaultWorkspace();
          const preset = wsObj.presets.find((p) => p.id === wsObj.activePresetId) || wsObj.presets[0];
          const res = await alignBoundCarriersByKey({
            preset,
            bindings: stored?.[STORAGE_KEYS.BINDINGS] || {},
            options: { ...wsObj.options, ...(payload.options || {}) },
            rectByCarrierId: payload.rectByCarrierId || {}
          });
          if (!res?.ok) throw new Error(res?.error || '对齐失败');
          return res;
        });
        break;
      }
      case 'FOCUS_CARRIERS': {
        data = await runSerializedWindowOp(async () => {
          const stored = await chrome.storage.local.get([STORAGE_KEYS.WORKSPACE, STORAGE_KEYS.BINDINGS]);
          const wsObj = stored?.[STORAGE_KEYS.WORKSPACE] || createDefaultWorkspace();
          const preset = wsObj.presets.find((p) => p.id === wsObj.activePresetId) || wsObj.presets[0];
          return await focusCarriers({
            preset,
            bindings: stored?.[STORAGE_KEYS.BINDINGS] || {},
            carrierIds: payload.carrierIds || []
          });
        });
        break;
      }
      case 'FOCUS_PROFILE_WINDOW': {
        data = await runSerializedWindowOp(async () => {
          const winId = await resolveAnchorWinFn();
          if (winId == null) throw new Error('当前没有普通浏览器窗口');
          const win = await chrome.windows.get(winId);
          if (win.state === 'minimized') {
            await chrome.windows.update(winId, { state: 'normal' });
          }
          await chrome.windows.update(winId, { focused: true });
          return { ok: true };
        });
        break;
      }
      case 'MERGE_ALL': {
        data = await runSerializedWindowOp(async () => {
          const targetWindowId = await resolveAnchorWinFn();
          const res = await mergeAllWindows({ targetWindowId });
          if (!res?.ok) throw new Error(res?.error || '合并失败');
          await reportProfileState(true).catch(() => {});
          return res;
        });
        break;
      }
      case 'CAPTURE_CURRENT': {
        const anchorWindowId = await resolveAnchorWinFn();
        const captured = await captureWorkspace({ anchorWindowId }, async () => {
          await syncLocalSnapshotDigest();
          await reportProfileState(true).catch(() => {});
        });
        data = { workspace: captured.workspace, bindings: captured.bindings };
        break;
      }
      case 'NAVIGATE_SLOT': {
        data = await runSerializedWindowOp(async () => {
          const stored = await chrome.storage.local.get(STORAGE_KEYS.WORKSPACE);
          const wsObj = stored?.[STORAGE_KEYS.WORKSPACE] || createDefaultWorkspace();
          const res = await navigateBoundSlot({ ...payload, options: wsObj.options || {} });
          if (!res?.ok) throw new Error(res?.error || '跳转失败');
          await reportProfileState(true).catch(() => {});
          return res;
        });
        break;
      }
      case 'FOCUS_TAB': {
        data = await runSerializedWindowOp(async () => {
          const tabId = Number(payload.tabId);
          if (!tabId) throw new Error('missing tabId');
          const activateTab = payload.activateTab !== false;
          const tab = await chrome.tabs.get(tabId);
          const win = await chrome.windows.get(tab.windowId);
          if (win.state === 'minimized') {
            await chrome.windows.update(tab.windowId, { state: 'normal' });
          }
          if (activateTab) {
            await chrome.tabs.update(tab.id, { active: true });
          }
          await chrome.windows.update(tab.windowId, { focused: true });
          return { ok: true };
        });
        break;
      }
      case 'INSPECT_LAYOUT': {
        const [stored, liveWindows, anchorWindowId, displays] = await Promise.all([
          chrome.storage.local.get([STORAGE_KEYS.WORKSPACE, STORAGE_KEYS.BINDINGS]),
          chrome.windows.getAll({ populate: true, windowTypes: ['normal'] }),
          resolveAnchorWinFn(),
          collectDisplays()
        ]);
        const wsObj = stored?.[STORAGE_KEYS.WORKSPACE] || createDefaultWorkspace();
        data = buildLayoutInspectionSnapshot({
          workspace: wsObj,
          bindings: stored?.[STORAGE_KEYS.BINDINGS] || {},
          windows: liveWindows,
          displays,
          anchorWindowId,
          options: payload?.options || {}
        });
        break;
      }
      default:
        throw new Error(`未知指令: ${msg.commandType}`);
    }
  } catch (err) {
    ok = false;
    error = err?.message || String(err);
  }

  if (gen === activeConnGen && ws.readyState === WebSocket.OPEN) {
    sendWsJson(ws, {
      type: 'ack',
      commandId: msg.commandId,
      profileUid: uid,
      ok,
      data,
      error
    });
  }
}

async function connectHubWs() {
  if (!hubEnabled || activeWs || connectingGen !== 0) return;

  const gen = ++activeConnGen;
  connectingGen = gen;

  try {
    if (pairingRejected || pairingResetRequired) {
      if (connectingGen === gen) connectingGen = 0;
      return;
    }
    const profileUid = await getOrCreateProfileUid();
    if (gen !== activeConnGen || !hubEnabled) {
      if (connectingGen === gen) connectingGen = 0;
      return;
    }

    const ws = new WebSocket(HUB_WS_URL);
    let wsAuthenticated = false;
    let attemptedStoredToken = false;
    let pairRequested = false;
    let currentServerNonce = '';
    let expectedServerProof = '';

    const sendAuthResponse = async (token) => {
      if (!currentServerNonce || !token) return;
      const clientNonce = generateNonceHex(16);
      const authProof = await hmacSha256Hex(token, `ext-auth:${currentServerNonce}:${clientNonce}`);
      expectedServerProof = await hmacSha256Hex(token, `hub-auth:${currentServerNonce}:${clientNonce}`);
      if (gen !== activeConnGen || ws.readyState !== WebSocket.OPEN) return;
      sendWsJson(ws, { type: 'auth', profileUid, clientNonce, authProof });
    };

    const sendPairRequest = async () => {
      const alias = await getStoredProfileAlias();
      if (gen !== activeConnGen || ws.readyState !== WebSocket.OPEN) return;
      pairRequested = true;
      sendWsJson(ws, { type: 'pair_request', profileUid, alias });
    };

    ws.onopen = () => {
      if (gen !== activeConnGen || !hubEnabled) {
        try {
          ws.close(1000, 'superseded');
        } catch {
          // Ignore
        }
        return;
      }
      connectingGen = 0;
      activeWs = ws;
      lastSentFocusKey = '';
      clearTimeout(reconnectTimer);
    };

    ws.onmessage = async (ev) => {
      if (gen !== activeConnGen) return;
      let msg;
      try {
        msg = JSON.parse(String(ev.data || ''));
      } catch {
        return;
      }
      if (!msg || !msg.type) return;

      if (msg.type === 'ping') {
        sendWsJson(ws, { type: 'pong', ts: msg.ts || Date.now() });
        return;
      }

      if (!wsAuthenticated) {
        if (msg.type === 'auth_challenge') {
          currentServerNonce = typeof msg.serverNonce === 'string' ? msg.serverNonce.trim() : '';
          if (currentServerNonce.length < 16) {
            try { ws.close(4001, 'invalid challenge'); } catch {}
            return;
          }
          const storedToken = await loadAuthToken();
          if (storedToken) {
            attemptedStoredToken = true;
            await sendAuthResponse(storedToken);
          } else {
            attemptedStoredToken = false;
            await sendPairRequest();
          }
          return;
        }
        if (msg.type === 'auth_required') {
          const hasStoredToken = attemptedStoredToken || Boolean(await loadAuthToken());
          if (hasStoredToken) {
            pairingResetRequired = true;
            pairingPending = false;
            hubConnected = false;
            logBridge('auth_required', 'stored token rejected; waiting for explicit user re-pair');
            notifyPopupStatus();
            try { ws.close(4002, 're-pair confirmation required'); } catch {}
            return;
          }
          await sendPairRequest();
          return;
        }
        if (msg.type === 'pair_pending') {
          if (!pairRequested) return;
          pairingPending = true;
          hubConnected = false;
          notifyPopupStatus();
          return;
        }
        if (msg.type === 'pair_approved' && pairRequested && typeof msg.token === 'string' && msg.token.trim().length >= 32) {
          pairingPending = false;
          pairingRejected = false;
          pairingResetRequired = false;
          const newTok = msg.token.trim();
          await saveAuthToken(newTok);
          await sendAuthResponse(newTok);
          return;
        }
        if (msg.type === 'pair_rejected') {
          if (!pairRequested) {
            logBridge('pair_rejected ignored', 'unsolicited pair_rejected while not pairing');
            try { ws.close(4001, 'unsolicited pair_rejected'); } catch {}
            return;
          }
          pairingPending = false;
          pairingRejected = true;
          hubConnected = false;
          await clearAuthToken();
          notifyPopupStatus();
          try { ws.close(4003, 'pair rejected'); } catch {}
          return;
        }
        if (msg.type !== 'auth_ok' || !expectedServerProof || !constantTimeEqual(msg.serverProof, expectedServerProof)) {
          logBridge('auth rejected', 'server proof mismatch');
          try { ws.close(4001, 'auth failed'); } catch {}
          return;
        }
        wsAuthenticated = true;
        pairingPending = false;
        hubConnected = true;
        reconnectDelayMs = 1500;
        try {
          const snap = await collectProfileSnapshot();
          if (gen !== activeConnGen || ws.readyState !== WebSocket.OPEN) return;
          sendWsJson(ws, { type: 'hello', ...snap });
          lastSentStateHash = computeSnapshotDigest(snap);
          logBridge('connected', `gen=${gen} uid=${snap.profileUid} displays=${snap.displays.length}`);
        } catch {
          // Closed before hello
        }
        notifyPopupStatus();
        return;
      }
      if (msg.type === 'welcome') {
        notifyPopupStatus();
        return;
      }
      if (msg.type === 'command') {
        handleHubCommand(msg, ws, gen).catch(() => {});
      }
    };

    ws.onerror = () => {
      // Final state transition handled in onclose
    };

    ws.onclose = (ev) => {
      if (gen !== activeConnGen) return;
      logBridge('closed', `gen=${gen} code=${ev?.code ?? 0}`);
      if (activeWs === ws) {
        activeWs = null;
      }
      if (connectingGen === gen) {
        connectingGen = 0;
      }
      hubConnected = false;
      lastSentStateHash = '';
      lastSentFocusKey = '';
      notifyPopupStatus();
      if (hubEnabled && !pairingRejected && !pairingResetRequired) {
        scheduleReconnect();
      }
    };
  } catch (err) {
    if (gen === activeConnGen) {
      logBridge('connect error', err?.message || String(err));
      if (connectingGen === gen) connectingGen = 0;
      hubConnected = false;
      if (hubEnabled) {
        scheduleReconnect();
      }
    }
  }
}

async function ensureHubConnected() {
  const enabled = await loadHubEnabled();
  if (!enabled || activeWs || connectingGen !== 0) return;
  connectHubWs().catch(() => {});
}

export function notifyWindowFocused() {
  lastFocusedAt = Date.now();
  clearTimeout(focusTimer);
  focusTimer = setTimeout(() => {
    sendFocusUpdate().catch(() => {});
  }, 150);
}

export async function handleHubMessage(message) {
  switch (message?.type) {
    case 'GET_HUB_STATUS': {
      const enabled = await loadHubEnabled();
      const hubRunning = await probeHubHealth();
      if (enabled && hubRunning && !hubConnected && !pairingResetRequired) {
        ensureHubConnected();
      }
      return {
        ok: true,
        enabled,
        connected: enabled && hubConnected,
        pairingPending: enabled && pairingPending,
        pairingResetRequired: enabled && pairingResetRequired,
        hubRunning
      };
    }
    case 'SET_HUB_ENABLED': {
      hubEnabled = Boolean(message.enabled);
      await chrome.storage.local.set({ [STORAGE_KEYS.HUB_ENABLED]: hubEnabled });
      if (!hubEnabled) {
        pairingPending = false;
        disconnectStream(true);
      } else {
        pairingRejected = false;
        reconnectDelayMs = 1500;
        ensureHubConnected();
      }
      const hubRunning = await probeHubHealth();
      return {
        ok: true,
        enabled: hubEnabled,
        connected: hubEnabled && hubConnected,
        pairingPending: hubEnabled && pairingPending,
        pairingResetRequired: hubEnabled && pairingResetRequired,
        hubRunning
      };
    }
    case 'HUB_CONFIRM_REPAIR': {
      pairingResetRequired = false;
      pairingRejected = false;
      pairingPending = false;
      await clearAuthToken();
      disconnectStream(false);
      reconnectDelayMs = 1500;
      const enabled = await loadHubEnabled();
      const hubRunning = await probeHubHealth();
      if (enabled && hubRunning) {
        ensureHubConnected();
      }
      return {
        ok: true,
        enabled,
        connected: enabled && hubConnected,
        pairingPending: enabled && pairingPending,
        pairingResetRequired: false,
        hubRunning
      };
    }
    case 'HUB_OPEN_WINDOW':
      return await postHubJson('/api/actions/show-window', {}, 3000);
    default:
      return null;
  }
}

export function initHubBridge({ resolveLastActiveNormalWindowId }) {
  if (typeof resolveLastActiveNormalWindowId === 'function') {
    resolveAnchorWinFn = resolveLastActiveNormalWindowId;
  }

  chrome.storage.onChanged.addListener((changes, areaName) => {
    if (areaName !== 'local') return;
    if (
      changes[STORAGE_KEYS.WORKSPACE] ||
      changes[STORAGE_KEYS.HUB_META] ||
      changes[STORAGE_KEYS.BINDINGS]
    ) {
      scheduleReportProfileState();
    }
  });

  chrome.tabs.onRemoved.addListener(() => scheduleReportProfileState());
  chrome.windows.onRemoved.addListener(() => scheduleReportProfileState());
  if (chrome.system?.display?.onDisplayChanged) {
    chrome.system.display.onDisplayChanged.addListener(() => scheduleReportProfileState());
  }

  chrome.alarms.get(RECONNECT_ALARM, (existing) => {
    if (!existing) {
      chrome.alarms.create(RECONNECT_ALARM, { periodInMinutes: 0.5 });
    }
  });
  chrome.alarms.onAlarm.addListener((alarm) => {
    if (alarm?.name === RECONNECT_ALARM) {
      ensureHubConnected();
    }
  });

  chrome.runtime.onStartup.addListener(() => ensureHubConnected());
  chrome.runtime.onInstalled.addListener(() => ensureHubConnected());

  ensureHubConnected();
}
