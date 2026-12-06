'use strict';

const { app, BrowserWindow, ipcMain, dialog, shell, Menu } = require('electron');
const path = require('path');
const fs = require('fs');
const os = require('os');
const { spawn } = require('child_process');

const SMOKE = process.argv.includes('--smoke-test');
const STARTUP_TEST = process.argv.includes('--startup-test');
const UI_TEST = process.argv.includes('--ui-test');
const AUTH_TEST = process.argv.includes('--auth-test');
if (SMOKE || STARTUP_TEST || UI_TEST || AUTH_TEST) {
  const testData = path.join(os.tmpdir(), 'zynx-desktop-test-' + process.pid);
  fs.mkdirSync(testData, { recursive: true });
  app.setPath('userData', testData);
}
const CLI_ROOT = app.isPackaged
  ? path.join(process.resourcesPath, 'cli')
  : path.resolve(__dirname, '..');

function cliModule(...parts) {
  return require(path.join(CLI_ROOT, ...parts));
}

const { createWorkspace } = cliModule('src', 'workspace');
const { PermissionEngine } = cliModule('src', 'permissions');
const { createTools } = cliModule('src', 'tools');
const { Agent } = cliModule('src', 'agent');
const { killTree } = cliModule('src', 'tools', 'shell');
const { discoverSkills, skillTools } = cliModule('src', 'skills');
const { McpManager, loadMcpConfig } = cliModule('src', 'mcp');
const { buildIndex } = cliModule('src', 'project');
const { projectTools } = cliModule('src', 'tools', 'project');
const { subagentTools } = cliModule('src', 'tools', 'subagent');
const { streamChat, getJson } = cliModule('src', 'api');
const { apiToken, loadConfig, saveConfig, apiBase, DEFAULT_API } = cliModule('src', 'config');
const sessionStore = cliModule('src', 'session');

const state = {
  win: null,
  rt: null,
  session: null,
  running: false,
  mode: 'build',
  projectRoot: null,
  pendingPermissions: new Map(),
  permissionSeq: 0,
};

function send(channel, payload) {
  if (state.win && !state.win.isDestroyed()) {
    state.win.webContents.send(channel, payload);
  }
}

function settingsFile() {
  return path.join(app.getPath('userData'), 'desktop-settings.json');
}

function loadSettings() {
  try {
    return JSON.parse(fs.readFileSync(settingsFile(), 'utf8'));
  } catch {
    return {};
  }
}

function saveSettings(patch) {
  try {
    const next = { ...loadSettings(), ...patch };
    fs.mkdirSync(path.dirname(settingsFile()), { recursive: true });
    fs.writeFileSync(settingsFile(), JSON.stringify(next, null, 2) + '\n');
  } catch (e) {
    console.error('Could not save desktop settings:', e.message);
  }
}

function samePath(a, b) {
  if (!a || !b) return false;
  return path.resolve(a).toLowerCase() === path.resolve(b).toLowerCase();
}

function initialProject() {
  const settings = loadSettings();
  const candidates = [
    settings.projectRoot,
    process.env.ZYNX_DESKTOP_PROJECT,
    path.join(os.homedir(), 'Documents'),
    os.homedir(),
  ];
  for (const candidate of candidates) {
    if (candidate && fs.existsSync(candidate)) return path.resolve(candidate);
  }
  return process.cwd();
}

function historyForUi(session) {
  const out = [];
  for (const message of session.history || []) {
    const role = message.role;
    const raw = String(message.content || '');
    if (role === 'user' && /^TOOL RESULT/.test(raw)) continue;
    let content = raw;
    if (role === 'assistant') {
      content = content.replace(/```tool\s*\n[\s\S]*?```/g, '').trim();
    }
    if (!content) continue;
    out.push({ role, content });
  }
  return out;
}

function listSessions() {
  const root = state.rt ? state.rt.ws.root : state.projectRoot;
  const all = sessionStore.list();
  const filtered = root
    ? all.filter((s) => !s.cwd || samePath(s.cwd, root))
    : all;
  return filtered.slice(0, 80);
}

