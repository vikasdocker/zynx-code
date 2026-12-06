'use strict';
const fs = require('fs');
const path = require('path');
const { configDir } = require('./config');

function logDir() {
  const d = path.join(configDir(), 'logs');
  fs.mkdirSync(d, { recursive: true });
  return d;
}
function audit(event) {
  try {
    const day = new Date().toISOString().slice(0, 10);
    const line = JSON.stringify({ ts: new Date().toISOString(), pid: process.pid, cwd: process.cwd(), ...event }) + '\n';
    fs.appendFileSync(path.join(logDir(), `audit-${day}.jsonl`), line);
  } catch {}
}
function recentAudit(n = 30) {
  const day = new Date().toISOString().slice(0, 10);
  const file = path.join(logDir(), `audit-${day}.jsonl`);
  try {
    return fs.readFileSync(file, 'utf8').trim().split('\n').slice(-n);
  } catch { return []; }
}

module.exports = { audit, recentAudit, logDir };
