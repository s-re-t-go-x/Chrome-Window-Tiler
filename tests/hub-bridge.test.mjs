import test from 'node:test';
import assert from 'node:assert/strict';

import { STORAGE_KEYS, createDefaultWorkspace } from '../extension/core/layout-core.js';
import { applyProfileStatePatch, buildDesktopBoundsSnapshot, buildLayoutInspectionSnapshot } from '../extension/bridge/hub-bridge-core.js';

function makeSampleWorkspace() {
  const ws = createDefaultWorkspace();
  ws.presets[0].defaultRule = {
    name: '',
    anchor: { type: 'fixedRect', fixedRect: { left: 10, top: 20, width: 640, height: 500 } },
    strategy: { type: 'tile', tile: { gap: 0, wrapMode: 'anchor' } }
  };
  ws.presets[0].carriers = [
    {
      id: 'c1',
      name: 'Slot 1',
      selected: true,
      tabs: [{ id: 's1', name: 'Slot 1', url: 'https://a.com' }],
      ext: {
        hub: {
          rule: { name: 'Old', anchor: { type: 'monitorArea', monitorArea: { display: { fallbackIndex: 0 }, areaPreset: 'full' } }, strategy: { type: 'grid', grid: { cols: 3, rows: 2, gap: 0 } } },
          rank: '11'
        }
      }
    },
    {
      id: 'c2',
      name: 'Slot 2',
      selected: true,
      tabs: [{ id: 's2', name: 'Slot 2', url: 'https://b.com' }],
      ext: {
        hub: {
          rule: { name: 'Keep', anchor: { type: 'monitorArea', monitorArea: { display: { fallbackIndex: 0 }, areaPreset: 'full' } }, strategy: { type: 'stack' } },
          rank: '12'
        }
      }
    },
    {
      id: 'g1',
      name: 'Group 1',
      selected: true,
      tabs: [{ id: 'gs1', name: 'Tab 1', url: 'https://c.com' }]
    }
  ];
  ws.presets.push({
    id: 'preset-other',
    name: 'Other',
    defaultRule: { name: '', anchor: { type: 'followActive' }, strategy: { type: 'tile', tile: { gap: 0, wrapMode: 'anchor' } } },
    carriers: [{ id: 'oc1', name: 'Other', selected: true, tabs: [{ id: 'os1', name: 'Other', url: 'https://other.com' }] }]
  });
  return ws;
}

test('applyProfileStatePatch enforces expectedActivePresetId and writes carrier.ext.hub atomically', () => {
  const ws = makeSampleWorkspace();
  const meta = { alias: '最新备注' };

  assert.throws(
    () =>
      applyProfileStatePatch({
        currentWorkspace: ws,
        currentHubMeta: meta,
        payload: {
          expectedActivePresetId: 'preset-other',
          hubMetaPatch: { c1: { rank: '15' } }
        }
      }),
    /方案已切换/
  );

  const newRule = {
    name: '新规则',
    anchor: { type: 'monitorArea', monitorArea: { display: { fallbackIndex: 0 }, areaPreset: 'full' } },
    strategy: { type: 'freeform' }
  };
  const { updates } = applyProfileStatePatch({
    currentWorkspace: ws,
    currentHubMeta: meta,
    payload: {
      expectedActivePresetId: 'preset-default',
      selectionPatch: { c1: false, g1: false },
      hubMetaPatch: { c1: { rule: newRule, rank: '13', freeformRect: { left: 10, top: 20, width: 400, height: 300 } } }
    }
  });

  const nextWs = updates[STORAGE_KEYS.WORKSPACE];
  assert.ok(nextWs, 'expected single atomic workspace update');
  assert.equal(updates[STORAGE_KEYS.HUB_META], undefined, 'no dual-write to hubMeta when alias unchanged');

  assert.equal(nextWs.presets[0].carriers[0].selected, false);
  assert.equal(nextWs.presets[0].carriers[0].tabs[0].url, 'https://a.com');
  assert.equal(nextWs.presets[0].carriers[0].ext.hub.rank, '13');
  assert.equal(nextWs.presets[0].carriers[0].ext.hub.freeformRect.width, 400);
  assert.equal(nextWs.presets[0].carriers[1].selected, true);
  assert.equal(nextWs.presets[0].carriers[1].ext.hub.rule.name, 'Keep');
  assert.equal(nextWs.presets[0].carriers[2].selected, false);
  assert.equal(nextWs.presets[1].carriers[0].tabs[0].url, 'https://other.com');

  // Empty hubMetaPatch clears carrier.ext.hub cleanly (ResetUnitRuleToDefault)
  const { updates: clearedUpdates } = applyProfileStatePatch({
    currentWorkspace: nextWs,
    currentHubMeta: meta,
    payload: { expectedActivePresetId: 'preset-default', hubMetaPatch: { c1: {} } }
  });
  assert.equal(clearedUpdates[STORAGE_KEYS.WORKSPACE].presets[0].carriers[0].ext, undefined);
});

