#!/usr/bin/env node
'use strict';

const fs = require('fs');
const path = require('path');
const readline = require('readline');
const { spawnSync } = require('child_process');

const { C, parseArgs, ask, fmtDuration } = require('../src/util');
const { apiBase, apiToken, loadConfig, saveConfig, CONFIG_FILE, configDir } = require('../src/config');
const { streamChat, getJson, request, readAll, authHeaders } = require('../src/api');
const { createWorkspace } = require('../src/workspace');
const { PermissionEngine } = require('../src/permissions');
const { createTools } = require('../src/tools');
const { Agent } = require('../src/agent');
const { killTree } = require('../src/tools/shell');
const { discoverSkills, skillTools } = require('../src/skills');
const { McpManager, loadMcpConfig } = require('../src/mcp');
const { recentAudit, logDir } = require('../src/audit');
const { runCompanion } = require('../src/companion');
const { runRepl } = require('../src/repl');
const { checkUpdate, performUpdate } = require('../src/update');
const ui = require('../src/ui');
const { buildIndex, summarize } = require('../src/project');
const { projectTools } = require('../src/tools/project');
const { subagentTools } = require('../src/tools/subagent');
const sessionStore = require('../src/session');

const VERSION = '1.8.0';

function defaultShellName() {
  return process.platform === 'win32' ? 'powershell' : 'bash';
}
async function getPublicJson(p) {
  const { res } = await request('GET', apiBase() + p);
  const text = await readAll(res);
  if (res.statusCode !== 200) throw new Error(text || ('HTTP ' + res.statusCode));
  return JSON.parse(text);
}

/* ---------------- runtime ---------------- */
function buildRuntime({ flags, rl, mode = 'chat', session, startMcp = true }) {
  return buildRuntimeAsync({ flags, rl, mode, session, startMcp });
}
async function buildRuntimeAsync({ flags, rl, mode, session, startMcp }) {
  const ws = createWorkspace(process.cwd());
  const processes = new Map();
  const ctx = {
    ws, processes,
    defaultShell: flags.shell || defaultShellName(),
    cancelled: false,
    currentChild: null,
    registerChild(child) { this.currentChild = child; },
  };
  const promptFn = rl ? async (category, detail) => {
    const ans = await ask(rl, `\n${C.yellow}? Allow ${C.bold}${category}${C.reset}${C.yellow} ${C.dim}${detail}${C.reset}${C.yellow}  [y/N/a] ${C.reset}`);
    return ans === null ? 'n' : ans.trim().toLowerCase();
  } : null;
  const permissions = new PermissionEngine({ root: ws.root, yes: flags.yes, allowSecrets: flags.allowSecrets, prompt: promptFn });
  const skills = discoverSkills(ws.root);
  let index = null;
  try { index = buildIndex(ws.root); } catch {}
  ctx.index = index;
  ctx.delegate = null;
  const mcpDefs = loadMcpConfig(ws.root);
  const mcp = new McpManager(mcpDefs, (m) => console.log(`${C.dim}${m}${C.reset}`));
  if (startMcp && mode !== 'plan' && Object.keys(mcpDefs).length) await mcp.startAll();
  const extraTools = [
    ...projectTools(ctx),
    ...(mode === 'plan' ? [] : subagentTools(ctx)),
    ...skillTools({ skills }),
    ...((startMcp && mode !== 'plan') ? mcp.toolDefinitions() : []),
  ];
  const { tools, byName } = createTools(ctx, extraTools);
  const allowed = mode === 'plan' ? tools.filter(t => t.readOnly) : tools;
  const allowedByName = new Map(allowed.map(t => [t.name, t]));
  const rt = { ws, ctx, permissions, tools: allowed, byName: allowedByName, allTools: tools, byNameAll: byName, agent: null, mode, mcp, skills };

  rt.agent = new Agent({
    streamChat,
    tools: allowed,
    byName: allowedByName,
    permissions,
    session,
    projectRoot: ws.root,
    skills,
    onEvent: (ev) => {
      if (ev.type === 'assistant_start') { streamInCode = false; streamTail = ''; process.stdout.write(ui.assistantHeader()); ui.spinnerStart(mode === 'plan' ? 'Planning' : 'Thinking'); }
      else if (ev.type === 'delta') { ui.spinnerStop(); writeDelta(ev.text); }
      else if (ev.type === 'assistant_end') { ui.spinnerStop(); process.stdout.write('\n'); }
      else if (ev.type === 'tool_start') ui.toolLine(ev.tool, ev.args);
      else if (ev.type === 'tool_result') ui.toolResult(ev.result, ev.ms);
      else if (ev.type === 'denied') ui.denied(ev.tool, ev.reason);
      else if (ev.type === 'notice') ui.notice(ev.text);
    },
  });
  ctx.delegate = (opts) => rt.agent.runSubagent(opts);
  return rt;
}

