
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import test from 'node:test';
import vm from 'node:vm';

import { STORAGE_KEYS, createDefaultWorkspace } from '../extension/core/layout-core.js';
import { updateWorkspaceFromUI } from '../extension/core/workspace-store.js';

async function loadExtensionModule(relative, expose, removeInit = false) {
  const url = new URL(relative, import.meta.url);
  let source = (await readFile(url, 'utf8')).replace(/from '(\.\.?\/[^']+)';/g,
    (_, path) => 'from ' + JSON.stringify(new URL(path, url).href) + ';');
  if (removeInit) source = source.replace(/\ninit\(\);\s*$/, '\n');
  return import('data:text/javascript;base64,' + Buffer.from(source + '\nexport { ' + expose + ' };').toString('base64'));
}

function fakeChrome(initial = {}) {
  const values = structuredClone(initial);
  const writes = [];
  const events = {};
  const noopEvent = { addListener() {} };
  return {
    values,
    writes,
    events,
    chrome: {
      storage: {
        local: {
          async get(keys) {
            return Object.fromEntries((Array.isArray(keys) ? keys : [keys])
              .filter((key) => Object.hasOwn(values, key)).map((key) => [key, structuredClone(values[key])]));
          },
          async set(updates) {
            writes.push(structuredClone(updates));
            Object.assign(values, structuredClone(updates));
          }
        },
        onChanged: { addListener(listener) { events.storage = listener; } }
      },
      windows: { async getAll() { return []; }, onFocusChanged: noopEvent },
      tabs: { onRemoved: noopEvent, onAttached: noopEvent, onUpdated: noopEvent },
      runtime: {
        async sendMessage(message) {
          assert.equal(message.type, 'UPDATE_WORKSPACE');
          return { ok: true, workspace: await updateWorkspaceFromUI(message.action) };
        }
      }
    }
  };
}

function gate() {
  let release;
  const promise = new Promise((resolve) => { release = resolve; });
  return { promise, release };
}

test('Hub patch and browser preset switch commit in queue order without reverting the switch', async () => {
  const { handleHubCommand } = await loadExtensionModule('../extension/bridge/hub-bridge.js', 'handleHubCommand');
  const original = createDefaultWorkspace();
  original.activePresetId = 'A';
  const sample = { id: 'c', name: 'Window', selected: true, tabs: [{ id: 't', name: 'Page', url: '' }] };
  original.presets = ['A', 'B'].map((id) => ({ ...original.presets[0], id, carriers: [sample] }));
  const initial = { [STORAGE_KEYS.WORKSPACE]: original, [STORAGE_KEYS.HUB_PROFILE_UID]: 'test-profile' };

  async function hubPatch() {
    let acknowledgement;
    await handleHubCommand({
      commandId: 'patch',
      commandType: 'SAVE_PROFILE_STATE',
      payload: { expectedActivePresetId: 'A', selectionPatch: { c: false } }
    }, {
      readyState: WebSocket.OPEN,
      send(raw) { acknowledgement = JSON.parse(raw); }
    }, 0);
    return acknowledgement;
  }

  const first = fakeChrome(initial);
  globalThis.chrome = first.chrome;
  const read = gate();
  const continueRead = gate();
  const get = chrome.storage.local.get;
  let paused = false;
  chrome.storage.local.get = async (keys) => {
    const snapshot = await get(keys);
    if (!paused && Array.isArray(keys) && keys.includes(STORAGE_KEYS.HUB_META)) {
      paused = true;
      read.release();
      await continueRead.promise;
    }
    return snapshot;
  };

  const patch = hubPatch();
  await read.promise;
  const select = chrome.runtime.sendMessage({ type: 'UPDATE_WORKSPACE', action: { kind: 'select', presetId: 'B' } });
  await Promise.resolve();
  continueRead.release();
  const [ack, selected] = await Promise.all([patch, select]);
  assert.equal(ack.ok, true);
  assert.equal(selected.workspace.activePresetId, 'B');
  const final = first.values[STORAGE_KEYS.WORKSPACE];
  assert.equal(final.activePresetId, 'B');
  assert.equal(final.presets[0].carriers[0].selected, false);
  assert.equal(final.presets[1].carriers[0].selected, true);

  const second = fakeChrome(initial);
  globalThis.chrome = second.chrome;
  await chrome.runtime.sendMessage({ type: 'UPDATE_WORKSPACE', action: { kind: 'select', presetId: 'B' } });
  const rejected = await hubPatch();
  assert.equal(rejected.ok, false);
  assert.match(rejected.error, /方案已切换/);
  assert.equal(second.values[STORAGE_KEYS.WORKSPACE].activePresetId, 'B');
  assert.equal(second.values[STORAGE_KEYS.WORKSPACE].presets[0].carriers[0].selected, true);
  await assert.rejects(updateWorkspaceFromUI({ kind: 'edit', baseWorkspace: original, workspace: original }), /配置已在其他窗口更新/);
  assert.equal(second.values[STORAGE_KEYS.WORKSPACE].activePresetId, 'B');
});