function publicState() {
  return {
    ready: !!(state.rt && state.session),
    projectRoot: state.rt ? state.rt.ws.root : state.projectRoot,
    mode: state.mode,
    running: state.running,
    version: app.getVersion(),
    session: state.session
      ? {
          id: state.session.id,
          title: state.session.title || 'New chat',
          updatedAt: state.session.updatedAt,
          toolCount: (state.session.toolLog || []).length,
          history: historyForUi(state.session),
        }
      : null,
    sessions: listSessions(),
  };
}

function resolvePermissions(answer = 'n') {
  for (const [id, resolve] of state.pendingPermissions) {
    send('permission:cancel', { id });
    try {
      resolve(answer);
    } catch {}
  }
  state.pendingPermissions.clear();
}

function askPermission(category, detail) {
  return new Promise((resolve) => {
    if (!state.win || state.win.isDestroyed()) {
      resolve('n');
      return;
    }
    const id = 'perm_' + ++state.permissionSeq;
    const timer = setTimeout(() => {
      if (!state.pendingPermissions.has(id)) return;
      state.pendingPermissions.delete(id);
      send('permission:cancel', { id });
      resolve('n');
    }, 120000);
    state.pendingPermissions.set(id, (answer) => {
      clearTimeout(timer);
      resolve(answer);
    });
    send('permission:request', { id, category, detail });
  });
}

function applyMode(mode) {
  if (!['plan', 'build'].includes(mode)) throw new Error('Unknown mode: ' + mode);
  state.mode = mode;
  if (state.rt) {
    state.rt.mode = mode;
    const allowed = mode === 'plan'
      ? state.rt.allTools.filter((tool) => tool.readOnly)
      : state.rt.allTools;
    state.rt.tools = allowed;
    state.rt.agent.tools = allowed;
    state.rt.agent.byName = new Map(allowed.map((tool) => [tool.name, tool]));
    state.rt.byName = state.rt.agent.byName;
  }
  send('state:update', publicState());
}

async function initRuntime(root, options = {}) {
  root = path.resolve(root);
  if (state.rt) {
    try {
      state.rt.agent.cancel();
    } catch {}
    try {
      state.rt.mcp.closeAll();
    } catch {}
  }
  resolvePermissions('n');
  state.running = false;
  state.projectRoot = root;

  const ws = createWorkspace(root);
  const processes = new Map();
  const ctx = {
    ws,
    processes,
    defaultShell: process.platform === 'win32' ? 'powershell' : (process.env.SHELL || 'bash'),
    cancelled: false,
    currentChild: null,
    registerChild(child) {
      this.currentChild = child;
    },
  };

  const permissions = new PermissionEngine({
    root: ws.root,
    yes: false,
    allowSecrets: false,
    prompt: askPermission,
  });

  const skills = discoverSkills(ws.root);
  let index = null;
  try {
    index = buildIndex(ws.root);
  } catch (e) {
    send('app:log', 'Project index unavailable: ' + e.message);
  }
  ctx.index = index;
  ctx.delegate = null;

  const mcpDefs = loadMcpConfig(ws.root);
  const mcp = new McpManager(mcpDefs, (message) => send('app:log', message));
  if (Object.keys(mcpDefs).length) {
    try {
      await Promise.race([
        mcp.startAll(),
        new Promise((resolve) => setTimeout(resolve, 8000)),
      ]);
    } catch (e) {
      send('app:log', 'MCP: ' + e.message);
    }
  }

  let session = options.sessionId ? sessionStore.load(options.sessionId) : null;
  if (!session) session = sessionStore.create(ws.root);
  if (!session.cwd) session.cwd = ws.root;

  const extraTools = [
    ...projectTools(ctx),
    ...(state.mode === 'plan' ? [] : subagentTools(ctx)),
    ...skillTools({ skills }),
    ...(Object.keys(mcpDefs).length ? mcp.toolDefinitions() : []),
  ];
  const { tools, byName } = createTools(ctx, extraTools);
  const allowed = state.mode === 'plan' ? tools.filter((tool) => tool.readOnly) : tools;
  const allowedByName = new Map(allowed.map((tool) => [tool.name, tool]));

  const agent = new Agent({
    streamChat,
    tools: allowed,
    byName: allowedByName,
    permissions,
    session,
    projectRoot: ws.root,
    skills,
    onEvent: (event) => send('chat:event', event),
  });
  ctx.delegate = (opts) => agent.runSubagent(opts);

  state.rt = {
    ws,
    ctx,
    permissions,
    tools: allowed,
    allTools: tools,
    byName: allowedByName,
    agent,
    mcp,
    skills,
    mode: state.mode,
  };
  state.session = session;

  saveSettings({ projectRoot: ws.root });
  send('state:update', publicState());
  send('sessions:update', listSessions());
  return publicState();
}

