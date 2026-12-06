'use strict';
const fs = require('fs');
const path = require('path');
const readline = require('readline');
const { spawn } = require('child_process');
const { configDir } = require('./config');

const PROTOCOL_VERSION = '2025-06-18';

function loadMcpConfig(root) {
  const files = [path.join(configDir(), 'mcp.json'), path.join(root, '.zynx', 'mcp.json')];
  const servers = {};
  for (const f of files) {
    try {
      const j = JSON.parse(fs.readFileSync(f, 'utf8'));
      Object.assign(servers, j.mcpServers || j.servers || {});
    } catch {}
  }
  return servers;
}

class McpClient {
  constructor(name, def, log = () => {}) {
    this.name = name;
    this.def = def || {};
    this.log = log;
    this.transport = this.def.url ? 'http' : 'stdio';
    this.child = null;
    this.pending = new Map();
    this.nextId = 1;
    this.tools = [];
    this.sessionId = null;
    this.serverInfo = null;
  }
  async start() {
    if (this.transport === 'stdio') {
      if (!this.def.command) throw new Error('MCP server needs "command" or "url"');
      this.spawn();
    }
    const init = await this.request('initialize', {
      protocolVersion: PROTOCOL_VERSION,
      capabilities: { tools: {} },
      clientInfo: { name: 'zynx-code', version: '1.2.0' },
    }, 20000);
    this.serverInfo = init && init.serverInfo ? init.serverInfo : {};
    await this.notify('notifications/initialized', {});
    await this.refreshTools();
    return this;
  }
  spawn() {
    const cmd = String(this.def.command);
    const needsShell = process.platform === 'win32' && !/[\\/]/.test(cmd) && !cmd.toLowerCase().endsWith('.exe');
    this.child = spawn(cmd, this.def.args || [], {
      env: { ...process.env, ...(this.def.env || {}) },
      stdio: ['pipe', 'pipe', 'pipe'],
      windowsHide: true,
      shell: needsShell,
    });
    const rl = readline.createInterface({ input: this.child.stdout });
    rl.on('line', (line) => this.onLine(line));
    this.child.stderr.on('data', (d) => this.log(`[mcp:${this.name}] ${String(d).trim().slice(0, 300)}`));
    this.child.on('error', (e) => this.log(`[mcp:${this.name}] ${e.message}`));
    this.child.on('exit', (code) => {
      for (const p of this.pending.values()) { clearTimeout(p.timer); p.reject(new Error(`MCP server "${this.name}" exited (${code})`)); }
      this.pending.clear();
    });
  }
  onLine(line) {
    line = String(line).trim();
    if (!line) return;
    let msg;
    try { msg = JSON.parse(line); } catch { return; }
    if (msg.id !== undefined && msg.id !== null && this.pending.has(msg.id)) {
      const p = this.pending.get(msg.id);
      this.pending.delete(msg.id);
      clearTimeout(p.timer);
      if (msg.error) p.reject(new Error(msg.error.message || 'MCP error'));
      else p.resolve(msg.result);
      return;
    }
    if (msg.method && msg.id !== undefined) {
      this.sendRaw({ jsonrpc: '2.0', id: msg.id, error: { code: -32601, message: 'Method not supported by zynx-code' } });
    }
  }
  sendRaw(obj) {
    if (this.transport !== 'stdio' || !this.child) return;
    try { this.child.stdin.write(JSON.stringify(obj) + '\n'); } catch {}
  }
  request(method, params, timeoutMs = 60000) {
    if (this.transport === 'http') return this.httpRequest(method, params, timeoutMs);
    return new Promise((resolve, reject) => {
      const id = this.nextId++;
      const timer = setTimeout(() => {
        this.pending.delete(id);
        reject(new Error(`MCP ${method} timed out on "${this.name}"`));
      }, timeoutMs);
      this.pending.set(id, { resolve, reject, timer });
      this.sendRaw({ jsonrpc: '2.0', id, method, params });
    });
  }
  async notify(method, params) {
    if (this.transport === 'stdio') this.sendRaw({ jsonrpc: '2.0', method, params });
    else await this.httpRequest(method, params, 10000).catch(() => {});
  }
  async httpRequest(method, params, timeoutMs = 60000) {
    const isNotification = method.startsWith('notifications/');
    const id = isNotification ? undefined : this.nextId++;
    const msg = { jsonrpc: '2.0', method, params };
    if (id !== undefined) msg.id = id;
    const headers = {
      'Content-Type': 'application/json',
      Accept: 'application/json, text/event-stream',
      ...(this.def.headers || {}),
    };
    if (this.sessionId) headers['Mcp-Session-Id'] = this.sessionId;
    const ctrl = new AbortController();
    const timer = setTimeout(() => ctrl.abort(), timeoutMs);
    try {
      const res = await fetch(this.def.url, { method: 'POST', headers, body: JSON.stringify(msg), signal: ctrl.signal });
      const sid = res.headers.get('mcp-session-id');
      if (sid) this.sessionId = sid;
      if (isNotification) return null;
      if (!res.ok) throw new Error(`MCP HTTP ${res.status} from "${this.name}"`);
      const ct = res.headers.get('content-type') || '';
      if (ct.includes('text/event-stream')) {
        const text = await res.text();
        for (const block of text.split('\n\n')) {
          const data = block.split('\n').filter(l => l.startsWith('data:')).map(l => l.slice(5).trim()).join('');
          if (!data) continue;
          let m;
          try { m = JSON.parse(data); } catch { continue; }
          if (m.id === id) {
            if (m.error) throw new Error(m.error.message || 'MCP error');
            return m.result;
          }
        }
        throw new Error(`No MCP response in SSE stream from "${this.name}"`);
      }
      const json = await res.json();
      const m = Array.isArray(json) ? json.find(x => x.id === id) : json;
      if (!m) throw new Error(`No MCP response from "${this.name}"`);
      if (m.error) throw new Error(m.error.message || 'MCP error');
      return m.result;
    } finally { clearTimeout(timer); }
  }
  async refreshTools() {
    this.tools = [];
    let cursor = null;
    for (let page = 0; page < 10; page++) {
      const r = await this.request('tools/list', cursor ? { cursor } : {}, 20000);
      for (const t of (r && r.tools) || []) if (t && t.name) this.tools.push(t);
      cursor = r && r.nextCursor;
      if (!cursor) break;
    }
    return this.tools;
  }
  async callTool(name, args) {
    const r = await this.request('tools/call', { name, arguments: args || {} }, 120000);
    const parts = r && Array.isArray(r.content) ? r.content : [];
    const text = parts.map(p => (p && p.type === 'text') ? p.text : `[${p && p.type}]`).join('\n');
    if (r && r.isError) throw new Error(text || 'MCP tool failed');
    return text || JSON.stringify(r);
  }
  close() {
    for (const p of this.pending.values()) { clearTimeout(p.timer); p.reject(new Error('MCP client closed')); }
    this.pending.clear();
    try { if (this.child) this.child.kill(); } catch {}
    this.child = null;
  }
}

