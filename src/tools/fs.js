'use strict';
const fs = require('fs');
const path = require('path');

const MAX_READ_LINES = 400;
const MAX_RESULT = 14000;
const IGNORED = new Set(['.git', 'node_modules', '.zynx', 'dist', 'build', '.next', 'target', '__pycache__', '.venv', 'venv']);

function trunc(s, n = MAX_RESULT) {
  s = String(s == null ? '' : s);
  return s.length > n ? s.slice(0, n) + `\n... [truncated ${s.length - n} chars]` : s;
}
function isBinary(buf) {
  const n = Math.min(buf.length, 8000);
  for (let i = 0; i < n; i++) if (buf[i] === 0) return true;
  return false;
}
function globToRegex(glob) {
  const g = String(glob).replace(/\\/g, '/');
  let re = '^';
  for (let i = 0; i < g.length; i++) {
    const c = g[i];
    if (c === '*') {
      if (g[i + 1] === '*') { re += '.*'; i++; if (g[i + 1] === '/') i++; }
      else re += '[^/]*';
    } else if (c === '?') re += '[^/]';
    else if ('\\^$.|+()[]{}'.includes(c)) re += '\\' + c;
    else re += c;
  }
  return new RegExp(re + '$');
}
function walk(dir, out, opts = {}) {
  const max = opts.max || 2000;
  let entries;
  try { entries = fs.readdirSync(dir, { withFileTypes: true }); } catch { return; }
  for (const e of entries) {
    if (out.length >= max) return;
    if (opts.ignored !== false && IGNORED.has(e.name)) continue;
    const full = path.join(dir, e.name);
    if (e.isDirectory()) { out.push(full + path.sep); walk(full, out, opts); }
    else if (e.isFile()) out.push(full);
  }
}
function lineDiff(oldText, newText, label = '') {
  const A = String(oldText).split('\n');
  const B = String(newText).split('\n');
  if (A.length * B.length > 1_000_000) return '[diff too large]';
  const n = A.length, m = B.length;
  const dp = new Int32Array((n + 1) * (m + 1));
  const at = (i, j) => i * (m + 1) + j;
  for (let i = n - 1; i >= 0; i--) {
    for (let j = m - 1; j >= 0; j--) {
      dp[at(i, j)] = A[i] === B[j] ? dp[at(i + 1, j + 1)] + 1 : Math.max(dp[at(i + 1, j)], dp[at(i, j + 1)]);
    }
  }
  const out = [`--- a/${label}`, `+++ b/${label}`];
  let i = 0, j = 0, hunk = 0;
  while (i < n || j < m) {
    if (i < n && j < m && A[i] === B[j]) { i++; j++; continue; }
    const hunkLines = [];
    while (i < n || j < m) {
      if (i < n && j < m && A[i] === B[j]) break;
      if (j < m && (i >= n || dp[at(i, j + 1)] >= dp[at(i + 1, j)])) { hunkLines.push('+' + B[j]); j++; }
      else { hunkLines.push('-' + A[i]); i++; }
      if (hunkLines.length > 400) break;
    }
    hunk++;
    out.push(`@@ hunk ${hunk} @@`);
    out.push(...hunkLines);
  }
  return out.join('\n');
}

