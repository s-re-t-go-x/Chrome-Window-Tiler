import test from 'node:test';
import assert from 'node:assert/strict';
import {
  STORAGE_KEYS,
  planDefaultRule,
  executeWorkspaceLayout,
  alignExistingWindows,
  alignBoundCarriersByKey,
  focusCarriers,
  captureCurrentWindowsIntoWorkspace,
  mergeAllWindows,
  navigateBoundSlot,
  runSerializedWindowOp
} from '../extension/core/layout-engine.js';

function createChromeMock({ windows = [], displays = null, storage = {} } = {}) {
  let nextWinId = 1000;
  let nextTabId = 5000;
  let lastFocusedWindowId = windows[0]?.id ?? null;

  const store = new Map(Object.entries(storage));
  const winList = windows.map((w) => {
    const winId = w.id ?? nextWinId++;
    const tabs = (w.tabs || []).map((t, idx) => ({
      id: t.id ?? nextTabId++,
      windowId: winId,
      index: idx,
      url: t.url ?? 'about:blank',
      pendingUrl: t.pendingUrl,
      pinned: Boolean(t.pinned),
      active: t.active ?? idx === 0,
      title: t.title ?? ''
    }));
    return {
      id: winId,
      type: w.type ?? 'normal',
      state: w.state ?? 'normal',
      left: w.left ?? 0,
      top: w.top ?? 0,
      width: w.width ?? 640,
      height: w.height ?? 520,
      focused: w.focused ?? false,
      tabs
    };
  });

  const displayList = displays || [
    {
      isPrimary: true,
      bounds: { left: 0, top: 0, width: 1920, height: 1080 },
      workArea: { left: 0, top: 0, width: 1920, height: 1040 }
    }
  ];

  const findWindow = (winId) => winList.find((w) => w.id === winId) || null;
  const findTabLocation = (tabId) => {
    for (const w of winList) {
      const idx = w.tabs.findIndex((t) => t.id === tabId);
      if (idx !== -1) return { win: w, idx, tab: w.tabs[idx] };
    }
    return null;
  };
  const reindexTabs = (w) => {
    w.tabs.forEach((t, i) => {
      t.windowId = w.id;
      t.index = i;
    });
  };
  const cloneWin = (w, populate = false) => ({
    id: w.id,
    type: w.type,
    state: w.state,
    left: w.left,
    top: w.top,
    width: w.width,
    height: w.height,
    focused: w.focused,
    ...(populate ? { tabs: w.tabs.map((t) => ({ ...t })) } : {})
  });

  const chromeMock = {
    windows: {
      WINDOW_ID_NONE: -1,
      async getAll({ populate = false, windowTypes } = {}) {
        return winList
          .filter((w) => !windowTypes || windowTypes.includes(w.type))
          .map((w) => cloneWin(w, populate));
      },
      async get(winId, { populate = false } = {}) {
        const w = findWindow(winId);
        if (!w) throw new Error(`Window ${winId} not found`);
        return cloneWin(w, populate);
      },
      async getLastFocused({ windowTypes } = {}) {
        const filtered = winList.filter((w) => !windowTypes || windowTypes.includes(w.type));
        const match = filtered.find((w) => w.id === lastFocusedWindowId) || filtered[0] || null;
        return match ? cloneWin(match, false) : null;
      },
      async create({ url, tabId, left = 0, top = 0, width = 640, height = 520, focused = true, type = 'normal' } = {}) {
        const winId = nextWinId++;
        const newWin = {
          id: winId,
          type,
          state: 'normal',
          left,
          top,
          width,
          height,
          focused: Boolean(focused),
          tabs: []
        };

        if (tabId != null) {
          const loc = findTabLocation(tabId);
          if (!loc) throw new Error(`Tab ${tabId} not found`);
          loc.win.tabs.splice(loc.idx, 1);
          if (loc.win.tabs.length === 0) {
            const wIdx = winList.indexOf(loc.win);
            if (wIdx !== -1) winList.splice(wIdx, 1);
          } else {
            reindexTabs(loc.win);
          }
          // Real Chrome unpins tabs when moved across windows
          loc.tab.pinned = false;
          newWin.tabs.push(loc.tab);
        } else {
          const urls = Array.isArray(url) ? url : [url || 'about:blank'];
          urls.forEach((u, idx) => {
            newWin.tabs.push({
              id: nextTabId++,
              windowId: winId,
              index: idx,
              url: u,
              pinned: false,
              active: idx === 0,
              title: ''
            });
          });
        }

        reindexTabs(newWin);
        winList.push(newWin);
        if (focused) lastFocusedWindowId = winId;
        return cloneWin(newWin, true);
      },
      async update(winId, props = {}) {
        const w = findWindow(winId);
        if (!w) throw new Error(`Window ${winId} not found`);
        if (props.state !== undefined) w.state = props.state;
        if (props.left !== undefined) w.left = props.left;
        if (props.top !== undefined) w.top = props.top;
        if (props.width !== undefined) w.width = props.width;
        if (props.height !== undefined) w.height = props.height;
        if (props.focused !== undefined) {
          w.focused = props.focused;
          if (props.focused) lastFocusedWindowId = winId;
        }
        return cloneWin(w, false);
      }
    },
    tabs: {
      async get(tabId) {
        const loc = findTabLocation(tabId);
        if (!loc) throw new Error(`Tab ${tabId} not found`);
        return { ...loc.tab };
      },
      async create({ windowId, url = 'about:blank', active = true } = {}) {
        const w = findWindow(windowId);
        if (!w) throw new Error(`Window ${windowId} not found`);
        const tab = {
          id: nextTabId++,
          windowId,
          index: w.tabs.length,
          url,
          pinned: false,
          active: Boolean(active),
          title: ''
        };
        w.tabs.push(tab);
        reindexTabs(w);
        return { ...tab };
      },
      async update(tabId, props = {}) {
        const loc = findTabLocation(tabId);
        if (!loc) throw new Error(`Tab ${tabId} not found`);
        Object.assign(loc.tab, props);
        return { ...loc.tab };
      },
      async move(tabId, { windowId } = {}) {
        const loc = findTabLocation(tabId);
        const target = findWindow(windowId);
        if (!loc || !target) throw new Error('Tab or target window not found');
        if (loc.win.id !== target.id) {
          loc.win.tabs.splice(loc.idx, 1);
          if (loc.win.tabs.length === 0) {
            const wIdx = winList.indexOf(loc.win);
            if (wIdx !== -1) winList.splice(wIdx, 1);
          } else {
            reindexTabs(loc.win);
          }
          // Real Chrome unpins tabs when moved across windows
          loc.tab.pinned = false;
          target.tabs.push(loc.tab);
          reindexTabs(target);
        }
        return { ...loc.tab };
      },
      async remove(tabId) {
        const loc = findTabLocation(tabId);
        if (!loc) return;
        loc.win.tabs.splice(loc.idx, 1);
        if (loc.win.tabs.length === 0) {
          const wIdx = winList.indexOf(loc.win);
          if (wIdx !== -1) winList.splice(wIdx, 1);
        } else {
          reindexTabs(loc.win);
        }
      }
    },
    system: {
      display: {
        async getInfo() {
          return displayList.map((d) => ({ ...d }));
        }
      }
    },
    storage: {
      local: {
        async get(keys) {
          if (keys == null) return Object.fromEntries(store.entries());
          const keyList = Array.isArray(keys) ? keys : [keys];
          const out = {};
          for (const k of keyList) {
            if (store.has(k)) out[k] = structuredClone(store.get(k));
          }
          return out;
        },
        async set(obj) {
          for (const [k, v] of Object.entries(obj)) {
            store.set(k, structuredClone(v));
          }
        }
      }
    }
  };

  return { chromeMock, winList, store };
}

