import test from 'node:test';
import assert from 'node:assert/strict';
import {
  STORAGE_KEYS,
  findDisplayForBounds,
  computeAlignedPositions,
  computeGridPositions,
  planDefaultRule,
  normalizeUrl,
  normCompareUrl,
  parseUrlLines,
  isBlankNewTabUrl,
  expandBatchEntries,
  expandBatchEntriesDetailed,
  resolveBatchReplacementName,
  getEditableTemplates,
  isSlotUrlDirty,
  buildWorkspaceCarriers,
  createDefaultWorkspace,
  autoRebindSlotsByUrl,
  assignExistingHostWindows,
  resolveLayoutPlanSlots,
  resolveAlignOnlyParams,
  validateAndNormalizeWorkspaceImport
} from '../extension/core/layout-engine.js';

test('computeAlignedPositions tiles horizontally and wraps to anchor.left or screenLeft without border comp', () => {
  const workArea = { left: 0, top: 0, width: 1920, height: 1040 };
  const anchorBounds = { left: 100, top: 50, width: 600, height: 400 };

  const anchorWrap = computeAlignedPositions({
    anchorBounds,
    count: 4,
    workArea,
    gap: 0,
    winBorderComp: false,
    wrapMode: 'anchor'
  });

  assert.equal(anchorWrap.length, 4);
  assert.deepEqual(anchorWrap[0], { left: 100, top: 50, width: 600, height: 400, overflowed: false });
  assert.deepEqual(anchorWrap[1], { left: 700, top: 50, width: 600, height: 400, overflowed: false });
  assert.deepEqual(anchorWrap[2], { left: 1300, top: 50, width: 600, height: 400, overflowed: false });
  // 1900 + 600 > 1920 => wraps to anchor.left (100)
  assert.deepEqual(anchorWrap[3], { left: 100, top: 450, width: 600, height: 400, overflowed: false });

  const screenLeftWrap = computeAlignedPositions({
    anchorBounds,
    count: 4,
    workArea,
    gap: 0,
    winBorderComp: false,
    wrapMode: 'screenLeft'
  });

  assert.deepEqual(screenLeftWrap[3], { left: 0, top: 450, width: 600, height: 400, overflowed: false });
});

test('computeAlignedPositions applies Windows 14px X / 7px Y border compensation accurately', () => {
  const workArea = { left: 0, top: 0, width: 1920, height: 1040 };
  // 3 Windows windows of width 654 starting at -7 have stepX = 640 => -7, 633, 1273 (right edge 1927 <= 1920+7)
  const anchorBounds = { left: -7, top: 0, width: 654, height: 520 };

  const rects = computeAlignedPositions({
    anchorBounds,
    count: 4,
    workArea,
    gap: 0,
    winBorderComp: true,
    wrapMode: 'anchor'
  });

  assert.deepEqual(rects[0], { left: -7, top: 0, width: 654, height: 520, overflowed: false });
  assert.deepEqual(rects[1], { left: 633, top: 0, width: 654, height: 520, overflowed: false });
  assert.deepEqual(rects[2], { left: 1273, top: 0, width: 654, height: 520, overflowed: false });
  // Row 2 wraps and uses stepY = 520 - 7 = 513
  assert.deepEqual(rects[3], { left: -7, top: 513, width: 654, height: 520, overflowed: false });
});

test('computeAlignedPositions respects custom gap spacing', () => {
  const workArea = { left: 0, top: 0, width: 1920, height: 1040 };
  const anchorBounds = { left: 0, top: 0, width: 500, height: 400 };

  const rects = computeAlignedPositions({
    anchorBounds,
    count: 2,
    workArea,
    gap: 10,
    winBorderComp: false,
    wrapMode: 'anchor'
  });

  assert.deepEqual(rects[1], { left: 510, top: 0, width: 500, height: 400, overflowed: false });
});

test('computeAlignedPositions cascades gracefully when vertical space overflows', () => {
  const workArea = { left: 0, top: 0, width: 1200, height: 800 };
  const anchorBounds = { left: 0, top: 0, width: 600, height: 500 };

  // Row 1 fits 2 windows (0, 600). Window 3 would need top = 500 -> bottom 1000 > 800 => overflow cascade!
  const rects = computeAlignedPositions({
    anchorBounds,
    count: 4,
    workArea,
    gap: 0,
    winBorderComp: false,
    wrapMode: 'anchor'
  });

  assert.equal(rects[0].overflowed, false);
  assert.equal(rects[1].overflowed, false);
  assert.equal(rects[2].overflowed, true);
  assert.equal(rects[3].overflowed, true);
  assert.ok(rects[2].left + rects[2].width <= workArea.width);
  assert.ok(rects[2].top + rects[2].height <= workArea.height);
  assert.notEqual(rects[2].left, rects[3].left);
});

