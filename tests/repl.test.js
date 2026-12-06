'use strict';
const test = require('node:test');
const assert = require('node:assert');
const { applyMode } = require('../src/repl');

test('applyMode filters tools for plan and restores them for build', () => {
  const allTools = [
    { name: 'read_file', readOnly: true },
    { name: 'run_command', readOnly: false },
    { name: 'write_file', readOnly: false },
  ];
  const rt = { allTools, agent: {}, byName: new Map() };
  applyMode(rt, 'plan');
  assert.deepStrictEqual(rt.agent.tools.map(t => t.name), ['read_file']);
  assert.ok(!rt.agent.byName.has('write_file'));
  assert.strictEqual(rt.mode, 'plan');
  applyMode(rt, 'build');
  assert.strictEqual(rt.agent.tools.length, 3);
  assert.ok(rt.agent.byName.has('run_command'));
});