test('executeWorkspaceLayout creates missing slots, reuses bound tabs, updates dirty URLs, and tiles cleanly', async () => {
  const { chromeMock, winList, store } = createChromeMock({
    windows: [
      {
        id: 10,
        left: 0,
        top: 0,
        width: 600,
        height: 400,
        tabs: [{ id: 101, url: 'https://old.example.com' }]
      }
    ]
  });
  globalThis.chrome = chromeMock;

  const preset = {
    id: 'p1',
    name: '测试方案',
    defaultRule: { name: '', anchor: { type: 'followActive' }, strategy: { type: 'tile', tile: { gap: 0, wrapMode: 'anchor' } } },
    carriers: [
      { id: 's1', name: 'A', selected: true, tabs: [{ id: 's1', name: 'A', url: 'https://new.example.com' }] },
      { id: 's2', name: 'B', selected: true, tabs: [{ id: 's2', name: 'B', url: 'https://b.example.com' }] }
    ]
  };

  const res = await executeWorkspaceLayout({
    preset,
    bindings: {
      s1: { tabId: 101, lastAppliedUrl: 'https://old.example.com' }
    },
    anchorWindowId: 10,
    options: { winBorderComp: false, gap: 0 }
  });

  assert.equal(res.ok, true);
  assert.equal(res.alignedCount, 2);
  assert.equal(winList.length, 2);
  assert.equal(winList[0].tabs[0].url, 'https://new.example.com');
  assert.equal(winList[1].left, 600);
  assert.equal(winList[1].top, 0);
  assert.equal(winList[1].tabs[0].url, 'https://b.example.com');

  const savedBindings = store.get(STORAGE_KEYS.BINDINGS);
  assert.equal(savedBindings.s1.tabId, 101);
  assert.equal(savedBindings.s1.lastAppliedUrl, 'https://new.example.com');
  assert.equal(savedBindings.s2.lastAppliedUrl, 'https://b.example.com');
});