test('findDisplayForBounds selects matching monitor including negative-coordinate left monitor', () => {
  const displays = [
    {
      isPrimary: false,
      bounds: { left: -1920, top: 0, width: 1920, height: 1080 },
      workArea: { left: -1920, top: 0, width: 1920, height: 1040 }
    },
    {
      isPrimary: true,
      bounds: { left: 0, top: 0, width: 2560, height: 1440 },
      workArea: { left: 0, top: 0, width: 2560, height: 1400 }
    }
  ];

  const leftArea = findDisplayForBounds({ left: -1500, top: 100, width: 600, height: 500 }, displays);
  assert.deepEqual(leftArea, { left: -1920, top: 0, width: 1920, height: 1040 });

  const rightArea = findDisplayForBounds({ left: 100, top: 100, width: 600, height: 500 }, displays);
  assert.deepEqual(rightArea, { left: 0, top: 0, width: 2560, height: 1400 });
});

test('STORAGE_KEYS and createDefaultWorkspace expose consistent schema and template notes', () => {
  assert.equal(STORAGE_KEYS.WORKSPACE, 'tiler_workspace_v3');
  assert.equal(STORAGE_KEYS.BINDINGS, 'slot_bindings_v2');

  const ws = createDefaultWorkspace();
  assert.equal(ws.version, 3);
  assert.equal(ws.urlTemplates.length, 2);
  assert.equal(ws.urlTemplates[0].note, '');
  assert.equal(ws.urlTemplates[1].note, '');
});

test('normalizeUrl and parseUrlLines handle schemes, localhost, IPv4, blanks, and comments', () => {
  assert.equal(normalizeUrl(''), null);
  assert.equal(normalizeUrl('   # comment line'), null);
  assert.equal(normalizeUrl('https://example.com/path'), 'https://example.com/path');
  assert.equal(normalizeUrl('github.com/openai'), 'https://github.com/openai');
  assert.equal(normalizeUrl('localhost:3000/app'), 'http://localhost:3000/app');
  assert.equal(normalizeUrl('127.0.0.1:8080'), 'http://127.0.0.1:8080');
  assert.equal(normalizeUrl('about:blank'), 'about:blank');
  assert.equal(normalizeUrl('javascript:alert(1)'), null);
  assert.equal(normalizeUrl('javascript://%0aalert(1)'), null);
  assert.equal(normalizeUrl('vbscript:msgbox(1)'), null);
  assert.equal(normalizeUrl('data:text/html,<script>alert(1)</script>'), null);
  assert.equal(normalizeUrl('\x00javascript:alert(1)'), null);
  assert.equal(normalizeUrl('java\tscript:alert(1)'), null);
  assert.equal(normalizeUrl('blob:https://example.com/123'), null);
  assert.equal(normalizeUrl('filesystem:https://example.com/temporary/a'), null);
  assert.equal(normalizeUrl('chrome-extension://biinkenmgbklndlhpdmgjeohmjkljfmp/ui/sidepanel.html'), 'chrome-extension://biinkenmgbklndlhpdmgjeohmjkljfmp/ui/sidepanel.html');
  assert.equal(normalizeUrl('file:///C:/Users/demo/index.html'), 'file:///C:/Users/demo/index.html');
  assert.equal(normalizeUrl('file://localhost/Users/demo/index.html'), 'file://localhost/Users/demo/index.html');
  assert.equal(normalizeUrl('file://10.0.0.1/share/secret.txt'), null);
  assert.equal(normalizeUrl('file:////10.0.0.1/share/secret.txt'), null);
  assert.equal(normalizeUrl('file:///\\10.0.0.1\\share\\secret.txt'), null);
  assert.equal(normalizeUrl('file://localhost//10.0.0.1/share/secret.txt'), null);
  assert.equal(normalizeUrl('chrome://settings'), null);
  assert.equal(normalizeUrl('search-ms:query=test'), null);
  assert.equal(normalizeUrl('chrome://settings', { allowExtendedSchemes: true }), 'chrome://settings');
  assert.equal(normalizeUrl('chrome://restart', { allowExtendedSchemes: true }), null);
  assert.equal(normalizeUrl('chrome://crash', { allowExtendedSchemes: true }), null);

  const parsed = parseUrlLines('\n# header\ngithub.com\n  http://192.168.1.10 \n\n');
  assert.deepEqual(parsed, ['https://github.com', 'http://192.168.1.10']);
});

test('isBlankNewTabUrl strictly identifies blank and browser newtab pages without guessing websites', () => {
  assert.equal(isBlankNewTabUrl(''), true);
  assert.equal(isBlankNewTabUrl('about:blank'), true);
  assert.equal(isBlankNewTabUrl('chrome://newtab/'), true);
  assert.equal(isBlankNewTabUrl('chrome://new-tab-page/'), true);
  assert.equal(isBlankNewTabUrl('chrome-search://local-ntp/local-ntp.html'), true);
  assert.equal(isBlankNewTabUrl('edge://newtab'), true);

  assert.equal(isBlankNewTabUrl('https://www.google.com/'), false);
  assert.equal(isBlankNewTabUrl('https://www.bing.com/'), false);
  assert.equal(isBlankNewTabUrl('https://www.baidu.com/'), false);
  assert.equal(isBlankNewTabUrl('https://github.com/'), false);
});