function getSession(flags) {
  if (flags.session) {
    const s = sessionStore.load(flags.session);
    if (!s) { console.error(`Session not found: ${flags.session}`); process.exit(1); }
    return s;
  }
  if (flags.continue) {
    const s = sessionStore.latestFor(process.cwd());
    if (s) return s;
  }
  return sessionStore.create(process.cwd());
}

/* ---------------- chat / run / plan / build ---------------- */
let streamInCode = false, streamTail = '';
function writeDelta(text) {
  const combined = streamTail + text;
  const fences = (combined.match(/```/g) || []).length;
  if (fences % 2 === 1) streamInCode = !streamInCode;
  streamTail = combined.slice(-3);
  if (streamInCode) process.stdout.write(`\x1b[36m${text}\x1b[0m`);
  else process.stdout.write(text);
}
async function cmdChat(flags, prompt, mode = 'chat') {
  const COMMANDS = ['/help', '/exit', '/new', '/yes', '/tools', '/permissions', '/cwd', '/shell', '/session', '/status', '/usage', '/ps', '/logs', '/stop', '/mode', '/model', '/sessions', '/rename', '/mcp', '/skills'];
  const rl = readline.createInterface({
    input: process.stdin, output: process.stdout,
    completer: (line) => {
      if (!line.startsWith('/')) return [[], line];
      const hits = COMMANDS.filter(c => c.startsWith(line));
      return [hits.length ? hits : COMMANDS, line];
    },
  });
  const session = getSession(flags);
  const rt = await buildRuntime({ flags, rl, mode: prompt ? mode : 'chat', session });
  const cleanup = () => { try { rt.mcp.closeAll(); } catch {} };
  process.on('exit', cleanup);
  process.on('SIGINT', () => {
    if (rt.agent.running) {
      rt.agent.cancel();
      if (rt.ctx.currentChild) killTree(rt.ctx.currentChild);
      process.stdout.write(`\n${C.yellow}Cancelling...${C.reset}\n`);
    } else {
      rl.close();
      process.exit(0);
    }
  });

  if (prompt) {
    try { await rt.agent.run(prompt); }
    catch (e) { console.error(`\n${C.red}${e.message}${C.reset}`); process.exitCode = 1; }
    finally { rl.close(); cleanup(); }
    return;
  }

  await runRepl({ rt, session, mode: mode === 'plan' ? 'plan' : 'build', version: VERSION, rl, flags });
  rl.close();
  cleanup();
}

/* ---------------- auth commands ---------------- */
async function cmdLogin(argToken) {
  let token = argToken || '';
  if (!token) {
    const rl = readline.createInterface({ input: process.stdin, output: process.stdout });
    token = (await ask(rl, 'Paste your Zynx API token (create one at https://zynx.blueflutex.in → Code CLI): ')) || '';
    rl.close();
  }
  token = token.trim();
  if (!token) { console.error('No token provided.'); process.exit(1); }
  const cfg = loadConfig();
  cfg.token = token;
  if (!cfg.apiUrl) cfg.apiUrl = apiBase();
  saveConfig(cfg);
  try {
    const me = await getJson('/api/cli/me');
    console.log(`${C.green}✓${C.reset} Logged in as ${C.bold}${me.user.name}${C.reset} (${me.user.email})`);
  } catch (e) {
    console.error(`${C.red}Token saved but could not be verified: ${e.message}${C.reset}`);
    process.exit(1);
  }
}
function cmdLogout() {
  const cfg = loadConfig();
  delete cfg.token;
  saveConfig(cfg);
  console.log('Logged out (token removed from ' + CONFIG_FILE + ').');
}
async function cmdUsage() {
  if (!apiToken()) { console.error('Not logged in. Run: zynx login'); process.exit(1); }
  const u = await getJson('/api/usage');
  console.log(`${C.bold}Zynx free plan${C.reset}`);
  console.log(`  Limits:  ${u.limit.session} messages / 5 hours · ${u.limit.week} per week`);
  console.log(`  Session: ${C.green}${u.sessionLeft}${C.reset}/${u.limit.session} left (resets in ${fmtDuration(u.resetSessionIn)})`);
  console.log(`  Week:    ${C.green}${u.weekLeft}${C.reset}/${u.limit.week} left (resets in ${fmtDuration(u.resetWeekIn)})`);
  console.log(`${C.dim}Website and CLI share the same account limit.${C.reset}`);
}
async function cmdUpdate(rest) {
  try {
    if (rest[0] === 'check') {
      const r = await checkUpdate(VERSION);
      if (r.available) console.log(`${C.yellow}Update available: v${r.latest} (you have v${VERSION})${C.reset}`);
      else console.log(`${C.green}Up to date (v${VERSION}).${C.reset}`);
      return;
    }
    const r = await performUpdate({ currentVersion: VERSION });
    console.log((r.updated ? `${C.green}?${C.reset}` : `${C.dim}?${C.reset}`) + ' ' + r.message);
  } catch (e) {
    console.error(`${C.red}${e.message}${C.reset}`);
    process.exitCode = 1;
  }
}
function cmdConfig() {
  const cfg = loadConfig();
  const token = cfg.token || '';
  console.log('API URL: ' + apiBase());
  console.log('Token:   ' + (token ? token.slice(0, 10) + '…' + token.slice(-4) : '(none)'));
  console.log('Config:  ' + CONFIG_FILE);
}

/* ---------------- inspection commands ---------------- */
async function cmdDoctor() {
  const rows = [];
  rows.push(['Node.js', process.version, true]);
  rows.push(['Platform', process.platform + ' ' + process.arch, true]);
  rows.push(['Project', process.cwd(), fs.existsSync(process.cwd())]);
  rows.push(['Shell', defaultShellName(), true]);
  for (const bin of ['git', 'npm', 'python', 'pip', 'docker']) {
    const r = spawnSync(bin + ' --version', { encoding: 'utf8', shell: process.platform === 'win32', timeout: 15000, windowsHide: true });
    const ok = r.status === 0;
    const out = ok ? String(r.stdout || r.stderr).split('\n')[0].trim() : 'not found';
    rows.push([bin, out, ok]);
  }
  try { const cfg = await getPublicJson('/api/config'); rows.push(['Zynx API', apiBase() + ' (model: ' + cfg.model + ')', true]); }
  catch (e) { rows.push(['Zynx API', e.message, false]); }
  if (apiToken()) {
    try { const me = await getJson('/api/cli/me'); rows.push(['Login', me.user.email, true]); }
    catch (e) { rows.push(['Login', e.message, false]); }
  } else rows.push(['Login', 'not logged in (zynx login)', false]);

  console.log(`${C.bold}Zynx doctor${C.reset}\n`);
  for (const [name, val, ok] of rows) {
    console.log(`${ok ? C.green + '✔' : C.red + '✖'}${C.reset} ${String(name).padEnd(10)} ${C.dim}${val}${C.reset}`);
  }
  const failed = rows.filter(r => !r[2]).length;
  console.log(`\n${failed ? C.yellow + failed + ' check(s) need attention.' : C.green + 'All checks passed.'}${C.reset}`);
}
async function cmdStatus() {
  console.log(`${C.bold}Zynx status${C.reset}`);
  console.log('  API:     ' + apiBase());
  const tok = apiToken();
  console.log('  Token:   ' + (tok ? tok.slice(0, 10) + '…' + tok.slice(-4) : '(not logged in)'));
  console.log('  Project: ' + process.cwd());
  console.log('  Config:  ' + CONFIG_FILE);
  if (tok) {
    try {
      const me = await getJson('/api/cli/me');
      console.log('  Account: ' + me.user.email);
      const u = await getJson('/api/usage');
      console.log(`  Usage:   ${u.sessionLeft}/${u.limit.session} left (5h) · ${u.weekLeft}/${u.limit.week} left (week)`);
    } catch (e) { console.log('  Account: ' + C.red + e.message + C.reset); }
  }
}
async function cmdModels() {
  try {
    const cfg = await getPublicJson('/api/config');
    console.log(`${C.bold}Models${C.reset}`);
    console.log(`  zynx/auto   ${cfg.model || 'auto'}  ${C.dim}(Zynx routes each request to an available model)${C.reset}`);
  } catch (e) { console.error('Could not reach the Zynx API: ' + e.message); }
}
function cmdAgents() {
  const agents = [
    ['build', 'Full development workflow (default)', 'available'],
    ['plan', 'Read-only repository analysis and planning', 'available'],
    ['explore', 'Search large repositories (subagent)', 'available'],
    ['general', 'Complex delegated tasks (subagent)', 'available'],
    ['debug', 'Root-cause analysis (subagent)', 'roadmap'],
    ['review', 'Code review (subagent)', 'roadmap'],
    ['test', 'Testing workflows (subagent)', 'roadmap'],
  ];
  console.log(`${C.bold}Agents${C.reset}`);
  for (const [n, d, s] of agents) console.log(`  ${n.padEnd(9)} ${s === 'available' ? C.green + '●' : C.dim + '○'}${C.reset} ${d}${s === 'available' ? '' : C.dim + ' [' + s + ']' + C.reset}`);
}
function cmdIndex() {
  const ws = createWorkspace(process.cwd());
  const idx = buildIndex(ws.root);
  console.log(`${C.bold}Project index${C.reset}`);
  console.log(summarize(idx));
  console.log(`\n${C.dim}${idx.stats.files} files indexed, ${idx.stats.reused} reused from cache. Cache: .zynx/cache/index.json${C.reset}`);
}
async function cmdTools(flags) {
  const session = sessionStore.create(process.cwd());
  const rt = await buildRuntime({ flags: { ...flags, yes: true }, rl: null, mode: 'chat', session, startMcp: false });
  const groups = {};
  for (const t of rt.tools) {
    const cat = t.permission ? (t.permission({}) || {}).category || 'other' : 'other';
    (groups[cat] = groups[cat] || []).push(t.name);
  }
  console.log(`${C.bold}Tools${C.reset} (${rt.tools.length})`);
  for (const [cat, names] of Object.entries(groups)) console.log(`  ${cat.padEnd(10)} ${names.join(', ')}`);
  if (rt.skills.length) console.log(`\n${C.dim}Skills: ${rt.skills.map(s => s.name).join(', ')}${C.reset}`);
}
async function cmdPermissions(flags) {
  const session = sessionStore.create(process.cwd());
  const rt = await buildRuntime({ flags: { ...flags, yes: true }, rl: null, mode: 'chat', session, startMcp: false });
  console.log(`${C.bold}Permission policy${C.reset} (${rt.ws.root})`);
  for (const [k, v] of Object.entries(rt.permissions.policy)) {
    const color = v === 'allow' ? C.green : v === 'deny' ? C.red : C.yellow;
    console.log(`  ${k.padEnd(10)} ${color}${v}${C.reset}`);
  }
  console.log(`${C.dim}Override in ${path.join(configDir(), 'config.json')} → "permissions", or .zynx/permissions.json in a project.${C.reset}`);
}
function cmdSessions() {
  const all = sessionStore.list();
  if (!all.length) { console.log('No saved sessions yet.'); return; }
  console.log(`${C.bold}Sessions${C.reset} (${all.length})`);
  for (const s of all.slice(0, 25)) console.log(`  ${s.id}  ${C.dim}${s.messages} msgs · ${s.updatedAt.slice(0, 16).replace('T', ' ')} · ${s.cwd}${C.reset}\n    ${s.title || '(untitled)'}`);
}
async function cmdMcp(rest) {
  const servers = loadMcpConfig(process.cwd());
  const names = Object.keys(servers);
  if (!names.length) {
    console.log(`${C.bold}MCP servers${C.reset}: none configured.`);
    console.log(`${C.dim}Create ${path.join(configDir(), 'mcp.json')} with {"mcpServers":{"name":{"command":"npx","args":["-y","pkg"]}}}.${C.reset}`);
    return;
  }
  if (rest[0] === 'tools') {
    const mgr = new McpManager(servers, (m) => console.log(`${C.dim}${m}${C.reset}`));
    await mgr.startAll();
    const defs = mgr.toolDefinitions();
    if (!defs.length) console.log('No tools discovered.');
    for (const d of defs) console.log(`  ${d.name}  ${C.dim}${d.description.slice(0, 90)}${C.reset}`);
    mgr.closeAll();
    return;
  }
  console.log(`${C.bold}MCP servers${C.reset} (${names.length})`);
  for (const n of names) {
    const d = servers[n] || {};
    console.log(`  ${n}  ${C.dim}${d.url || ((d.command || '') + ' ' + (d.args || []).join(' '))}${C.reset}`);
  }
  console.log(`${C.dim}Run "zynx mcp tools" to connect and list tools.${C.reset}`);
}
function cmdSkills() {
  const skills = discoverSkills(process.cwd());
  const dirs = [path.join(configDir(), 'skills'), path.join(process.cwd(), '.zynx', 'skills')];
  if (!skills.length) {
    console.log(`${C.bold}Skills${C.reset}: none found.`);
    console.log(`${C.dim}Add skills as folders with a SKILL.md in ${dirs[0]} or .zynx/skills.${C.reset}`);
    return;
  }
  console.log(`${C.bold}Skills${C.reset} (${skills.length})`);
  for (const s of skills) console.log(`  ${s.name}\n    ${C.dim}${s.description}${C.reset}\n    ${C.dim}${s.dir}${C.reset}`);
}
function cmdLogs(rest) {
  const n = Math.max(1, Math.min(200, Number(rest[0]) || 30));
  const lines = recentAudit(n);
  if (!lines.length) { console.log('No audit entries today.\n' + logDir()); return; }
  for (const l of lines) {
    try {
      const j = JSON.parse(l);
      console.log(`${String(j.ts).slice(11, 19)}  ${String(j.type).padEnd(12)} ${j.tool || ''} ${j.args || ''} ${j.reason || ''}${j.ms ? ' (' + j.ms + 'ms)' : ''}`);
    } catch { console.log(l); }
  }
  console.log(`\n${C.dim}${logDir()}${C.reset}`);
}
async function cmdConnect(flags) {
  const rl = readline.createInterface({ input: process.stdin, output: process.stdout });
  console.log(`${C.bold}Zynx Local Companion${C.reset} ${C.dim}(outbound-only connection; Ctrl+C to stop)${C.reset}`);
  try {
    await runCompanion({ yes: flags.yes, cwd: process.cwd(), rl });
  } catch (e) {
    console.error(`${C.red}${e.message}${C.reset}`);
    process.exitCode = 1;
  } finally {
    rl.close();
  }
}

/* ---------------- help ---------------- */
function printUsage() {
  console.log(`${C.bold}zynx${C.reset} ${C.dim}v${VERSION}${C.reset} - Zynx Code, the autonomous coding agent

${C.bold}Usage${C.reset}
  zynx [chat]              Interactive coding session
  zynx run "task"          One-shot task with all tools
  zynx plan "task"         Read-only analysis and planning
  zynx build "task"        Implement a task (writes allowed)
  zynx login [token]       Save your API token
  zynx logout              Remove the saved token
  zynx usage               Free-plan usage
  zynx status              API, account, usage, project
  zynx doctor              Check environment and connectivity
  zynx models              Available models
  zynx agents              Agent presets
  zynx index               Build and show the project index
  zynx tools               List tools
  zynx permissions         Show the permission policy
  zynx sessions            Saved sessions
  zynx mcp                 MCP servers
  zynx skills              Installed skills
  zynx logs [n]            Recent audit log entries
  zynx connect             Start the local companion (remote tool access)

${C.bold}Options${C.reset}
  -y, --yes                Auto-approve tool actions
  --allow-secrets          Allow access to credential files (still explicit)
  --cwd <dir>              Work in another directory
  --shell <name>           powershell | cmd | bash | zsh | wsl
  -c, --continue           Resume the latest session in this directory
  --session <id>           Resume a specific session
  -h, --help               Show this help
  -v, --version            Show version`);
}

/* ---------------- main ---------------- */
async function main() {
  const { flags, rest } = parseArgs(process.argv.slice(2));
  if (flags.cwd) {
    try { process.chdir(path.resolve(flags.cwd)); }
    catch { console.error('Cannot cd to ' + flags.cwd); process.exit(1); }
  }
  if (flags.version) { console.log('zynx-code ' + VERSION); return; }
  const cmd = rest[0];
  const prompt = rest.slice(1).join(' ').trim();

  if (flags.help || cmd === 'help') return printUsage();
  if (cmd === 'login') return cmdLogin(rest[1]);
  if (cmd === 'logout') return cmdLogout();
  if (cmd === 'usage') return cmdUsage();
  if (cmd === 'config') return cmdConfig();
  if (cmd === 'update') return await cmdUpdate(rest.slice(1));
  if (cmd === 'doctor') return cmdDoctor();
  if (cmd === 'status') return cmdStatus();
  if (cmd === 'models') return cmdModels();
  if (cmd === 'agents') return cmdAgents();
  if (cmd === 'index') return cmdIndex();
  if (cmd === 'tools') return await cmdTools(flags);
  if (cmd === 'permissions') return await cmdPermissions(flags);
  if (cmd === 'sessions') return cmdSessions();
  if (cmd === 'mcp') return await cmdMcp(rest.slice(1));
  if (cmd === 'skills') return cmdSkills();
  if (cmd === 'logs') return cmdLogs(rest.slice(1));
  if (cmd === 'connect') return await cmdConnect(flags);
  if (cmd === 'companion') return await cmdConnect(flags);

  if (cmd === 'plan') return cmdChat(flags, prompt, 'plan');
  if (cmd === 'build') return cmdChat(flags, prompt, 'chat');
  if (cmd === 'run') {
    if (!prompt) { console.error('Usage: zynx run "task"'); process.exit(1); }
    return cmdChat(flags, prompt, 'chat');
  }
  if (cmd === 'chat') {
    const p = rest.slice(1).join(' ').trim();
    return cmdChat(flags, p, 'chat');
  }
  // default: treat everything as a prompt or start interactive chat
  return cmdChat(flags, rest.join(' ').trim(), 'chat');
}

main().catch(e => { console.error(`${C.red}${e.message || e}${C.reset}`); process.exit(1); });