function ok(extra = {}) {
  return { ok: true, ...extra };
}

function fail(error) {
  return { ok: false, error: error && error.message ? error.message : String(error) };
}

async function authStatus() {
  const token = apiToken();
  if (!token) return { loggedIn: false };
  try {
    const me = await getJson('/api/cli/me');
    let usage = null;
    try {
      usage = await getJson('/api/usage');
    } catch {}
    return { loggedIn: true, user: me.user, usage };
  } catch (e) {
    return { loggedIn: false, error: e.message };
  }
}

async function serverRequest(method, pathname, options = {}) {
  const headers = { Accept: 'application/json', ...(options.headers || {}) };
  let body;
  if (options.body !== undefined) {
    headers['Content-Type'] = 'application/json';
    body = JSON.stringify(options.body);
  }
  if (options.cookie) headers.Cookie = options.cookie;
  const response = await fetch(apiBase() + pathname, { method, headers, body });
  const text = await response.text();
  let json = {};
  try {
    json = text ? JSON.parse(text) : {};
  } catch {}
  if (!response.ok) {
    throw new Error(json.error || `Zynx request failed (${response.status})`);
  }
  return { json, response };
}

function sessionCookie(response) {
  let values = [];
  if (typeof response.headers.getSetCookie === 'function') {
    values = response.headers.getSetCookie();
  } else {
    const value = response.headers.get('set-cookie');
    if (value) values = [value];
  }
  return values.map((value) => String(value).split(';')[0]).filter(Boolean).join('; ');
}

async function provisionDesktopToken(cookie) {
  if (!cookie) throw new Error('Zynx did not return a login session.');
  const tokenName = ('Zynx Desktop · ' + os.hostname()).slice(0, 40);
  const { json: listed } = await serverRequest('GET', '/api/tokens', { cookie });
  for (const token of listed.tokens || []) {
    if (token.name === tokenName) {
      try {
        await serverRequest('DELETE', '/api/tokens/' + encodeURIComponent(token.id), { cookie });
      } catch {}
    }
  }
  const { json } = await serverRequest('POST', '/api/tokens', {
    cookie,
    body: { name: tokenName },
  });
  if (!json.token) throw new Error('Zynx did not return an API token.');
  const config = loadConfig();
  config.token = json.token;
  config.apiUrl = apiBase();
  saveConfig(config);
  return json.token;
}

async function signInWithEmail(email, password) {
  const cleanEmail = String(email || '').trim().toLowerCase();
  if (!cleanEmail || !cleanEmail.includes('@')) throw new Error('Enter a valid email address.');
  if (!password) throw new Error('Enter your password.');
  const { response } = await serverRequest('POST', '/api/auth/login', {
    body: { email: cleanEmail, password: String(password) },
  });
  await provisionDesktopToken(sessionCookie(response));
  return authStatus();
}