test('resolveAlignOnlyParams handles followActive, unchecked anchor, and lockedBounds consistently', () => {
  const preset = {
    defaultRule: { name: '', anchor: { type: 'followActive' }, strategy: { type: 'tile', tile: { gap: 0, wrapMode: 'anchor' } } },
    carriers: [
      { id: 'g1', name: '未选组', selected: false, tabs: [{ id: 'gs1', name: '主窗口', url: 'https://main.com' }] },
      { id: 's1', name: '独立1', selected: true, tabs: [{ id: 's1', name: '独立1', url: 'https://a.com' }] },
      { id: 's2', name: '独立2', selected: true, tabs: [{ id: 's2', name: '独立2', url: 'https://b.com' }] }
    ]
  };
  const bindings = {
    gs1: { tabId: 1, lastAppliedUrl: 'https://main.com' },
    s1: { tabId: 2, lastAppliedUrl: 'https://a.com' },
    s2: { tabId: 3, lastAppliedUrl: 'https://b.com' }
  };
  const liveTabWindowMap = new Map([
    [1, 100],
    [2, 200],
    [3, 300]
  ]);

  // Anchor is external window 999 -> included as slot #0
  const externalRes = resolveAlignOnlyParams({
    preset,
    bindings,
    liveTabWindowMap,
    anchorWindowId: 999,
    orderPriority: 'groupsFirst'
  });
  assert.equal(externalRes.isLockedMode, false);
  assert.equal(externalRes.anchorBoundsOverride, null);
  assert.deepEqual(externalRes.selectedWindowIds, [200, 300]);
  assert.equal(externalRes.includeAnchorInLayout, true);

  // Anchor is unchecked group window 100 -> excluded from layout
  const uncheckedRes = resolveAlignOnlyParams({
    preset,
    bindings,
    liveTabWindowMap,
    anchorWindowId: 100,
    orderPriority: 'groupsFirst'
  });
  assert.equal(uncheckedRes.includeAnchorInLayout, false);
  assert.deepEqual(uncheckedRes.selectedWindowIds, [200, 300]);

  // lockedBounds mode -> supplies override and excludes external anchor
  const lockedRes = resolveAlignOnlyParams({
    preset: { ...preset, defaultRule: { name: '', anchor: { type: 'fixedRect', fixedRect: { left: 10, top: 20, width: 500, height: 400 } }, strategy: { type: 'tile', tile: { gap: 0, wrapMode: 'anchor' } } } },
    bindings,
    liveTabWindowMap,
    anchorWindowId: 999,
    orderPriority: 'groupsFirst'
  });
  assert.equal(lockedRes.isLockedMode, true);
  assert.deepEqual(lockedRes.anchorBoundsOverride, { left: 10, top: 20, width: 500, height: 400 });
  assert.equal(lockedRes.includeAnchorInLayout, false);
});

test('expandBatchEntries supports Messenger {id} template, prefix template, bare URLs, tab/comma names, and comments', () => {
  const messenger = expandBatchEntries(
    '\n# group list\n客户A\t1000112233\n客户B, 1000445566\n1000778899\nhttps://custom.example.com/chat\n',
    'https://www.messenger.com/t/{id}'
  );

  assert.deepEqual(messenger, [
    { name: '客户A', url: 'https://www.messenger.com/t/1000112233' },
    { name: '客户B', url: 'https://www.messenger.com/t/1000445566' },
    { name: '1000778899', url: 'https://www.messenger.com/t/1000778899' },
    { name: 'custom.example.com', url: 'https://custom.example.com/chat' }
  ]);

  const prefixOnly = expandBatchEntries('998877', 'www.messenger.com/t/');
  assert.deepEqual(prefixOnly, [
    { name: '998877', url: 'https://www.messenger.com/t/998877' }
  ]);

  const plainUrls = expandBatchEntries('github.com\nlocalhost:3000', '');
  assert.deepEqual(plainUrls, [
    { name: 'github.com', url: 'https://github.com' },
    { name: 'localhost', url: 'http://localhost:3000' }
  ]);
});

test('isSlotUrlDirty detects URL edits on bound slots accurately', () => {
  assert.equal(isSlotUrlDirty({ url: 'https://a.com' }, null), false);
  assert.equal(
    isSlotUrlDirty({ url: 'https://a.com/' }, { tabId: 10, lastAppliedUrl: 'https://a.com' }),
    false
  );
  assert.equal(
    isSlotUrlDirty({ url: 'https://b.com' }, { tabId: 10, lastAppliedUrl: 'https://a.com' }),
    true
  );
  assert.equal(
    isSlotUrlDirty({ url: '' }, { tabId: 10, lastAppliedUrl: 'https://a.com' }),
    false
  );
});