test('executeWorkspaceLayout preserves pinned state when detaching or moving pinned tabs across windows', async () => {
  const { chromeMock, winList } = createChromeMock({
    windows: [
      {
        id: 10,
        left: 0,
        top: 0,
        width: 500,
        height: 400,
        tabs: [
          { id: 101, url: 'https://anchor.com', pinned: false },
          { id: 102, url: 'https://pinned-detach.com', pinned: true },
          { id: 103, url: 'https://pinned-move.com', pinned: true }
        ]
      },
      {
        id: 20,
        left: 500,
        top: 0,
        width: 500,
        height: 400,
        tabs: [{ id: 201, url: 'https://group-host.com', pinned: false }]
      }
    ]
  });
  globalThis.chrome = chromeMock;

  const preset = {
    id: 'p1',
    name: '固定页保留',
    defaultRule: { name: '', anchor: { type: 'followActive' }, strategy: { type: 'tile', tile: { gap: 0, wrapMode: 'anchor' } } },
    carriers: [
      { id: 's-anchor', name: '基准锚点', selected: true, tabs: [{ id: 's-anchor', name: '基准锚点', url: 'https://anchor.com' }] },
      { id: 's-detach', name: '独立固定', selected: true, tabs: [{ id: 's-detach', name: '独立固定', url: 'https://pinned-detach.com' }] },
      { id: 'g1', name: '工作组', selected: true, tabs: [{ id: 'gs1', name: '组宿主', url: 'https://group-host.com' }, { id: 'gs2', name: '移入固定', url: 'https://pinned-move.com' }] }
    ]
  };

  const res = await executeWorkspaceLayout({
    preset,
    bindings: {
      's-anchor': { tabId: 101, lastAppliedUrl: 'https://anchor.com' },
      's-detach': { tabId: 102, lastAppliedUrl: 'https://pinned-detach.com' },
      gs1: { tabId: 201, lastAppliedUrl: 'https://group-host.com' },
      gs2: { tabId: 103, lastAppliedUrl: 'https://pinned-move.com' }
    },
    anchorWindowId: 10,
    options: { winBorderComp: false, orderPriority: 'independentFirst' }
  });

  assert.equal(res.ok, true);
  const allTabs = winList.flatMap((w) => w.tabs);
  const detachedTab = allTabs.find((t) => t.id === 102);
  const movedTab = allTabs.find((t) => t.id === 103);
  assert.equal(detachedTab.pinned, true);
  assert.equal(movedTab.pinned, true);
  assert.equal(movedTab.windowId, 20);
  assert.notEqual(detachedTab.windowId, 10);
});

