'use strict';
const fs = require('fs');
const path = require('path');
const { configDir } = require('./config');

function parseSkillFile(file) {
  const text = fs.readFileSync(file, 'utf8').replace(/^\uFEFF/, '').replace(/\r\n/g, '\n');
  const meta = { name: path.basename(path.dirname(file)), description: '' };
  const fm = text.match(/^---\s*\n([\s\S]*?)\n---\s*\n?/);
  if (fm) {
    for (const line of fm[1].split('\n')) {
      const m = line.match(/^(\w[\w-]*):\s*(.+)$/);
      if (m) meta[m[1].toLowerCase()] = m[2].trim().replace(/^["']|["']$/g, '');
    }
  }
  if (!meta.description) {
    const body = fm ? text.slice(fm[0].length) : text;
    const h = body.match(/^#\s+(.+)$/m);
    const para = body.replace(/^#.*$/gm, '').split(/\n\s*\n/).map(s => s.trim()).find(Boolean);
    meta.description = (para || h?.[1] || '').slice(0, 200);
  }
  return { ...meta, dir: path.dirname(file), file, content: text };
}

function discoverSkills(root) {
  const dirs = [path.join(configDir(), 'skills'), path.join(root, '.zynx', 'skills')];
  const out = [];
  const seen = new Set();
  for (const d of dirs) {
    let entries = [];
    try { entries = fs.readdirSync(d, { withFileTypes: true }); } catch { continue; }
    for (const e of entries) {
      if (!e.isDirectory()) continue;
      const file = path.join(d, e.name, 'SKILL.md');
      if (!fs.existsSync(file) || seen.has(e.name)) continue;
      try { out.push(parseSkillFile(file)); seen.add(e.name); } catch {}
    }
  }
  return out;
}

function skillsPrompt(skills) {
  if (!skills.length) return '';
  return 'Available skills (call read_skill with the name to load one when relevant):\n' +
    skills.map(s => `- ${s.name}: ${s.description}`).join('\n');
}

function skillTools(ctx) {
  const { skills } = ctx;
  return [{
    name: 'read_skill',
    description: 'Load the full instructions of an available skill.',
    params: '{"name":"skill-name"}',
    readOnly: true,
    permission: () => ({ category: 'read', detail: 'read skill' }),
    run: (a) => {
      const s = skills.find(x => x.name === a.name);
      if (!s) throw new Error('Unknown skill: ' + a.name + '. Available: ' + skills.map(x => x.name).join(', '));
      return s.content.slice(0, 12000);
    },
  }];
}

module.exports = { discoverSkills, skillsPrompt, skillTools, parseSkillFile };