test('buildWorkspaceCarriers returns unified carriers in exact order and skips empty carriers', () => {
  const preset = {
    carriers: [
      { id: 'g1', name: '组1', selected: true, tabs: [{ id: 'gs1', name: '页1', url: 'https://b.com' }, { id: 'gs2', name: '页2', url: 'https://c.com' }] },
      { id: 'g2', name: '空组', selected: true, tabs: [] },
      { id: 's1', name: '独立1', selected: true, tabs: [{ id: 's1', name: '独立1', url: 'https://a.com' }] }
    ]
  };

  const carriers = buildWorkspaceCarriers(preset);
  assert.equal(carriers.length, 2);
  assert.equal(carriers[0].key, 'g1');
  assert.equal(carriers[0].kind, 'group');
  assert.equal(carriers[1].key, 's1');
  assert.equal(carriers[1].kind, 'independent');
});

test('validateAndNormalizeWorkspaceImport validates JSON and strips runtime fields while preserving ext', () => {
  const raw = JSON.stringify({
    version: 3,
    presets: [
      {
        id: 'p1',
        name: '跨境小组',
        carriers: [{ id: 'c1', name: '组1', selected: true, tabs: [{ id: 's1', name: '组1', url: 'https://example.com', tabId: 999 }], ext: { hub: { rank: '11' } } }]
      }
    ],
    activePresetId: 'p1'
  });

  const normalized = validateAndNormalizeWorkspaceImport(raw);
  assert.equal(normalized.version, 3);
  assert.equal(normalized.presets[0].carriers[0].tabs[0].tabId, undefined);
  assert.equal(normalized.presets[0].carriers[0].ext.hub.rank, '11');
  assert.equal(normalized.urlTemplates.length, 2);

  assert.throws(() => validateAndNormalizeWorkspaceImport('{bad json'), /JSON/);
  assert.throws(() => validateAndNormalizeWorkspaceImport({ presets: [] }), /presets/);
});

test('validateAndNormalizeWorkspaceImport rejects legacy and unversioned backups', () => {
  const presets = [{ id: 'p1', independentSlots: [{ id: 's1', url: 'https://example.com' }] }];
  assert.throws(() => validateAndNormalizeWorkspaceImport({ version: 2, presets }), /不支持导入 v2.*v3/);
  assert.throws(() => validateAndNormalizeWorkspaceImport({ version: 4, presets }), /不支持导入 v4.*v3/);
  assert.throws(() => validateAndNormalizeWorkspaceImport({ presets }), /缺少有效的版本号/);
});

test('resolveLayoutPlanSlots excludes unchecked groups even when they host the anchor window', () => {
  const carriers = [
    {
      key: 'grp-g1',
      kind: 'group',
      label: '未勾选组',
      selected: false,
      slots: [{ id: 'gs1', name: '页1', url: 'https://a.com' }]
    },
    {
      key: 'ind-s1',
      kind: 'independent',
      label: '独立1',
      selected: true,
      slots: [{ id: 's1', name: '独立1', url: 'https://b.com' }]
    }
  ];
  const bindings = {
    gs1: { tabId: 101, lastAppliedUrl: 'https://a.com' },
    s1: { tabId: 202, lastAppliedUrl: 'https://b.com' }
  };
  const liveTabWindowMap = new Map([
    [101, 5001],
    [202, 5002]
  ]);

  // 1) Unchecked group is NOT the anchor
  const resExternal = resolveLayoutPlanSlots({
    carriers,
    bindings,
    liveTabWindowMap,
    anchorWinInfo: { id: 9999, tabCount: 1, isBlank: false },
    reuseBlankAnchor: true
  });
  assert.equal(resExternal.keepExternalAnchor, true);
  assert.equal(resExternal.orderedCarriers.length, 1);
  assert.equal(resExternal.orderedCarriers[0].key, 'ind-s1');

  // 2) Unchecked group IS the anchor window -> must NOT become external slot #0
  const resUncheckedAnchor = resolveLayoutPlanSlots({
    carriers,
    bindings,
    liveTabWindowMap,
    anchorWinInfo: { id: 5001, tabCount: 2, isBlank: false },
    reuseBlankAnchor: true
  });
  assert.ok(resUncheckedAnchor.uncheckedAnchorCarrier);
  assert.equal(resUncheckedAnchor.keepExternalAnchor, false);
  assert.deepEqual(
    resUncheckedAnchor.orderedCarriers.map((c) => c.key),
    ['ind-s1']
  );

  // 3) Blank unmanaged anchor with reuseBlankAnchor=true reuses slot #0
  const resBlank = resolveLayoutPlanSlots({
    carriers,
    bindings,
    liveTabWindowMap,
    anchorWinInfo: { id: 8888, tabCount: 1, isBlank: true },
    reuseBlankAnchor: true
  });
  assert.equal(resBlank.canReuseBlankAnchor, true);
  assert.equal(resBlank.keepExternalAnchor, false);
});

