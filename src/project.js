'use strict';
const fs = require('fs');
const path = require('path');

const IGNORED = new Set(['.git', 'node_modules', '.zynx', 'dist', 'build', '.next', 'target', '__pycache__', '.venv', 'venv', '.cache', 'coverage']);
const MAX_FILES = 3000;
const MAX_FILE_SIZE = 1024 * 1024;

const LANGS = {
  '.js': 'JavaScript', '.mjs': 'JavaScript', '.cjs': 'JavaScript', '.jsx': 'JavaScript',
  '.ts': 'TypeScript', '.tsx': 'TypeScript', '.py': 'Python', '.go': 'Go', '.rs': 'Rust',
  '.java': 'Java', '.cs': 'C#', '.c': 'C', '.h': 'C', '.cpp': 'C++', '.hpp': 'C++',
  '.rb': 'Ruby', '.php': 'PHP', '.swift': 'Swift', '.kt': 'Kotlin', '.scala': 'Scala',
  '.sh': 'Shell', '.ps1': 'PowerShell', '.sql': 'SQL', '.html': 'HTML', '.css': 'CSS',
  '.json': 'JSON', '.yml': 'YAML', '.yaml': 'YAML', '.md': 'Markdown', '.toml': 'TOML',
};

const CONFIG_FILES = ['package.json', 'requirements.txt', 'pyproject.toml', 'Cargo.toml', 'go.mod', 'pom.xml', 'build.gradle', 'Dockerfile', 'docker-compose.yml', 'docker-compose.yaml', '.env.example', 'tsconfig.json', 'vite.config.js', 'next.config.js'];

function detectLang(file) { return LANGS[path.extname(file).toLowerCase()] || null; }

function walk(root) {
  const out = [];
  const rec = (dir) => {
    if (out.length >= MAX_FILES) return;
    let entries;
    try { entries = fs.readdirSync(dir, { withFileTypes: true }); } catch { return; }
    for (const e of entries) {
      if (out.length >= MAX_FILES) return;
      if (IGNORED.has(e.name)) continue;
      const full = path.join(dir, e.name);
      if (e.isDirectory()) rec(full);
      else if (e.isFile()) {
        try { const st = fs.statSync(full); if (st.size <= MAX_FILE_SIZE) out.push({ full, st }); } catch {}
      }
    }
  };
  rec(root);
  return out;
}

function extractSymbols(text, lang) {
  const syms = [];
  const push = (name, kind, line) => { if (name && syms.length < 300) syms.push({ name, kind, line }); };
  const lines = text.split('\n');
  for (let i = 0; i < lines.length; i++) {
    const l = lines[i];
    let m;
    if (lang === 'JavaScript' || lang === 'TypeScript') {
      if ((m = l.match(/^\s*(?:export\s+)?(?:default\s+)?(?:async\s+)?function\s+(\w+)/))) push(m[1], 'function', i + 1);
      else if ((m = l.match(/^\s*(?:export\s+)?(?:default\s+)?class\s+(\w+)/))) push(m[1], 'class', i + 1);
      else if ((m = l.match(/^\s*(?:export\s+)?(?:const|let|var)\s+(\w+)\s*=\s*(?:async\s*)?(?:\([^)]*\)|\w+)\s*=>/))) push(m[1], 'function', i + 1);
      else if ((m = l.match(/^\s*(?:module\.)?exports\.(\w+)\s*=/))) push(m[1], 'export', i + 1);
      else if ((m = l.match(/^\s*(?:export\s+)?(?:interface|type)\s+(\w+)/))) push(m[1], 'type', i + 1);
    } else if (lang === 'Python') {
      if ((m = l.match(/^\s*(?:async\s+)?def\s+(\w+)/))) push(m[1], 'function', i + 1);
      else if ((m = l.match(/^\s*class\s+(\w+)/))) push(m[1], 'class', i + 1);
    } else if (lang === 'Go') {
      if ((m = l.match(/^\s*func\s+(?:\([^)]*\)\s*)?(\w+)/))) push(m[1], 'function', i + 1);
      else if ((m = l.match(/^\s*type\s+(\w+)/))) push(m[1], 'type', i + 1);
    } else if (lang === 'Rust') {
      if ((m = l.match(/^\s*(?:pub\s+)?(?:async\s+)?fn\s+(\w+)/))) push(m[1], 'function', i + 1);
      else if ((m = l.match(/^\s*(?:pub\s+)?(struct|enum|trait)\s+(\w+)/))) push(m[2], m[1], i + 1);
    } else if (lang === 'Java' || lang === 'C#') {
      if ((m = l.match(/^\s*(?:public|private|protected)?\s*(?:static\s+)?(?:final\s+)?(?:class|interface|enum|record)\s+(\w+)/))) push(m[1], 'type', i + 1);
      else if ((m = l.match(/^\s*(?:public|private|protected|internal)[\w\s<>\[\],]*\s(\w+)\s*\(/))) push(m[1], 'method', i + 1);
    } else if (lang === 'Ruby') {
      if ((m = l.match(/^\s*def\s+(\w+)/))) push(m[1], 'function', i + 1);
      else if ((m = l.match(/^\s*(?:class|module)\s+(\w+)/))) push(m[1], 'class', i + 1);
    }
  }
  return syms;
}