function fsTools(ctx) {
  const { ws, permissions } = ctx;
  const tool = (name, description, params, readOnly, category, run) => ({ name, description, params, readOnly, permission: category, run });
  const readCat = (args) => ({ category: 'read', detail: args.path, path: args.path });

  return [
    tool('read_file', 'Read a text file with line numbers (paginated).', '{"path":"src/app.js","start":1,"end":200}', true, readCat,
      (a) => {
        const file = ws.resolve(a.path);
        const st = fs.statSync(file);
        if (st.isDirectory()) throw new Error(a.path + ' is a directory; use read_directory');
        const buf = fs.readFileSync(file);
        if (isBinary(buf)) return `[binary file: ${buf.length} bytes]`;
        const lines = buf.toString(a.encoding || 'utf8').split('\n');
        const start = Math.max(1, Number(a.start) || 1);
        const end = Math.min(lines.length, Number(a.end) || start + MAX_READ_LINES - 1, start + MAX_READ_LINES - 1);
        const out = [];
        for (let i = start; i <= end; i++) out.push(String(i).padStart(5) + ' | ' + lines[i - 1]);
        return trunc(out.join('\n') + (end < lines.length ? `\n... (${lines.length - end} more lines)` : ''));
      }),

    tool('read_directory', 'List a directory tree.', '{"path":".","depth":2}', true, readCat,
      (a) => {
        const dir = ws.resolve(a.path || '.');
        const depth = Math.max(1, Math.min(5, Number(a.depth) || 2));
        const out = [];
        const rec = (d, lvl) => {
          if (lvl > depth || out.length > 500) return;
          let entries;
          try { entries = fs.readdirSync(d, { withFileTypes: true }); } catch { return; }
          for (const e of entries) {
            if (IGNORED.has(e.name)) continue;
            const full = path.join(d, e.name);
            out.push('  '.repeat(lvl - 1) + e.name + (e.isDirectory() ? '/' : ''));
            if (e.isDirectory() && lvl < depth) rec(full, lvl + 1);
          }
        };
        rec(dir, 1);
        return trunc(out.join('\n')) || '(empty)';
      }),

    tool('write_file', 'Create or overwrite a file.', '{"path":"src/new.js","content":"..."}', false, (a) => ({ category: 'write', detail: a.path, path: a.path }),
      (a) => {
        const file = ws.resolve(a.path);
        fs.mkdirSync(path.dirname(file), { recursive: true });
        const content = String(a.content == null ? '' : a.content);
        fs.writeFileSync(file, content, 'utf8');
        return `Wrote ${ws.rel(file)} (${content.length} chars, ${content.split('\n').length} lines)`;
      }),

    tool('edit_file', 'Replace exact text in a file (must be unique).', '{"path":"src/app.js","old":"exact","new":"replacement"}', false, (a) => ({ category: 'write', detail: a.path, path: a.path }),
      (a) => {
        const file = ws.resolve(a.path);
        const src = fs.readFileSync(file, 'utf8');
        const oldText = String(a.old == null ? '' : a.old);
        if (!oldText) throw new Error('edit_file requires "old"');
        const idx = src.indexOf(oldText);
        if (idx < 0) throw new Error('Text not found in ' + a.path);
        if (src.indexOf(oldText, idx + 1) >= 0) throw new Error('Text appears more than once; include more context');
        const next = src.slice(0, idx) + String(a.new == null ? '' : a.new) + src.slice(idx + oldText.length);
        fs.writeFileSync(file, next, 'utf8');
        return `Edited ${ws.rel(file)} (${oldText.length} → ${String(a.new || '').length} chars)`;
      }),

    tool('apply_patch', 'Apply one or more validated edits atomically.', '{"patches":[{"path":"a.js","old":"...","new":"..."}]}', false, () => ({ category: 'write', detail: 'apply_patch' }),
      (a) => {
        const patches = Array.isArray(a.patches) ? a.patches : [{ path: a.path, old: a.old, new: a.new }];
        if (!patches.length) throw new Error('No patches');
        const prepared = [];
        for (const p of patches) {
          const file = ws.resolve(p.path);
          const src = fs.readFileSync(file, 'utf8');
          const oldText = String(p.old == null ? '' : p.old);
          if (!oldText) throw new Error('Patch for ' + p.path + ' has no "old"');
          const idx = src.indexOf(oldText);
          if (idx < 0) throw new Error('Text not found in ' + p.path);
          if (src.indexOf(oldText, idx + 1) >= 0) throw new Error('Text appears more than once in ' + p.path);
          prepared.push({ file, src, idx, oldText, newText: String(p.new == null ? '' : p.new) });
        }
        for (const p of prepared) fs.writeFileSync(p.file, p.src.slice(0, p.idx) + p.newText + p.src.slice(p.idx + p.oldText.length), 'utf8');
        return 'Applied ' + prepared.length + ' patch(es): ' + prepared.map(p => ws.rel(p.file)).join(', ');
      }),

    tool('create_directory', 'Create a directory (recursive).', '{"path":"src/components"}', false, (a) => ({ category: 'write', detail: a.path, path: a.path }),
      (a) => { const d = ws.resolve(a.path); fs.mkdirSync(d, { recursive: true }); return 'Created ' + ws.rel(d); }),

    tool('move_file', 'Move or rename a file/directory.', '{"from":"a.js","to":"b.js"}', false, (a) => ({ category: 'write', detail: a.from + ' → ' + a.to, path: a.from }),
      (a) => {
        const from = ws.resolve(a.from), to = ws.resolve(a.to);
        fs.mkdirSync(path.dirname(to), { recursive: true });
        fs.renameSync(from, to);
        return `Moved ${ws.rel(from)} → ${ws.rel(to)}`;
      }),

    tool('rename_file', 'Rename a file in place.', '{"path":"a.js","name":"b.js"}', false, (a) => ({ category: 'write', detail: a.path, path: a.path }),
      (a) => {
        const from = ws.resolve(a.path);
        const to = path.join(path.dirname(from), path.basename(String(a.name)));
        if (to !== ws.root && !to.startsWith(ws.root + path.sep)) throw new Error('Invalid target');
        if (fs.existsSync(to)) throw new Error('Target already exists: ' + ws.rel(to));
        fs.renameSync(from, to);
        return `Renamed → ${ws.rel(to)}`;
      }),

    tool('delete_file', 'Delete a file or directory.', '{"path":"old.js","recursive":false}', false, (a) => ({ category: 'delete', detail: a.path, path: a.path }),
      (a) => {
        const target = ws.resolve(a.path);
        if (target === ws.root) throw new Error('Refusing to delete the project root');
        const st = fs.statSync(target);
        if (st.isDirectory()) {
          if (!a.recursive) throw new Error('Directory not empty; pass "recursive": true');
          fs.rmSync(target, { recursive: true, force: true });
        } else fs.unlinkSync(target);
        return 'Deleted ' + ws.rel(target);
      }),

    tool('glob_search', 'Find files by glob pattern (e.g. "**/*.js").', '{"pattern":"**/*.ts","path":"."}', true, readCat,
      (a) => {
        const dir = ws.resolve(a.path || '.');
        const re = globToRegex(a.pattern || '**/*');
        const files = [];
        walk(dir, files, { max: 2000 });
        const hits = files.filter(f => !f.endsWith(path.sep)).filter(f => re.test(path.relative(ws.root, f).replace(/\\/g, '/')) || re.test(path.basename(f)));
        return trunc(hits.map(f => ws.rel(f)).join('\n')) || 'No matches';
      }),

    tool('grep_search', 'Search file contents with a regex.', '{"pattern":"TODO","path":".","include":"*.js"}', true, readCat,
      (a) => {
        const dir = ws.resolve(a.path || '.');
        let re;
        try { re = new RegExp(String(a.pattern || ''), 'i'); } catch (e) { throw new Error('Invalid regex: ' + e.message); }
        const include = a.include ? globToRegex(a.include) : null;
        const files = [];
        walk(dir, files, { max: 2000 });
        const hits = [];
        for (const f of files) {
          if (f.endsWith(path.sep)) continue;
          const rel = path.relative(ws.root, f).replace(/\\/g, '/');
          if (include && !include.test(rel) && !include.test(path.basename(f))) continue;
          let st; try { st = fs.statSync(f); } catch { continue; }
          if (st.size > 2 * 1024 * 1024) continue;
          let txt; try { txt = fs.readFileSync(f, 'utf8'); } catch { continue; }
          if (txt.includes('\u0000')) continue;
          txt.split('\n').forEach((line, i) => {
            if (hits.length < 80 && re.test(line)) hits.push(rel + ':' + (i + 1) + ': ' + line.trim().slice(0, 240));
          });
          if (hits.length >= 80) break;
        }
        return trunc(hits.join('\n')) || 'No matches';
      }),

    tool('file_metadata', 'Get file size, type, dates and line count.', '{"path":"src/app.js"}', true, readCat,
      (a) => {
        const file = ws.resolve(a.path);
        const st = fs.statSync(file);
        const out = { path: ws.rel(file), type: st.isDirectory() ? 'directory' : 'file', size: st.size, modified: st.mtime.toISOString(), created: st.birthtime.toISOString() };
        if (st.isFile() && st.size < 2 * 1024 * 1024) {
          const buf = fs.readFileSync(file);
          out.binary = isBinary(buf);
          if (!out.binary) out.lines = buf.toString('utf8').split('\n').length;
        }
        return JSON.stringify(out, null, 2);
      }),

    tool('file_diff', 'Diff a file against given content or another file.', '{"path":"src/app.js","content":"..."}', true, readCat,
      (a) => {
        const file = ws.resolve(a.path);
        const current = fs.readFileSync(file, 'utf8');
        let other;
        if (a.against) other = fs.readFileSync(ws.resolve(a.against), 'utf8');
        else other = String(a.content == null ? '' : a.content);
        return trunc(lineDiff(current, other, ws.rel(file)));
      }),
  ];
}

module.exports = { fsTools, globToRegex, isBinary, lineDiff, walk, IGNORED };