test('executeWorkspaceLayout appends unbound non-participating groups into unoccupied windows without tiling', async () => {
  const { chromeMock, winList } = createChromeMock({
    windows: [
      {
        id: 10,
        left: 900,
        top: 200,
        width: 500,
        height: 400,
        tabs: [{ id: 101, url: 'https://existing-home.com' }]
      }
    ]
  });
  globalThis.chrome = chromeMock;

  const preset = {
    id: 'p1',
    name: '锁定与未勾选组',
    defaultRule: { name: '', anchor: { type: 'fixedRect', fixedRect: { left: 0, top: 0, width: 500, height: 400 } }, strategy: { type: 'tile', tile: { gap: 0, wrapMode: 'anchor' } } },
    carriers: [
      { id: 'g1', name: '未选组', selected: false, tabs: [{ id: 'gs1', name: '附着页', url: 'https://attached.com' }, { id: 'gs1b', name: '附着页2', url: 'https://attached2.com' }] },
      { id: 's1', name: '独立1', selected: true, tabs: [{ id: 's1', name: '独立1', url: 'https://tile1.com' }] }
    ]
  };

  const res = await executeWorkspaceLayout({
    preset,
    bindings: {},
    anchorWindowId: 10,
    options: { winBorderComp: false }
  });

  assert.equal(res.ok, true);
  assert.equal(res.alignedCount, 1);
  assert.equal(res.openedUnselectedCount, 1);

  const hostWin = winList.find((w) => w.id === 10);
  assert.equal(hostWin.tabs.length, 3);
  assert.equal(hostWin.tabs[0].url, 'https://existing-home.com');
  assert.equal(hostWin.tabs[1].url, 'https://attached.com');
  assert.equal(hostWin.left, 900);

  const tiledWin = winList.find((w) => w.id !== 10);
  assert.equal(tiledWin.left, 0);
  assert.equal(tiledWin.top, 0);
  assert.equal(tiledWin.tabs[0].url, 'https://tile1.com');
});

test('executeWorkspaceLayout minimizes non-participating windows when minimizeUnselected is true', async () => {
  const { chromeMock, winList } = createChromeMock({
    windows: [
      { id: 10, left: 0, top: 0, width: 500, height: 400, tabs: [{ id: 101, url: 'https://a.com' }] },
      { id: 20, left: 500, top: 0, width: 500, height: 400, tabs: [{ id: 201, url: 'https://other.com' }] }
    ]
  });
  globalThis.chrome = chromeMock;

  const preset = {
    id: 'p1',
    name: '最小化其余窗',
    defaultRule: { name: '', anchor: { type: 'fixedRect', fixedRect: { left: 0, top: 0, width: 500, height: 400 } }, strategy: { type: 'tile', tile: { gap: 0, wrapMode: 'anchor' } } },
    carriers: [{ id: 's1', name: 'A', selected: true, tabs: [{ id: 's1', name: 'A', url: 'https://a.com' }] }]
  };

  const res = await executeWorkspaceLayout({
    preset,
    bindings: { s1: { tabId: 101, lastAppliedUrl: 'https://a.com' } },
    anchorWindowId: 10,
    options: { winBorderComp: false, minimizeUnselected: true }
  });

  assert.equal(res.ok, true);
  assert.equal(winList.find((w) => w.id === 10).state, 'normal');
  assert.equal(winList.find((w) => w.id === 20).state, 'minimized');
});

test('alignExistingWindows respects anchorBoundsOverride and includeAnchorInLayout=false', async () => {
  const { chromeMock, winList } = createChromeMock({
    windows: [
      { id: 10, left: 900, top: 300, width: 400, height: 300, tabs: [{ id: 101, url: 'https://anchor.com' }] },
      { id: 20, left: 100, top: 100, width: 400, height: 300, tabs: [{ id: 201, url: 'https://w1.com' }] },
      { id: 30, left: 200, top: 200, width: 400, height: 300, tabs: [{ id: 301, url: 'https://w2.com' }] }
    ]
  });
  globalThis.chrome = chromeMock;

  const res = await alignExistingWindows({
    anchorWindowId: 10,
    anchorBoundsOverride: { left: 0, top: 0, width: 500, height: 400 },
    windowIds: [20, 30],
    options: { winBorderComp: false, gap: 0 },
    includeAnchorInLayout: false,
    allowAllFallback: false
  });

  assert.equal(res.ok, true);
  assert.equal(res.alignedCount, 2);
  assert.equal(winList.find((w) => w.id === 10).left, 900);
  assert.equal(winList.find((w) => w.id === 20).left, 0);
  assert.equal(winList.find((w) => w.id === 30).left, 500);
});

