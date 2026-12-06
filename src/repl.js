'use strict';
const path = require('path');
const { C, ask } = require('./util');
const ui = require('./ui');
const sessionStore = require('./session');
const { getJson } = require('./api');
const { apiToken } = require('./config');
const { discoverSkills } = require('./skills');
const { loadMcpConfig } = require('./mcp');

const PALETTE = [
  ['New session', '/new'],
  ['Switch session', '/sessions'],
  ['Switch model', '/model'],
  ['Switch agent mode', '/mode'],
  ['Change project directory', '/cwd'],
  ['View tools', '/tools'],
  ['View permissions', '/permissions'],
  ['Manage MCP', '/mcp'],
  ['Manage skills', '/skills'],
  ['Settings / status', '/status'],
  ['Exit', '/exit'],
];

function applyMode(rt, mode) {
  rt.mode = mode;
  const allowed = mode === 'plan' ? rt.allTools.filter(t => t.readOnly) : rt.allTools;
  rt.tools = allowed;
  rt.agent.tools = allowed;
  rt.agent.byName = new Map(allowed.map(t => [t.name, t]));
  rt.byName = rt.agent.byName;
}

async function runRepl({ rt, session: initialSession, mode = 'build', version, rl, flags }) {
  let session = initialSession;
  let palettePending = false;
  let exitRequested = false;
  let usageCache = null, usageAt = 0;
  let sessions = sessionStore.list();

  const refreshUsage = () => {
    if (!apiToken() || Date.now() - usageAt < 60000) return;
    usageAt = Date.now();
    getJson('/api/usage').then(u => { usageCache = u; }).catch(() => {});
  };

  const STATUS_HINT = () => `  ${C.dim}Enter send · Shift+Enter / trailing \\ newline · Tab complete · Esc close${C.reset}`;

  const printHelp = () => {
    ui.helpBlock([
      ['/new, /clear', 'Start a fresh session'],
      ['/sessions', 'Switch, rename or delete sessions'],
      ['/rename <t>', 'Rename the current session'],
      ['/mode [p|b]', 'Switch Plan / Build mode'],
      ['/model', 'Show the active model'],
      ['/yes', 'Toggle auto-approve for tools'],
      ['/tools', 'List available tools'],
      ['/permissions', 'Show the permission policy'],
      ['/cwd [dir]', 'Show or change the project directory'],
      ['/shell [name]', 'Change the shell (powershell, cmd, bash, zsh, wsl)'],
      ['/ps', 'Show project processes'],
      ['/logs <id>', 'Tail a background process'],
      ['/stop <id>', 'Stop a background process'],
      ['/status', 'Account, usage, project and policy'],
      ['/usage', 'Free-plan quota'],
      ['/mcp', 'Configured MCP servers'],
      ['/skills', 'Installed skills'],
      ['/help', 'This help'],
      ['/exit', 'Quit'],
    ]);
  };

  const printPalette = () => {
    console.log(`\n  ${C.bold}Command palette${C.reset}`);
    PALETTE.forEach(([label], i) => console.log(`  ${String(i + 1).padStart(2)}  ${label}`));
    console.log(`  ${C.dim}Type a number or name · Enter to close${C.reset}`);
  };

  const switchSession = (id) => {
    const s = sessionStore.load(id);
    if (!s) { ui.error('Session not found'); return; }
    session = s;
    rt.agent.session = s;
    sessions = sessionStore.list();
    ui.success(`Switched to ${s.id} (${s.history.length} messages)`);
  };
  const newSession = () => {
    session = sessionStore.create(process.cwd());
    rt.agent.session = session;
    sessions = sessionStore.list();
    ui.success('New session ' + session.id);
  };

  const onKey = (str, key) => {
    if (!key) return;
    if (palettePending) {
      if (key.name === 'escape') { palettePending = false; console.log(`  ${C.dim}Palette closed${C.reset}`); }
      return;
    }
    if (!key.ctrl) return;
    if (key.name === 'p') {
      if (rl.line && rl.line.length) rl.write(null, { ctrl: true, name: 'u' });
      palettePending = true;
      printPalette();
    } else if (key.name === 'n') {
      if (rl.line && rl.line.length) rl.write(null, { ctrl: true, name: 'u' });
      newSession();
    }
  };
  process.stdin.on('keypress', onKey);

  const readComposer = async () => {
    if (palettePending) {
      return await ask(rl, `\n  ${C.dim}palette >${C.reset} `);
    }
    const width = ui.composerWidth();
    console.log(ui.composerTop(width));
    const parts = [];
    while (true) {
      const line = await ask(rl, parts.length ? ui.composerCont() : ui.composerPrompt());
      if (line === null) { console.log(ui.composerBottom(width)); return null; }
      if (!process.stdin.isTTY) console.log('');
      if (line.endsWith('\\')) { parts.push(line.slice(0, -1)); continue; }
      parts.push(line);
      break;
    }
    console.log(ui.composerBottom(width));
    return parts.join('\n').trim();
  };

  const handleInput = async (raw) => {
    const t = String(raw).trim();
    if (!t) return false;
    if (t === '/exit' || t === '/quit') return true;
    if (t === '/help') { printHelp(); return false; }
    if (t === '/new' || t === '/clear') { newSession(); return false; }
    if (t === '/rename' || t.startsWith('/rename ')) {
      const title = t.slice(7).trim();
      if (!title) { ui.error('Usage: /rename <title>'); return false; }
      sessionStore.rename(session, title);
      sessions = sessionStore.list();
      ui.success('Renamed to: ' + session.title);
      return false;
    }
    if (t === '/sessions') {
      const all = sessionStore.list();
      if (!all.length) { console.log('No saved sessions.'); return false; }
      all.slice(0, 15).forEach((s, i) => {
        console.log(`  ${String(i + 1).padStart(2)}  ${s.id === session.id ? ui.LIME() + '●' + C.reset : ' '} ${s.title || '(untitled)'}  ${C.dim}${s.messages} msgs · ${String(s.updatedAt).slice(0, 16).replace('T', ' ')}${C.reset}`);
      });
      const pick = (await ask(rl, '  # open · r# rename · d# delete · Enter cancel: ')) || '';
      const m = pick.trim().match(/^([rd])?\s*(\d+)$/i);
      if (!m) { if (pick.trim()) ui.error('Invalid choice'); return false; }
      const target = all[Number(m[2]) - 1];
      if (!target) { ui.error('No such session'); return false; }
      if (m[1] === 'r') {
        const title = await ask(rl, '  new title: ');
        if (title && title.trim()) sessionStore.rename(sessionStore.load(target.id), title.trim());
        sessions = sessionStore.list();
      } else if (m[1] === 'd') {
        if (target.id === session.id) { ui.error('Switch to another session before deleting this one'); return false; }
        sessionStore.remove(target.id);
        sessions = sessionStore.list();
        ui.success('Deleted ' + target.id);
      } else switchSession(target.id);
      return false;
    }
    if (t === '/mode' || t.startsWith('/mode ')) {
      let m = t.slice(5).trim();
      if (!m) {
        console.log(`\n  ${C.bold}Agent mode${C.reset}\n  ${ui.LIME()}●${C.reset} ${rt.mode === 'build' ? 'Build' : 'Plan'} active\n  1  Plan   ${C.dim}read-only analysis${C.reset}\n  2  Build  ${C.dim}full tools${C.reset}`);
        const pick = (await ask(rl, '  choose [1/2] or p/b (Enter cancel): ')) || '';
        m = /^(1|p|plan)$/i.test(pick.trim()) ? 'plan' : /^(2|b|build)$/i.test(pick.trim()) ? 'build' : '';
      } else if (/^(p|plan)$/i.test(m)) m = 'plan';
      else if (/^(b|build)$/i.test(m)) m = 'build';
      if (!m) return false;
      if (!['plan', 'build'].includes(m)) { ui.error('Unknown mode: ' + m); return false; }
      applyMode(rt, m);
      ui.success('Mode: ' + m + (m === 'plan' ? ' (read-only tools)' : ''));
      return false;
    }
    if (t === '/model') {
      console.log(`\n  ${C.bold}Model${C.reset}  ${ui.LIME()}●${C.reset} Auto · Zynx Router`);
      console.log(`  ${C.dim}The Zynx server routes each request to an available model. Per-model selection is not exposed by the API yet.${C.reset}\n`);
      return false;
    }
    if (t === '/yes') { rt.permissions.yes = !rt.permissions.yes; console.log('Auto-approve: ' + rt.permissions.yes); return false; }
    if (t === '/permissions') { console.log(rt.permissions.describe()); return false; }
    if (t === '/tools') { console.log(rt.tools.map(x => x.name).join(', ')); return false; }
    if (t === '/session') { console.log(session.id + '  (' + session.history.length + ' messages)'); return false; }
    if (t === '/mcp') {
      const servers = loadMcpConfig(rt.ws.root);
      const names = Object.keys(servers);
      console.log(names.length ? names.map(n => `  ${n}  ${C.dim}${servers[n].url || servers[n].command || ''}${C.reset}`).join('\n') : '  No MCP servers configured.');
      return false;
    }
    if (t === '/skills') {
      const skills = discoverSkills(rt.ws.root);
      console.log(skills.length ? skills.map(s => `  ${s.name}  ${C.dim}${s.description}${C.reset}`).join('\n') : '  No skills installed.');
      return false;
    }
    if (t === '/status') {
      let usage = null, user = null;
      try { if (apiToken()) { usage = await getJson('/api/usage'); const me = await getJson('/api/cli/me'); user = me.user; } } catch {}
      ui.statusBlock({
        user, apiUrl: require('./config').apiBase(), cwd: rt.ws.root, session: session.id,
        shell: rt.ctx.defaultShell, mode: rt.mode, usage,
        permissions: Object.entries(rt.permissions.policy).map(([k, v]) => `${k}:${v}`).join(' '),
      });
      return false;
    }
    if (t === '/usage') {
      try {
        const u = await getJson('/api/usage');
        console.log(`  ${C.bold}Free plan${C.reset}  ${u.sessionLeft}/${u.limit.session} left (5h) · ${u.weekLeft}/${u.limit.week} left (week)`);
      } catch (e) { ui.error(e.message); }
      return false;
    }
    if (t === '/ps' || t === '/processes') { ui.processTable([...rt.ctx.processes.values()]); return false; }
    if (t.startsWith('/logs ')) {
      const id = t.slice(6).trim();
      const p = rt.ctx.processes.get(id);
      if (!p) { ui.error('Unknown process: ' + id); return false; }
      const lines = (p.logs || []).join('').split('\n').slice(-40).join('\n');
      console.log(`\n${C.dim}${lines || '(no output yet)'}${C.reset}\n`);
      return false;
    }
    if (t.startsWith('/stop ')) {
      const id = t.slice(6).trim();
      if (!rt.ctx.processes.get(id)) { ui.error('Unknown process: ' + id); return false; }
      try { await rt.byName.get('stop_process').run({ id }); ui.success('Stopped ' + id); }
      catch (e) { ui.error(e.message); }
      return false;
    }
    if (t === '/shell' || t.startsWith('/shell ')) {
      const sh = t.slice(6).trim();
      if (!sh) console.log('Shell: ' + rt.ctx.defaultShell);
      else { rt.ctx.defaultShell = sh; console.log('Shell: ' + sh); }
      return false;
    }
    if (t === '/cwd' || t.startsWith('/cwd ')) {
      let d = t.slice(4).trim();
      if (!d) {
        console.log('Project: ' + rt.ws.root);
        d = (await ask(rl, '  new directory (Enter cancel): ')) || '';
        if (!d.trim()) return false;
        d = d.trim();
      }
      try { process.chdir(path.resolve(d)); console.log('Project: ' + process.cwd()); }
      catch (e) { ui.error('Cannot cd: ' + e.message); }
      return false;
    }
    try { await rt.agent.run(t); }
    catch (e) { ui.error(e.message); }
    return false;
  };

  const runPalette = async (input) => {
    const q = String(input || '').trim().toLowerCase();
    if (!q) return;
    let entry = null;
    if (/^\d+$/.test(q)) entry = PALETTE[Number(q) - 1];
    else entry = PALETTE.find(([label, cmd]) => label.toLowerCase().includes(q) || cmd.includes(q));
    if (!entry) { ui.error('No matching command'); return; }
    let cmd = entry[1];
    if (cmd === '/cwd') {
      const d = (await ask(rl, '  directory: ')) || '';
      if (!d.trim()) return;
      cmd = '/cwd ' + d.trim();
    }
    if (cmd === '/exit') { exitRequested = true; return; }
    await handleInput(cmd);
  };

  ui.home({ version });
  ui.homeFooter({ cwd: rt.ws.root, shell: rt.ctx.defaultShell });

  while (!exitRequested) {
    refreshUsage();
    console.log(ui.statusBar({
      processes: [...rt.ctx.processes.values()], usage: usageCache,
      mode: rt.mode, model: 'auto', provider: 'Zynx Router',
      session: session.id, sessionCount: sessions.length,
    }));
    const line = await readComposer();
    if (line === null) break;
    if (palettePending) { palettePending = false; await runPalette(line); continue; }
    const done = await handleInput(line);
    if (done) break;
  }
  process.stdin.removeListener('keypress', onKey);
}

module.exports = { runRepl, applyMode };
