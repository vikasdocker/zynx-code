'use strict';
const fs = require('fs');
const os = require('os');
const path = require('path');
const crypto = require('crypto');
const { spawnSync } = require('child_process');
const { request, readAll } = require('./api');
const { apiBase } = require('./config');

function manifestUrl() { return apiBase() + '/downloads/latest.json'; }
function compareVersions(a, b) {
  const pa = String(a).split('.').map(n => parseInt(n, 10) || 0);
  const pb = String(b).split('.').map(n => parseInt(n, 10) || 0);
  for (let i = 0; i < 3; i++) {
    const x = pa[i] || 0, y = pb[i] || 0;
    if (x !== y) return x - y;
  }
  return 0;
}
async function fetchManifest() {
  const { res } = await request('GET', manifestUrl() + '?t=' + Date.now());
  const text = await readAll(res);
  if (res.statusCode !== 200) throw new Error('Update manifest unavailable (' + res.statusCode + ')');
  return JSON.parse(text.replace(/^\uFEFF/, ''));
}
function sha256File(file) {
  return crypto.createHash('sha256').update(fs.readFileSync(file)).digest('hex');
}
async function checkUpdate(currentVersion) {
  const manifest = await fetchManifest();
  const latest = String(manifest.version || '0.0.0');
  return { manifest, latest, available: compareVersions(latest, currentVersion) > 0 };
}
function downloadTo(url, dest) {
  return new Promise((resolve, reject) => {
    request('GET', url).then(({ res }) => {
      if (res.statusCode !== 200) return reject(new Error('Download failed (' + res.statusCode + ')'));
      const out = fs.createWriteStream(dest);
      res.pipe(out);
      out.on('finish', resolve);
      out.on('error', reject);
      res.on('error', reject);
    }).catch(reject);
  });
}
async function performUpdate({ currentVersion, installDir }) {
  const { manifest, latest, available } = await checkUpdate(currentVersion);
  if (!available) return { updated: false, message: `Already up to date (v${currentVersion}).` };
  const url = /^https?:\/\//i.test(manifest.url) ? manifest.url : apiBase() + manifest.url;
  const tmp = path.join(os.tmpdir(), 'zynx-update-' + Date.now() + '.tgz');
  await downloadTo(url, tmp);
  try {
    const expected = String(manifest.sha256 || '').toLowerCase();
    const actual = sha256File(tmp);
    if (!expected || expected !== actual) throw new Error('SHA-256 mismatch - update rejected.');
    const dir = installDir || path.resolve(__dirname, '..');
    const staging = fs.mkdtempSync(path.join(os.tmpdir(), 'zynx-upd-'));
    const r = spawnSync('tar', ['-xzf', tmp, '-C', staging, '--strip-components=1'], { encoding: 'utf8' });
    if (r.status !== 0) throw new Error('Could not unpack update: ' + (r.stderr || r.error?.message || 'tar failed'));
    const backup = dir + '.backup';
    fs.rmSync(backup, { recursive: true, force: true });
    fs.cpSync(dir, backup, { recursive: true });
    try {
      fs.cpSync(staging, dir, { recursive: true, force: true });
    } catch (e) {
      fs.cpSync(backup, dir, { recursive: true, force: true });
      throw new Error('Update failed and was rolled back: ' + e.message);
    }
    fs.writeFileSync(path.join(dir, 'version.txt'), latest + '\n');
    return { updated: true, message: `Updated ${currentVersion} → ${latest}. Restart zynx to use it.` };
  } finally {
    try { fs.unlinkSync(tmp); } catch {}
  }
}

module.exports = { checkUpdate, performUpdate, compareVersions, sha256File, manifestUrl };
