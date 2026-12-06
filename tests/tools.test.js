'use strict';
const test = require('node:test');
const assert = require('node:assert');
const fs = require('fs');
const os = require('os');
const path = require('path');
const { createWorkspace } = require('../src/workspace');
const { fsTools } = require('../src/tools/fs');
const { classifyCommand, isProtectedPath } = require('../src/permissions');

function setup() {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'zynx-test-'));
  const ws = createWorkspace(root);
  const tools = Object.fromEntries(fsTools({ ws, permissions: {} }).map(t => [t.name, t]));
  return { root, ws, tools };
}

test('write, read and edit a file', () => {
  const { root, tools } = setup();
  tools.write_file.run({ path: 'src/a.js', content: 'const x = 1;\nconst y = 2;\n' });
  assert.ok(fs.existsSync(path.join(root, 'src', 'a.js')));
  const read = tools.read_file.run({ path: 'src/a.js' });
  assert.match(read, /const x = 1;/);
  tools.edit_file.run({ path: 'src/a.js', old: 'const y = 2;', new: 'const y = 3;' });
  assert.match(fs.readFileSync(path.join(root, 'src/a.js'), 'utf8'), /const y = 3;/);
});

test('edit_file rejects ambiguous and missing text', () => {
  const { tools } = setup();
  tools.write_file.run({ path: 'b.txt', content: 'same\nsame\n' });
  assert.throws(() => tools.edit_file.run({ path: 'b.txt', old: 'same', new: 'x' }), /more than once/);
  assert.throws(() => tools.edit_file.run({ path: 'b.txt', old: 'nope', new: 'x' }), /not found/);
});

test('apply_patch is atomic', () => {
  const { root, tools } = setup();
  tools.write_file.run({ path: 'c.txt', content: 'alpha beta' });
  assert.throws(() => tools.apply_patch.run({ patches: [
    { path: 'c.txt', old: 'alpha', new: 'ALPHA' },
    { path: 'c.txt', old: 'missing', new: 'x' },
  ] }), /not found/);
  assert.strictEqual(fs.readFileSync(path.join(root, 'c.txt'), 'utf8'), 'alpha beta');
});

test('path traversal is blocked', () => {
  const { tools } = setup();
  assert.throws(() => tools.read_file.run({ path: '../../etc/passwd' }), /escapes/);
  assert.throws(() => tools.write_file.run({ path: '../evil.txt', content: 'x' }), /escapes/);
});

test('glob and grep search', () => {
  const { tools } = setup();
  tools.write_file.run({ path: 'src/one.js', content: 'const NEEDLE = 1;' });
  tools.write_file.run({ path: 'src/two.ts', content: 'const other = 2;' });
  tools.write_file.run({ path: 'docs/readme.md', content: 'NEEDLE in docs' });
  const glob = tools.glob_search.run({ pattern: '**/*.js' });
  assert.match(glob, /src[\\/]one\.js/);
  assert.doesNotMatch(glob, /two\.ts/);
  const grep = tools.grep_search.run({ pattern: 'NEEDLE' });
  assert.match(grep, /one\.js:1/);
  assert.match(grep, /readme\.md:1/);
});

test('move, rename, metadata and delete', () => {
  const { root, tools } = setup();
  tools.write_file.run({ path: 'a.txt', content: 'hello' });
  tools.move_file.run({ from: 'a.txt', to: 'dir/b.txt' });
  assert.ok(fs.existsSync(path.join(root, 'dir', 'b.txt')));
  const meta = JSON.parse(tools.file_metadata.run({ path: 'dir/b.txt' }));
  assert.strictEqual(meta.size, 5);
  assert.strictEqual(meta.lines, 1);
  tools.rename_file.run({ path: 'dir/b.txt', name: 'c.txt' });
  assert.ok(fs.existsSync(path.join(root, 'dir', 'c.txt')));
  tools.delete_file.run({ path: 'dir/c.txt' });
  assert.ok(!fs.existsSync(path.join(root, 'dir', 'c.txt')));
});

test('file_diff reports changes', () => {
  const { tools } = setup();
  tools.write_file.run({ path: 'd.txt', content: 'one\ntwo\nthree\n' });
  const diff = tools.file_diff.run({ path: 'd.txt', content: 'one\nTWO\nthree\n' });
  assert.match(diff, /-two/);
  assert.match(diff, /\+TWO/);
});

test('command classification', () => {
  assert.strictEqual(classifyCommand('ls -la'), 'shell');
  assert.strictEqual(classifyCommand('npm install lodash'), 'install');
  assert.strictEqual(classifyCommand('curl https://example.com'), 'network');
  assert.strictEqual(classifyCommand('sudo apt install nginx'), 'admin');
  assert.strictEqual(classifyCommand('git commit -m "x"'), 'git_write');
  assert.strictEqual(classifyCommand('rm -rf dist'), 'delete');
});

test('protected credential paths', () => {
  assert.ok(isProtectedPath('/home/u/.ssh/id_rsa'));
  assert.ok(isProtectedPath('/home/u/project/.env'));
  assert.ok(isProtectedPath('/home/u/.aws/credentials'));
  assert.ok(isProtectedPath('/home/u/key.pem'));
  assert.ok(!isProtectedPath('/home/u/project/src/app.js'));
});