function extractImports(text, lang) {
  const imports = new Set();
  const lines = text.split('\n').slice(0, 4000);
  for (const l of lines) {
    let m;
    if ((m = l.match(/require\(\s*['"]([^'"]+)['"]\s*\)/))) imports.add(m[1]);
    else if ((m = l.match(/^\s*import\s+(?:[\w*{}\s,]+\s+from\s+)?['"]([^'"]+)['"]/))) imports.add(m[1]);
    else if ((m = l.match(/^\s*from\s+([\w.]+)\s+import\b/))) imports.add(m[1]);
    else if ((m = l.match(/^\s*import\s+([\w.]+)/)) && lang === 'Python') imports.add(m[1]);
    else if ((m = l.match(/^\s*import\s+(?:\(\s*)?["']([^"']+)["']/)) && lang === 'Go') imports.add(m[1]);
    else if ((m = l.match(/^\s*use\s+([\w:]+)/)) && lang === 'Rust') imports.add(m[1]);
    else if ((m = l.match(/^\s*#include\s+[<"]([^>"]+)[>"]/))) imports.add(m[1]);
  }
  return [...imports];
}

function extractEndpoints(text, lang) {
  const out = [];
  const re = [
    /\b(?:app|router|server)\.(get|post|put|patch|delete|use)\(\s*['"`]([^'"`]+)['"`]/g,
    /@(?:app|router|bp)\.(get|post|put|patch|delete|route)\(\s*['"]([^'"]+)['"]/g,
    /\bHandleFunc\(\s*"([^"]+)"/g,
    /\b(?:Get|Post|Put|Patch|Delete)\(\s*"([^"]+)"/g,
  ];
  for (const r of re) {
    let m;
    while ((m = r.exec(text)) && out.length < 200) {
      out.push(m.length >= 3 ? `${String(m[1]).toUpperCase()} ${m[2]}` : `ROUTE ${m[1]}`);
    }
  }
  return out;
}

function readConfigs(root) {
  const cfgs = {};
  for (const name of CONFIG_FILES) {
    const p = path.join(root, name);
    try {
      if (!fs.existsSync(p)) continue;
      const text = fs.readFileSync(p, 'utf8').slice(0, 20000);
      if (name === 'package.json') {
        const j = JSON.parse(text);
        cfgs[name] = { name: j.name, version: j.version, scripts: Object.keys(j.scripts || {}), dependencies: Object.keys({ ...(j.dependencies || {}), ...(j.devDependencies || {}) }).slice(0, 40) };
      } else if (name === '.env.example') {
        cfgs[name] = text.split('\n').map(l => l.split('=')[0].trim()).filter(l => l && !l.startsWith('#')).slice(0, 40);
      } else {
        cfgs[name] = text.split('\n').slice(0, 30).join('\n');
      }
    } catch {}
  }
  return cfgs;
}

function buildIndex(root, { incremental = true } = {}) {
  const cacheFile = path.join(root, '.zynx', 'cache', 'index.json');
  let cache = null;
  if (incremental) { try { cache = JSON.parse(fs.readFileSync(cacheFile, 'utf8')); } catch {} }
  const files = {};
  const entries = walk(root);
  let reused = 0;
  for (const { full, st } of entries) {
    const rel = path.relative(root, full).replace(/\\/g, '/');
    const lang = detectLang(full);
    if (!lang) continue;
    const key = rel;
    if (cache && cache.files && cache.files[key] && cache.files[key].mtime === st.mtimeMs && cache.files[key].size === st.size) {
      files[key] = cache.files[key];
      reused++;
      continue;
    }
    let text;
    try { text = fs.readFileSync(full, 'utf8'); } catch { continue; }
    if (text.includes('\u0000')) continue;
    files[key] = {
      mtime: st.mtimeMs, size: st.size, lang,
      symbols: extractSymbols(text, lang),
      imports: extractImports(text, lang),
      endpoints: extractEndpoints(text, lang),
      lines: text.split('\n').length,
    };
  }
  const index = { root, builtAt: new Date().toISOString(), files, configs: readConfigs(root) };
  try {
    fs.mkdirSync(path.dirname(cacheFile), { recursive: true });
    fs.writeFileSync(cacheFile, JSON.stringify(index));
  } catch {}
  index.stats = { files: Object.keys(files).length, reused, scanned: entries.length };
  return index;
}

function summarize(index) {
  const byLang = {};
  let lines = 0;
  for (const f of Object.values(index.files)) {
    byLang[f.lang] = (byLang[f.lang] || 0) + 1;
    lines += f.lines || 0;
  }
  const langs = Object.entries(byLang).sort((a, b) => b[1] - a[1]).map(([l, n]) => `${l} (${n})`).join(', ');
  const endpoints = Object.values(index.files).flatMap(f => f.endpoints).slice(0, 30);
  const pkg = index.configs['package.json'];
  const parts = [
    `Project: ${index.root}`,
    `Files indexed: ${index.stats ? index.stats.files : Object.keys(index.files).length} (${lines} lines)`,
    `Languages: ${langs || 'none'}`,
  ];
  if (pkg) parts.push(`package.json: ${pkg.name || ''} ${pkg.version || ''} · scripts: ${(pkg.scripts || []).join(', ')}`);
  const cfgNames = Object.keys(index.configs);
  if (cfgNames.length) parts.push(`Config files: ${cfgNames.join(', ')}`);
  if (endpoints.length) parts.push(`API routes: ${endpoints.slice(0, 15).join(' · ')}${endpoints.length > 15 ? ' …' : ''}`);
  return parts.join('\n');
}

module.exports = { buildIndex, summarize, walk, extractSymbols, extractImports, extractEndpoints, detectLang, IGNORED };
