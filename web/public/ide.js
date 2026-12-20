/* Zynx Files — a lightweight IDE side panel for the Zynx web chat.
 * No dependencies. Talks to /api/files* on the Zynx Go backend.
 * Relies on globals from index.html: $, api, toast, escapeHtml, currentUser,
 * isGuest, showAuth, autoResize, updateSendState. */
(() => {
'use strict';

/* ------------------------------------------------------------------ state */
const ST_KEY = 'zynx.ide.v1';
const HL_LIMIT = 150 * 1024;            // skip highlighting for large files
const ASK_LIMIT = 7000;                 // chat messages are capped at 8000 chars
const IDE = {
  open: false, uid: null, loaded: false, loading: null,
  files: [], usage: null, expanded: new Set(), sel: null,
  tabs: [], active: null, fresh: new Set(), gutN: -1, curLine: -1,
  saved: new Set(),   // files Zynx saved from chat replies (this page load)
  previewing: false,  // HTML preview shown instead of the editor
};

/* --------------------------------------------------------------- language */
const EXT_LANG = {js:'js',mjs:'js',cjs:'js',jsx:'js',ts:'ts',tsx:'ts',py:'py',go:'go',rs:'rs',java:'java',kt:'java',swift:'java',dart:'java',scala:'java',
  c:'c',h:'c',cpp:'c',cc:'c',hpp:'c',cs:'c',php:'php',rb:'rb',sh:'sh',bash:'sh',zsh:'sh',ps1:'sh',env:'sh',
  html:'html',htm:'html',xml:'html',svg:'html',vue:'html',css:'css',scss:'css',less:'css',json:'json',
  md:'md',markdown:'md',yml:'yaml',yaml:'yaml',toml:'yaml',ini:'yaml',sql:'sql',lua:'sql'};
const LANG_EXT = {javascript:'js',js:'js',node:'js',jsx:'jsx',typescript:'ts',ts:'ts',tsx:'tsx',python:'py',py:'py',python3:'py',go:'go',golang:'go',
  rust:'rs',rs:'rs',java:'java',kotlin:'kt',kt:'kt',c:'c',cpp:'cpp','c++':'cpp',csharp:'cs',cs:'cs','c#':'cs',php:'php',ruby:'rb',rb:'rb',
  bash:'sh',sh:'sh',shell:'sh',zsh:'sh',console:'sh',powershell:'ps1',ps1:'ps1',html:'html',xml:'xml',svg:'svg',vue:'vue',css:'css',scss:'scss',
  json:'json',jsonc:'json',markdown:'md',md:'md',yaml:'yml',yml:'yml',toml:'toml',sql:'sql',swift:'swift',dart:'dart',lua:'lua',ini:'ini',
  dockerfile:'Dockerfile',makefile:'Makefile',text:'txt',txt:'txt',plaintext:'txt',env:'env'};
const extOf = (p) => { const b = p.split('/').pop(); const i = b.lastIndexOf('.'); return i > 0 ? b.slice(i + 1).toLowerCase() : (b === 'Dockerfile' || b === 'Makefile' ? 'sh' : ''); };
const langOf = (p) => EXT_LANG[extOf(p)] || 'txt';
const fenceLang = (p) => { const e = extOf(p); return ({mjs:'js',cjs:'js',yml:'yaml',rb:'ruby',py:'python',rs:'rust',sh:'bash',md:'markdown'})[e] || e || 'text'; };

const W = (s) => new Set(s.split(' '));
const JS_KW = 'break case catch class const continue debugger default delete do else export extends finally for from function if import in instanceof let new of return static super switch throw try typeof var void while with yield async await';
const KW = {
  js: W(JS_KW), ts: W(JS_KW + ' type interface enum implements private public protected readonly declare namespace abstract as keyof satisfies'),
  py: W('and as assert async await break class continue def del elif else except finally for from global if import in is lambda nonlocal not or pass raise return try while with yield match case print'),
  go: W('break case chan const continue default defer else fallthrough for func go goto if import interface map package range return select struct switch type var'),
  rs: W('as async await break const continue crate dyn else enum extern fn for if impl in let loop match mod move mut pub ref return static struct super trait type unsafe use where while'),
  java: W('abstract boolean break byte case catch char class const continue default do double else enum extends final finally float for if implements import instanceof int interface long new package private protected public return short static super switch synchronized throw throws try void volatile while var val fun when override let func struct guard'),
  c: W('auto break case char const continue default do double else enum extern float for goto if inline int long return short signed sizeof static struct switch typedef union unsigned void volatile while class namespace template typename public private protected virtual new delete using try catch throw bool include define ifdef ifndef endif pragma'),
  php: W('abstract and array as break case catch class clone const continue declare default do echo else elseif empty extends final finally fn for foreach function global if implements include interface isset list match namespace new or print private protected public require return static switch throw trait try unset use var while'),
  rb: W('alias and begin break case class def defined do else elsif end ensure for if in module next not or redo rescue retry return super then undef unless until when while yield require attr_accessor puts'),
  sh: W('if then else elif fi for while until do done case esac function in return local export echo exit set unset source alias readonly shift cd'),
  sql: W('select from where insert into values update set delete create table drop alter add primary key foreign references join left right inner outer on group by order having limit offset as and or not null is in like distinct union all index view default unique check begin commit rollback case when then else end function local return if'),
};
const LITS = W('true false null undefined None True False nil NaN Infinity this self NULL');
const LINE_C = {js:'//', ts:'//', go:'//', rs:'//', java:'//', c:'//', php:'//|#', py:'#', rb:'#', sh:'#', sql:'--'};
const BLOCK_C = W('js ts go rs java c php sql');
const esc = (s) => s.replace(/[&<>]/g, (c) => c === '&' ? '&amp;' : c === '<' ? '&lt;' : '&gt;');
const specCache = {};

function spec(lang) {
  if (specCache[lang] !== undefined) return specCache[lang];
  let s = null;
  const STR = `"(?:[^"\\\\\\n]|\\\\.)*"?|'(?:[^'\\\\\\n]|\\\\.)*'?`;
  const NUM = `\\b(?:0[xX][\\da-fA-F_]+|\\d[\\d_]*(?:\\.\\d+)?(?:[eE][+-]?\\d+)?)`;
  if (KW[lang]) {
    const com = [];
    if (BLOCK_C.has(lang)) com.push('\\/\\*[\\s\\S]*?(?:\\*\\/|$)');
    if (LINE_C[lang]) com.push(`(?:${LINE_C[lang]})[^\\n]*`);
    const strs = [];
    if (lang === 'py') strs.push(`"""[\\s\\S]*?(?:"""|$)`, `'''[\\s\\S]*?(?:'''|$)`);
    if (lang === 'js' || lang === 'ts' || lang === 'go') strs.push('`(?:[^`\\\\]|\\\\[\\s\\S])*(?:`|$)');
    strs.push(STR);
    const re = new RegExp(`(${com.join('|') || '(?!)'})|(${strs.join('|')})|(${NUM})|([A-Za-z_$][\\w$]*)`, 'g');
    const kw = KW[lang];
    s = {re, cls(m, code, end) {
      if (m[1]) return 'tk-c';
      if (m[2]) return 'tk-s';
      if (m[3]) return 'tk-n';
      const w = m[4];
      if (kw.has(w) || (lang === 'sql' && kw.has(w.toLowerCase()))) return 'tk-k';
      if (LITS.has(w)) return 'tk-b';
      let i = end; while (code[i] === ' ') i++;
      if (code[i] === '(') return 'tk-f';
      if (/^[A-Z][a-z]/.test(w) && lang !== 'sql') return 'tk-t';
      return '';
    }};
  } else if (lang === 'html') {
    s = {re: /(<!--[\s\S]*?(?:-->|$))|("[^"]*"?|'[^']*'?)|(<\/?[A-Za-z][\w:-]*|\/?>)|([\w:@.-]+(?==))/g,
      cls: (m) => m[1] ? 'tk-c' : m[2] ? 'tk-s' : m[3] ? 'tk-t' : 'tk-a'};
  } else if (lang === 'css') {
    s = {re: /(\/\*[\s\S]*?(?:\*\/|$))|("[^"\n]*"?|'[^'\n]*'?)|(#[\da-fA-F]{3,8}\b|-?\b\d+(?:\.\d+)?(?:px|em|rem|%|vh|vw|s|ms|deg|fr)?)|(@[\w-]+|!important)|([\w-]+(?=\s*:[^{}\n]*(?:;|$)))/gm,
      cls: (m) => m[1] ? 'tk-c' : m[2] ? 'tk-s' : m[3] ? 'tk-n' : m[4] ? 'tk-k' : 'tk-a'};
  } else if (lang === 'json') {
    s = {re: /("(?:[^"\\\n]|\\.)*"(?=\s*:))|("(?:[^"\\\n]|\\.)*"?)|(-?\b\d+(?:\.\d+)?(?:[eE][+-]?\d+)?)|\b(true|false|null)\b/g,
      cls: (m) => m[1] ? 'tk-a' : m[2] ? 'tk-s' : m[3] ? 'tk-n' : 'tk-b'};
  } else if (lang === 'yaml') {
    s = {re: /((?:^|\s)#[^\n]*)|("[^"\n]*"?|'[^'\n]*'?)|(^[ \t-]*[\w.\/-]+(?=\s*[:=]))|(\b(?:true|false|null|yes|no|on|off)\b|-?\b\d+(?:\.\d+)?\b)|(^\s*\[[^\]\n]*\])/gm,
      cls: (m) => m[1] ? 'tk-c' : m[2] ? 'tk-s' : m[3] ? 'tk-a' : m[4] ? 'tk-n' : 'tk-k'};
  } else if (lang === 'md') {
    s = {re: /(^#{1,6} [^\n]*)|(^```[\s\S]*?(?:^```|$(?![\s\S]))|`[^`\n]+`)|(\*\*[^*\n]+\*\*|__[^_\n]+__)|(\[[^\]\n]+\]\([^)\n]+\))|(^\s*(?:[-*+]|\d+[.)])\s)/gm,
      cls: (m) => m[1] ? 'tk-k' : m[2] ? 'tk-s' : m[3] ? 'tk-a' : m[4] ? 'tk-f' : 'tk-p'};
  }
  specCache[lang] = s;
  return s;
}

function highlight(code, lang) {
  const s = spec(lang);
  if (!s) return esc(code);
  const re = s.re; re.lastIndex = 0;
  let out = '', last = 0, m;
  while ((m = re.exec(code))) {
    if (m[0] === '') { re.lastIndex++; continue; }
    const cls = s.cls(m, code, re.lastIndex);
    out += esc(code.slice(last, m.index));
    out += cls ? `<span class="${cls}">${esc(m[0])}</span>` : esc(m[0]);
    last = re.lastIndex;
  }
  return out + esc(code.slice(last));
}

/* ------------------------------------------------------------------ icons */
const svg = (d, w = 15) => `<svg width="${w}" height="${w}" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">${d}</svg>`;
const I = {
  files: svg('<path d="M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8z"/><path d="M14 3v5h5"/>', 16),
  newFile: svg('<path d="M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8z"/><path d="M14 3v5h5M12 11v6M9 14h6"/>'),
  newDir: svg('<path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/><path d="M12 10v6M9 13h6"/>'),
  refresh: svg('<path d="M21 12a9 9 0 1 1-2.6-6.4L21 8"/><path d="M21 3v5h-5"/>'),
  zip: svg('<path d="M12 4v11M7 11l5 5 5-5M5 20h14"/>'),
  close: svg('<path d="M18 6 6 18M6 6l12 12"/>'),
  rename: svg('<path d="M12 20h9"/><path d="M16.5 3.5a2.1 2.1 0 0 1 3 3L7 19l-4 1 1-4z"/>', 12),
  trash: svg('<path d="M3 6h18M8 6V4h8v2M6 6l1 14h10l1-14"/>', 12),
  addF: svg('<path d="M12 5v14M5 12h14"/>', 12),
  save: svg('<path d="M5 3h11l5 5v11a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2z"/><path d="M7 3v6h8M7 21v-7h10v7"/>', 13),
  dir: svg('<path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/>', 14),
  dirOpen: svg('<path d="M3 7a2 2 0 0 1 2-2h4l2 2h6a2 2 0 0 1 2 2v1"/><path d="M3 19 5.5 11h16L19 19z"/>', 14),
};
const FILE_COLORS = {js:'#f7df1e',ts:'#3b82f6',py:'#facc15',go:'#22d3ee',rs:'#f97316',java:'#f87171',c:'#60a5fa',php:'#a78bfa',rb:'#ef4444',sh:'#a3e635',
  html:'#fb923c',css:'#38bdf8',json:'#fbbf24',md:'#d4d4d8',yaml:'#f472b6',sql:'#facc15',txt:'#9ca3af'};
const fileIcon = (p) => `<svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="${FILE_COLORS[langOf(p)] || '#9ca3af'}" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><path d="M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8z"/><path d="M14 3v5h5"/></svg>`;

/* -------------------------------------------------------------- utilities */
const signedIn = () => { try { return !!currentUser && !isGuest; } catch { return false; } };
const uid = () => { try { return currentUser?.id || null; } catch { return null; } };
const dirOf = (p) => p.includes('/') ? p.slice(0, p.lastIndexOf('/')) : '';
const baseOf = (p) => p.split('/').pop();
const normPath = (p) => (p || '').replace(/\\/g, '/').split('/').filter((x) => x && x !== '.').join('/');
const under = (p, prefix) => p === prefix || p.startsWith(prefix + '/');
const cur = () => IDE.tabs.find((t) => t.path === IDE.active) || null;
const dirty = (t) => t && !t.binary && t.content !== t.saved;
const fmtBytes = (n) => n < 1024 ? n + ' B' : n < 1048576 ? (n / 1024).toFixed(1) + ' KB' : (n / 1048576).toFixed(1) + ' MB';
const exists = (p) => IDE.files.some((f) => f.path === p);
const isDir = (p) => IDE.files.some((f) => f.path === p && f.dir);
const enc = encodeURIComponent;
function say(msg) { try { toast(msg); } catch { alert(msg); } }

let persistTimer = null;
function persist() {
  clearTimeout(persistTimer);
  persistTimer = setTimeout(() => {
    try {
      localStorage.setItem(ST_KEY, JSON.stringify({open: IDE.open, w: app().style.getPropertyValue('--ide-w') || '', uid: IDE.uid,
        tabs: IDE.tabs.map((t) => t.path), active: IDE.active, expanded: [...IDE.expanded]}));
    } catch {}
  }, 250);
}
function restoreState() { try { return JSON.parse(localStorage.getItem(ST_KEY) || 'null'); } catch { return null; } }

/* -------------------------------------------------------------------- DOM */
const app = () => document.getElementById('appView');
let el = {};
function build() {
  const panel = document.getElementById('idePanel');
  panel.innerHTML = `
    <div class="ide-resize" title="Drag to resize"></div>
    <div class="ide-head">
      <div class="ide-title">${I.files}<span>Files</span><small data-ide="count"></small></div>
      <button class="ide-btn" data-act="newFile" title="New file" aria-label="New file">${I.newFile}</button>
      <button class="ide-btn" data-act="newDir" title="New folder" aria-label="New folder">${I.newDir}</button>
      <button class="ide-btn" data-act="refresh" title="Refresh" aria-label="Refresh files">${I.refresh}</button>
      <button class="ide-btn" data-act="zip" title="Download all as .zip" aria-label="Download all files as zip">${I.zip}</button>
      <button class="ide-btn" data-act="close" title="Close Files" aria-label="Close Files">${I.close}</button>
    </div>
    <div class="ide-body">
      <div class="ide-explorer">
        <div class="ide-sec">Explorer</div>
        <div class="ide-tree" role="tree" aria-label="Files"></div>
        <div class="ide-usage" hidden></div>
      </div>
      <div class="ide-editor">
        <div class="ide-tabs" role="tablist"></div>
        <div class="ide-code">
          <div class="ide-gutter" aria-hidden="true"><div class="gin"></div></div>
          <div class="ide-scroll">
            <pre class="ide-pre" aria-hidden="true"></pre>
            <textarea class="ide-ta" spellcheck="false" autocapitalize="off" autocomplete="off" autocorrect="off" wrap="off" aria-label="Code editor"></textarea>
          </div>
          <div class="ide-welcome"></div>
          <iframe class="ide-frame" title="Website preview" sandbox="allow-scripts allow-forms allow-modals" hidden></iframe>
        </div>
        <div class="ide-status"></div>
      </div>
    </div>`;
  const q = (s) => panel.querySelector(s);
  el = {frame: q('.ide-frame'), panel, tree: q('.ide-tree'), usage: q('.ide-usage'), tabs: q('.ide-tabs'), code: q('.ide-code'), gutter: q('.ide-gutter'),
    gin: q('.gin'), pre: q('.ide-pre'), ta: q('.ide-ta'), welcome: q('.ide-welcome'), status: q('.ide-status'),
    count: q('[data-ide=count]'), resize: q('.ide-resize')};

  panel.querySelector('.ide-head').addEventListener('click', (e) => {
    const b = e.target.closest('[data-act]'); if (!b) return;
    ({newFile: () => newFile(), newDir: () => newDir(), refresh: () => refresh(true), zip: downloadZip, close: () => toggle(false)})[b.dataset.act]?.();
  });
  bindTree(); bindTabs(); bindEditor(); bindResize();
  el.status.addEventListener('click', (e) => {
    const b = e.target.closest('[data-act]'); if (!b) return;
    if (b.dataset.act === 'save') save(cur());
    if (b.dataset.act === 'ask') askZynx();
    if (b.dataset.act === 'preview') setPreview(!IDE.previewing);
  });
  el.welcome.addEventListener('click', (e) => {
    const b = e.target.closest('[data-act]'); if (!b) return;
    if (b.dataset.act === 'signin') { try { showAuth('login'); } catch {} }
    if (b.dataset.act === 'newFile') newFile();
  });
}

/* ------------------------------------------------------------ open / load */
function toggle(force) {
  const open = force === undefined ? !IDE.open : !!force;
  if (open === IDE.open) return;
  IDE.open = open;
  app().classList.toggle('ide-open', open);
  document.getElementById('filesBtn')?.classList.toggle('on', open);
  document.getElementById('filesBtn')?.setAttribute('aria-pressed', String(open));
  if (open) { refresh(); setTimeout(() => (cur() ? el.ta : el.tree.querySelector('.ide-row'))?.focus({preventScroll: true}), 50); }
  persist();
}

function resetForUser() {
  const u = uid();
  if (u === IDE.uid) return;
  IDE.uid = u; IDE.files = []; IDE.tabs = []; IDE.active = null; IDE.loaded = false; IDE.expanded = new Set(); IDE.fresh = new Set();
  const st = restoreState();
  if (st && st.uid === u && u) { IDE.expanded = new Set(st.expanded || []); IDE._restoreTabs = st.tabs || []; IDE._restoreActive = st.active; }
  renderTabs(); loadEditor();
}

async function refresh(manual) {
  resetForUser();
  if (!signedIn()) { IDE.files = []; renderTree(); renderTabs(); loadEditor(); return; }
  if (IDE.loading) return IDE.loading;
  IDE.loading = (async () => {
    try {
      const data = await api('/api/files');
      IDE.files = data.files || []; IDE.usage = data.usage || null; IDE.loaded = true;
      // close tabs whose files vanished (unless they have unsaved edits)
      IDE.tabs = IDE.tabs.filter((t) => exists(t.path) || dirty(t));
      if (IDE.active && !cur()) IDE.active = IDE.tabs[0]?.path || null;
      renderTree(); renderTabs();
      if (IDE._restoreTabs) {
        const want = IDE._restoreTabs.filter(exists), act = IDE._restoreActive; IDE._restoreTabs = null;
        for (const p of want) await openFile(p, {quiet: true, activate: false});
        if (act && cur() == null && IDE.tabs.some((t) => t.path === act)) IDE.active = act;
        if (!IDE.active && IDE.tabs[0]) IDE.active = IDE.tabs[0].path;
        renderTabs(); loadEditor();
      } else if (!cur()) loadEditor();
      if (manual) say('Files refreshed');
    } catch (err) { if (manual) say(err.message); }
    finally { IDE.loading = null; }
  })();
  return IDE.loading;
}

/* ------------------------------------------------------------------- tree */
function treeModel() {
  const nodes = new Map(); const root = {path: '', dir: true, children: []};
  nodes.set('', root);
  const ensure = (p, dir) => {
    if (nodes.has(p)) return nodes.get(p);
    const n = {path: p, name: baseOf(p), dir, children: []};
    nodes.set(p, n); ensure(dirOf(p), true).children.push(n);
    return n;
  };
  IDE.files.forEach((f) => ensure(f.path, f.dir));
  const sort = (n) => { n.children.sort((a, b) => (b.dir - a.dir) || a.name.localeCompare(b.name, undefined, {numeric: true, sensitivity: 'base'})); n.children.forEach(sort); };
  sort(root);
  return root;
}

function renderTree() {
  const files = IDE.files.filter((f) => !f.dir).length;
  el.count.textContent = signedIn() && IDE.loaded ? `${files} file${files === 1 ? '' : 's'}` : '';
  if (!signedIn()) {
    el.tree.innerHTML = `<div class="ide-empty">Sign in to keep your code in Files. Saved files stay in your account and can be downloaded as a .zip.<br><br><button type="button" data-act="signin">Sign in</button></div>`;
    el.usage.hidden = true; return;
  }
  if (!IDE.files.length) {
    el.tree.innerHTML = `<div class="ide-empty">No files yet.<br><br>Click <b>Save</b> on any code block in the chat, or <button type="button" data-act="newFile">create a file</button>.</div>`;
  } else {
    let html = '';
    const walk = (n, depth) => {
      for (const c of n.children) {
        const open = c.dir && IDE.expanded.has(c.path);
        const cls = ['ide-row', c.path === IDE.active ? 'active' : '', IDE.fresh.has(c.path) ? 'new' : ''].join(' ');
        const acts = (c.dir ? `<button data-act="newFile" title="New file here" aria-label="New file in ${escapeHtml(c.name)}">${I.addF}</button>` : '') +
          `<button data-act="rename" title="Rename / move (F2)" aria-label="Rename ${escapeHtml(c.name)}">${I.rename}</button><button data-act="delete" title="Delete" aria-label="Delete ${escapeHtml(c.name)}">${I.trash}</button>`;
        html += `<div class="${cls}" role="treeitem" tabindex="0" draggable="true" ${c.dir ? `aria-expanded="${open}"` : ''} data-path="${escapeHtml(c.path)}" data-dir="${c.dir ? 1 : 0}" style="padding-left:${6 + depth * 12}px">` +
          `<span class="tw">${c.dir ? (open ? '▾' : '▸') : ''}</span><span class="ic">${c.dir ? (open ? I.dirOpen : I.dir) : fileIcon(c.path)}</span>` +
          `<span class="nm" title="${escapeHtml(c.path)}">${escapeHtml(c.name)}</span><span class="acts">${acts}</span></div>`;
        if (open) walk(c, depth + 1);
      }
    };
    walk(treeModel(), 0);
    el.tree.innerHTML = html;
  }
  const u = IDE.usage;
  if (u) {
    const pct = Math.min(100, Math.round((u.bytes / u.limitBytes) * 100));
    el.usage.hidden = false;
    el.usage.innerHTML = `${fmtBytes(u.bytes)} of ${fmtBytes(u.limitBytes)} used<div class="bar"><i style="width:${pct}%"></i></div>`;
  }
}

function bindTree() {
  el.tree.addEventListener('click', (e) => {
    if (e.target.closest('[data-act=signin]')) { try { showAuth('login'); } catch {} return; }
    if (e.target.closest('.ide-empty [data-act=newFile]')) { newFile(); return; }
    const row = e.target.closest('.ide-row'); if (!row) return;
    const p = row.dataset.path, isD = row.dataset.dir === '1';
    const act = e.target.closest('[data-act]')?.dataset.act;
    IDE.sel = p;
    if (act === 'rename') return renamePath(p);
    if (act === 'delete') return deletePath(p);
    if (act === 'newFile') { IDE.expanded.add(p); return newFile(p); }
    if (isD) { IDE.expanded.has(p) ? IDE.expanded.delete(p) : IDE.expanded.add(p); renderTree(); focusRow(p); persist(); }
    else openFile(p);
  });
  el.tree.addEventListener('keydown', (e) => {
    const row = e.target.closest('.ide-row'); if (!row || e.target !== row) return;
    const p = row.dataset.path;
    if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); row.click(); }
    else if (e.key === 'F2') { e.preventDefault(); renamePath(p); }
    else if (e.key === 'Delete') { e.preventDefault(); deletePath(p); }
    else if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      const rows = [...el.tree.querySelectorAll('.ide-row')]; const i = rows.indexOf(row);
      rows[Math.max(0, Math.min(rows.length - 1, i + (e.key === 'ArrowDown' ? 1 : -1)))]?.focus();
    } else if ((e.key === 'ArrowRight' || e.key === 'ArrowLeft') && row.dataset.dir === '1') {
      e.preventDefault();
      if (e.key === 'ArrowRight') IDE.expanded.add(p); else IDE.expanded.delete(p);
      renderTree(); focusRow(p); persist();
    }
  });
  // drag & drop to move files between folders
  let dragPath = null;
  el.tree.addEventListener('dragstart', (e) => { const r = e.target.closest('.ide-row'); if (!r) return; dragPath = r.dataset.path; e.dataTransfer.effectAllowed = 'move'; e.dataTransfer.setData('text/plain', dragPath); });
  el.tree.addEventListener('dragover', (e) => {
    if (!dragPath) return; e.preventDefault();
    el.tree.querySelectorAll('.drop').forEach((x) => x.classList.remove('drop'));
    const r = e.target.closest('.ide-row'); if (r) (r.dataset.dir === '1' ? r : null)?.classList.add('drop');
  });
  el.tree.addEventListener('dragleave', () => el.tree.querySelectorAll('.drop').forEach((x) => x.classList.remove('drop')));
  el.tree.addEventListener('drop', (e) => {
    if (!dragPath) return; e.preventDefault();
    el.tree.querySelectorAll('.drop').forEach((x) => x.classList.remove('drop'));
    const r = e.target.closest('.ide-row');
    const target = r ? (r.dataset.dir === '1' ? r.dataset.path : dirOf(r.dataset.path)) : '';
    const from = dragPath; dragPath = null;
    const to = normPath((target ? target + '/' : '') + baseOf(from));
    if (to !== from && !under(target, from)) movePath(from, to);
  });
  el.tree.addEventListener('dragend', () => { dragPath = null; });
}
function focusRow(p) { el.tree.querySelector(`.ide-row[data-path="${CSS.escape(p)}"]`)?.focus(); }
function expandTo(p) { let d = dirOf(p); while (d) { IDE.expanded.add(d); d = dirOf(d); } }

/* ------------------------------------------------------- file operations */
function defaultDir() {
  if (IDE.sel && isDir(IDE.sel)) return IDE.sel;
  if (IDE.sel && exists(IDE.sel)) return dirOf(IDE.sel);
  return IDE.active ? dirOf(IDE.active) : '';
}
function needSignIn() { if (signedIn()) return false; say('Sign in to save files'); try { showAuth('login'); } catch {} return true; }

async function newFile(dir) {
  if (needSignIn()) return;
  const base = dir ?? defaultDir();
  const raw = prompt('New file name (use / for folders):', base ? base + '/' : '');
  const p = normPath(raw); if (!p || p === base) return;
  if (exists(p)) { say('That name is already taken'); return; }
  try {
    await api('/api/files/content', {method: 'PUT', body: JSON.stringify({path: p, content: '', overwrite: false})});
    expandTo(p); await refresh(); await openFile(p);
  } catch (err) { say(err.message); }
}
async function newDir() {
  if (needSignIn()) return;
  const base = defaultDir();
  const p = normPath(prompt('New folder name:', base ? base + '/' : '')); if (!p || p === base) return;
  try { await api('/api/files/mkdir', {method: 'POST', body: JSON.stringify({path: p})}); expandTo(p + '/x'); await refresh(); focusRow(p); }
  catch (err) { say(err.message); }
}
async function renamePath(p) {
  const to = normPath(prompt('Rename or move to:', p)); if (!to || to === p) return;
  movePath(p, to);
}
async function movePath(from, to) {
  try {
    await api('/api/files/rename', {method: 'POST', body: JSON.stringify({from, to})});
    IDE.tabs.forEach((t) => { if (under(t.path, from)) t.path = to + t.path.slice(from.length); });
    if (IDE.active && under(IDE.active, from)) IDE.active = to + IDE.active.slice(from.length);
    IDE.expanded = new Set([...IDE.expanded].map((d) => under(d, from) ? to + d.slice(from.length) : d));
    expandTo(to); IDE.sel = to;
    await refresh(); renderTabs(); updateStatus(); persist();
  } catch (err) { say(err.message); }
}
async function deletePath(p) {
  const d = isDir(p);
  const unsaved = IDE.tabs.some((t) => under(t.path, p) && dirty(t));
  if (!confirm(`Delete ${d ? 'folder' : 'file'} "${p}"${d ? ' and everything in it' : ''}?${unsaved ? '\nUnsaved changes will be lost.' : ''}\nThis cannot be undone.`)) return;
  try {
    await api('/api/files/content?path=' + enc(p), {method: 'DELETE'});
    IDE.tabs = IDE.tabs.filter((t) => !under(t.path, p));
    if (IDE.active && under(IDE.active, p)) IDE.active = IDE.tabs[IDE.tabs.length - 1]?.path || null;
    await refresh(); renderTabs(); loadEditor(); persist();
  } catch (err) { say(err.message); }
}
function downloadZip() {
  if (needSignIn()) return;
  if (!IDE.files.some((f) => !f.dir)) { say('No files to download yet'); return; }
  const a = document.createElement('a'); a.href = '/api/files/zip'; a.download = 'zynx-files.zip';
  document.body.appendChild(a); a.click(); a.remove();
}

async function openFile(p, opts = {}) {
  let t = IDE.tabs.find((x) => x.path === p);
  if (!t || (opts.reload && !dirty(t))) {
    try {
      const data = await api('/api/files/content?path=' + enc(p));
      const fresh = {path: p, binary: !!data.binary, content: data.content ?? '', saved: data.content ?? '', size: data.size || 0, st: 0, sl: 0, ss: 0, se: 0};
      if (t) Object.assign(t, fresh); else { t = fresh; IDE.tabs.push(t); }
    } catch (err) { if (!opts.quiet) say(err.message); return; }
  }
  IDE.fresh.delete(p);
  if (opts.activate === false) return;
  activate(p);
  expandTo(p); IDE.sel = p; renderTree();
  if (!opts.noFocus) el.ta.focus({preventScroll: true});
}

function stash() {
  const t = cur(); if (!t || t.binary) return;
  t.content = el.ta.value; t.st = el.ta.scrollTop; t.sl = el.ta.scrollLeft; t.ss = el.ta.selectionStart; t.se = el.ta.selectionEnd;
}
function activate(p) { if (IDE.active !== p) stash(); IDE.active = p; renderTabs(); loadEditor(); persist(); }

async function save(t) {
  if (!t || t.binary) return;
  if (t === cur()) t.content = el.ta.value;
  const content = t.content;
  try {
    await api('/api/files/content', {method: 'PUT', body: JSON.stringify({path: t.path, content})});
    t.saved = content; renderTabs(); updateStatus();
    if (IDE.previewing) setPreview(true);
    refresh();
  } catch (err) { say(err.message); }
}

function closeTab(p) {
  const t = IDE.tabs.find((x) => x.path === p); if (!t) return;
  if (dirty(t) && !confirm(`"${baseOf(p)}" has unsaved changes. Close it anyway?`)) return;
  const i = IDE.tabs.indexOf(t);
  if (p === IDE.active) stash();
  IDE.tabs.splice(i, 1);
  if (IDE.active === p) IDE.active = (IDE.tabs[i] || IDE.tabs[i - 1])?.path || null;
  renderTabs(); loadEditor(); renderTree(); persist();
}

/* ------------------------------------------------------------------- tabs */
function renderTabs() {
  el.tabs.innerHTML = IDE.tabs.map((t) => `<div class="ide-tab${t.path === IDE.active ? ' active' : ''}${dirty(t) ? ' dirty' : ''}" role="tab" aria-selected="${t.path === IDE.active}" tabindex="0" data-path="${escapeHtml(t.path)}" title="${escapeHtml(t.path)}">` +
    `${fileIcon(t.path)}<span>${escapeHtml(baseOf(t.path))}</span><button class="x" data-close="1" aria-label="Close ${escapeHtml(baseOf(t.path))}"><span>×</span></button></div>`).join('');
  el.tabs.querySelector('.ide-tab.active')?.scrollIntoView({block: 'nearest', inline: 'nearest'});
}
function bindTabs() {
  el.tabs.addEventListener('click', (e) => {
    const tab = e.target.closest('.ide-tab'); if (!tab) return;
    if (e.target.closest('[data-close]')) { e.stopPropagation(); closeTab(tab.dataset.path); return; }
    activate(tab.dataset.path); el.ta.focus({preventScroll: true});
  });
  el.tabs.addEventListener('auxclick', (e) => { const tab = e.target.closest('.ide-tab'); if (tab && e.button === 1) closeTab(tab.dataset.path); });
  el.tabs.addEventListener('keydown', (e) => { const tab = e.target.closest('.ide-tab'); if (tab && (e.key === 'Enter' || e.key === ' ')) { e.preventDefault(); tab.click(); } });
}

/* ----------------------------------------------------------------- editor */
function loadEditor() {
  const t = cur();
  if (IDE.previewing && (!t || langOf(t.path) !== 'html')) setPreview(false, true);
  const show = !!t && !t.binary;
  el.ta.style.display = el.pre.style.display = el.gutter.style.display = show ? '' : 'none';
  el.welcome.style.display = show ? 'none' : 'flex';
  if (!t) {
    el.welcome.innerHTML = !signedIn()
      ? `<b>Your code, next to your chat</b><span>Sign in to save code from Zynx into files, edit it here and download it as a project.</span><button type="button" data-act="signin" class="ide-btn" style="width:auto;padding:0 12px;color:var(--lime)">Sign in</button>`
      : `<b>No file open</b><span>Pick a file on the left, press <b>Save</b> on a code block in the chat, or <button type="button" data-act="newFile" style="color:var(--lime);text-decoration:underline">create a new file</button>.</span><span><kbd>Ctrl</kbd> + <kbd>S</kbd> saves · <kbd>Tab</kbd> indents · <kbd>Esc</kbd> then <kbd>Tab</kbd> leaves the editor</span>`;
    el.status.innerHTML = ''; return;
  }
  if (t.binary) { el.welcome.innerHTML = `<b>${escapeHtml(baseOf(t.path))}</b><span>This file is not text, so it can't be edited here (${fmtBytes(t.size)}). It is still included in the .zip download.</span>`; updateStatus(); return; }
  el.ta.value = t.content;
  el.ta.classList.toggle('plain', t.content.length > HL_LIMIT);
  IDE.gutN = -1; IDE.curLine = -1;
  paint();
  el.ta.scrollTop = t.st; el.ta.scrollLeft = t.sl;
  try { el.ta.setSelectionRange(t.ss, t.se); } catch {}
  syncScroll(); updateStatus();
}

let paintRaf = 0;
function schedulePaint() { if (!paintRaf) paintRaf = requestAnimationFrame(() => { paintRaf = 0; paint(); }); }
function paint() {
  const t = cur(); if (!t || t.binary) return;
  const v = el.ta.value;
  el.pre.innerHTML = (v.length > HL_LIMIT ? '' : highlight(v, langOf(t.path))) + (v.endsWith('\n') || !v ? ' ' : '');
  const n = (v.match(/\n/g) || []).length + 1;
  if (n !== IDE.gutN) {
    IDE.gutN = n; IDE.curLine = -1;
    let s = ''; for (let i = 1; i <= n; i++) s += '<div>' + i + '</div>';
    el.gin.innerHTML = s;
  }
  markLine();
}
function lineCol() {
  const v = el.ta.value, pos = el.ta.selectionStart;
  let line = 1, last = -1;
  for (let i = v.indexOf('\n'); i !== -1 && i < pos; i = v.indexOf('\n', i + 1)) { line++; last = i; }
  return {line, col: pos - last};
}
function markLine() {
  const {line} = lineCol();
  if (line === IDE.curLine) return;
  el.gin.children[IDE.curLine - 1]?.classList.remove('cur');
  el.gin.children[line - 1]?.classList.add('cur');
  IDE.curLine = line;
}
function syncScroll() {
  el.pre.style.transform = `translate(${-el.ta.scrollLeft}px,${-el.ta.scrollTop}px)`;
  el.gin.style.transform = `translateY(${-el.ta.scrollTop}px)`;
}
function updateStatus() {
  const t = cur(); if (!t) { el.status.innerHTML = ''; return; }
  if (t.binary) { el.status.innerHTML = `<span>${escapeHtml(t.path)}</span>`; return; }
  const {line, col} = lineCol(), d = dirty(t);
  el.status.innerHTML = `<span title="${escapeHtml(t.path)}">${escapeHtml(t.path)}</span><span>Ln ${line}, Col ${col}</span><span>${escapeHtml(fenceLang(t.path))}</span>` +
    `<span class="${d ? 'unsaved' : 'saved'}">${d ? '● Unsaved' : 'Saved'}</span><span class="sp"></span>` +
    (langOf(t.path) === 'html' ? `<button type="button" data-act="preview" title="Run this page here">${IDE.previewing ? 'Back to code' : '▶ Preview'}</button>` : '') +
    `<button type="button" data-act="ask" title="Put this file into your message">Ask Zynx</button><button type="button" data-act="save" ${d ? '' : 'disabled style="opacity:.45"'}>Save</button>`;
}

/* HTML preview: runs the page in a sandboxed iframe (no access to Zynx or
 * the user's session). Relative stylesheets and scripts are inlined from Files. */
async function fileText(p) {
  const t = IDE.tabs.find((x) => x.path === p);
  if (t && !t.binary) return t === cur() ? el.ta.value : t.content;
  try { const d = await api('/api/files/content?path=' + enc(p)); return d.binary ? null : d.content; } catch { return null; }
}
function resolveRel(fromFile, href) {
  if (!href || /^([a-z][\w+.-]*:|\/\/|#|\/)/i.test(href)) return null;
  const parts = (dirOf(fromFile) ? dirOf(fromFile).split('/') : []);
  for (const seg of href.split(/[?#]/)[0].split('/')) {
    if (seg === '..') parts.pop(); else if (seg && seg !== '.') parts.push(seg);
  }
  return parts.join('/');
}
async function buildPreview(t) {
  const doc = new DOMParser().parseFromString(t === cur() ? el.ta.value : t.content, 'text/html');
  for (const link of doc.querySelectorAll('link[rel~="stylesheet"][href]')) {
    const p = resolveRel(t.path, link.getAttribute('href')); if (!p) continue;
    const css = await fileText(p); if (css == null) continue;
    const st = doc.createElement('style'); st.textContent = css; link.replaceWith(st);
  }
  for (const sc of doc.querySelectorAll('script[src]')) {
    const p = resolveRel(t.path, sc.getAttribute('src')); if (!p) continue;
    const js = await fileText(p); if (js == null) continue;
    const n = doc.createElement('script'); for (const a of sc.attributes) if (a.name !== 'src') n.setAttribute(a.name, a.value);
    n.textContent = js; sc.replaceWith(n);
  }
  return '<!doctype html>\n' + doc.documentElement.outerHTML;
}
async function setPreview(on, quiet) {
  const t = cur();
  IDE.previewing = !!on && !!t && langOf(t.path) === 'html';
  if (IDE.previewing) { el.frame.srcdoc = await buildPreview(t); el.frame.hidden = false; }
  else { el.frame.hidden = true; el.frame.removeAttribute('srcdoc'); }
  if (!quiet) updateStatus();
}

/* Called by index.html when the server saved files from a Zynx reply. */
function filesSaved(ev) {
  const files = ev.files || [];
  if (ev.folder) { try { const c = chats.find((x) => x.id === activeId); if (c) c.folder = ev.folder; } catch {} }
  if (ev.errors?.length) say(ev.errors[0]);
  if (!files.length) return;
  files.forEach((p) => { IDE.fresh.add(p); IDE.saved.add(p); expandTo(p); });
  const clash = IDE.tabs.filter((t) => files.includes(t.path) && dirty(t)).map((t) => baseOf(t.path));
  const main = files.find((p) => /(^|\/)index\.html$/.test(p)) || files[0];
  const desktop = window.innerWidth > 900;
  (async () => {
    if (desktop) toggle(true);
    await refresh();
    for (const t of IDE.tabs.filter((x) => files.includes(x.path) && !dirty(x) && x.path !== main)) await openFile(t.path, {reload: true, activate: false, quiet: true});
    if (desktop) {
      await openFile(main, {reload: true, noFocus: true});
      if (langOf(main) === 'html') setPreview(true);
    }
  })();
  say(clash.length ? `Zynx updated ${clash.join(', ')} — you have unsaved edits there` : `Saved ${files.length} file${files.length === 1 ? '' : 's'} to ${ev.folder}/ in Files`);
}
window.ZynxFiles = {saved: filesSaved};

function insertText(text) {
  const ta = el.ta; ta.focus();
  // execCommand keeps the browser's undo stack working
  if (!document.execCommand('insertText', false, text)) {
    ta.setRangeText(text, ta.selectionStart, ta.selectionEnd, 'end');
    ta.dispatchEvent(new Event('input'));
  }
}
function indentLines(outdent) {
  const ta = el.ta, v = ta.value;
  const s = v.lastIndexOf('\n', ta.selectionStart - 1) + 1;
  let e = ta.selectionEnd; if (e > s && v[e - 1] === '\n') e--;
  const le = v.indexOf('\n', e); const end = le === -1 ? v.length : le;
  const block = v.slice(s, end).split('\n');
  const out = block.map((l) => outdent ? l.replace(/^( {1,2}|\t)/, '') : '  ' + l).join('\n');
  ta.setSelectionRange(s, end); insertText(out); ta.setSelectionRange(s, s + out.length);
}
let escPressed = false;
function bindEditor() {
  const ta = el.ta;
  ta.addEventListener('input', () => {
    const t = cur(); if (!t) return;
    t.content = ta.value;
    const wasDirty = el.tabs.querySelector('.ide-tab.active')?.classList.contains('dirty');
    if (wasDirty !== dirty(t)) renderTabs();
    schedulePaint(); updateStatus();
  });
  ta.addEventListener('scroll', syncScroll);
  ['keyup', 'click', 'select'].forEach((ev) => ta.addEventListener(ev, () => { markLine(); updateStatus(); }));
  ta.addEventListener('keydown', (e) => {
    const mod = e.ctrlKey || e.metaKey;
    if (mod && e.key.toLowerCase() === 's') { e.preventDefault(); save(cur()); return; }
    if (e.key === 'Escape') { escPressed = true; return; }
    if (e.key === 'Tab' && !mod && !e.altKey) {
      if (escPressed) { escPressed = false; return; } // let focus move on
      e.preventDefault();
      const multi = ta.value.slice(ta.selectionStart, ta.selectionEnd).includes('\n');
      if (multi || e.shiftKey) indentLines(e.shiftKey); else insertText('  ');
      return;
    }
    escPressed = false;
    if (e.key === 'Enter' && !mod && !e.altKey && !e.shiftKey) {
      const v = ta.value, pos = ta.selectionStart;
      const ls = v.lastIndexOf('\n', pos - 1) + 1;
      const line = v.slice(ls, pos);
      let ind = (line.match(/^[ \t]*/) || [''])[0];
      const prev = line.trimEnd().slice(-1);
      const next = v[ta.selectionEnd];
      if ('{[('.includes(prev) && prev) {
        e.preventDefault();
        const pair = {'{': '}', '[': ']', '(': ')'}[prev];
        if (next === pair) { insertText('\n' + ind + '  ' + '\n' + ind); const p = ta.selectionStart - ind.length - 1; ta.setSelectionRange(p, p); }
        else insertText('\n' + ind + '  ');
        return;
      }
      if (prev === ':' && langOf(cur()?.path || '') === 'py') ind += '    ';
      e.preventDefault(); insertText('\n' + ind);
    }
  });
}

function bindResize() {
  el.resize.addEventListener('pointerdown', (e) => {
    e.preventDefault(); el.resize.setPointerCapture(e.pointerId); el.resize.classList.add('drag');
    const move = (ev) => {
      const max = Math.min(window.innerWidth * 0.78, window.innerWidth - 380);
      const w = Math.max(320, Math.min(max, window.innerWidth - ev.clientX));
      app().style.setProperty('--ide-w', w + 'px');
    };
    const up = () => { el.resize.classList.remove('drag'); el.resize.removeEventListener('pointermove', move); el.resize.removeEventListener('pointerup', up); persist(); };
    el.resize.addEventListener('pointermove', move); el.resize.addEventListener('pointerup', up);
  });
}

/* ------------------------------------------------------- chat integration */
function askZynx() {
  const t = cur(); if (!t || t.binary) return;
  const content = el.ta.value;
  if (content.length > ASK_LIMIT) { say(`This file is too long to send in one message (max about ${ASK_LIMIT.toLocaleString()} characters)`); return; }
  const fence = content.includes('```') ? '````' : '```';
  const input = document.getElementById('input');
  const text = `Here is \`${t.path}\`:\n\n${fence}${fenceLang(t.path)}\n${content.replace(/\n$/, '')}\n${fence}\n\n`;
  input.value = text + input.value;
  try { autoResize(); updateSendState(); } catch {}
  input.focus(); input.setSelectionRange(input.value.length, input.value.length);
  if (window.innerWidth <= 900) toggle(false);
}

const PATH_RE = /([\w@~+-][\w@~+.-]*(?:\/[\w@~+.-]+)*\.[A-Za-z0-9]{1,10}|Dockerfile|Makefile)/;
const EXTRA_EXT = W('txt env lock cfg conf gitignore dockerignore editorconfig csv tsv log graphql gql proto mod sum gradle properties bat cmd r jl ex exs erl hs ml clj scala zig nim tf hcl');
const JS_FRAMEWORKS = W('node next vue nuxt express three d3 chart react angular ember backbone p5 alpine solid svelte deno meteor nest knockout');
function plausible(p) {
  const e = extOf(p), b = baseOf(p);
  if (b === 'Dockerfile' || b === 'Makefile') return true;
  if (!Object.hasOwn(EXT_LANG, e) && !EXTRA_EXT.has(e)) return false;
  // "Node.js", "Vue.js", "Next.js" are frameworks, not files
  if (!p.includes('/') && /\.js$/i.test(b) && JS_FRAMEWORKS.has(b.slice(0, -3).toLowerCase())) return false;
  return !/^https?:/.test(p) && !/^\d+(\.\d+)+$/.test(p);
}
function detectName(div) {
  const lang = (div.dataset.lang || '').toLowerCase();
  const info = (div.dataset.info || '').trim();
  const code = div.querySelector('code')?.textContent || '';
  const clean = (p) => normPath(p.replace(/^[`'"*]+|[`'"*:,]+$/g, ''));
  // 1. fence info string: ```js src/app.js   ```js title="app.js"   ```app.py   ```src/app.js
  const whole = (lang + (div.dataset.info || '')).trim();
  let m = info.match(/(?:title|file|filename|name|path)\s*=\s*["']?([^"'\s]+)/i);
  if (m && plausible(clean(m[1]))) return {path: clean(m[1]), sure: true};
  if (/[./]/.test(whole) && !/\s/.test(whole) && PATH_RE.test(whole) && plausible(clean(whole))) return {path: clean(whole), sure: true};
  m = info.match(/^\s*:?\s*(\S+)/);
  if (m && PATH_RE.test(m[1]) && m[1].includes('.') && plausible(clean(m[1]))) return {path: clean(m[1]), sure: true};
  // 2. a short line right before the block that ends with a file name: "**`src/app.js`**", "Create index.html:"
  const prev = div.previousElementSibling;
  if (prev && /^(P|H\d)$/.test(prev.tagName)) {
    const lines = prev.textContent.trim().split('\n');
    const last = lines[lines.length - 1].trim();
    m = last.length <= 140 && last.match(new RegExp(PATH_RE.source + '[`*_)\\s]*:?\\s*$'));
    if (m && plausible(clean(m[1]))) return {path: clean(m[1]), sure: true};
  }
  // 3. a comment on the first line: "// file: src/app.js", "# app.py"
  const first = code.split('\n', 1)[0];
  m = first.match(/^\s*(?:\/\/|#|<!--|\/\*|--|;)\s*(?:file(?:name)?\s*:\s*)?([\w@~+./-]+\.[A-Za-z0-9]{1,10})\s*(?:-->|\*\/)?\s*$/i);
  if (m && plausible(clean(m[1]))) return {path: clean(m[1]), sure: true};
  // 4. fallback: snippet.<ext>
  const ext = LANG_EXT[lang] || (/^[a-z0-9]{1,6}$/.test(lang) ? lang : 'txt');
  if (ext === 'Dockerfile' || ext === 'Makefile') return {path: ext, sure: false};
  let name = `snippet.${ext}`, i = 2;
  while (exists(name)) name = `snippet-${i++}.${ext}`;
  return {path: name, sure: false};
}

async function saveCode(items, ask) {
  if (needSignIn()) return;
  await (IDE.loaded ? null : refresh());
  if (ask) {
    const it = items[0];
    const p = normPath(prompt('Save to Files as:', it.path)); if (!p) return;
    it.path = p;
    if (isDir(p)) { say('A folder with that name already exists'); return; }
    if (exists(p) && !confirm(`"${p}" already exists in Files. Replace it?`)) return;
  } else {
    const clash = items.filter((x) => exists(x.path)).map((x) => x.path);
    const list = items.map((x) => '  • ' + x.path).join('\n');
    if (!confirm(`Save ${items.length} files to Files?\n${list}${clash.length ? `\n\nThese will be replaced: ${clash.join(', ')}` : ''}`)) return;
  }
  let ok = 0;
  for (const it of items) {
    try {
      await api('/api/files/content', {method: 'PUT', body: JSON.stringify({path: it.path, content: it.content})});
      ok++; IDE.fresh.add(it.path); expandTo(it.path);
      const t = IDE.tabs.find((x) => x.path === it.path);
      if (t && !dirty(t)) { t.content = t.saved = it.content; if (t === cur()) loadEditor(); }
    } catch (err) { say(`${it.path}: ${err.message}`); }
  }
  if (!ok) return;
  toggle(true);
  await refresh();
  await openFile(items[0].path, {reload: true, noFocus: true});
  say(ok === 1 ? `Saved ${items[0].path}` : `Saved ${ok} files`);
}

const codeOf = (div) => (div.querySelector('code')?.textContent || '').replace(/\n?$/, '\n');
function decorate() {
  document.querySelectorAll('#messages .msg.assistant:not(.streaming) .code:not([data-ide])').forEach((div) => {
    div.dataset.ide = '1';
    const name = detectName(div);
    let folder = ''; try { folder = chats.find((c) => c.id === activeId)?.folder || ''; } catch {}
    if (folder && !under(name.path, folder)) name.path = folder + '/' + name.path;
    div.dataset.file = name.path; div.dataset.sure = name.sure ? '1' : '';
    const head = div.querySelector('.code-head'), copy = head?.querySelector('.code-copy');
    if (!head || !copy) return;
    if (name.sure) head.firstElementChild.innerHTML = `${escapeHtml(div.dataset.lang || 'code')} · <span class="code-file">${escapeHtml(name.path)}</span>`;
    const box = document.createElement('div'); box.className = 'code-btns';
    const btn = document.createElement('button'); btn.type = 'button'; btn.className = 'code-save';
    btn.title = name.sure ? `Save as ${name.path} in Files` : 'Save to Files'; btn.innerHTML = I.save + (IDE.saved.has(name.path) ? 'Saved ✓' : 'Save');
    head.insertBefore(box, copy); box.append(btn, copy);
  });
  document.querySelectorAll('#messages .msg.assistant:not(.streaming) .msg-actions:not([data-ide])').forEach((acts) => {
    acts.dataset.ide = '1';
    const named = [...acts.closest('.msg').querySelectorAll('.code[data-sure="1"]')];
    const uniq = new Set(named.map((d) => d.dataset.file));
    if (uniq.size < 2) return;
    const b = document.createElement('button'); b.type = 'button'; b.className = 'ide-saveall';
    b.innerHTML = I.save + `Save ${uniq.size} files`;
    acts.appendChild(b);
  });
}

document.addEventListener('click', (e) => {
  const one = e.target.closest('.code-save');
  if (one) { const div = one.closest('.code'); saveCode([{path: div.dataset.file, content: codeOf(div)}], true); return; }
  const all = e.target.closest('.ide-saveall');
  if (all) {
    const seen = new Map();
    all.closest('.msg').querySelectorAll('.code[data-sure="1"]').forEach((d) => seen.set(d.dataset.file, codeOf(d))); // later blocks win
    saveCode([...seen].map(([path, content]) => ({path, content})), false);
  }
});

/* ------------------------------------------------------------------- boot */
function boot() {
  const panel = document.getElementById('idePanel'), btn = document.getElementById('filesBtn');
  if (!panel || !btn) return;
  build();
  btn.addEventListener('click', () => toggle());
  const msgs = document.getElementById('messages');
  if (msgs) {
    let raf = 0;
    new MutationObserver(() => { if (!raf) raf = requestAnimationFrame(() => { raf = 0; decorate(); }); }).observe(msgs, {childList: true, subtree: true});
  }
  window.addEventListener('beforeunload', (e) => { stash(); if (IDE.tabs.some(dirty)) { e.preventDefault(); e.returnValue = ''; } });
  window.addEventListener('focus', () => { if (IDE.open && signedIn()) refresh(); });
  document.addEventListener('keydown', (e) => {
    if (e.key === 'Escape' && IDE.open && window.innerWidth <= 900 && !el.panel.contains(document.activeElement)) toggle(false);
  });
  const st = restoreState();
  if (st?.w) app().style.setProperty('--ide-w', st.w);
  if (st?.open) {
    // wait until index.html has decided whether the user is signed in
    let tries = 0;
    const wait = setInterval(() => {
      tries++;
      const ready = app().style.display !== 'none' && (signedIn() || (() => { try { return isGuest; } catch { return false; } })());
      if (ready || tries > 60) { clearInterval(wait); if (ready && window.innerWidth > 900) toggle(true); }
    }, 250);
  }
  // reset tabs when the account changes (login / logout)
  let lastUid = uid();
  setInterval(() => { const u = uid(); if (u !== lastUid) { lastUid = u; if (IDE.open) refresh(); else resetForUser(); } }, 1500);
}
if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', boot); else boot();
})();
