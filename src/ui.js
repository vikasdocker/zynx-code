'use strict';
const os = require('os');
const { C } = require('./util');

const tty = () => process.stdout.isTTY && !process.env.NO_COLOR;
const LIME = () => (tty() ? '\x1b[38;5;191m' : '');
const LIME_DIM = () => (tty() ? '\x1b[38;5;107m' : '');

function stripAnsi(s) { return String(s).replace(/\x1b\[[0-9;]*m/g, ''); }
function padEnd(s, n) { s = String(s); return s + ' '.repeat(Math.max(0, n - stripAnsi(s).length)); }
function padStart(s, n) { s = String(s); return ' '.repeat(Math.max(0, n - stripAnsi(s).length)) + s; }

function box(lines, width = 66) {
  const top = LIME() + '╭' + '─'.repeat(width) + '╮' + C.reset;
  const bottom = LIME() + '╰' + '─'.repeat(width) + '╯' + C.reset;
  const body = lines.map(l => LIME() + '│' + C.reset + ' ' + padEnd(l, width - 1) + LIME() + '│' + C.reset);
  return [top, ...body, bottom].join('\n');
}

function banner({ version, cwd, mode, shell, session, model, tools, skills, mcp, resumed }) {
  const title = `${LIME()}◈${C.reset} ${C.bold}ZYNX CODE${C.reset}`;
  const right = `${C.dim}v${version}${C.reset}`;
  const head = `${title}${' '.repeat(Math.max(1, 64 - stripAnsi(title).length - stripAnsi(right).length))}${right}`;
  const tagline = `${C.dim}autonomous coding agent · Blueflutex${C.reset}`;
  console.log('\n' + box([head, tagline]) + '\n');
  const kv = (k, v) => console.log(`  ${C.dim}${padEnd(k, 9)}${C.reset}${v}`);
  kv('project', C.bold + cwd + C.reset);
  kv('mode', mode + '  ' + C.dim + '· shell' + C.reset + ' ' + shell + '  ' + C.dim + '· session' + C.reset + ' ' + session);
  kv('model', model + '  ' + C.dim + '(Zynx routes each request)' + C.reset);
  kv('tools', `${tools}` + (skills ? `  ${C.dim}· skills${C.reset} ${skills}` : '') + (mcp ? `  ${C.dim}· mcp${C.reset} ${mcp}` : ''));
  if (resumed) console.log(`\n  ${C.yellow}Recovered session with ${resumed} messages.${C.reset}`);
  console.log(`\n  ${C.dim}Type your task.${C.reset} ${LIME_DIM()}/help${C.reset}${C.dim} for commands ·${C.reset} ${LIME_DIM()}/exit${C.reset}${C.dim} to quit${C.reset}\n`);
}

function emptyState() {
  console.log(`  ${C.dim}Try:${C.reset}`);
  for (const s of ['Explain this codebase', 'Fix the failing tests', 'Add a README with setup steps']) {
    console.log(`   ${LIME_DIM()}❯${C.reset} ${C.dim}${s}${C.reset}`);
  }
  console.log('');
}

function promptString() { return `\n${LIME()}❯${C.reset} `; }

function assistantHeader() {
  return `\n${LIME()}◆${C.reset} ${C.bold}Zynx${C.reset}\n`;
}

let spinnerTimer = null;
const FRAMES = ['⠋', '⠙', '⠹', '⠸', '⠼', '⠴', '⠦', '⠧', '⠇', '⠏'];
function spinnerStart(label = 'Thinking') {
  if (!tty() || spinnerTimer) return;
  let i = 0;
  spinnerTimer = setInterval(() => {
    process.stdout.write('\r\x1b[2K' + C.dim + '  ' + FRAMES[i++ % FRAMES.length] + ' ' + label + '…' + C.reset);
  }, 80);
}
function spinnerStop() {
  if (!spinnerTimer) return;
  clearInterval(spinnerTimer);
  spinnerTimer = null;
  process.stdout.write('\r\x1b[2K');
}

function toolLine(tool, args) {
  console.log(`\n  ${LIME_DIM()}${toolIcon(tool)}${C.reset} ${C.bold}${tool}${C.reset} ${C.dim}${args}${C.reset}`);
}
function toolIcon(name) {
  if (String(name).startsWith('mcp__')) return '⬡';
  if (name === 'delegate') return '◈';
  if (/^(write|edit|apply|create|move|rename)_/.test(name)) return '✎';
  if (name === 'delete_file') return '✖';
  if (/^(run_command|start_process|stop_process)$/.test(name)) return '⌘';
  if (String(name).startsWith('git_')) return '⑂';
  if (/^(list_processes|read_process_logs)$/.test(name)) return '⚙';
  return '▤';
}
function toolResult(result, ms) {
  const lines = String(result).split('\n');
  const shown = lines.slice(0, 10);
  const ok = /^(Wrote|Edited|Applied|Moved|Renamed|Created|Deleted|Staged|Started|Stopped)/.test(lines[0] || '');
  console.log(`  ${C.dim}╰ ${ms != null ? ms + 'ms · ' : ''}${lines.length} line(s)${C.reset}`);
  shown.forEach((l, i) => {
    const color = i === 0 && ok ? C.green : C.dim;
    console.log(`    ${color}${l}${C.reset}`);
  });
  if (lines.length > 10) console.log(`    ${C.dim}… ${lines.length - 10} more line(s)${C.reset}`);
}
function pixelLogo() {
  const glyphs = {
    Z: ['██████', '    ██', '   ██ ', '  ██  ', ' ██   ', '██████'],
    Y: ['██  ██', '██  ██', ' ████ ', '  ██  ', '  ██  ', '  ██  '],
    N: ['██   ██', '███  ██', '███  ██', '██ █ ██', '██  ███', '██   ██'],
    X: ['██  ██', '██  ██', ' ████ ', '  ██  ', ' ████ ', '██  ██'],
  };
  const rows = ['', '', '', '', '', ''];
  let first = true;
  for (const ch of 'ZYNX') {
    const g = glyphs[ch];
    for (let i = 0; i < 6; i++) rows[i] += (first ? '' : '  ') + g[i];
    first = false;
  }
  return rows.map(r => `${C.bold}${r}${C.reset}`);
}

function home({ version, cwd, shell, session, sessionCount }) {
  const w = Math.max(40, process.stdout.columns || 80);
  const center = (s) => ' '.repeat(Math.max(0, Math.floor((w - stripAnsi(s).length) / 2))) + s;
  console.log('');
  console.log(center(`${C.dim}ZYNX CODE${C.reset} ${C.dim}·${C.reset} ${C.dim}v${version}${C.reset}`));
  console.log('');
  for (const line of pixelLogo()) console.log(center(line));
  console.log('');
  console.log(center(`${C.dim}Your Autonomous Coding Agent${C.reset}`));
  console.log(center(`${LIME_DIM()}──────────${C.reset}`));
  console.log('');
}

function composerWidth() {
  return Math.max(30, Math.min(98, (process.stdout.columns || 80) - 6));
}
function composerTop(width = composerWidth()) { return '  ' + C.dim + '╭' + '─'.repeat(width) + '╮' + C.reset; }
function composerBottom(width = composerWidth()) { return '  ' + C.dim + '╰' + '─'.repeat(width) + '╯' + C.reset; }
function composerPrompt() { return '  ' + C.dim + '│' + C.reset + ' ' + LIME() + '❯' + C.reset + ' '; }
function composerCont() { return '  ' + C.dim + '│' + C.reset + '   '; }

function statusBar({ processes = [], usage = null, mode = 'build', model = 'auto', provider = 'Zynx Router', session = '', sessionCount = 1 }) {
  const running = processes.filter(p => p.status === 'running').length;
  const seg = [];
  seg.push(`${running ? LIME() : C.dim}⚙ ${running} proc${C.reset}`);
  if (usage && usage.limit) seg.push(`${C.dim}${usage.sessionLeft}/${usage.limit.session} msgs${C.reset}`);
  const modes = mode === 'plan'
    ? `${LIME()}Plan${C.reset}${C.dim}/${C.reset}${C.dim}Build${C.reset}`
    : `${C.dim}Plan${C.reset}${C.dim}/${C.reset}${LIME()}Build${C.reset}`;
  seg.push(modes);
  seg.push(`${C.dim}Model${C.reset} ${model} ${C.dim}· ${provider}${C.reset}`);
  if (sessionCount > 1) seg.push(`${C.dim}sess ${sessionCount}${C.reset}`);
  seg.push(`${C.dim}${new Date().toTimeString().slice(0, 5)}${C.reset}`);
  return '  ' + seg.join(`  ${C.dim}│${C.reset}  `);
}

function homeFooter({ cwd, shell }) {
  console.log(`  ${C.bold}${cwd}${C.reset}  ${C.dim}· ${shell}${C.reset}`);
  console.log(`  ${C.dim}/help commands${C.reset}${' '.repeat(Math.max(1, (process.stdout.columns || 80) - 32))}${C.dim}Ctrl+P palette · Ctrl+N new session${C.reset}`);
}
function processBar({ processes = [], usage = null }) {
  const running = processes.filter(p => p.status === 'running').length;
  const exited = processes.length - running;
  const seg = [];
  seg.push(`${running ? LIME() : C.dim}⚙ ${running} running${C.reset}${exited ? `${C.dim} · ${exited} exited${C.reset}` : ''}`);
  if (usage && usage.limit) seg.push(`${C.dim}${usage.sessionLeft}/${usage.limit.session} msgs${C.reset}`);
  seg.push(`${C.dim}${new Date().toTimeString().slice(0, 5)}${C.reset}`);
  return '  ' + seg.join(`  ${C.dim}│${C.reset}  `);
}
function processTable(processes) {
  if (!processes.length) {
    console.log(`\n  ${C.dim}No background processes in this session. The agent can start dev servers/builds with the start_process tool.${C.reset}\n`);
    return;
  }
  console.log(`\n  ${C.bold}${padEnd('ID', 22)}${padEnd('STATUS', 10)}${padEnd('UPTIME', 10)}${padEnd('LOGS', 7)}COMMAND${C.reset}`);
  for (const p of processes) {
    const status = p.status === 'running' ? `${LIME()}running${C.reset}` : `${C.dim}${p.status}${C.reset}`;
    const up = Math.round((Date.now() - p.startedAt) / 1000) + 's';
    const lines = (p.logs || []).join('').split('\n').length - 1;
    console.log(`  ${padEnd(p.id, 22)}${padEnd(status, 10)}${padEnd(up, 10)}${padEnd(String(lines), 7)}${C.dim}${String(p.command).slice(0, 60)}${C.reset}`);
  }
  console.log(`\n  ${C.dim}/logs <id> to view output · /stop <id> to stop${C.reset}\n`);
}
function denied(tool, reason) {
  console.log(`  ${C.red}✖ ${tool} denied${C.reset}${reason ? ' ' + C.dim + reason + C.reset : ''}`);
}
function notice(text) { console.log(`  ${C.yellow}! ${text}${C.reset}`); }
function error(text) { console.log(`  ${C.red}✖ ${text}${C.reset}`); }
function success(text) { console.log(`  ${LIME()}✓${C.reset} ${text}`); }

function statusBlock({ user, apiUrl, cwd, session, shell, mode, usage, permissions }) {
  const kv = (k, v) => console.log(`  ${C.dim}${padEnd(k, 11)}${C.reset}${v}`);
  console.log(`\n${LIME()}◈${C.reset} ${C.bold}Status${C.reset}`);
  kv('account', user ? `${user.name} <${user.email}>` : 'guest (not logged in)');
  kv('api', apiUrl);
  kv('project', cwd);
  kv('session', session);
  kv('mode', mode + ' · shell ' + shell);
  if (usage && usage.limit) kv('usage', `${usage.sessionLeft}/${usage.limit.session} left (5h) · ${usage.weekLeft}/${usage.limit.week} left (week)`);
  if (permissions) kv('policy', permissions);
  console.log('');
}

function helpBlock(lines) {
  console.log(`\n${LIME()}◈${C.reset} ${C.bold}Commands${C.reset}`);
  for (const [cmd, desc] of lines) console.log(`  ${LIME_DIM()}${padEnd(cmd, 16)}${C.reset}${C.dim}${desc}${C.reset}`);
  console.log('');
}

module.exports = {
  banner, emptyState, promptString, assistantHeader, spinnerStart, spinnerStop,
  toolLine, toolResult, denied, notice, error, success, statusBlock, helpBlock,
  processBar, processTable, toolIcon,
  home, homeFooter, statusBar, composerWidth, composerTop, composerBottom, composerPrompt, composerCont, pixelLogo,
  box, padEnd, padStart, stripAnsi, LIME, LIME_DIM,
};