test('mergeAllWindows merges tabs into target window and preserves pinned tabs', async () => {
  const { chromeMock, winList } = createChromeMock({
    windows: [
      { id: 10, tabs: [{ id: 101, url: 'https://target.com', pinned: false }] },
      {
        id: 20,
        tabs: [
          { id: 201, url: 'https://normal.com', pinned: false },
          { id: 202, url: 'https://pinned.com', pinned: true }
        ]
      }
    ]
  });
  globalThis.chrome = chromeMock;

  const res = await mergeAllWindows({ targetWindowId: 10 });
  assert.equal(res.ok, true);
  assert.equal(res.mergedTabCount, 2);
  assert.equal(winList.length, 1);
  assert.equal(winList[0].tabs.length, 3);
  assert.equal(winList[0].tabs.find((t) => t.id === 202).pinned, true);
});

test('navigateBoundSlot updates tab URL and persists updated binding', async () => {
  const { chromeMock, winList, store } = createChromeMock({
    windows: [{ id: 10, tabs: [{ id: 101, url: 'https://old.com' }] }],
    storage: {
      [STORAGE_KEYS.BINDINGS]: { s1: { tabId: 101, lastAppliedUrl: 'https://old.com' } }
    }
  });
  globalThis.chrome = chromeMock;

  const res = await navigateBoundSlot({
    slot: { id: 's1', url: 'example.com/updated' },
    binding: { tabId: 101, lastAppliedUrl: 'https://old.com' }
  });

  assert.equal(res.ok, true);
  assert.equal(res.url, 'https://example.com/updated');
  assert.equal(winList[0].tabs[0].url, 'https://example.com/updated');
  assert.equal(store.get(STORAGE_KEYS.BINDINGS).s1.lastAppliedUrl, 'https://example.com/updated');
});

test('executeWorkspaceLayout, alignBoundCarriersByKey, and focusCarriers work with rectByCarrierId across zones', async () => {
  const { chromeMock, winList } = createChromeMock({
    windows: [
      { id: 10, left: 20, top: 20, width: 400, height: 300, tabs: [{ id: 101, url: 'https://a.com' }] },
      { id: 20, left: 50, top: 50, width: 400, height: 300, tabs: [{ id: 201, url: 'https://unassigned.com' }] }
    ]
  });
  globalThis.chrome = chromeMock;

  const preset = {
    id: 'p1',
    name: '多区协调',
    defaultRule: { name: '', anchor: { type: 'followActive' }, strategy: { type: 'tile', tile: { gap: 0, wrapMode: 'anchor' } } },
    carriers: [
      { id: 's1', name: '区1窗', selected: true, tabs: [{ id: 's1', name: '区1窗', url: 'https://a.com' }] },
      { id: 's2', name: '区2窗', selected: true, tabs: [{ id: 's2', name: '区2窗', url: 'https://b.com' }] },
      { id: 's3', name: '未分区', selected: true, tabs: [{ id: 's3', name: '未分区', url: 'https://unassigned.com' }] }
    ]
  };

  const execRes = await executeWorkspaceLayout({
    preset,
    bindings: {
      s1: { tabId: 101, lastAppliedUrl: 'https://a.com' },
      s3: { tabId: 201, lastAppliedUrl: 'https://unassigned.com' }
    },
    anchorWindowId: 10,
    options: { winBorderComp: true, minimizeUnselected: true },
    rectByCarrierId: {
      's1': { left: -7, top: 0, width: 654, height: 527 },
      's2': { left: 1000, top: 100, width: 600, height: 500 }
    }
  });

  assert.equal(execRes.ok, true);
  assert.equal(execRes.alignedCount, 2);
  assert.equal(winList.find((w) => w.id === 10).left, -7);
  assert.equal(winList.find((w) => w.id === 20).state, 'minimized');
  const win2 = winList.find((w) => w.id !== 10 && w.id !== 20);
  assert.equal(win2.left, 1000);
  assert.equal(win2.top, 100);

  const alignRes = await alignBoundCarriersByKey({
    preset,
    bindings: execRes.bindings,
    options: { minimizeUnselected: false },
    rectByCarrierId: {
      's1': { left: 10, top: 10, width: 500, height: 400 },
      's2': { left: 520, top: 10, width: 500, height: 400 }
    }
  });
  assert.equal(alignRes.ok, true);
  assert.equal(alignRes.alignedCount, 2);
  assert.equal(winList.find((w) => w.id === 10).left, 10);
  assert.equal(win2.left, 520);

  const focusRes = await focusCarriers({
    preset,
    bindings: execRes.bindings,
    carrierIds: ['s2', 's1']
  });
  assert.equal(focusRes.ok, true);
  assert.equal(focusRes.focusedCount, 2);
  assert.equal(winList.find((w) => w.id === 10).focused, true);
});

