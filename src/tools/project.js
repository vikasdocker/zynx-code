'use strict';
const path = require('path');
const { summarize } = require('../project');

function projectTools(ctx) {
  const { index } = ctx;
  const tool = (name, description, params, run) => ({
    name, description, params, readOnly: true,
    permission: () => ({ category: 'read', detail: name }),
    run,
  });
  if (!index) return [];

  return [
    tool('project_overview', 'High-level summary of the project (languages, files, routes, config).', '{}',
      () => summarize(index)),

    tool('find_symbol', 'Find function/class/type definitions by name.', '{"name":"handleChat"}',
      (a) => {
        const name = String(a.name || '');
        if (!name) throw new Error('find_symbol needs a name');
        const re = new RegExp(name, 'i');
        const hits = [];
        for (const [file, f] of Object.entries(index.files)) {
          for (const s of f.symbols) if (re.test(s.name)) hits.push(`${file}:${s.line}  ${s.kind} ${s.name}`);
        }
        return hits.slice(0, 80).join('\n') || 'No symbol matches';
      }),

    tool('find_references', 'Find where a symbol is used across the project.', '{"name":"saveDb"}',
      (a) => {
        const name = String(a.name || '');
        if (!name) throw new Error('find_references needs a name');
        const re = new RegExp('\\b' + name.replace(/[.*+?^${}()|[\]\\]/g, '\\$&') + '\\b', 'i');
        const out = [];
        for (const [file, f] of Object.entries(index.files)) {
          for (const s of f.symbols) if (re.test(s.name)) out.push(`${file}:${s.line}  (definition: ${s.kind})`);
        }
        for (const [file, f] of Object.entries(index.files)) {
          for (const dep of f.imports) if (re.test(dep)) out.push(`${file}  imports ${dep}`);
        }
        return out.slice(0, 100).join('\n') || 'No references in the index (try grep_search for a full scan)';
      }),

    tool('dependency_graph', 'Show imports of a file, or which files import a module.', '{"file":"src/server.js"}',
      (a) => {
        const target = String(a.file || '');
        if (!target) {
          const agg = {};
          for (const [file, f] of Object.entries(index.files)) {
            for (const dep of f.imports) (agg[dep] = agg[dep] || []).push(file);
          }
          return Object.entries(agg).sort((x, y) => y[1].length - x[1].length).slice(0, 40)
            .map(([dep, files]) => `${dep}  ← ${files.length} file(s)`).join('\n') || 'No imports found';
        }
        const rel = path.relative(index.root, require('../workspace').createWorkspace(index.root).resolve(target)).replace(/\\/g, '/');
        const f = index.files[rel];
        if (!f) throw new Error('File not in the index: ' + target);
        const importers = Object.entries(index.files).filter(([, x]) => x.imports.some(d => rel.includes(d) || d.includes(path.basename(rel, path.extname(rel))))).map(([k]) => k);
        return `imports of ${rel}:\n  ${(f.imports.join('\n  ') || '(none)')}\n\nimported by:\n  ${(importers.join('\n  ') || '(none)')}`;
      }),
  ];
}

module.exports = { projectTools };
