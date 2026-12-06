'use strict';
const fs = require('fs');
const path = require('path');
const { sha1, truncate } = require('./util');
const { toolPrompt } = require('./tools');
const { audit } = require('./audit');

const MAX_ROUNDS = 16;
const MAX_HISTORY_CHARS = Number(process.env.ZYNX_CONTEXT_CHARS || 120000);
const MAX_TOOL_RESULT = 8000;
const LOOP_REPEAT_LIMIT = 3;
const SUBAGENT_ROLES = {
  explore: { readOnly: true, prompt: 'You are the EXPLORE subagent. Search the repository and report findings concisely. Do not modify files.' },
  plan: { readOnly: true, prompt: 'You are the PLAN subagent. Analyze the repository and produce a concrete implementation plan. Do not modify files.' },
  general: { readOnly: false, prompt: 'You are the GENERAL subagent. Complete the delegated task carefully. Prefer small, safe changes and report what you did.' },
};

function readProjectInstructions(root) {
  const files = ['AGENTS.md', 'ZYNX.md'];
  const parts = [];
  for (const f of files) {
    try {
      const p = path.join(root, f);
      if (fs.existsSync(p)) parts.push(`# ${f}\n` + fs.readFileSync(p, 'utf8').slice(0, 6000));
    } catch {}
  }
  return parts.join('\n\n');
}

function extractToolCalls(text) {
  const calls = [];
  const re = /```tool\s*\n([\s\S]*?)```/g;
  let m;
  while ((m = re.exec(text))) {
    try { const j = JSON.parse(m[1].trim()); if (j && j.tool) calls.push(j); } catch {}
  }
  return calls;
}
function previewArgs(call) {
  const copy = { ...call };
  delete copy.tool;
  let s = JSON.stringify(copy);
  if (s.length > 140) s = s.slice(0, 137) + '...';
  return s;
}
// Models sometimes emit keys like ".path"; normalize to "path".
function normalizeArgs(call) {
  const out = {};
  for (const [k, v] of Object.entries(call)) {
    if (k === 'tool') continue;
    out[k.replace(/^[.\s]+/, '')] = v;
  }
  out.tool = call.tool;
  return out;
}