class TestElement {
  style = { setProperty() {} };
  dataset = {};
  children = [];
  handlers = {};
  #classes = new Set();
  classList = {
    add: (...names) => names.forEach((n) => this.#classes.add(n)),
    remove: (...names) => names.forEach((n) => this.#classes.delete(n)),
    toggle: (name, force) => {
      if (force === undefined) {
        if (this.#classes.has(name)) { this.#classes.delete(name); return false; }
        this.#classes.add(name); return true;
      }
      if (force) this.#classes.add(name);
      else this.#classes.delete(name);
      return Boolean(force);
    },
    contains: (name) => this.#classes.has(name)
  };
  set innerHTML(_html) { this.children = []; }
  appendChild(child) { this.children.push(child); return child; }
  append(...children) { this.children.push(...children); }
  addEventListener(event, listener) { this.handlers[event] = listener; }
  click() { return this.handlers.click?.(); }
  setAttribute() {}
  querySelector() { return null; }
  contains() { return false; }
}

function fakeDocument() {
  const items = new Map();
  const getElementById = (id) => {
    if (!items.has(id)) items.set(id, new TestElement());
    return items.get(id);
  };
  return {
    getElementById,
    createElement: () => new TestElement(),
    createElementNS: () => new TestElement(),
    createTextNode: (textContent) => ({ textContent }),
    querySelector: () => new TestElement(),
    querySelectorAll: () => [],
    addEventListener() {}
  };
}

test('sidepanel preserves invalid stored workspace and ignores corrupt live updates', async () => {
  globalThis.document = fakeDocument();
  const corrupted = { version: 3, presets: [] };
  const env = fakeChrome({ [STORAGE_KEYS.WORKSPACE]: corrupted });
  globalThis.chrome = env.chrome;
  const panel = await loadExtensionModule('../extension/ui/sidepanel.js', 'loadFromStorage, bindEvents, state', true);

  await panel.loadFromStorage();
  assert.deepEqual(env.values[STORAGE_KEYS.WORKSPACE], corrupted);
  assert.equal(env.writes.length, 0);
  assert.match(document.getElementById('toastBanner').textContent, /本地配置无法读取/);

  const good = createDefaultWorkspace();
  good.presets[0].name = '配置 A';
  env.values[STORAGE_KEYS.WORKSPACE] = good;
  await panel.loadFromStorage();
  panel.bindEvents();
  for (const newValue of [corrupted, { version: 3, presets: [null] }]) {
    await env.events.storage({ [STORAGE_KEYS.WORKSPACE]: { newValue } }, 'local');
    assert.deepEqual(panel.state.workspace, good);
    assert.match(document.getElementById('toastBanner').textContent, /已保留当前配置/);
  }
  assert.equal(env.writes.length, 0);
});

test('saving and reopening a one-page Hub drawer group allows adding the second page', async () => {
  const document = fakeDocument();
  let saved;
  const profile = { uid: 'p', alias: 'Profile', workspace: createDefaultWorkspace() };
  const context = vm.createContext({
    document,
    localStorage: { getItem() { return null; } },
    window: { mygo: { async call(method, _id, workspace) {
      assert.equal(method, 'HubService.SaveProfileWorkspace');
      saved = JSON.parse(JSON.stringify(workspace));
      return { profiles: [{ ...profile, workspace: JSON.parse(JSON.stringify(saved)) }] };
    } } },
    profile,
    setTimeout() {},
    clearTimeout() {}
  });
  const urlBatchCode = await readFile(new URL('../hub/frontend/url-batch.js', import.meta.url), 'utf8');
  const code = urlBatchCode + '\n' + await readFile(new URL('../hub/frontend/app.js', import.meta.url), 'utf8');
  vm.runInContext(code.replace(/\ninit\(\);\s*$/, '') +
    '\nrenderHeader=()=>{};renderProfiles=()=>{};renderZones=()=>{};renderPreview=()=>{};' +
    '\nstate.view={profiles:[profile]}; openDrawer(profile.uid); bindEvents();', context);

  const buttonIn = (el) => el.textContent === '+ 分页' ? el
    : el.children?.map(buttonIn).find(Boolean);
  const addPage = () => buttonIn(document.getElementById('drawerGroupList'));
  document.getElementById('btnDrawerAddGroup').handlers.click();
  assert.ok(addPage());
  addPage().handlers.click();
  await Promise.resolve();
  context.closeDrawer();
  context.openDrawer(profile.uid);
  assert.ok(addPage(), 'reopened drawer renders a group with its add-page button');
  addPage().handlers.click();
  assert.equal(saved.presets[0].carriers[0].tabs.length, 2);
});

test('sidepanel batch modal defaults to plain replace, folds template manager, smart-renames, and trims extras safely', async () => {
  const document = fakeDocument();
  globalThis.document = document;

  const ws = createDefaultWorkspace();
  ws.presets[0].carriers = [
    {
      id: 'car-1',
      name: '主号客服',
      selected: true,
      ext: { hub: { zoneKey: 'z1' } },
      tabs: [{ id: 'tab-1', name: '主号客服', url: 'https://old1.com' }]
    },
    {
      id: 'car-2',
      name: '分页 2',
      selected: true,
      tabs: [{ id: 'tab-2', name: '分页 2', url: 'https://old2.com' }]
    },
    {
      id: 'car-3',
      name: 'old3.com',
      selected: true,
      tabs: [{ id: 'tab-3', name: 'old3.com', url: 'https://old3.com' }]
    }
  ];

  const env = fakeChrome({
    [STORAGE_KEYS.WORKSPACE]: ws,
    [STORAGE_KEYS.BINDINGS]: {
      'tab-1': { tabId: 101, lastAppliedUrl: 'https://old1.com' },
      'tab-3': { tabId: 103, lastAppliedUrl: 'https://old3.com' }
    }
  });
  globalThis.chrome = env.chrome;

  const panel = await loadExtensionModule(
    '../extension/ui/sidepanel.js',
    'loadFromStorage, bindEvents, openBatchModal, state',
    true
  );
  await panel.loadFromStorage();
  panel.bindEvents();

  // 1. Open batch modal -> defaults to plain mode, replace mode, trimExtras unchecked
  document.getElementById('btnIndBatch').click();
  assert.equal(panel.state.batchMode, 'plain');
  assert.equal(panel.state.batchWriteMode, 'replace');
  assert.equal(panel.state.batchTrimExtras, false);
  assert.equal(document.getElementById('batchTemplateSection').classList.contains('hidden'), true);
  assert.equal(document.getElementById('batchTrimRow').classList.contains('hidden'), false);

  // 2. Replace 2 URLs with trimExtras = false -> preserves custom name '主号客服', updates auto name '分页 2', keeps car-3
  document.getElementById('batchInputText').value = 'https://new1.com\nhttps://new2.com';
  document.getElementById('batchInputText').handlers.input();
  document.getElementById('btnBatchApply').click();

  let carriers = panel.state.workspace.presets[0].carriers;
  assert.equal(carriers.length, 3);
  assert.equal(carriers[0].id, 'car-1');
  assert.deepEqual(carriers[0].ext, { hub: { zoneKey: 'z1' } });
  assert.equal(carriers[0].tabs[0].name, '主号客服');
  assert.equal(carriers[0].tabs[0].url, 'https://new1.com');
  assert.equal(carriers[1].tabs[0].name, 'new2.com');
  assert.equal(carriers[1].tabs[0].url, 'https://new2.com');
  assert.equal(carriers[2].id, 'car-3');

  // 3. Reopen, switch to template mode -> hides tpl-plain, keeps manager collapsed until toggle clicked
  document.getElementById('btnIndBatch').click();
  document.getElementById('btnBatchModeTemplate').click();
  assert.equal(document.getElementById('batchTemplateSection').classList.contains('hidden'), false);
  assert.equal(document.getElementById('batchTemplateManager').classList.contains('hidden'), true);
  const tplOptions = document.getElementById('batchTemplateSelect').children.map((o) => o.value);
  assert.deepEqual(tplOptions, ['tpl-messenger']);

  // Expand manager, test {id} insert + live test, and delete the only editable template -> leaves tpl-plain sentinel
  document.getElementById('btnToggleTemplateMgr').click();
  assert.equal(document.getElementById('batchTemplateManager').classList.contains('hidden'), false);
  document.getElementById('batchTemplateInput').value = 'https://chat.example.com/room/';
  document.getElementById('btnInsertTplId').click();
  assert.equal(document.getElementById('batchTemplateInput').value, 'https://chat.example.com/room/{id}');
  assert.match(document.getElementById('batchTemplateLiveTest').textContent, /https:\/\/chat\.example\.com\/room\/100012345678/);

  document.getElementById('btnDeleteTemplate').click();
  assert.equal(panel.state.workspace.urlTemplates.length, 1);
  assert.equal(panel.state.workspace.urlTemplates[0].id, 'tpl-plain');
  assert.equal(document.getElementById('batchTemplateEditorFields').classList.contains('hidden'), true);
  assert.equal(document.getElementById('batchTemplateEmptyHint').classList.contains('hidden'), false);
  assert.equal(document.getElementById('batchTemplateUndoBar').classList.contains('hidden'), false);

  // Undo restore -> restores deleted template and clears undo bar
  document.getElementById('btnUndoDeleteTemplate').click();
  assert.equal(panel.state.workspace.urlTemplates.some((t) => t.id === 'tpl-messenger'), true);
  assert.equal(document.getElementById('batchTemplateUndoBar').classList.contains('hidden'), true);

  // Undo preserves customized tpl-plain with non-empty pattern while replacing legacy empty tpl-plain
  panel.state.workspace.urlTemplates = [
    { id: 'tpl-plain', name: '自定义保留', pattern: 'https://keep.example.com/{id}', note: '' },
    { id: 'tpl-extra', name: '待删', pattern: 'https://del.example.com/{id}', note: '' }
  ];
  document.getElementById('batchTemplateSelect').value = 'tpl-extra';
  document.getElementById('batchTemplateSelect').handlers.change();
  document.getElementById('btnDeleteTemplate').click();
  document.getElementById('btnUndoDeleteTemplate').click();
  assert.equal(panel.state.workspace.urlTemplates.some((t) => t.id === 'tpl-plain'), true);
  assert.equal(panel.state.workspace.urlTemplates.some((t) => t.id === 'tpl-extra'), true);

  // Clear button resets input & count pill
  document.getElementById('btnBatchModePlain').click();
  document.getElementById('batchInputText').value = 'https://temp.com';
  document.getElementById('batchInputText').handlers.input();
  assert.equal(document.getElementById('batchInputCount').classList.contains('hidden'), false);
  document.getElementById('btnBatchClear').click();
  assert.equal(document.getElementById('batchInputText').value, '');
  assert.equal(document.getElementById('batchInputCount').classList.contains('hidden'), true);

  // Replace 1 URL with trimExtras = true -> triggers danger guardrail, deletes car-2 and car-3, prunes tab-3 binding
  document.getElementById('batchInputText').value = '新名称,https://final1.com';
  document.getElementById('batchInputText').handlers.input();
  document.getElementById('batchTrimExtras').checked = true;
  document.getElementById('batchTrimExtras').handlers.change();
  assert.equal(document.getElementById('batchTrimRow').classList.contains('is-danger'), true);
  assert.equal(document.getElementById('btnBatchApply').classList.contains('btn-danger'), true);
  assert.equal(document.getElementById('btnBatchApply').classList.contains('btn-primary'), false);
  document.getElementById('btnBatchApply').click();

  carriers = panel.state.workspace.presets[0].carriers;
  assert.equal(carriers.length, 1);
  assert.equal(carriers[0].tabs[0].name, '新名称');
  assert.equal(carriers[0].tabs[0].url, 'https://final1.com');
  assert.equal(Object.hasOwn(panel.state.bindings, 'tab-3'), false);
  assert.equal(Object.hasOwn(panel.state.bindings, 'tab-1'), true);
});

test('Hub drawer batch panel defaults to plain replace, preserves carrier.ext & groups, and edits template notes', async () => {
  const document = fakeDocument();
  let saved;
  const ws = createDefaultWorkspace();
  ws.presets[0].carriers = [
    {
      id: 'ind-1',
      name: '专属客户',
      selected: true,
      ext: { hub: { zoneKey: 'zone-a' } },
      tabs: [{ id: 's-1', name: '专属客户', url: 'https://old1.com' }]
    },
    {
      id: 'ind-2',
      name: 'old2.com',
      selected: true,
      tabs: [{ id: 's-2', name: 'old2.com', url: 'https://old2.com' }]
    },
    {
      id: 'grp-1',
      name: '保留组',
      selected: true,
      ext: { ui: { group: true } },
      tabs: [{ id: 'gs-1', name: '组内页', url: 'https://group.com' }]
    }
  ];
  const profile = { uid: 'p1', alias: 'Account 1', workspace: ws };
  const profile2 = { uid: 'p2', alias: 'Account 2', workspace: createDefaultWorkspace() };
  const context = vm.createContext({
    document,
    localStorage: { getItem() { return null; } },
    window: {
      mygo: {
        async call(method, _id, workspace) {
          assert.equal(method, 'HubService.SaveProfileWorkspace');
          saved = JSON.parse(JSON.stringify(workspace));
          return { profiles: [{ ...profile, workspace: JSON.parse(JSON.stringify(saved)) }, profile2] };
        }
      }
    },
    profile,
    profile2,
    setTimeout() {},
    clearTimeout() {}
  });
  const urlBatchCode = await readFile(new URL('../hub/frontend/url-batch.js', import.meta.url), 'utf8');
  const code = urlBatchCode + '\n' + await readFile(new URL('../hub/frontend/app.js', import.meta.url), 'utf8');
  vm.runInContext(
    code.replace(/\ninit\(\);\s*$/, '') +
      '\nrenderHeader=()=>{};renderProfiles=()=>{};renderZones=()=>{};renderPreview=()=>{};' +
      '\nstate.view={profiles:[profile, profile2]}; openDrawer(profile.uid); bindEvents();',
    context
  );

  // Open batch panel -> defaults to plain mode & replace mode
  document.getElementById('btnDrawerBatch').click();
  assert.equal(document.getElementById('drawerBatchBox').classList.contains('hidden'), false);
  assert.equal(document.getElementById('batchTemplateSection').classList.contains('hidden'), true);
  assert.equal(document.getElementById('btnBatchWriteReplace').classList.contains('active'), true);

  // Switch to template mode, expand manager, test {id} insert + live test, edit note, and test delete/undo isolation
  document.getElementById('btnBatchModeTemplate').click();
  assert.equal(document.getElementById('batchTemplateSection').classList.contains('hidden'), false);
  assert.equal(document.getElementById('batchTemplateManager').classList.contains('hidden'), true);
  document.getElementById('btnToggleTemplateMgr').click();
  assert.equal(document.getElementById('batchTemplateManager').classList.contains('hidden'), false);
  document.getElementById('batchTemplateNote').value = '主号专用';
  document.getElementById('batchTemplateNote').handlers.input();
  assert.equal(profile.workspace.urlTemplates[0].note, '主号专用');

  document.getElementById('batchTemplatePattern').value = 'https://www.messenger.com/t/';
  document.getElementById('btnInsertTplId').click();
  assert.equal(document.getElementById('batchTemplatePattern').value, 'https://www.messenger.com/t/{id}');
  assert.match(document.getElementById('batchTemplateLiveTest').textContent, /100012345678/);

  // Delete + undo restores template without dropping customized tpl-plain
  profile.workspace.urlTemplates.push({ id: 'tpl-plain', name: '自定义', pattern: 'https://custom/{id}', note: '' });
  document.getElementById('btnDeleteTemplate').click();
  assert.equal(document.getElementById('batchTemplateUndoBar').classList.contains('hidden'), false);
  document.getElementById('btnUndoDeleteTemplate').click();
  assert.equal(profile.workspace.urlTemplates.some((t) => t.id === 'tpl-messenger'), true);
  assert.equal(profile.workspace.urlTemplates.some((t) => t.id === 'tpl-plain'), true);

  // Switching drawer to another profile clears lastDeletedTemplate so it cannot leak across profiles
  document.getElementById('btnDeleteTemplate').click();
  assert.ok(vm.runInContext('state.lastDeletedTemplate', context));
  context.openDrawer('p2');
  assert.equal(vm.runInContext('state.lastDeletedTemplate', context), null);
  context.openDrawer('p1');
  document.getElementById('btnDrawerBatch').click();
  document.getElementById('btnBatchModeTemplate').click();
  profile.workspace.urlTemplates = [
    { id: 'tpl-messenger', name: 'Messenger 小组', pattern: 'https://www.messenger.com/t/{id}', note: '主号专用' },
    { id: 'tpl-plain', name: '纯网址（无模板）', pattern: '', note: '' }
  ];

  // Clear button + danger guardrail + paste 1 ID with trimExtras checked
  document.getElementById('batchInputText').value = 'temp-id';
  document.getElementById('batchInputText').handlers.input();
  document.getElementById('btnBatchClear').click();
  assert.equal(document.getElementById('batchInputText').value, '');

  document.getElementById('batchInputText').value = '889900';
  document.getElementById('batchInputText').handlers.input();
  document.getElementById('batchTrimExtras').checked = true;
  document.getElementById('batchTrimExtras').handlers.change();
  assert.equal(document.getElementById('batchTrimRow').classList.contains('is-danger'), true);
  assert.equal(document.getElementById('btnBatchApply').classList.contains('btn-danger'), true);
  assert.equal(document.getElementById('btnBatchApply').classList.contains('btn-primary'), false);

  document.getElementById('btnBatchApply').click();
  await Promise.resolve();

  assert.equal(saved.presets[0].carriers.length, 2);
  assert.equal(saved.presets[0].carriers[0].id, 'ind-1');
  assert.deepEqual(saved.presets[0].carriers[0].ext, { hub: { zoneKey: 'zone-a' } });
  assert.equal(saved.presets[0].carriers[0].tabs[0].name, '专属客户');
  assert.equal(saved.presets[0].carriers[0].tabs[0].url, 'https://www.messenger.com/t/889900');
  assert.equal(saved.presets[0].carriers[1].id, 'grp-1');
});
