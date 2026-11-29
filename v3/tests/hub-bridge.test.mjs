import test from 'node:test';
import assert from 'node:assert/strict';

import { STORAGE_KEYS, createDefaultWorkspace } from '../extension/layout-core.js';
import { applyProfileStatePatch, buildDesktopBoundsSnapshot } from '../extension/hub-bridge-core.js';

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