test('autoRebindSlotsByUrl matches exact and non-root origin+path URLs and prioritizes anchor window', () => {
  const carriers = [
    {
      key: 'ind-s1',
      kind: 'independent',
      selected: true,
      slots: [{ id: 's1', url: 'https://www.messenger.com/t/10001' }]
    },
    {
      key: 'ind-s2',
      kind: 'independent',
      selected: true,
      slots: [{ id: 's2', url: 'https://github.com/openai' }]
    },
    {
      key: 'ind-s3',
      kind: 'independent',
      selected: true,
      slots: [{ id: 's3', url: 'https://example.com/?tab=2' }]
    }
  ];

  const liveTabs = [
    { id: 11, windowId: 100, url: 'https://www.messenger.com/t/10001?notif_t=1' },
    { id: 22, windowId: 200, url: 'https://www.messenger.com/t/10001' },
    { id: 33, windowId: 100, url: 'https://github.com/openai/' },
    { id: 44, windowId: 100, url: 'https://example.com/?tab=1' }
  ];

  const rebound = autoRebindSlotsByUrl({
    carriers,
    bindings: {},
    liveTabs,
    priorityWindowId: 200
  });

  // Priority window 200 matched for s1 via exact pass
  assert.equal(rebound.s1?.tabId, 22);
  // Trailing slash normalized exact match for s2
  assert.equal(rebound.s2?.tabId, 33);
  // Root pathname '/' with different query string must NOT collide
  assert.equal(rebound.s3, undefined);
});

test('resolveLayoutPlanSlots lockedBounds mode keeps order and ignores external anchor window', () => {
  const carriers = [
    {
      key: 'ind-1',
      kind: 'independent',
      selected: true,
      slots: [{ id: '1', url: 'https://a.com' }]
    },
    {
      key: 'ind-2',
      kind: 'independent',
      selected: true,
      slots: [{ id: '2', url: 'https://b.com' }]
    }
  ];

  const resLocked = resolveLayoutPlanSlots({
    carriers,
    bindings: { 2: { tabId: 20, lastAppliedUrl: 'https://b.com' } },
    liveTabWindowMap: new Map([[20, 500]]),
    anchorWinInfo: { id: 500, tabCount: 1, isBlank: false },
    reuseBlankAnchor: true,
    anchorMode: 'lockedBounds'
  });

  assert.equal(resLocked.keepExternalAnchor, false);
  assert.deepEqual(
    resLocked.orderedCarriers.map((c) => c.key),
    ['ind-1', 'ind-2']
  );

  const resBlank = resolveLayoutPlanSlots({
    carriers,
    bindings: {},
    liveTabWindowMap: new Map(),
    anchorWinInfo: { id: 900, tabCount: 1, isBlank: true },
    reuseBlankAnchor: true,
    anchorMode: 'lockedBounds'
  });
  assert.equal(resBlank.canReuseBlankAnchor, true);
  assert.equal(resBlank.keepExternalAnchor, false);
});

test('validateAndNormalizeWorkspaceImport preserves defaultRule and template notes', () => {
  const raw = {
    version: 3,
    presets: [
      {
        id: 'p-locked',
        name: '锁定方案',
        defaultRule: {
          name: '',
          anchor: { type: 'fixedRect', fixedRect: { left: -7, top: 0, width: 654, height: 520 } },
          strategy: { type: 'tile', tile: { gap: 0, wrapMode: 'anchor' } }
        },
        carriers: []
      }
    ],
    activePresetId: 'p-locked',
    urlTemplates: [
      { id: 'tpl-1', name: 'A', pattern: 'https://a.com/{id}', note: '账号1常用模板' }
    ]
  };
  const parsed = validateAndNormalizeWorkspaceImport(raw);
  assert.equal(parsed.presets[0].defaultRule.anchor.type, 'fixedRect');
  assert.deepEqual(parsed.presets[0].defaultRule.anchor.fixedRect, {
    left: -7,
    top: 0,
    width: 654,
    height: 520
  });
  assert.equal(parsed.urlTemplates[0].note, '账号1常用模板');
});

test('resolveLayoutPlanSlots respects lockedBounds and followActive rules for unchecked groups', () => {
  const carriersWithUncheckedGroup = [
    {
      key: 'grp-g1',
      kind: 'group',
      selected: false,
      slots: [{ id: 'gs1', url: 'https://main.com' }, { id: 'gs2', url: 'https://docs.com' }]
    },
    {
      key: 'ind-s1',
      kind: 'independent',
      selected: true,
      slots: [{ id: 's1', url: 'https://messenger.com/t/1' }]
    }
  ];

  // lockedBounds + 1 blank window + unbound unchecked group -> participating[0] leaves that window free
  const resLockedOne = resolveLayoutPlanSlots({
    carriers: carriersWithUncheckedGroup,
    bindings: {},
    liveTabWindowMap: new Map(),
    anchorWinInfo: { id: 1000, tabCount: 1, isBlank: true },
    reuseBlankAnchor: true,
    anchorMode: 'lockedBounds'
  });
  assert.equal(resLockedOne.canReuseBlankAnchor, false);
  assert.equal(resLockedOne.keepExternalAnchor, false);

  // followActive + blank active window -> dragged active window goes to participating[0]
  const resFollow = resolveLayoutPlanSlots({
    carriers: carriersWithUncheckedGroup,
    bindings: {},
    liveTabWindowMap: new Map(),
    anchorWinInfo: { id: 2000, tabCount: 1, isBlank: true },
    reuseBlankAnchor: true,
    anchorMode: 'followActive'
  });
  assert.equal(resFollow.canReuseBlankAnchor, true);
  assert.equal(resFollow.keepExternalAnchor, false);
});

