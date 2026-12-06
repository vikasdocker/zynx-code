'use strict';

function subagentTools(ctx) {
  return [{
    name: 'delegate',
    description: 'Delegate a focused task to a subagent with isolated context. Agents: explore (read-only search), plan (read-only design), general (can modify).',
    params: '{"agent":"explore|plan|general","task":"what to do"}',
    readOnly: false,
    permission: (a) => ({ category: 'subagent', detail: `${a.agent || 'explore'}: ${String(a.task || '').slice(0, 90)}` }),
    run: async (a) => {
      if (!ctx.delegate) throw new Error('Subagents are not available in this mode');
      const agent = String(a.agent || 'explore');
      const task = String(a.task || '').trim();
      if (!task) throw new Error('delegate needs a task');
      return ctx.delegate({ agent, task });
    },
  }];
}

module.exports = { subagentTools };