test('buildDesktopBoundsSnapshot returns raw rounded bounds, windowState, and unboundWindowCount', () => {
  const ws = makeSampleWorkspace();
  const bindings = {
    s1: { tabId: 11, lastAppliedUrl: 'https://a.com' },
    gs1: { tabId: 22, lastAppliedUrl: 'https://c.com' },
    s2: { tabId: 99, lastAppliedUrl: 'https://b.com' }
  };
  const windows = [
    { id: 101, type: 'normal', state: 'normal', left: -7.4, top: 0.2, width: 653.8, height: 520.1, tabs: [{ id: 11 }] },
    { id: 102, type: 'normal', state: 'maximized', left: -8, top: -8, width: 1936, height: 1056, tabs: [{ id: 22 }] },
    { id: 103, type: 'normal', state: 'normal', left: 10, top: 10, width: 120, height: 90, tabs: [{ id: 99 }] },
    { id: 104, type: 'normal', state: 'minimized', left: 0, top: 0, width: 500, height: 400, tabs: [{ id: 100 }] }
  ];

  const snap = buildDesktopBoundsSnapshot({ workspace: ws, bindings, windows });
  assert.equal(snap.activePresetId, 'preset-default');
  assert.equal(snap.carriers.length, 3);
  assert.deepEqual(snap.carriers[0], {
    carrierId: 'c1',
    selected: true,
    bound: true,
    windowState: 'normal',
    windowId: 101,
    bounds: { left: -7, top: 0, width: 654, height: 520 }
  });
  assert.deepEqual(snap.carriers[1].bounds, { left: 10, top: 10, width: 120, height: 90 });
  assert.equal(snap.carriers[2].carrierId, 'g1');
  assert.equal(snap.carriers[2].windowState, 'maximized');
  assert.equal(snap.unboundWindowCount, 0);

  delete bindings.s2;
  const snap2 = buildDesktopBoundsSnapshot({ workspace: ws, bindings, windows });
  assert.equal(snap2.carriers[1].bound, false);
  assert.equal(snap2.carriers[1].windowState, '');
  assert.equal(snap2.unboundWindowCount, 1);
});

test('buildLayoutInspectionSnapshot returns local plan, live bounds, and strictly excludes all URLs', () => {
  const ws = {
    version: 3,
    activePresetId: 'p1',
    presets: [
      {
        id: 'p1',
        name: '默认方案',
        defaultRule: {
          anchor: { type: 'monitorArea', monitorArea: { display: { index: 0 }, areaPreset: 'full' } },
          strategy: { type: 'grid', grid: { cols: 2, rows: 1, gap: 0 } }
        },
        carriers: [
          {
            id: 'c1',
            name: '账号窗1',
            selected: true,
            tabs: [{ id: 's1', url: 'https://private.example.com/secret?token=ABC123' }]
          },
          {
            id: 'c2',
            name: '账号窗2',
            selected: true,
            tabs: [{ id: 's2', url: 'https://private.example.com/other?sid=XYZ789' }]
          }
        ]
      }
    ],
    options: { winBorderComp: true }
  };

  const snap = buildLayoutInspectionSnapshot({
    workspace: ws,
    bindings: { s1: { tabId: 11 }, s2: { tabId: 22 } },
    windows: [
      { id: 101, type: 'normal', state: 'normal', focused: true, left: -7, top: 0, width: 974, height: 1047, tabs: [{ id: 11, url: 'https://private.example.com/secret?token=ABC123' }] },
      { id: 102, type: 'normal', state: 'normal', focused: false, left: 960, top: 20, width: 900, height: 900, tabs: [{ id: 22, url: 'https://private.example.com/other?sid=XYZ789' }] },
      { id: 199, type: 'normal', state: 'normal', focused: false, left: 100, top: 100, width: 600, height: 500, tabs: [{ id: 99, url: 'https://untracked.example.com/' }] }
    ],
    displays: [
      { id: 1, label: '主屏', primary: true, bounds: { left: 0, top: 0, width: 1920, height: 1080 }, workArea: { left: 0, top: 0, width: 1920, height: 1040 } }
    ],
    anchorWindowId: 101
  });

  const serialized = JSON.stringify(snap);
  assert.equal(serialized.includes('private.example.com'), false);
  assert.equal(serialized.includes('ABC123'), false);
  assert.equal(serialized.includes('untracked.example.com'), false);
  assert.equal(snap.carriers.length, 2);
  assert.deepEqual(snap.carriers[0].localPlanRect, { left: -7, top: 0, width: 974, height: 1047 });
  assert.deepEqual(snap.carriers[1].localPlanRect, { left: 953, top: 0, width: 974, height: 1047 });
  assert.equal(snap.liveWindows.length, 3);
  assert.deepEqual(snap.liveWindows[2].boundCarrierIds, []);
});

