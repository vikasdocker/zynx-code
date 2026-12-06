'use strict';
const test = require('node:test');
const assert = require('node:assert');
const fs = require('fs');
const os = require('os');
const path = require('path');
const { buildIndex, extractSymbols, extractImports, extractEndpoints } = require('../src/project');

function fixture() {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'zynx-proj-'));
  fs.mkdirSync(path.join(root, 'src'));
  fs.writeFileSync(path.join(root, 'src', 'app.js'), [
    "const express = require('express');",
    'function hello() { return 1; }',
    'class Foo {}',
    "app.get('/api/x', (req, res) => res.end());",
    'module.exports = { hello };',
  ].join('\n'));
  fs.writeFileSync(path.join(root, 'main.py'), [
    'import os',
    'from flask import Flask',
    '@app.route("/home")',
    'def index():',
    '    pass',
    'class Handler:',
    '    pass',
  ].join('\n'));
  fs.writeFileSync(path.join(root, 'package.json'), JSON.stringify({ name: 'demo', version: '0.1.0', scripts: { test: 'node --test' } }));
  return root;
}

test('extracts symbols, imports and endpoints', () => {
  const js = "const x = require('y');\nfunction a(){}\nclass B {}\nrouter.post('/p', h);";
  assert.ok(extractSymbols(js, 'JavaScript').some(s => s.name === 'a'));
  assert.ok(extractSymbols(js, 'JavaScript').some(s => s.name === 'B'));
  assert.deepStrictEqual(extractImports(js, 'JavaScript'), ['y']);
  assert.ok(extractEndpoints(js, 'JavaScript').some(e => e.includes('/p')));

  const py = 'def f():\n  pass\nclass C:\n  pass\n';
  assert.ok(extractSymbols(py, 'Python').some(s => s.name === 'f'));
  assert.ok(extractSymbols(py, 'Python').some(s => s.name === 'C'));
});

test('builds a full index and reuses the cache', () => {
  const root = fixture();
  const idx = buildIndex(root);
  assert.ok(idx.files['src/app.js']);
  assert.ok(idx.files['main.py']);
  assert.ok(idx.files['src/app.js'].symbols.some(s => s.name === 'hello'));
  assert.ok(idx.files['src/app.js'].imports.includes('express'));
  assert.ok(idx.files['src/app.js'].endpoints.some(e => e.includes('/api/x')));
  assert.ok(idx.files['main.py'].symbols.some(s => s.name === 'index'));
  assert.strictEqual(idx.configs['package.json'].name, 'demo');

  const again = buildIndex(root);
  assert.ok(again.stats.reused >= 2, 'expected cached files to be reused');
});