test('assignExistingHostWindows appends unbound unchecked groups into unoccupied windows without overwriting', () => {
  const oneGroupNonPart = [
    { key: 'grp-g1', kind: 'group', selected: false, slots: [{ id: 'gs1' }] }
  ];
  const twoGroupsNonPart = [
    { key: 'grp-g1', kind: 'group', selected: false, slots: [{ id: 'gs1' }] },
    { key: 'grp-g2', kind: 'group', selected: false, slots: [{ id: 'gs2' }] }
  ];
  const participating = [
    { key: 'ind-s1', kind: 'independent', selected: true, slots: [{ id: 's1' }] },
    { key: 'ind-s2', kind: 'independent', selected: true, slots: [{ id: 's2' }] }
  ];

  // 1) lockedBounds + 1 initial window A (non-blank e.g. Google homepage)
  const l1NonBlank = assignExistingHostWindows({
    anchorMode: 'lockedBounds',
    anchorWinId: 100,
    liveWindowIds: [100],
    blankWindowIds: new Set(),
    occupiedWindowIds: new Set(),
    participating,
    nonParticipating: oneGroupNonPart
  });
  assert.deepEqual(l1NonBlank.get('grp-g1'), { windowId: 100, mode: 'append' });
  assert.equal(l1NonBlank.get('ind-s1'), undefined);

  // 2) lockedBounds + 1 initial window A (true blank) + NO unchecked group
  const l1BlankNoGroup = assignExistingHostWindows({
    anchorMode: 'lockedBounds',
    anchorWinId: 100,
    liveWindowIds: [100],
    blankWindowIds: new Set([100]),
    occupiedWindowIds: new Set(),
    participating,
    nonParticipating: []
  });
  assert.deepEqual(l1BlankNoGroup.get('ind-s1'), { windowId: 100, mode: 'replaceBlank' });

  // 3) followActive + 2 windows (initial non-blank A=100 + dragged blank active B=200)
  const f2BlankActive = assignExistingHostWindows({
    anchorMode: 'followActive',
    anchorWinId: 200,
    liveWindowIds: [100, 200],
    blankWindowIds: new Set([200]),
    occupiedWindowIds: new Set(),
    participating,
    nonParticipating: oneGroupNonPart
  });
  assert.deepEqual(f2BlankActive.get('ind-s1'), { windowId: 200, mode: 'replaceBlank' });
  assert.deepEqual(f2BlankActive.get('grp-g1'), { windowId: 100, mode: 'append' });

  // 4) followActive + 2 windows (initial non-blank A=100 + dragged non-blank active B=200 kept as external anchor)
  const f2NonBlankActive = assignExistingHostWindows({
    anchorMode: 'followActive',
    anchorWinId: 200,
    liveWindowIds: [100, 200],
    blankWindowIds: new Set(),
    occupiedWindowIds: new Set([200]),
    participating,
    nonParticipating: oneGroupNonPart
  });
  assert.deepEqual(f2NonBlankActive.get('grp-g1'), { windowId: 100, mode: 'append' });
  assert.equal(f2NonBlankActive.get('ind-s1'), undefined);

  // 5) followActive + 1 dragged blank window B=200 -> participating[0] takes B, unchecked group opens new window
  const f1Blank = assignExistingHostWindows({
    anchorMode: 'followActive',
    anchorWinId: 200,
    liveWindowIds: [200],
    blankWindowIds: new Set([200]),
    occupiedWindowIds: new Set(),
    participating,
    nonParticipating: oneGroupNonPart
  });
  assert.deepEqual(f1Blank.get('ind-s1'), { windowId: 200, mode: 'replaceBlank' });
  assert.equal(f1Blank.get('grp-g1'), undefined);

  // 6) 2 unbound unchecked groups + 1 initial window A=100 -> group 1 appends into A, group 2 opens new window
  const twoGroupsRes = assignExistingHostWindows({
    anchorMode: 'lockedBounds',
    anchorWinId: 100,
    liveWindowIds: [100],
    blankWindowIds: new Set(),
    occupiedWindowIds: new Set(),
    participating,
    nonParticipating: twoGroupsNonPart
  });
  assert.deepEqual(twoGroupsRes.get('grp-g1'), { windowId: 100, mode: 'append' });
  assert.equal(twoGroupsRes.get('grp-g2'), undefined);
});

test('normCompareUrl normalizes scheme/host case and default ports while preserving path/query case', () => {
  assert.equal(
    normCompareUrl('HTTPS://Example.COM:443/Path/Item/?a=Foo#Bar'),
    'https://example.com/Path/Item?a=Foo#Bar'
  );
  assert.notEqual(
    normCompareUrl('https://example.com/Path/CaseA'),
    normCompareUrl('https://example.com/path/casea')
  );
});