test('captureCurrentWindowsIntoWorkspace captures 1-tab and multi-tab windows and prunes stale bindings', async () => {
  const { chromeMock } = createChromeMock({
    windows: [
      { id: 10, left: 0, top: 0, width: 640, height: 520, tabs: [{ id: 101, url: 'https://a.com', title: 'Page A' }] },
      {
        id: 20,
        left: 640,
        top: 0,
        width: 640,
        height: 520,
        tabs: [
          { id: 201, url: 'https://b.com', title: 'Page B' },
          { id: 202, url: 'https://c.com', title: 'Page C' }
        ]
      }
    ]
  });
  globalThis.chrome = chromeMock;

  const initialWs = {
    version: 3,
    activePresetId: 'p1',
    presets: [
      {
        id: 'p1',
        name: '默认方案',
        defaultRule: { name: '', anchor: { type: 'followActive' }, strategy: { type: 'tile', tile: { gap: 0, wrapMode: 'anchor' } } },
        carriers: [{ id: 'old-car', name: '旧', selected: true, tabs: [{ id: 'old-slot', name: '旧', url: 'https://old.com' }] }]
      }
    ],
    urlTemplates: [],
    options: {}
  };

  const captured = await captureCurrentWindowsIntoWorkspace({
    workspace: initialWs,
    bindings: { 'old-slot': { tabId: 999, lastAppliedUrl: 'https://old.com' } },
    anchorWindowId: 10
  });

  assert.equal(captured.independentCount, 1);
  assert.equal(captured.groupCount, 1);
  assert.equal(captured.bindings['old-slot'], undefined);
  assert.equal(captured.workspace.presets[0].carriers[0].tabs[0].url, 'https://a.com');
  assert.equal(captured.workspace.presets[0].carriers[1].tabs.length, 2);
});

test('executeWorkspaceLayout with scopedCarrierIds only arranges the target zone and leaves other zones untouched', async () => {
  const { chromeMock, winList } = createChromeMock({
    windows: [
      { id: 10, left: 0, top: 0, width: 400, height: 300, tabs: [{ id: 101, url: 'https://zone1.com' }] },
      { id: 20, left: 1200, top: 200, width: 500, height: 400, tabs: [{ id: 201, url: 'https://zone2.com' }] }
    ]
  });
  globalThis.chrome = chromeMock;

  const preset = {
    id: 'p1',
    name: '多区隔离',
    defaultRule: { name: '', anchor: { type: 'followActive' }, strategy: { type: 'tile', tile: { gap: 0, wrapMode: 'anchor' } } },
    carriers: [
      { id: 's1', name: '区1', selected: true, tabs: [{ id: 's1', name: '区1', url: 'https://zone1.com' }] },
      { id: 's2', name: '区2', selected: true, tabs: [{ id: 's2', name: '区2', url: 'https://zone2.com' }] },
      { id: 's3', name: '区2未开', selected: true, tabs: [{ id: 's3', name: '区2未开', url: 'https://zone2-new.com' }] }
    ]
  };

  const res = await executeWorkspaceLayout({
    preset,
    bindings: {
      s1: { tabId: 101, lastAppliedUrl: 'https://zone1.com' },
      s2: { tabId: 201, lastAppliedUrl: 'https://zone2.com' }
    },
    anchorWindowId: 10,
    options: { winBorderComp: false, minimizeUnselected: true },
    rectByCarrierId: {
      's1': { left: 100, top: 50, width: 640, height: 480 }
    },
    scopedCarrierIds: ['s1']
  });

  assert.equal(res.ok, true);
  assert.equal(res.alignedCount, 1);
  assert.equal(winList.length, 2);
  const w1 = winList.find((w) => w.id === 10);
  const w2 = winList.find((w) => w.id === 20);
  assert.equal(w1.left, 100);
  assert.equal(w1.width, 640);
  // Zone 2 window must neither move nor be minimized, and s3 must not be opened
  assert.equal(w2.left, 1200);
  assert.equal(w2.top, 200);
  assert.equal(w2.state, 'normal');
});

