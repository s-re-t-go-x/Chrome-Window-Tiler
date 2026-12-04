(function (root) {
  'use strict';

  const DANGEROUS_URL_SCHEME_RE = /^(?:javascript|vbscript|data|blob|filesystem):/i;
  const DANGEROUS_BROWSER_INTERNAL_RE = /^(?:chrome|edge|brave|vivaldi|opera|about):(?:\/\/)?(?:crash|crashdump|crashrust|kill|quit|restart|gpucrash|gpuclean|gpuhang|hang|shorthang|memory-exhaust|badcastcrash|checkcrash|heapcorruptioncrash|inducebrowsercrashforrealz|inducebrowserdcheckforrealz)(?:[/?#]|$)/i;
  const ALLOWED_STRICT_SCHEME_RE = /^(?:https?:\/\/|chrome-extension:\/\/|file:\/\/\/[^/\\]|file:\/\/localhost\/[^/\\]|about:blank$)/i;
  const ASCII_CTRL_RE = /[\u0000-\u001f\u007f]+/g;

  function normalizeUrl(raw, { allowExtendedSchemes = false } = {}) {
    const trimmed = String(raw ?? '').replace(ASCII_CTRL_RE, '').trim();
    if (!trimmed || trimmed.startsWith('#')) return null;
    if (DANGEROUS_URL_SCHEME_RE.test(trimmed) || DANGEROUS_BROWSER_INTERNAL_RE.test(trimmed)) return null;
    if (/^[a-zA-Z][a-zA-Z0-9+.-]*:\/\//.test(trimmed) || /^about:/i.test(trimmed)) {
      if (!allowExtendedSchemes && !ALLOWED_STRICT_SCHEME_RE.test(trimmed)) return null;
      return trimmed;
    }
    if (/^(localhost|\d{1,3}(\.\d{1,3}){3})(:\d+)?(\/|$)/i.test(trimmed)) {
      return `http://${trimmed}`;
    }
    if (/^[a-zA-Z][a-zA-Z0-9+.-]*:/.test(trimmed) && !/^[a-zA-Z0-9.-]+\.[a-zA-Z]{2,}:\d+(?:\/|$)/.test(trimmed)) {
      return allowExtendedSchemes ? trimmed : null;
    }
    return `https://${trimmed}`;
  }

  function parseUrlLines(text, opts = {}) {
    return String(text ?? '')
      .split(/\r?\n/)
      .map((line) => normalizeUrl(line, opts))
      .filter((u) => u !== null);
  }

  function isBlankNewTabUrl(url) {
    const s = String(url ?? '').trim().toLowerCase();
    return (
      s === '' ||
      s === 'about:blank' ||
      s.startsWith('chrome://newtab') ||
      s.startsWith('chrome://new-tab-page') ||
      s.startsWith('edge://newtab') ||
      s.startsWith('chrome-search://')
    );
  }

  function labelForUrl(url) {
    try {
      const u = new URL(url);
      return u.hostname || url;
    } catch {
      return url;
    }
  }

  function normCompareUrl(url) {
    const trimmed = String(url ?? '').trim();
    if (!trimmed) return '';
    try {
      const u = new URL(trimmed);
      const proto = u.protocol.toLowerCase();
      const host = u.hostname.toLowerCase();
      let port = u.port;
      if ((proto === 'http:' && port === '80') || (proto === 'https:' && port === '443')) {
        port = '';
      }
      const portPart = port ? `:${port}` : '';
      const cleanPath = u.pathname.replace(/\/+$/, '') || '/';
      return `${proto}//${host}${portPart}${cleanPath}${u.search}${u.hash}`;
    } catch {
      return trimmed.replace(/\/+$/, '');
    }
  }

  function expandBatchEntriesDetailed(rawText, templatePattern = '', { allowExtendedSchemes = false } = {}) {
    const lines = String(rawText ?? '').split(/\r?\n/);
    const trimmedTemplate = String(templatePattern ?? '').trim();
    const normalizedTemplate = trimmedTemplate ? normalizeUrl(trimmedTemplate, { allowExtendedSchemes }) : '';
    const results = [];

    for (const rawLine of lines) {
      const line = rawLine.trim();
      if (!line || line.startsWith('#')) continue;

      let name = '';
      let token = line;

      const tabIdx = line.indexOf('\t');
      if (tabIdx !== -1) {
        const left = line.slice(0, tabIdx).trim();
        const right = line.slice(tabIdx + 1).trim();
        if (left && right) {
          name = left;
          token = right;
        }
      } else if (!line.includes('://')) {
        const commaParts = line.split(/[,，]/).map((s) => s.trim()).filter(Boolean);
        if (commaParts.length === 2) {
          name = commaParts[0];
          token = commaParts[1];
        }
      } else {
        const schemeIdx = line.indexOf('://');
        const commaMatch = line.slice(0, schemeIdx).match(/[,，]/);
        if (commaMatch) {
          const idx = commaMatch.index;
          const left = line.slice(0, idx).trim();
          const right = line.slice(idx + 1).trim();
          if (left && /^(?:[a-zA-Z][a-zA-Z0-9+.-]*:\/\/|about:)/i.test(right)) {
            name = left;
            token = right;
          }
        }
      }

      token = token.replace(ASCII_CTRL_RE, '').trim();
      if (!token) continue;

      const hasExplicitScheme =
        /^[a-zA-Z][a-zA-Z0-9+.-]*:\/\//.test(token) || /^about:/i.test(token);

      if (DANGEROUS_URL_SCHEME_RE.test(token) || DANGEROUS_BROWSER_INTERNAL_RE.test(token)) continue;

      let url;
      let usedTemplate = false;
      if (hasExplicitScheme) {
        url = normalizeUrl(token, { allowExtendedSchemes });
      } else if (normalizedTemplate) {
        usedTemplate = true;
        const expanded = /\{id\}/i.test(normalizedTemplate)
          ? normalizedTemplate.replace(/\{id\}/gi, token)
          : normalizedTemplate + token;
        url = normalizeUrl(expanded, { allowExtendedSchemes });
      } else {
        url = normalizeUrl(token, { allowExtendedSchemes });
      }

      if (!url) continue;

      const explicitName = Boolean(name);
      if (!name) {
        name = usedTemplate && !hasExplicitScheme ? token : labelForUrl(url);
      }

      results.push({ name, url, explicitName });
    }

    return results;
  }

  function expandBatchEntries(rawText, templatePattern = '', opts = {}) {
    return expandBatchEntriesDetailed(rawText, templatePattern, opts).map(({ name, url }) => ({ name, url }));
  }

  function extractLastPathSegment(rawUrl) {
    const norm = normalizeUrl(rawUrl);
    if (!norm) return '';
    try {
      const u = new URL(norm);
      const segments = u.pathname.split('/').filter(Boolean);
      if (segments.length === 0) return '';
      const last = segments[segments.length - 1];
      try {
        return decodeURIComponent(last);
      } catch {
        return last;
      }
    } catch {
      return '';
    }
  }

  function resolveBatchReplacementName(existingName, existingUrl, entry) {
    if (entry?.explicitName) return entry.name;
    const cur = String(existingName ?? '').trim();
    if (!cur || /^(分页|窗口|新分页|新窗口)\s*\d*$/.test(cur)) {
      return entry.name;
    }
    const oldUrl = String(existingUrl ?? '').trim();
    if (oldUrl) {
      const normOld = normalizeUrl(oldUrl) || oldUrl;
      if (
        cur === oldUrl ||
        cur === normOld ||
        cur === labelForUrl(oldUrl) ||
        cur === labelForUrl(normOld) ||
        cur === extractLastPathSegment(oldUrl)
      ) {
        return entry.name;
      }
    }
    return cur;
  }

  function isLegacyPlainTemplate(tpl) {
    return Boolean(tpl && tpl.id === 'tpl-plain' && !String(tpl.pattern ?? '').trim());
  }

  function getEditableTemplates(urlTemplates) {
    return (Array.isArray(urlTemplates) ? urlTemplates : []).filter((t) => t && !isLegacyPlainTemplate(t));
  }

  root.TilerUrlBatch = Object.freeze({
    normalizeUrl,
    parseUrlLines,
    isBlankNewTabUrl,
    labelForUrl,
    normCompareUrl,
    expandBatchEntriesDetailed,
    expandBatchEntries,
    resolveBatchReplacementName,
    isLegacyPlainTemplate,
    getEditableTemplates
  });
})(globalThis);