class Agent {
  constructor({ streamChat, tools, byName, permissions, session, onEvent = () => {}, projectRoot, skills = [], persist = true, depth = 0 }) {
    this.streamChat = streamChat;
    this.tools = tools;
    this.byName = byName;
    this.permissions = permissions;
    this.session = session;
    this.onEvent = onEvent;
    this.projectRoot = projectRoot;
    this.skills = skills;
    this.persist = persist;
    this.depth = depth;
    this.cancelled = false;
    this.running = false;
  }
  emit(ev) { try { this.onEvent(ev); } catch {} }
  cancel() { this.cancelled = true; }
  historyChars() {
    return this.session.history.reduce((n, m) => n + String(m.content || '').length, 0);
  }
  trimHistory() {
    const removed = [];
    while (this.session.history.length > 6 && this.historyChars() > MAX_HISTORY_CHARS) {
      removed.push(this.session.history.shift());
    }
    if (!removed.length) return;
    const notes = [];
    for (const m of removed) {
      const text = String(m.content || '').replace(/\s+/g, ' ');
      if (m.role === 'user' && !text.startsWith('TOOL RESULT')) notes.push('- user asked: ' + text.slice(0, 120));
      else if (m.role === 'assistant') notes.push('- assistant: ' + text.slice(0, 100));
    }
    const summary = `[Earlier context compacted: ${removed.length} message(s)]\n` + notes.slice(-10).join('\n');
    this.session.history.unshift({ role: 'user', content: summary });
    this.emit({ type: 'notice', text: `Compacted ${removed.length} old message(s) to fit the context budget.` });
  }
  systemPrompt() {
    const instructions = readProjectInstructions(this.projectRoot);
    const skills = require('./skills').skillsPrompt(this.skills || []);
    return [
      'You are Zynx Code, an autonomous terminal coding agent. You help the user inspect, write, debug and run code in their project.',
      'Project directory: ' + this.projectRoot,
      'Platform: ' + process.platform + ' (' + process.arch + '), Node ' + process.version,
      '',
      'To act on the machine, emit one or more tool calls as fenced blocks exactly like:',
      '```tool',
      '{"tool":"read_file","path":"src/app.js"}',
      '```',
      '',
      'Available tools:',
      toolPrompt(this.tools),
      '',
      'Rules:',
      '- Use paths relative to the project directory. Never touch files outside it.',
      '- Inspect before modifying: read the relevant files first.',
      '- Prefer targeted edits over full-file rewrites; use full writes only for new files.',
      '- You may batch several tool blocks in one reply. Independent read-only calls may run in parallel.',
      '- After tool results arrive, continue the task. Explain what you did briefly.',
      '- Never invent tool results. If you need information, call a tool.',
      '- Never claim a command succeeded unless its result says so.',
      '- Keep answers short and practical. Show code changes clearly.',
      skills ? '\n' + skills : '',
      instructions ? '\nProject instructions:\n' + instructions : '',
    ].filter(Boolean).join('\n');
  }
  async run(userText) {
    this.running = true;
    this.cancelled = false;
    this.session.status = 'running';
    audit({ type: 'session_start', session: this.session.id, cwd: this.projectRoot });
    this.session.history.push({ role: 'user', content: userText });
    this.trimHistory();
    let lastSig = null, repeats = 0, finalText = '';
    try {
      for (let round = 0; round < MAX_ROUNDS; round++) {
        if (this.cancelled) { this.emit({ type: 'notice', text: 'Cancelled.' }); break; }
        this.emit({ type: 'assistant_start', round });
        let out = '';
        await this.streamChat([{ role: 'system', content: this.systemPrompt() }, ...this.session.history], (d) => {
          out += d;
          this.emit({ type: 'delta', text: d });
        });
        this.emit({ type: 'assistant_end' });
        finalText = out;
        this.session.history.push({ role: 'assistant', content: out });
        const calls = extractToolCalls(out);
        if (!calls.length) break;
        const sig = sha1(JSON.stringify(calls));
        if (sig === lastSig) {
          repeats++;
          if (repeats >= LOOP_REPEAT_LIMIT - 1) {
            this.emit({ type: 'notice', text: 'Stopped: the model repeated the same tool calls. Try rephrasing the task.' });
            break;
          }
        } else { repeats = 0; lastSig = sig; }
        const results = await this.executeCalls(calls);
        for (const r of results) this.session.history.push({ role: 'user', content: r });
        this.trimHistory();
        if (this.persist) try { require('./session').save(this.session); } catch {}
        this.emit({ type: 'round_end', round });
      }
    } finally {
      this.running = false;
      this.session.status = 'done';
      if (this.cancelled) this.session.history.push({ role: 'assistant', content: '(interrupted)' });
      if (this.persist) try { require('./session').save(this.session); } catch {}
    }
    return finalText;
  }
  async runSubagent({ agent, task }) {
    if (this.depth >= 2) return 'SUBAGENT ERROR: maximum delegation depth reached';
    const role = SUBAGENT_ROLES[agent] || SUBAGENT_ROLES.explore;
    const subTools = this.tools.filter(t => (role.readOnly ? t.readOnly : t.name !== 'delegate'));
    const subByName = new Map(subTools.map(t => [t.name, t]));
    const subSession = {
      id: 'sub-' + Date.now().toString(36) + Math.random().toString(36).slice(2, 5),
      createdAt: new Date().toISOString(), cwd: this.projectRoot,
      title: 'Subagent: ' + agent, history: [], toolLog: [], status: 'running',
    };
    const sub = new Agent({
      streamChat: this.streamChat, tools: subTools, byName: subByName, permissions: this.permissions,
      session: subSession, projectRoot: this.projectRoot, skills: this.skills,
      persist: false, depth: this.depth + 1,
      onEvent: (ev) => {
        if (ev.type === 'delta') process.stdout.write(`\x1b[2m${ev.text}\x1b[0m`);
        else if (ev.type === 'tool_start') process.stdout.write(`\n\x1b[2m  ↳ subagent ${ev.tool} ${ev.args}\x1b[0m\n`);
        else if (ev.type === 'notice') process.stdout.write(`\n\x1b[2m  ↳ ${ev.text}\x1b[0m\n`);
      },
    });
    let out = '';
    try { out = await sub.run(role.prompt + '\n\nTASK:\n' + task); }
    catch (e) { return 'SUBAGENT ERROR: ' + e.message; }
    process.stdout.write('\n');
    return `SUBAGENT (${agent}) RESULT:\n${truncate(out || '(no output)', 6000)}`;
  }
  async executeCalls(calls) {
    const prepared = [];
    for (const raw of calls) {
      const call = normalizeArgs(raw);
      const tool = this.byName.get(call.tool);
      if (!tool) { prepared.push({ call, error: 'Unknown tool: ' + call.tool }); continue; }
      const perm = tool.permission ? tool.permission(call) : { category: 'read', detail: call.tool };
      const decision = await this.permissions.check(perm.category, perm.detail, { path: perm.path });
      prepared.push({ call, tool, decision });
    }
    const results = new Array(prepared.length);
    const canParallel = prepared.every(p => p.tool && p.decision && p.decision.allowed && p.tool.readOnly);
    if (canParallel) {
      await Promise.all(prepared.map(async (p, i) => { results[i] = await this.runOne(p); }));
    } else {
      for (let i = 0; i < prepared.length; i++) results[i] = await this.runOne(prepared[i]);
    }
    return results;
  }
  async runOne(p) {
    const { tool, decision, error } = p;
    const call = normalizeArgs(p.call);
    if (error) return `TOOL RESULT (${call.tool}): ERROR: ${error}`;
    if (!decision || !decision.allowed) {
      const reason = decision ? decision.reason : 'not allowed';
      audit({ type: 'tool_denied', session: this.session.id, tool: call.tool, args: previewArgs(call), reason });
      this.emit({ type: 'denied', tool: call.tool, args: previewArgs(call), reason });
      return `TOOL RESULT (${call.tool} ${previewArgs(call)}): DENIED: ${reason || 'user denied'}`;
    }
    this.emit({ type: 'tool_start', tool: call.tool, args: previewArgs(call) });
    const started = Date.now();
    let result;
    try {
      result = await tool.run(call);
    } catch (e) {
      result = 'ERROR: ' + e.message;
    }
    const ms = Date.now() - started;
    result = truncate(result == null ? '' : result, MAX_TOOL_RESULT);
    audit({ type: 'tool_result', session: this.session.id, tool: call.tool, args: previewArgs(call), ms, ok: !String(result).startsWith('ERROR') });
    this.session.toolLog = this.session.toolLog || [];
    this.session.toolLog.push({ tool: call.tool, args: previewArgs(call), result: String(result).slice(0, 2000), at: new Date().toISOString(), ms });
    if (this.session.toolLog.length > 200) this.session.toolLog.shift();
    this.emit({ type: 'tool_result', tool: call.tool, result: String(result), ms });
    return `TOOL RESULT (${call.tool} ${previewArgs(call)}):\n${result}`;
  }
}

module.exports = { Agent, extractToolCalls, readProjectInstructions };