test('runSerializedWindowOp executes overlapping tasks strictly sequentially', async () => {
  const trace = [];
  const p1 = runSerializedWindowOp(async () => {
    trace.push('start-1');
    await new Promise((r) => setTimeout(r, 25));
    trace.push('end-1');
    return 1;
  });
  const p2 = runSerializedWindowOp(async () => {
    trace.push('start-2');
    await new Promise((r) => setTimeout(r, 5));
    trace.push('end-2');
    return 2;
  });

  const [r1, r2] = await Promise.all([p1, p2]);
  assert.equal(r1, 1);
  assert.equal(r2, 2);
  assert.deepEqual(trace, ['start-1', 'end-1', 'start-2', 'end-2']);
});

test('standalone default rule preview and execution agree on geometry', async (t) => {
  const displays = [
    { name: 'Primary', isPrimary: true, workArea: { left: 0, top: 0, width: 1920, height: 1040 } },
    { name: 'Side', bounds: { left: -1600, top: 30, width: 1600, height: 1000 },
      workArea: { left: -1600, top: 30, width: 1600, height: 960 } }
  ];
  const fixed = { type: 'fixedRect', fixedRect: { left: 120, top: 60, width: 814, height: 407 } };
  const rightHalf = { type: 'monitorArea', monitorArea: {
    display: { label: 'Side', width: 1600, height: 1000, fallbackIndex: 0 }, areaPreset: 'rightHalf'
  } };
  const grid = { type: 'grid', grid: { cols: 2, rows: 1 } };
  const cases = [
    ['fixed grid', fixed, grid, [[120, 60, 414, 407], [520, 60, 414, 407]]],
    ['secondary right-half grid', rightHalf, grid, [[-807, 30, 414, 967], [-407, 30, 414, 967]]],
    ['fixed stack', fixed, { type: 'stack' }, [[120, 60, 814, 407], [120, 60, 814, 407]]],
    ['fixed cascade', fixed, { type: 'cascade', cascade: { offsetX: 36, offsetY: 18 } },
      [[120, 60, 814, 407], [156, 78, 814, 407]]],
    ['secondary tile with row limit', rightHalf, { type: 'tile', tile: { width: 310, height: 200, maxPerRow: 1, gap: 8 } },
      [[-807, 30, 310, 200], [-807, 231, 310, 200]]]
  ];
  const geometry = (r) => [r.left, r.top, r.width, r.height];
  for (const [name, anchor, strategy, expected] of cases) {
    await t.test(name, async () => {
      const { chromeMock, winList } = createChromeMock({ displays });
      globalThis.chrome = chromeMock;
      const rule = { anchor, strategy };
      const preview = planDefaultRule({ rule, displays, count: 2 });
      assert.deepEqual(preview.rects.map(geometry), expected);
      const carriers = ['a', 'b'].map((id) => ({ id, selected: true, tabs: [{ id, url: `https://${id}.example/` }] }));
      const result = await executeWorkspaceLayout({ preset: { carriers, defaultRule: rule } });
      assert.equal(result.ok, true);
      assert.deepEqual(winList.map(geometry), expected);

      for (const win of winList) win.left = 999;
      const aligned = await alignExistingWindows({ windowIds: winList.map((w) => w.id), defaultRule: rule, includeAnchorInLayout: false });
      assert.equal(aligned.ok, true);
      assert.deepEqual(winList.map(geometry), expected);
    });
  }
});

test('standalone freeform reports that Hub is required before mutating windows', async () => {
  const { chromeMock, winList, store } = createChromeMock();
  globalThis.chrome = chromeMock;
  const defaultRule = { strategy: { type: 'freeform' } };
  const carriers = [{ id: 'a', selected: true, tabs: [{ id: 'a', url: 'https://a.example/' }] }];
  const preview = planDefaultRule({ rule: defaultRule, count: 1 });
  const result = await executeWorkspaceLayout({ preset: { carriers, defaultRule } });
  assert.match(preview.error, /Hub/);
  assert.deepEqual(result, { ok: false, error: preview.error });
  assert.deepEqual(winList, []);
  assert.equal(store.size, 0);
});

