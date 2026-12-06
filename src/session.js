'use strict';
const fs = require('fs');
const path = require('path');
const crypto = require('crypto');
const { sessionDir } = require('./config');

function newId() {
  const ts = new Date().toISOString().replace(/[-:T.Z]/g, '').slice(0, 14);
  return ts + '-' + crypto.randomBytes(3).toString('hex');
}
function fileFor(id) { return path.join(sessionDir(), id + '.json'); }
function create(cwd, title = 'New session') {
  return { id: newId(), createdAt: new Date().toISOString(), updatedAt: new Date().toISOString(), cwd, title, history: [], toolLog: [] };
}
function save(session) {
  if (!session || !session.id) return;
  session.updatedAt = new Date().toISOString();
  if (session.history && session.history.length) {
    const firstUser = session.history.find(m => m.role === 'user' && !String(m.content).startsWith('TOOL RESULT'));
    if (firstUser && (!session.title || session.title === 'New session')) {
      session.title = String(firstUser.content).replace(/\s+/g, ' ').slice(0, 60);
    }
  }
  const file = fileFor(session.id);
  const tmp = file + '.tmp';
  fs.writeFileSync(tmp, JSON.stringify(session));
  fs.renameSync(tmp, file);
}
function load(id) {
  try { return JSON.parse(fs.readFileSync(fileFor(id), 'utf8')); } catch { return null; }
}
function list() {
  let files = [];
  try { files = fs.readdirSync(sessionDir()).filter(f => f.endsWith('.json')); } catch { return []; }
  return files.map(f => {
    try {
      const j = JSON.parse(fs.readFileSync(path.join(sessionDir(), f), 'utf8'));
      return { id: j.id, title: j.title, cwd: j.cwd, updatedAt: j.updatedAt, messages: (j.history || []).length };
    } catch { return null; }
  }).filter(Boolean).sort((a, b) => String(b.updatedAt).localeCompare(String(a.updatedAt)));
}
function latestFor(cwd) {
  const all = list().filter(s => path.resolve(s.cwd || '') === path.resolve(cwd));
  return all.length ? load(all[0].id) : null;
}
function remove(id) {
  try { fs.unlinkSync(fileFor(id)); return true; } catch { return false; }
}
function rename(session, title) {
  session.title = String(title || '').slice(0, 80) || session.title;
  save(session);
  return session;
}

module.exports = { create, save, load, list, latestFor, remove, rename, newId };
