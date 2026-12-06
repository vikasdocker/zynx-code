'use strict';
const test = require('node:test');
const assert = require('node:assert');
const fs = require('fs');
const os = require('os');
const path = require('path');
const { PermissionEngine } = require('../src/permissions');

function engine(opts = {}) {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'zynx-perm-'));
  return new PermissionEngine({ root, prompt: async () => opts.answer || 'n', ...opts });
}

test('allow policy executes without prompting', async () => {
  const e = engine();
  const r = await e.check('read', 'src/app.js');
  assert.strictEqual(r.allowed, true);
});

test('deny policy blocks', async () => {
  const e = engine();
  e.policy.shell = 'deny';
  const r = await e.check('shell', 'echo hi');
  assert.strictEqual(r.allowed, false);
  assert.match(r.reason, /Blocked by policy/);
});

test('ask policy requires approval', async () => {
  const no = engine({ answer: 'n' });
  no.policy.write = 'ask';
  assert.strictEqual((await no.check('write', 'a.txt')).allowed, false);

  const yes = engine({ answer: 'y' });
  yes.policy.write = 'ask';
  assert.strictEqual((await yes.check('write', 'a.txt')).allowed, true);
});

test('"a" upgrades the category to allow for the session', async () => {
  const e = engine({ answer: 'a' });
  e.policy.write = 'ask';
  assert.strictEqual((await e.check('write', 'a.txt')).allowed, true);
  assert.strictEqual(e.policy.write, 'allow');
});

test('protected paths are denied even when the category is allow', async () => {
  const e = engine({ allowSecrets: false });
  const r = await e.check('read', '.env', { path: '.env' });
  assert.strictEqual(r.allowed, false);
  assert.match(r.reason, /credential/i);

  const e2 = engine({ allowSecrets: true });
  assert.strictEqual((await e2.check('read', '.env', { path: '.env' })).allowed, true);
});

test('--yes auto-approves ask policies', async () => {
  const e = engine({ yes: true });
  e.policy.shell = 'ask';
  assert.strictEqual((await e.check('shell', 'echo hi')).allowed, true);
});

test('non-interactive ask is denied', async () => {
  const e = new PermissionEngine({ root: os.tmpdir(), prompt: null });
  e.policy.shell = 'ask';
  const r = await e.check('shell', 'echo hi');
  assert.strictEqual(r.allowed, false);
  assert.match(r.reason, /--yes/);
});