test('hub-bridge refuses silent re-pairing on auth_required or unsolicited pair_approved until user confirms', async () => {
  const store = {
    [STORAGE_KEYS.HUB_ENABLED]: true,
    [STORAGE_KEYS.HUB_PROFILE_UID]: 'prof-paired-1',
    [STORAGE_KEYS.HUB_AUTH_TOKEN]: 'a'.repeat(64)
  };
  const sentMessages = [];
  const sockets = [];

  class FakeWebSocket {
    static OPEN = 1;
    static CLOSED = 3;
    constructor(url) {
      this.url = url;
      this.readyState = FakeWebSocket.OPEN;
      this.sent = [];
      this.closed = false;
      sockets.push(this);
      queueMicrotask(() => this.onopen?.());
    }
    send(raw) {
      this.sent.push(JSON.parse(raw));
    }
    close(code, reason) {
      if (this.closed) return;
      this.closed = true;
      this.readyState = FakeWebSocket.CLOSED;
      this.onclose?.({ code, reason });
    }
  }

  const prevChrome = globalThis.chrome;
  const prevWS = globalThis.WebSocket;
  const prevFetch = globalThis.fetch;

  globalThis.WebSocket = FakeWebSocket;
  globalThis.fetch = async () => ({ ok: true, json: async () => ({ ok: true }) });
  globalThis.chrome = {
    storage: {
      local: {
        async get(keys) {
          if (typeof keys === 'string') return { [keys]: store[keys] };
          if (Array.isArray(keys)) {
            const out = {};
            for (const k of keys) out[k] = store[k];
            return out;
          }
          return { ...store };
        },
        async set(obj) {
          Object.assign(store, obj);
        },
        async remove(key) {
          delete store[key];
        }
      },
      onChanged: { addListener() {} }
    },
    runtime: {
      async sendMessage(msg) {
        sentMessages.push(msg);
      },
      onStartup: { addListener() {} },
      onInstalled: { addListener() {} }
    },
    tabs: { onRemoved: { addListener() {} } },
    windows: { onRemoved: { addListener() {} } },
    alarms: { get(_n, cb) { cb(null); }, create() {}, onAlarm: { addListener() {} } },
    system: { display: { onDisplayChanged: { addListener() {} } } }
  };

  try {
    const mod = await import(`../extension/bridge/hub-bridge.js?sec02=${Date.now()}`);
    mod.initHubBridge({ resolveLastActiveNormalWindowId: async () => null });
    await new Promise((r) => setTimeout(r, 20));
    assert.equal(sockets.length, 1);
    const ws1 = sockets[0];

    // Rogue server sends auth_challenge -> paired client sends auth (not pair_request)
    await ws1.onmessage({ data: JSON.stringify({ type: 'auth_challenge', serverNonce: '1'.repeat(32) }) });
    assert.equal(ws1.sent.length, 1);
    assert.equal(ws1.sent[0].type, 'auth');

    // Rogue server sends unsolicited pair_approved -> must be ignored (no token overwrite)
    await ws1.onmessage({ data: JSON.stringify({ type: 'pair_approved', token: 'e'.repeat(64) }) });
    assert.equal(store[STORAGE_KEYS.HUB_AUTH_TOKEN], 'a'.repeat(64));

    // Rogue server sends unsolicited pair_rejected -> must NOT wipe stored token
    await ws1.onmessage({ data: JSON.stringify({ type: 'pair_rejected' }) });
    assert.equal(store[STORAGE_KEYS.HUB_AUTH_TOKEN], 'a'.repeat(64));
    assert.equal(ws1.closed, true);
    ws1.closed = false;

    // Rogue server sends auth_required -> must NOT clear token or send pair_request; must require user confirmation
    await ws1.onmessage({ data: JSON.stringify({ type: 'auth_required', reason: 'invalid_token' }) });
    assert.equal(store[STORAGE_KEYS.HUB_AUTH_TOKEN], 'a'.repeat(64));
    assert.equal(ws1.sent.some((m) => m.type === 'pair_request'), false);
    assert.equal(ws1.closed, true);

    const statusBefore = await mod.handleHubMessage({ type: 'GET_HUB_STATUS' });
    assert.equal(statusBefore.pairingResetRequired, true);
    assert.equal(sockets.length, 1, 'must not auto-reconnect while awaiting explicit re-pair');

    // User clicks "重新配对" -> clears old token, opens new WS, and sends pair_request
    const repairRes = await mod.handleHubMessage({ type: 'HUB_CONFIRM_REPAIR' });
    assert.equal(repairRes.pairingResetRequired, false);
    assert.equal(store[STORAGE_KEYS.HUB_AUTH_TOKEN], undefined);
    await new Promise((r) => setTimeout(r, 20));
    assert.equal(sockets.length, 2);
    const ws2 = sockets[1];
    await ws2.onmessage({ data: JSON.stringify({ type: 'auth_challenge', serverNonce: '2'.repeat(32) }) });
    assert.equal(ws2.sent[0].type, 'pair_request');
  } finally {
    globalThis.chrome = prevChrome;
    globalThis.WebSocket = prevWS;
    globalThis.fetch = prevFetch;
  }
});
