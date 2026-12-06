'use strict';
const readline = require('readline');

const useColor = process.stdout.isTTY && !process.env.NO_COLOR;
const code = (n) => (useColor ? `\x1b[${n}m` : '');
const C = {
  reset: code(0), bold: code(1), dim: code(2),
  red: code(31), green: code(32), yellow: code(33), blue: code(34),
  magenta: code(35), cyan: code(36), gray: code(90),
};

function truncate(s, n = 12000) {
  s = String(s == null ? '' : s);
  return s.length > n ? s.slice(0, n) + `\n... [truncated ${s.length - n} chars]` : s;
}
function fmtDuration(sec) {
  sec = Math.max(0, Number(sec) || 0);
  const d = Math.floor(sec / 86400), h = Math.floor((sec % 86400) / 3600), m = Math.floor((sec % 3600) / 60);
  if (d) return `${d}d ${h}h`;
  if (h) return `${h}h ${m}m`;
  return `${m}m`;
}
function ask(rl, q) {
  return new Promise((resolve) => {
    if (!rl || rl.closed) return resolve(null);
    let done = false;
    const onClose = () => { if (!done) { done = true; resolve(null); } };
    rl.once('close', onClose);
    try {
      rl.question(q, (a) => {
        if (done) return;
        done = true;
        rl.removeListener('close', onClose);
        resolve(a);
      });
    } catch {
      rl.removeListener('close', onClose);
      resolve(null);
    }
  });
}
function sha1(s) {
  return require('crypto').createHash('sha1').update(String(s)).digest('hex');
}
function parseArgs(argv) {
  const flags = { yes: false, cwd: null, shell: null, continue: false, session: null, help: false, version: false, allowSecrets: false };
  const rest = [];
  for (let i = 0; i < argv.length; i++) {
    const a = argv[i];
    if (a === '-y' || a === '--yes') flags.yes = true;
    else if (a === '--allow-secrets') flags.allowSecrets = true;
    else if (a === '--cwd') flags.cwd = argv[++i] || null;
    else if (a === '--shell') flags.shell = argv[++i] || null;
    else if (a === '-c' || a === '--continue') flags.continue = true;
    else if (a === '--session') flags.session = argv[++i] || null;
    else if (a === '-h' || a === '--help') flags.help = true;
    else if (a === '-v' || a === '--version') flags.version = true;
    else rest.push(a);
  }
  return { flags, rest };
}
module.exports = { C, truncate, fmtDuration, ask, sha1, parseArgs, readline };