class McpManager {
  constructor(servers = {}, log = () => {}) {
    this.defs = servers;
    this.log = log;
    this.clients = new Map();
  }
  async startAll() {
    for (const [name, def] of Object.entries(this.defs)) {
      const client = new McpClient(name, def, this.log);
      try {
        await client.start();
        this.clients.set(name, client);
        this.log(`MCP "${name}": ${client.tools.length} tool(s)`);
      } catch (e) {
        this.log(`MCP "${name}" failed: ${e.message}`);
        try { client.close(); } catch {}
      }
    }
    return this;
  }
  toolDefinitions() {
    const out = [];
    for (const [server, client] of this.clients) {
      for (const t of client.tools) {
        out.push({
          name: `mcp__${server}__${t.name}`.replace(/[^\w.-]/g, '_').slice(0, 64),
          description: String(t.description || 'MCP tool').slice(0, 400),
          params: t.inputSchema ? JSON.stringify(t.inputSchema).slice(0, 800) : '{}',
          readOnly: false,
          permission: () => ({ category: 'mcp', detail: `${server}: ${t.name}` }),
          run: async (a) => {
            const { tool, ...args } = a;
            return client.callTool(t.name, args);
          },
        });
      }
    }
    return out;
  }
  closeAll() { for (const c of this.clients.values()) { try { c.close(); } catch {} } this.clients.clear(); }
  get toolCount() { let n = 0; for (const c of this.clients.values()) n += c.tools.length; return n; }
}

module.exports = { McpClient, McpManager, loadMcpConfig, PROTOCOL_VERSION };
