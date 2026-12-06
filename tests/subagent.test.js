'use strict';
const test = require('node:test');
const assert = require('node:assert');
const { Agent } = require('../src/agent');

function makeAgent(streamChat, depth = 0) {
  const tools = [
    { name: 'read_file', readOnly: true, permission: () => ({ category: 'read' }), run: async () => 'file content' },
    { name: 'write_file', readOnly: false, permission: () => ({ category: 'write' }), run: async () => 'written' },
    { name: 'delegate', readOnly: false, permission: () => ({ category: 'subagent' }), run: async () => 'delegated' },
  ];
  const session = { id: 'test-session', history: [], toolLog: [] };
  return new Agent({
    streamChat,
    tools,
    byName: new Map(tools.map(t => [t.name, t])),
    permissions: { check: async () => ({ allowed: true }) },
    session,
    projectRoot: process.cwd(),
    persist: false,
    depth,
    onEvent: () => {},
  });
}

test('subagent runs in isolated context with role-filtered tools', async () => {
  let subSystem = '';
  const streamChat = async (messages, onDelta) => {
    const sys = messages[0].content;
    const isSub = messages.some(m => m.role === 'user' && String(m.content).includes('EXPLORE subagent'));
    if (isSub) {
      subSystem = sys;
      onDelta('found 2 candidate files');
      return;
    }
    onDelta('parent answer');
  };
  const agent = makeAgent(streamChat);
  const out = await agent.runSubagent({ agent: 'explore', task: 'find the config' });
  assert.match(out, /SUBAGENT \(explore\) RESULT/);
  assert.match(out, /found 2 candidate files/);
  assert.match(subSystem, /read_file/);
  assert.ok(!subSystem.includes('write_file'), 'explore must not see write tools');
  assert.ok(!subSystem.includes('delegate'), 'subagents must not recurse');
  assert.strictEqual(agent.session.history.length, 0, 'parent history must stay clean');
});

test('delegation depth is capped', async () => {
  const agent = makeAgent(async (m, d) => d('x'), 2);
  const out = await agent.runSubagent({ agent: 'general', task: 'anything' });
  assert.match(out, /maximum delegation depth/);
});
