'use strict';
const os = require('os');
const crypto = require('crypto');
const { spawn } = require('child_process');
const { request, readAll } = require('./api');
const { loadConfig, saveConfig, apiBase, apiToken } = require('./config');
const { ask, C } = require('./util');

function deviceId() {
  const cfg = loadConfig();
  if (cfg.companionDeviceId) return cfg.companionDeviceId;
  const slug = os.hostname().toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '').slice(0, 24) || 'device';
  const id = 'dev_' + slug + '_' + crypto.randomBytes(4).toString('hex');
  cfg.companionDeviceId = id;
  saveConfig(cfg);
  return id;
}

async function post(path, body, token) {
  const payload = JSON.stringify(body);
  const { res } = await request('POST', apiBase() + path, {
    headers: { 'Content-Type': 'application/json', Authorization: 'Bearer ' + token, 'Content-Length': Buffer.byteLength(payload) },
    body: payload,
  });
  const text = await readAll(res);
  let json = null;
  try { json = JSON.parse(text); } catch {}
  if (res.statusCode >= 400) throw new Error((json && json.error) || text || ('HTTP ' + res.statusCode));
  return json;
}

async function poll(id, token) {
  const { res } = await request('GET', apiBase() + '/api/companion/poll?deviceId=' + encodeURIComponent(id), {
    headers: { Authorization: 'Bearer ' + token },
  });
  if (res.statusCode === 204) { await readAll(res); return null; }
  const text = await readAll(res);
  if (res.statusCode >= 400) throw new Error(text || ('HTTP ' + res.statusCode));
  try { return JSON.parse(text); } catch { return null; }
}

function runShell(command, cwd) {
  return new Promise((resolve) => {
    const child = spawn(command, { shell: true, cwd, windowsHide: true });
    let out = '';
    child.stdout.on('data', (d) => { out += d; process.stdout.write(d); });
    child.stderr.on('data', (d) => { out += d; process.stderr.write(d); });
    child.on('close', (code) => resolve({ output: out.slice(-50000), exitCode: code }));
    child.on('error', (e) => resolve({ output: 'ERROR: ' + e.message, exitCode: -1 }));
  });
}
const sleep = (ms) => new Promise(r => setTimeout(r, ms));

async function runCompanion({ yes = false, cwd = process.cwd(), rl = null, name = null, maxCommands = Infinity } = {}) {
  const token = apiToken();
  if (!token) throw new Error('Not logged in. Run: zynx login');
  const id = deviceId();
  await post('/api/companion/register', {
    deviceId: id,
    name: name || os.hostname(),
    platform: process.platform + '-' + process.arch,
    capabilities: ['shell', 'filesystem'],
  }, token);
  console.log(`${C.green}✓${C.reset} Companion connected as ${C.bold}${name || os.hostname()}${C.reset} ${C.dim}(${id})${C.reset}`);
  console.log(`${C.dim}Working directory: ${cwd} · Ctrl+C to stop${C.reset}`);

  let stop = false;
  const onSigint = () => { stop = true; };
  process.on('SIGINT', onSigint);
  let handled = 0;
  try {
    while (!stop && handled < maxCommands) {
      let msg;
      try { msg = await poll(id, token); }
      catch (e) { console.error(`${C.red}poll error: ${e.message}${C.reset}`); await sleep(3000); continue; }
      if (!msg || !msg.command) continue;
      const cmd = msg.command;
      handled++;
      console.log(`\n${C.yellow}? Remote command:${C.reset} ${cmd.command}`);
      let ok = yes;
      if (!ok && rl) {
        const a = await ask(rl, 'Run it? [y/N] ');
        ok = /^y/i.test(String(a || ''));
      }
      let output = '', exitCode = null;
      if (ok) {
        const r = await runShell(cmd.command, cwd);
        output = r.output; exitCode = r.exitCode;
      } else {
        output = 'Denied by the companion operator.';
        exitCode = -1;
      }
      try { await post('/api/companion/result', { id: cmd.id, output, exitCode }, token); }
      catch (e) { console.error(`${C.red}result error: ${e.message}${C.reset}`); }
    }
  } finally {
    process.removeListener('SIGINT', onSigint);
  }
  console.log('Companion stopped.');
}

module.exports = { runCompanion, deviceId, runShell };