test('autoRebindSlotsByUrl separates distinct query params while ignoring tracking params', () => {
  const carriers = [
    {
      key: 'ind-a',
      kind: 'independent',
      selected: true,
      slots: [{ id: 'sa', url: 'https://app.example.com/board?project=A' }]
    },
    {
      key: 'ind-t',
      kind: 'independent',
      selected: true,
      slots: [{ id: 'st', url: 'https://www.messenger.com/t/10002' }]
    }
  ];

  const liveTabs = [
    { id: 101, windowId: 1, url: 'https://app.example.com/board?project=B' },
    { id: 102, windowId: 1, url: 'https://www.messenger.com/t/10002?utm_source=fb&fbclid=xyz' }
  ];

  const rebound = autoRebindSlotsByUrl({ carriers, bindings: {}, liveTabs });
  assert.equal(rebound.sa, undefined);
  assert.equal(rebound.st?.tabId, 102);
});

test('same-name display fingerprints prefer exact dimensions and use the saved index for ties', () => {
  const displays = [
    { name: 'Primary', isPrimary: true, workArea: { left: 0, top: 0, width: 1920, height: 1040 } },
    { name: 'Dell', workArea: { left: 1920, top: 0, width: 2560, height: 1400 } },
    { name: 'Dell', workArea: { left: 4480, top: 0, width: 2560, height: 1360 } }
  ];
  const display = { label: 'Dell (2560×1360)', width: 2560, height: 1360, fallbackIndex: 1 };
  const rule = {
    anchor: { type: 'monitorArea', monitorArea: { display, areaPreset: 'full' } },
    strategy: { type: 'grid', grid: { cols: 1, rows: 1 } }
  };
  const firstLeft = () => planDefaultRule({ rule, displays, count: 1, winBorderComp: false }).rects[0].left;
  assert.equal(firstLeft(), 4480);
  displays[1].workArea.height = 1360;
  display.fallbackIndex = 2;
  assert.equal(firstLeft(), 4480);
});

test('computeGridPositions enforces 200x150 cell minimum without overlapping columns on dense grids', () => {
  const rects = computeGridPositions({
    bounds: { left: 0, top: 0, width: 1920, height: 1040 },
    cols: 12,
    rows: 12,
    count: 24,
    gap: 0,
    winBorderComp: false
  });
  assert.equal(rects[0].width, 200);
  assert.equal(rects[0].height, 150);
  assert.ok(rects[1].left >= rects[0].left + rects[0].width, 'column 2 must not overlap column 1');
});

test('dense grid overflow uses physical capacity and cascades inside the display', () => {
  const bounds = { left: -1920, top: 48, width: 1920, height: 1040 };
  for (const [gap, cols, rows, winBorderComp] of [
    [0, 9, 6, false], [60, 7, 5, false], [-20, 10, 7, false], [0, 10, 7, true]
  ]) {
    const rects = computeGridPositions({ bounds, cols: 12, rows: 12, count: 144, gap, winBorderComp });
    const tol = winBorderComp ? 7 : 0;
    assert.equal(rects.length, 144);
    assert.equal(rects[cols].left, bounds.left - tol);
    assert.equal(rects[cols].top, bounds.top + 150 - tol + gap);
    assert.equal(rects[cols * rows].left, bounds.left - tol + 28);
    assert.equal(rects[cols * rows].top, bounds.top + 28);
    for (const [i, r] of rects.entries()) {
      assert.equal(r.overflowed, i >= cols * rows);
      assert.equal(r.width, 200);
      assert.equal(r.height, 150);
      assert.ok(r.left >= bounds.left - tol && r.top >= bounds.top);
      assert.ok(r.left + r.width <= bounds.left + bounds.width + tol);
      assert.ok(r.top + r.height <= bounds.top + bounds.height + tol);
    }
  }
});

test('planDefaultRule clamps completely off-screen followActive anchor bounds back into work area', () => {
  const displays = [
    {
      isPrimary: true,
      name: '\\\\.\\DISPLAY1',
      bounds: { left: 0, top: 0, width: 1920, height: 1080 },
      workArea: { left: 0, top: 0, width: 1920, height: 1040 }
    }
  ];
  const { rects } = planDefaultRule({
    rule: {
      name: '',
      anchor: { type: 'followActive' },
      strategy: { type: 'tile', tile: { gap: 0, wrapMode: 'anchor' } }
    },
    displays,
    activeBounds: { left: -32000, top: -32000, width: 640, height: 520 },
    count: 2,
    winBorderComp: false
  });
  assert.equal(rects[0].left, 0);
  assert.equal(rects[0].top, 0);
  assert.equal(rects[1].left, 640);
});

