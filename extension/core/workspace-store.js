import { STORAGE_KEYS, createDefaultWorkspace, validateAndNormalizeWorkspaceImport } from './layout-core.js';
import { captureCurrentWindowsIntoWorkspace, runSerializedWindowOp } from './layout-engine.js';

let workspaceWrites = Promise.resolve();

// All workspace mutations must run in the extension background worker.
export function runWorkspaceWrite(task) {
  const pending = workspaceWrites.then(task);
  workspaceWrites = pending.catch(() => {});
  return pending;
}

export function workspaceFingerprint(workspace) {
  return JSON.stringify(workspace, (_key, value) => {
    if (!value || typeof value !== 'object' || Array.isArray(value)) return value;
    return Object.fromEntries(Object.keys(value).sort().map((key) => [key, value[key]]));
  });
}

export function updateWorkspaceFromUI(action = {}) {
  if (action.kind === 'capture') return captureWorkspace(action);
  return runWorkspaceWrite(async () => {
    const stored = await chrome.storage.local.get(STORAGE_KEYS.WORKSPACE);
    const exists = Object.hasOwn(stored, STORAGE_KEYS.WORKSPACE);
    const rawWorkspace = stored[STORAGE_KEYS.WORKSPACE];
    let next;
    if (action.kind === 'replace') {
      next = validateAndNormalizeWorkspaceImport(action.workspace);
    } else {
      const current = validateAndNormalizeWorkspaceImport(exists ? rawWorkspace : createDefaultWorkspace());
      switch (action.kind) {
        case 'initialize':
          if (exists) return current;
          next = current;
          break;
        case 'edit':
          if (!action.baseWorkspace || workspaceFingerprint(rawWorkspace) !== workspaceFingerprint(action.baseWorkspace)) {
            throw new Error('配置已在其他窗口更新，请重试');
          }
          next = validateAndNormalizeWorkspaceImport(action.workspace);
          break;
        case 'select':
        case 'lock': {
          const preset = current.presets.find((p) => p.id === action.presetId);
          if (!preset) throw new Error('该方案已不存在，请重新选择');
          if (action.kind === 'select') {
            current.activePresetId = preset.id;
          } else {
            preset.defaultRule.anchor = { type: 'fixedRect', fixedRect: action.fixedRect };
          }
          next = validateAndNormalizeWorkspaceImport(current);
          break;
        }
        default:
          throw new Error('未知工作区操作');
      }
    }
    await chrome.storage.local.set({ [STORAGE_KEYS.WORKSPACE]: next });
    return next;
  });
}

export function captureWorkspace({ anchorWindowId, expectedActivePresetId } = {}, afterSave) {
  return runSerializedWindowOp(() => runWorkspaceWrite(async () => {
    const stored = await chrome.storage.local.get([STORAGE_KEYS.WORKSPACE, STORAGE_KEYS.BINDINGS]);
    const workspace = Object.hasOwn(stored, STORAGE_KEYS.WORKSPACE)
      ? validateAndNormalizeWorkspaceImport(stored[STORAGE_KEYS.WORKSPACE])
      : createDefaultWorkspace();
    if (expectedActivePresetId && workspace.activePresetId !== expectedActivePresetId) {
      throw new Error('当前方案已切换，已取消捕获');
    }
    const captured = await captureCurrentWindowsIntoWorkspace({
      workspace,
      bindings: stored[STORAGE_KEYS.BINDINGS] || {},
      anchorWindowId
    });
    await chrome.storage.local.set({
      [STORAGE_KEYS.WORKSPACE]: captured.workspace,
      [STORAGE_KEYS.BINDINGS]: captured.bindings
    });
    if (afterSave) await afterSave();
    return captured;
  }));
}

export async function requestWorkspaceUpdate(action) {
  const result = await chrome.runtime.sendMessage({ type: 'UPDATE_WORKSPACE', action });
  if (!result?.ok) throw new Error(result?.error || '保存工作区失败');
  return result.workspace;
}
