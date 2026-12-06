'use strict';
const { spawn } = require('child_process');
const os = require('os');
const { classifyCommand } = require('../permissions');

const MAX_CAPTURE = 20000;

function shellInvocation(shell, command) {
  const s = String(shell || '').toLowerCase();
  if (s === 'cmd') return { file: 'cmd.exe', args: ['/d', '/s', '/c', command] };
  if (s === 'bash') return { file: 'bash', args: ['-lc', command] };
  if (s === 'zsh') return { file: 'zsh', args: ['-lc', command] };
  if (s === 'wsl') return { file: 'wsl.exe', args: ['bash', '-lc', command] };
  if (s === 'pwsh') return { file: 'pwsh', args: ['-NoProfile', '-NonInteractive', '-Command', command] };
  if (s === 'powershell') return { file: 'powershell.exe', args: ['-NoProfile', '-NonInteractive', '-Command', command] };
  if (process.platform === 'win32') return { file: 'powershell.exe', args: ['-NoProfile', '-NonInteractive', '-Command', command] };
  return { file: process.env.SHELL || 'bash', args: ['-lc', command] };
}

function killTree(child) {
  if (!child || child.exitCode !== null) return;
  try {
    if (process.platform === 'win32' && child.pid) {
      spawn('taskkill', ['/pid', String(child.pid), '/T', '/F'], { stdio: 'ignore' });
    } else if (child.pid) {
      process.kill(-child.pid, 'SIGKILL');
    } else child.kill('SIGKILL');
  } catch {
    try { child.kill('SIGKILL'); } catch {}
  }
}

function shellTools(ctx) {
  const { processes, defaultShell, registerChild } = ctx;
  const cat = (cmd) => ({ category: classifyCommand(cmd), detail: cmd });
  const tool = (name, description, params, readOnly, permission, run) => ({ name, description, params, readOnly, permission, run });

  return [
    tool('run_command', 'Run a shell command and stream its output.', '{"command":"npm test","shell":"bash","timeout":120}', false,
      (a) => cat(a.command),
      (a) => new Promise((resolve, reject) => {
        const command = String(a.command || '').trim();
        if (!command) return reject(new Error('run_command needs a command'));
        const shell = a.shell || defaultShell;
        const timeout = Math.min(600000, Math.max(1000, (Number(a.timeout) || 120) * 1000));
        const { file, args } = shellInvocation(shell, command);
        const child = spawn(file, args, { cwd: ctx.ws.root, env: { ...process.env, TERM: 'dumb', NO_COLOR: process.env.NO_COLOR || '' }, windowsHide: true });
        registerChild(child);
        let out = '', err = '', killed = false, timedOut = false;
        const timer = setTimeout(() => { timedOut = true; killTree(child); }, timeout);
        child.stdout.on('data', (d) => {
          const s = d.toString('utf8');
          out = (out + s).slice(-MAX_CAPTURE);
          process.stdout.write(s);
        });
        child.stderr.on('data', (d) => {
          const s = d.toString('utf8');
          err = (err + s).slice(-MAX_CAPTURE);
          if (process.stderr.isTTY) process.stderr.write('\x1b[31m' + s + '\x1b[0m');
          else process.stderr.write(s);
        });
        child.on('error', (e) => { clearTimeout(timer); reject(e); });
        child.on('close', (code, signal) => {
          clearTimeout(timer);
          if (ctx.cancelled) killed = true;
          const parts = [`[exit code ${code === null ? 'killed' : code}${signal ? ' signal ' + signal : ''}${timedOut ? ' timeout' : ''}${killed ? ' cancelled' : ''}]`];
          if (out) parts.push(out.trimEnd());
          if (err) parts.push('[stderr]\n' + err.trimEnd());
          resolve(parts.join('\n'));
        });
      })),

    tool('start_process', 'Start a long-running process in the background.', '{"command":"npm run dev"}', false,
      (a) => cat(a.command),
      (a) => {
        const command = String(a.command || '').trim();
        if (!command) throw new Error('start_process needs a command');
        const id = 'proc_' + Date.now().toString(36) + Math.random().toString(36).slice(2, 5);
        const { file, args } = shellInvocation(a.shell || defaultShell, command);
        const child = spawn(file, args, { cwd: ctx.ws.root, env: process.env, windowsHide: true, detached: process.platform !== 'win32' });
        const rec = { id, command, child, logs: [], startedAt: Date.now(), status: 'running', exitCode: null };
        processes.set(id, rec);
        const push = (s) => { rec.logs.push(s); if (rec.logs.length > 500) rec.logs.shift(); };
        child.stdout.on('data', d => push(d.toString('utf8')));
        child.stderr.on('data', d => push(d.toString('utf8')));
        child.on('close', (code) => { rec.status = 'exited'; rec.exitCode = code; push(`[process exited with code ${code}]`); });
        child.on('error', (e) => { rec.status = 'error'; push('[error] ' + e.message); });
        return `Started ${id}: ${command}`;
      }),

    tool('list_processes', 'List background processes started in this session.', '{}', true, () => ({ category: 'read', detail: 'processes' }),
      () => {
        if (!processes.size) return 'No background processes.';
        return [...processes.values()].map(p =>
          `${p.id}  ${p.status}  ${p.exitCode !== null ? 'exit=' + p.exitCode : Math.round((Date.now() - p.startedAt) / 1000) + 's'}  ${p.command}`
        ).join('\n');
      }),

    tool('read_process_logs', 'Read captured output of a background process.', '{"id":"proc_…","lines":80}', true, () => ({ category: 'read', detail: 'process logs' }),
      (a) => {
        const rec = processes.get(String(a.id));
        if (!rec) throw new Error('Unknown process: ' + a.id);
        const lines = Math.max(1, Math.min(500, Number(a.lines) || 80));
        return rec.logs.join('').split('\n').slice(-lines).join('\n') || '(no output yet)';
      }),

    tool('stop_process', 'Stop a background process.', '{"id":"proc_…"}', false, () => ({ category: 'shell', detail: 'stop background process' }),
      (a) => {
        const rec = processes.get(String(a.id));
        if (!rec) throw new Error('Unknown process: ' + a.id);
        killTree(rec.child);
        rec.status = 'stopped';
        return 'Stopped ' + rec.id;
      }),
  ];
}

module.exports = { shellTools, shellInvocation, killTree };
