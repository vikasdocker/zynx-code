'use strict';
const https = require('https');
const http = require('http');
const { apiBase, apiToken } = require('./config');

function request(method, urlStr, { headers = {}, body = null } = {}) {
  return new Promise((resolve, reject) => {
    const u = new URL(urlStr);
    const mod = u.protocol === 'https:' ? https : http;
    const req = mod.request({
      method, hostname: u.hostname, port: u.port || undefined,
      path: u.pathname + u.search, headers,
    }, (res) => resolve({ res, req }));
    req.on('error', reject);
    if (body) req.write(body);
    req.end();
  });
}
async function readAll(stream) {
  let out = '';
  for await (const chunk of stream) out += chunk.toString('utf8');
  return out;
}
function authHeaders(extra = {}) {
  const token = apiToken();
  return { Authorization: 'Bearer ' + token, ...extra };
}
async function getJson(path) {
  const { res } = await request('GET', apiBase() + path, { headers: authHeaders() });
  const text = await readAll(res);
  if (res.statusCode !== 200) {
    let msg = text || ('HTTP ' + res.statusCode);
    try { const j = JSON.parse(text); if (j.error) msg = j.error; } catch {}
    throw new Error(msg);
  }
  return JSON.parse(text);
}
async function streamChat(messages, onDelta) {
  const token = apiToken();
  if (!token) throw new Error('Not logged in. Run: zynx login');
  const body = JSON.stringify({ messages, stream: true });
  const { res } = await request('POST', apiBase() + '/api/cli/chat', {
    headers: { 'Content-Type': 'application/json', Authorization: 'Bearer ' + token, 'Content-Length': Buffer.byteLength(body) },
    body,
  });
  if (res.statusCode !== 200) {
    const text = await readAll(res);
    let msg = 'Request failed (' + res.statusCode + ')';
    try { const j = JSON.parse(text); if (j.error) msg = j.error; } catch {}
    if (res.statusCode === 401) msg += '\nRun: zynx login';
    throw new Error(msg);
  }
  let buf = '';
  for await (const chunk of res) {
    buf += chunk.toString('utf8');
    const lines = buf.split('\n');
    buf = lines.pop() || '';
    for (const line of lines) {
      const t = line.trim();
      if (!t.startsWith('data:')) continue;
      const data = t.slice(5).trim();
      if (!data || data === '[DONE]') continue;
      let j;
      try { j = JSON.parse(data); } catch { continue; }
      if (j.error) throw new Error(typeof j.error === 'string' ? j.error : (j.error.message || 'AI service error'));
      const d = j.choices && j.choices[0] && j.choices[0].delta && j.choices[0].delta.content;
      if (d) onDelta(d);
    }
  }
}

module.exports = { request, readAll, getJson, streamChat, authHeaders };
