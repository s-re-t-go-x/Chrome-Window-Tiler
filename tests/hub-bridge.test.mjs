import test from 'node:test';
import assert from 'node:assert/strict';

import { STORAGE_KEYS, createDefaultWorkspace } from '../extension/layout-core.js';
import { applyProfileStatePatch, buildDesktopBoundsSnapshot } from '../extension/hub-bridge-core.js';

function makeSampleWorkspace() {
  const ws = createDefaultWorkspace();
  ws.presets[0].anchorMode = 'lockedBounds';
  ws.presets[0].lockedAnchorBounds = { left: 10, top: 20, width: 640, height: 500 };
  ws.presets[0].independentSlots = [
    { id: 's1', name: 'Slot 1', url: 'https://a.com', selected: true },
    { id: 's2', name: 'Slot 2', url: 'https://b.com', selected: true }
  ];
  ws.presets[0].groups = [
    {
      id: 'g1',
      name: 'Group 1',
      selected: true,
      slots: [{ id: 'gs1', name: 'Tab 1', url: 'https://c.com' }]
    }
  ];
  ws.presets.push({
    id: 'preset-other',
    name: 'Other',
    anchorMode: 'followActive',
    lockedAnchorBounds: null,
    independentSlots: [{ id: 'os1', name: 'Other', url: 'https://other.com', selected: true }],
    groups: []
  });
  return ws;
}

test('applyProfileStatePatch enforces expectedActivePresetId and preserves unrelated fields', () => {
  const ws = makeSampleWorkspace();
  const meta = {
    alias: '最新备注',
    placements: {
      'ind-s1': { zone: { name: 'Old', anchor: { type: 'monitorArea', displayIndex: 0, areaPreset: 'full' }, strategy: { type: 'grid', cols: 3, rows: 2, gap: 0 } }, zoneOrder: 0 },
      'ind-s2': { zone: { name: 'Keep', anchor: { type: 'monitorArea', displayIndex: 0, areaPreset: 'full' }, strategy: { type: 'stack' } }, zoneOrder: 1 }
    }
  };

  assert.throws(
    () =>
      applyProfileStatePatch({
        currentWorkspace: ws,
        currentHubMeta: meta,
        payload: {
          expectedActivePresetId: 'preset-other',
          placementsPatch: { 'ind-s1': { zoneOrder: 5 } }
        }
      }),
    /方案已切换/
  );

  const newRule = { name: '新规则', anchor: { type: 'monitorArea', displayIndex: 0, areaPreset: 'full' }, strategy: { type: 'freeform' } };
  const { updates } = applyProfileStatePatch({
    currentWorkspace: ws,
    currentHubMeta: meta,
    payload: {
      expectedActivePresetId: 'preset-default',
      selectionPatch: { 'ind-s1': false, 'grp-g1': false },
      placementsPatch: { 'ind-s1': { zone: newRule, zoneOrder: 2, freeformRect: { left: 10, top: 20, width: 400, height: 300 } } }
    }
  });

  const nextWs = updates[STORAGE_KEYS.WORKSPACE];
  const nextMeta = updates[STORAGE_KEYS.HUB_META];
  assert.ok(nextWs && nextMeta, 'expected both workspace and hubMeta in single atomic updates object');

  // selectionPatch only toggles selected; URLs, names, anchorMode, lockedAnchorBounds, and other presets stay intact
  assert.equal(nextWs.presets[0].independentSlots[0].selected, false);
  assert.equal(nextWs.presets[0].independentSlots[0].url, 'https://a.com');
  assert.equal(nextWs.presets[0].independentSlots[1].selected, true);
  assert.equal(nextWs.presets[0].groups[0].selected, false);
  assert.equal(nextWs.presets[0].anchorMode, 'lockedBounds');
  assert.equal(nextWs.presets[1].independentSlots[0].url, 'https://other.com');

  // placementsPatch preserves latest alias and untouched ind-s2 placement
  assert.equal(nextMeta.alias, '最新备注');
  assert.equal(nextMeta.placements['ind-s1'].zoneOrder, 2);
  assert.equal(nextMeta.placements['ind-s1'].freeformRect.width, 400);
  assert.equal(nextMeta.placements['ind-s2'].zone.name, 'Keep');
});

test('buildDesktopBoundsSnapshot returns raw rounded bounds, windowState, and unboundWindowCount', () => {
  const ws = makeSampleWorkspace();
  const bindings = {
    s1: { tabId: 11, lastAppliedUrl: 'https://a.com' },
    gs1: { tabId: 22, lastAppliedUrl: 'https://c.com' }
  };
  const windows = [
    { id: 101, type: 'normal', state: 'normal', left: -7.4, top: 0.2, width: 653.8, height: 520.1, tabs: [{ id: 11 }] },
    { id: 102, type: 'normal', state: 'maximized', left: -8, top: -8, width: 1936, height: 1056, tabs: [{ id: 22 }] },
    // Tiny invalid window should NOT be pre-clamped to 200x150 by bridge
    { id: 103, type: 'normal', state: 'normal', left: 10, top: 10, width: 120, height: 90, tabs: [{ id: 99 }] },
    // Minimized unbound window should NOT count toward unboundWindowCount
    { id: 104, type: 'normal', state: 'minimized', left: 0, top: 0, width: 500, height: 400, tabs: [{ id: 100 }] }
  ];

  // Bind s2 to tiny window 103 to confirm raw size 120x90 is preserved
  bindings.s2 = { tabId: 99, lastAppliedUrl: 'https://b.com' };

  const snap = buildDesktopBoundsSnapshot({ workspace: ws, bindings, windows });
  assert.equal(snap.activePresetId, 'preset-default');
  assert.equal(snap.carriers.length, 3);
  assert.deepEqual(snap.carriers[0], {
    carrierKey: 'ind-s1',
    selected: true,
    bound: true,
    windowState: 'normal',
    windowId: 101,
    bounds: { left: -7, top: 0, width: 654, height: 520 }
  });
  assert.deepEqual(snap.carriers[1].bounds, { left: 10, top: 10, width: 120, height: 90 });
  assert.equal(snap.carriers[2].carrierKey, 'grp-g1');
  assert.equal(snap.carriers[2].windowState, 'maximized');
  assert.equal(snap.unboundWindowCount, 0);

  // If s2 is unbound, window 103 becomes an unbound non-minimized window
  delete bindings.s2;
  const snap2 = buildDesktopBoundsSnapshot({ workspace: ws, bindings, windows });
  assert.equal(snap2.carriers[1].bound, false);
  assert.equal(snap2.carriers[1].windowState, '');
  assert.equal(snap2.unboundWindowCount, 1);
});