test('expandBatchEntriesDetailed tracks explicitName and splits Name,https://... without breaking URLs with commas', () => {
  const plain = expandBatchEntriesDetailed(
    '客户A,https://example.com/a,b\nhttps://example.com/x,y\n客户B\tgithub.com\n',
    ''
  );
  assert.deepEqual(plain, [
    { name: '客户A', url: 'https://example.com/a,b', explicitName: true },
    { name: 'example.com', url: 'https://example.com/x,y', explicitName: false },
    { name: '客户B', url: 'https://github.com', explicitName: true }
  ]);

  const withTpl = expandBatchEntriesDetailed(
    '1000112233\nhttps://direct.example.com/foo\n',
    'https://www.messenger.com/t/{id}'
  );
  assert.deepEqual(withTpl, [
    { name: '1000112233', url: 'https://www.messenger.com/t/1000112233', explicitName: false },
    { name: 'direct.example.com', url: 'https://direct.example.com/foo', explicitName: false }
  ]);
});

test('resolveBatchReplacementName updates auto-generated names and preserves custom names unless explicit', () => {
  const bareEntry = { name: 'example.org', url: 'https://example.org', explicitName: false };
  const explicitEntry = { name: '新客户', url: 'https://example.org', explicitName: true };

  // Auto / placeholder names follow the new entry
  assert.equal(resolveBatchReplacementName('', 'https://old.com', bareEntry), 'example.org');
  assert.equal(resolveBatchReplacementName('分页 1', 'https://old.com', bareEntry), 'example.org');
  assert.equal(resolveBatchReplacementName('窗口 2', 'https://old.com', bareEntry), 'example.org');
  assert.equal(resolveBatchReplacementName('github.com', 'https://github.com/a', bareEntry), 'example.org');
  assert.equal(
    resolveBatchReplacementName('1000112233', 'https://www.messenger.com/t/1000112233', bareEntry),
    'example.org'
  );

  // Custom names are preserved when pasting bare URLs/IDs, and overwritten when pasting two columns
  assert.equal(resolveBatchReplacementName('主号客服', 'https://old.com', bareEntry), '主号客服');
  assert.equal(resolveBatchReplacementName('主号客服', 'https://old.com', explicitEntry), '新客户');
});

test('getEditableTemplates filters legacy empty tpl-plain while keeping usable and newly created templates', () => {
  const filtered = getEditableTemplates([
    { id: 'tpl-plain', name: '纯网址（无模板）', pattern: '', note: '' },
    { id: 'tpl-messenger', name: 'Messenger 小组', pattern: 'https://www.messenger.com/t/{id}', note: '' },
    { id: 'tpl-new', name: '新模板', pattern: '', note: '' }
  ]);
  assert.deepEqual(filtered.map((t) => t.id), ['tpl-messenger', 'tpl-new']);

  // If legacy tpl-plain was edited by user to have a non-empty pattern, keep it editable
  const editedPlain = getEditableTemplates([
    { id: 'tpl-plain', name: '自定义', pattern: 'https://a.com/{id}', note: '' }
  ]);
  assert.deepEqual(editedPlain.map((t) => t.id), ['tpl-plain']);
});

test('normalizeUrl blocks multi-Chromium crash and quit internal URLs even with allowExtendedSchemes', () => {
  for (const dangerous of [
    'brave://crash',
    'vivaldi://quit',
    'opera://kill',
    'chrome://memory-exhaust',
    'edge://gpuhang',
    'about:inducebrowsercrashforrealz'
  ]) {
    assert.equal(normalizeUrl(dangerous, { allowExtendedSchemes: true }), null, `should block ${dangerous}`);
  }
  assert.equal(normalizeUrl('chrome://settings', { allowExtendedSchemes: true }), 'chrome://settings');
  assert.equal(normalizeUrl('chrome://settings', { allowExtendedSchemes: false }), null);
});

test('shared url-batch.js in extension and hub/frontend stay byte-for-byte identical', async () => {
  const { readFile } = await import('node:fs/promises');
  const extSrc = await readFile(new URL('../extension/core/url-batch.js', import.meta.url), 'utf8');
  const hubSrc = await readFile(new URL('../hub/frontend/url-batch.js', import.meta.url), 'utf8');
  assert.equal(hubSrc, extSrc);
});

test('validateAndNormalizeWorkspaceImport strips prototype-pollution keys from carrier.ext', () => {
  const protoInjected = validateAndNormalizeWorkspaceImport(
    '{"version":3,"activePresetId":"p1","presets":[{"id":"p1","name":"P","carriers":[{"id":"c1","name":"C","tabs":[{"id":"t1","name":"T","url":"https://example.com"}],"ext":{"__proto__":{"polluted":true},"constructor":{"bad":1},"prototype":{"bad":2},"hub":{"rank":"a0"}}}]}]}'
  );
  const ext = protoInjected.presets[0].carriers[0].ext;
  assert.equal(Object.hasOwn(ext, '__proto__'), false);
  assert.equal(Object.hasOwn(ext, 'constructor'), false);
  assert.equal(Object.hasOwn(ext, 'prototype'), false);
  assert.deepEqual(ext, { hub: { rank: 'a0' } });
});