test('followActive grid resizes a participating anchor and preserves an external anchor', async () => {
  const active = { left: 50, top: 60, width: 800, height: 400 };
  const rule = { anchor: { type: 'followActive' }, strategy: { type: 'grid', grid: { cols: 2, rows: 1 } } };
  for (const external of [true, false]) {
    const { chromeMock, winList } = createChromeMock({ windows: [
      { id: 7, ...active, tabs: [{ id: 11, url: 'https://active.example/' }] }
    ] });
    globalThis.chrome = chromeMock;
    const url = external ? 'https://other.example/' : 'https://active.example/';
    const carriers = [{ id: 'c', selected: true, tabs: [{ id: 't', url }] }];
    const preview = planDefaultRule({ rule, activeBounds: active, count: external ? 2 : 1, winBorderComp: false, keepExternalAnchor: external });
    const result = await executeWorkspaceLayout({ preset: { defaultRule: rule, carriers }, anchorWindowId: 7, options: { winBorderComp: false } });
    assert.equal(result.ok, true);
    assert.equal(winList[0].width, external ? 800 : 400);
    assert.deepEqual(winList.map(({ left, top, width, height }) => ({ left, top, width, height })),
      preview.rects.map(({ overflowed, ...rect }) => rect));
  }
});

test('standalone monitor references preserve Hub labels and primary-first fallback indices', () => {
  const displays = [
    { name: '\\\\.\\DISPLAY2', workArea: { left: -1600, top: 0, width: 1600, height: 960 } },
    { name: 'Main', isPrimary: true, workArea: { left: 0, top: 0, width: 1920, height: 1040 } },
    { name: 'Wide', workArea: { left: 1920, top: -100, width: 2000, height: 900 } }
  ];
  for (const [ref, left] of [
    [{ fallbackIndex: 0 }, 0], [{ fallbackIndex: 1 }, -1600],
    [{ label: '显示器 2 (1600×960)', width: 1600, height: 960, fallbackIndex: 2 }, -1600],
    [{ label: 'Wide (2000×900)', fallbackIndex: 0 }, 1920]
  ]) {
    const rule = { anchor: { type: 'monitorArea', monitorArea: { display: ref } }, strategy: { type: 'stack' } };
    assert.equal(planDefaultRule({ rule, displays, count: 1 }).workArea.left, left);
  }
});

test('followActive restores only participating windows and withholds unknown restored geometry in preview', async () => {
  const active = { left: -7, top: 0, width: 1934, height: 1047 };
  const restored = { left: 20, top: 20, width: 640, height: 400 };
  const rule = { anchor: { type: 'followActive' }, strategy: { type: 'stack' } };
  const carrier = (id, selected) => ({ id, selected, tabs: [{ id, url: 'https://' + id + '.example/' }] });
  for (const state of ['minimized', 'maximized', 'fullscreen']) {
    const preview = planDefaultRule({ rule, activeBounds: { ...active, state }, count: 2, restoreActiveWindow: true });
    assert.deepEqual(preview.rects, []);
    assert.match(preview.error, /还原/);
  }
  for (const mode of ['participating', 'external', 'unchecked']) {
    const { chromeMock, winList } = createChromeMock({ windows: [
      { id: 7, ...active, state: 'maximized', tabs: [{ id: 11, url: 'https://active.example/' }] }
    ] });
    globalThis.chrome = chromeMock;
    const update = chromeMock.windows.update;
    chromeMock.windows.update = (id, props) => update(id, props.state === 'normal' ? { ...props, ...restored } : props);
    const carriers = [carrier('other', true)];
    if (mode !== 'external') carriers.unshift(carrier('active', mode === 'participating'));
    const res = await executeWorkspaceLayout({ preset: { defaultRule: rule, carriers }, anchorWindowId: 7 });
    assert.equal(res.ok, true);
    const expected = mode === 'participating' ? restored : active;
    assert.equal(winList[0].state, mode === 'participating' ? 'normal' : 'maximized');
    for (const win of winList) {
      const { left, top, width, height } = win;
      assert.deepEqual({ left, top, width, height }, expected);
    }
  }
});
