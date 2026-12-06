'use strict';
const test = require('node:test');
const assert = require('node:assert');
const fs = require('fs');
const os = require('os');
const path = require('path');
const { parseSkillFile } = require('../src/skills');
const { McpManager } = require('../src/mcp');

test('skill frontmatter parsing', () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'zynx-skill-'));
  const file = path.join(dir, 'SKILL.md');
  fs.writeFileSync(file, '---\nname: deploy\ndescription: Deploy the app safely\n---\n\n# Steps\n1. build\n');
  const s = parseSkillFile(file);
  assert.strictEqual(s.name, 'deploy');
  assert.strictEqual(s.description, 'Deploy the app safely');
  assert.match(s.content, /# Steps/);
});

test('skill description falls back to the first paragraph', () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'zynx-skill-'));
  const file = path.join(dir, 'SKILL.md');
  fs.writeFileSync(file, '# My Skill\n\nDoes something useful.\n\nMore detail.\n');
  const s = parseSkillFile(file);
  assert.strictEqual(s.description, 'Does something useful.');
});

test('stdio MCP: discovery and tool call', async () => {
  const mgr = new McpManager({
    fixture: { command: process.execPath, args: [path.join(__dirname, 'fixtures', 'mcp-server.js')] },
  });
  await mgr.startAll();
  const defs = mgr.toolDefinitions();
  assert.strictEqual(defs.length, 1);
  assert.strictEqual(defs[0].name, 'mcp__fixture__echo');
  const out = await defs[0].run({ tool: defs[0].name, text: 'hello' });
  assert.strictEqual(out, 'echo: hello');
  mgr.closeAll();
});