async function signUpWithEmail(name, email, password) {
  const cleanName = String(name || '').trim();
  const cleanEmail = String(email || '').trim().toLowerCase();
  if (!cleanName) throw new Error('Enter your name.');
  if (!cleanEmail || !cleanEmail.includes('@')) throw new Error('Enter a valid email address.');
  if (String(password || '').length < 6) throw new Error('Password must be at least 6 characters.');
  const { response } = await serverRequest('POST', '/api/auth/register', {
    body: { name: cleanName, email: cleanEmail, password: String(password) },
  });
  await provisionDesktopToken(sessionCookie(response));
  return authStatus();
}

function registerIpc() {
  ipcMain.handle('app:state', () => {
    return state.rt ? publicState() : { ready: false, starting: true };
  });

  ipcMain.handle('chat:send', async (event, text) => {
    if (!state.rt) return fail('Zynx is still starting.');
    if (state.running) return fail('Zynx is already working on a message.');
    const message = String(text || '').trim();
    if (!message) return fail('Message is empty.');
    state.running = true;
    send('chat:running', true);
    try {
      await state.rt.agent.run(message);
      send('chat:done', {
        session: { id: state.session.id, title: state.session.title },
      });
      send('sessions:update', listSessions());
      return ok();
    } catch (e) {
      send('chat:error', { message: e.message || String(e) });
      return fail(e);
    } finally {
      state.running = false;
      send('chat:running', false);
    }
  });

  ipcMain.handle('chat:cancel', () => {
    if (!state.rt) return fail('Zynx is still starting.');
    resolvePermissions('n');
    state.rt.agent.cancel();
    if (state.rt.ctx.currentChild) {
      try {
        killTree(state.rt.ctx.currentChild);
      } catch {}
    }
    return ok();
  });

  ipcMain.handle('permission:respond', (event, payload) => {
    const { id, answer } = payload || {};
    const resolve = state.pendingPermissions.get(id);
    if (resolve) {
      state.pendingPermissions.delete(id);
      resolve(answer === 'a' ? 'a' : answer === 'y' ? 'y' : 'n');
    }
    return ok();
  });

  ipcMain.handle('mode:set', (event, mode) => {
    if (state.running) return fail('Stop the current response before changing modes.');
    try {
      applyMode(mode);
      return ok({ state: publicState() });
    } catch (e) {
      return fail(e);
    }
  });

  ipcMain.handle('sessions:list', () => listSessions());

  ipcMain.handle('sessions:new', () => {
    if (!state.rt) return fail('Zynx is still starting.');
    if (state.running) return fail('Stop the current response before starting a new chat.');
    state.session = sessionStore.create(state.rt.ws.root);
    state.rt.agent.session = state.session;
    send('state:update', publicState());
    send('sessions:update', listSessions());
    return ok({ state: publicState() });
  });

  ipcMain.handle('sessions:load', async (event, id) => {
    if (!state.rt) return fail('Zynx is still starting.');
    if (state.running) return fail('Stop the current response before switching chats.');
    const session = sessionStore.load(id);
    if (!session) return fail('That chat no longer exists.');
    if (session.cwd && !samePath(session.cwd, state.rt.ws.root)) {
      const next = await initRuntime(session.cwd, { sessionId: id });
      return ok({ state: next });
    }
    state.session = session;
    state.rt.agent.session = session;
    send('state:update', publicState());
    send('sessions:update', listSessions());
    return ok({ state: publicState() });
  });

  ipcMain.handle('sessions:delete', (event, id) => {
    if (!state.rt) return fail('Zynx is still starting.');
    if (state.running) return fail('Stop the current response first.');
    if (state.session && state.session.id === id) {
      state.session = sessionStore.create(state.rt.ws.root);
      state.rt.agent.session = state.session;
    }
    sessionStore.remove(id);
    send('state:update', publicState());
    send('sessions:update', listSessions());
    return ok({ state: publicState() });
  });

  ipcMain.handle('sessions:rename', (event, payload) => {
    const { id, title } = payload || {};
    if (!state.rt) return fail('Zynx is still starting.');
    const session = sessionStore.load(id);
    if (!session) return fail('That chat no longer exists.');
    sessionStore.rename(session, title);
    if (state.session && state.session.id === id) state.session.title = session.title;
    send('state:update', publicState());
    send('sessions:update', listSessions());
    return ok({ state: publicState() });
  });

  ipcMain.handle('project:choose', async () => {
    if (state.running) return fail('Stop the current response before changing projects.');
    const result = await dialog.showOpenDialog(state.win, {
      title: 'Choose a project folder for Zynx',
      properties: ['openDirectory', 'createDirectory'],
    });
    if (result.canceled || !result.filePaths.length) return { ok: false, canceled: true };
    const next = await initRuntime(result.filePaths[0]);
    return ok({ state: next });
  });

  ipcMain.handle('auth:status', () => authStatus());

  ipcMain.handle('auth:login', async (event, payload) => {
    try {
      const auth = await signInWithEmail(payload?.email, payload?.password);
      return ok({ auth });
    } catch (e) {
      return fail(e);
    }
  });

  ipcMain.handle('auth:register', async (event, payload) => {
    try {
      const auth = await signUpWithEmail(payload?.name, payload?.email, payload?.password);
      return ok({ auth });
    } catch (e) {
      return fail(e);
    }
  });

  ipcMain.handle('auth:save-token', async (event, token) => {
    const clean = String(token || '').trim();
    if (!clean) return fail('Paste an API token first.');
    const config = loadConfig();
    config.token = clean;
    if (!config.apiUrl) config.apiUrl = DEFAULT_API;
    saveConfig(config);
    const status = await authStatus();
    if (!status.loggedIn) return fail(status.error || 'The token could not be verified.');
    return ok({ auth: status });
  });

  ipcMain.handle('auth:logout', () => {
    const config = loadConfig();
    delete config.token;
    saveConfig(config);
    return ok();
  });

  ipcMain.handle('cli:open', (event, args) => {
    const allowed = new Set(['', 'login', 'doctor', 'sessions', 'status', 'usage']);
    const command = allowed.has(String(args || '')) ? String(args || '') : '';
    const root = state.rt ? state.rt.ws.root : os.homedir();
    const zynxCmd = path.join(os.homedir(), '.zynx', 'bin', 'zynx.cmd');
    const cliBin = path.join(CLI_ROOT, 'bin', 'zynx.js');
    const run = fs.existsSync(zynxCmd)
      ? `& '${zynxCmd.replace(/'/g, "''")}' ${command}`
      : `node '${cliBin.replace(/'/g, "''")}' ${command}`;
    const child = spawn('powershell.exe', ['-NoExit', '-NoProfile', '-Command', run], {
      cwd: root,
      detached: true,
      stdio: 'ignore',
      windowsHide: false,
    });
    child.unref();
    return ok();
  });

  ipcMain.handle('external:open', (event, url) => {
    const value = String(url || '');
    if (!/^https?:\/\//i.test(value)) return fail('Only http(s) links can be opened.');
    shell.openExternal(value);
    return ok();
  });

  ipcMain.on('window:minimize', () => {
    if (state.win) state.win.minimize();
  });
  ipcMain.on('window:maximize', () => {
    if (!state.win) return;
    if (state.win.isMaximized()) state.win.unmaximize();
    else state.win.maximize();
  });
  ipcMain.on('window:close', () => {
    if (state.win) state.win.close();
  });
}

function createWindow() {
  const win = new BrowserWindow({
    width: 1320,
    height: 860,
    minWidth: 860,
    minHeight: 600,
    show: false,
    frame: false,
    title: 'Zynx Desktop',
    backgroundColor: '#0d0e10',
    icon: path.join(__dirname, 'assets', 'icon.ico'),
    webPreferences: {
      preload: path.join(__dirname, 'preload.js'),
      contextIsolation: true,
      nodeIntegration: false,
      sandbox: true,
    },
  });
  state.win = win;
  win.loadFile(path.join(__dirname, 'renderer', 'index.html'));
  win.once('ready-to-show', () => win.show());
  win.on('maximize', () => send('window:maximized', true));
  win.on('unmaximize', () => send('window:maximized', false));
  win.on('closed', () => {
    resolvePermissions('n');
    state.win = null;
  });
  win.webContents.setWindowOpenHandler(({ url }) => {
    if (/^https?:\/\//i.test(url)) shell.openExternal(url);
    return { action: 'deny' };
  });
  win.webContents.on('did-finish-load', () => {
    if (state.rt) send('state:update', publicState());
  });
}

async function runSmoke() {
  const errors = [];
  const win = new BrowserWindow({
    width: 1100,
    height: 760,
    show: false,
    webPreferences: {
      preload: path.join(__dirname, 'preload.js'),
      contextIsolation: true,
      nodeIntegration: false,
      sandbox: true,
    },
  });
  win.webContents.on('console-message', (event) => {
    const text = event.message;
    const severity = event.level;
    if (severity === 'error' || severity === 3) errors.push(text);
  });
  win.webContents.on('preload-error', (event, preloadPath, error) => {
    errors.push('preload: ' + error.message);
  });
  win.webContents.on('render-process-gone', (event, details) => {
    errors.push('renderer gone: ' + details.reason);
  });
  await win.loadFile(path.join(__dirname, 'renderer', 'index.html'));
  await new Promise((resolve) => setTimeout(resolve, 400));
  win.webContents.send('chat:running', true);
  win.webContents.send('chat:event', { type: 'assistant_start' });
  win.webContents.send('chat:event', { type: 'delta', text: 'Hello **Zynx**' });
  win.webContents.send('chat:event', { type: 'assistant_end' });
  win.webContents.send('chat:event', { type: 'tool_start', tool: 'read_file', args: '{"path":"README.md"}' });
  win.webContents.send('chat:event', { type: 'tool_result', tool: 'read_file', result: '# Zynx', ms: 42 });
  win.webContents.send('chat:event', { type: 'notice', text: 'Smoke notice' });
  win.webContents.send('permission:request', { id: 'smoke-perm', category: 'shell', detail: 'Run: npm test' });
  await new Promise((resolve) => setTimeout(resolve, 450));
  const result = await win.webContents.executeJavaScript(`({
    api: typeof window.zynx,
    title: document.title,
    composer: !!document.getElementById('composer'),
    sendButton: !!document.getElementById('send-btn'),
    welcome: !!document.getElementById('welcome'),
    sidebar: !!document.getElementById('sidebar'),
    assistantText: document.querySelector('.msg.assistant .msg-content')?.textContent || '',
    toolCard: !!document.querySelector('.tool-card'),
    permissionOpen: !document.getElementById('permission-modal').classList.contains('hidden')
  })`);
  const permissionShot = await win.webContents.capturePage();
  fs.writeFileSync(path.join(os.tmpdir(), 'zynx-desktop-smoke-permission.png'), permissionShot.toPNG());
  await win.webContents.executeJavaScript(`document.getElementById('permission-deny').click()`);
  await new Promise((resolve) => setTimeout(resolve, 180));
  result.permissionClosed = await win.webContents.executeJavaScript(`document.getElementById('permission-modal').classList.contains('hidden')`);
  const chatShot = await win.webContents.capturePage();
  fs.writeFileSync(path.join(os.tmpdir(), 'zynx-desktop-smoke-chat.png'), chatShot.toPNG());
  result.errors = errors;
  console.log('SMOKE_RESULT ' + JSON.stringify(result));
  win.destroy();
  app.exit(
    result.api === 'object'
      && result.composer
      && result.sendButton
      && result.sidebar
      && result.assistantText.includes('Hello Zynx')
      && result.toolCard
      && result.permissionOpen
      && result.permissionClosed
      && errors.length === 0
      ? 0
      : 1
  );
}

async function runUiTest() {
  const errors = [];
  const win = new BrowserWindow({
    width: 1320,
    height: 860,
    show: false,
    webPreferences: {
      preload: path.join(__dirname, 'preload.js'),
      contextIsolation: true,
      nodeIntegration: false,
      sandbox: true,
    },
  });
  state.win = win;
  win.webContents.on('console-message', (event) => {
    if (event.level === 'error' || event.level === 3) errors.push(event.message);
  });
  win.webContents.on('preload-error', (event, preloadPath, error) => {
    errors.push('preload: ' + error.message);
  });
  await win.loadFile(path.join(__dirname, 'renderer', 'index.html'));
  const next = await initRuntime(initialProject());
  await new Promise((resolve) => setTimeout(resolve, 900));
  const result = await win.webContents.executeJavaScript(`({
    readyText: document.getElementById('composer-status').textContent,
    project: document.getElementById('project-name').textContent,
    sessions: document.querySelectorAll('.session-item').length,
    welcomeVisible: !document.getElementById('welcome').classList.contains('hidden'),
    mode: document.querySelector('#mode-switch button.active')?.dataset.mode || '',
    title: document.getElementById('chat-title').textContent,
    sendDisabled: document.getElementById('send-btn').disabled
  })`);
  result.errors = errors;
  console.log('UI_RESULT ' + JSON.stringify(result));
  try { state.rt.mcp.closeAll(); } catch {}
  win.destroy();
  app.exit(
    result.readyText === 'Ready'
      && result.project !== 'Starting…'
      && result.mode === 'build'
      && result.sendDisabled === true
      && errors.length === 0
      ? 0
      : 1
  );
}

async function runAuthTest() {
  const home = os.homedir();
  const base = apiBase();
  if (!/zynx-auth-test/i.test(home)) {
    throw new Error('Refusing auth test outside an isolated home: ' + home);
  }
  if (!/^http:\/\/127\.0\.0\.1:/.test(base)) {
    throw new Error('Auth test must target a local server: ' + base);
  }
  const email = `desktop-${Date.now()}@example.com`;
  const created = await signUpWithEmail('Desktop Test', email, 'secret123');
  const again = await signInWithEmail(email, 'secret123');
  console.log('AUTH_RESULT ' + JSON.stringify({
    home,
    base,
    created: !!created.loggedIn,
    again: !!again.loggedIn,
    email: again.user && again.user.email,
    tokenSaved: !!apiToken(),
  }));
  app.exit(created.loggedIn && again.loggedIn && !!apiToken() ? 0 : 1);
}

process.on('uncaughtException', (error) => {
  console.error(error);
  send('app:fatal', { message: error.message || String(error) });
});
process.on('unhandledRejection', (error) => {
  console.error(error);
  send('app:fatal', { message: error && error.message ? error.message : String(error) });
});

app.whenReady().then(async () => {
  app.setAppUserModelId('in.blueflutex.zynx.desktop');
  Menu.setApplicationMenu(null);
  registerIpc();
  if (SMOKE) {
    await runSmoke();
    return;
  }
  if (STARTUP_TEST) {
    try {
      const next = await initRuntime(initialProject());
      console.log('STARTUP_RESULT ' + JSON.stringify({
        ready: next.ready,
        project: next.projectRoot,
        session: next.session && next.session.id,
        tools: state.rt ? state.rt.tools.length : 0,
        auth: apiToken() ? 'token-present' : 'no-token',
      }));
      try { state.rt.mcp.closeAll(); } catch {}
      app.exit(0);
    } catch (error) {
      console.error('STARTUP_ERROR', error);
      app.exit(1);
    }
    return;
  }
  if (UI_TEST) {
    await runUiTest();
    return;
  }
  if (AUTH_TEST) {
    try {
      await runAuthTest();
    } catch (error) {
      console.error('AUTH_ERROR ' + error.message);
      app.exit(1);
    }
    return;
  }
  createWindow();
  try {
    await initRuntime(initialProject());
  } catch (e) {
    send('app:fatal', { message: 'Could not start Zynx: ' + e.message });
  }
});

app.on('window-all-closed', () => {
  app.quit();
});

app.on('before-quit', () => {
  resolvePermissions('n');
  try {
    if (state.rt) state.rt.mcp.closeAll();
  } catch {}
});
