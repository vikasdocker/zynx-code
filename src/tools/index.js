'use strict';
const { fsTools } = require('./fs');
const { shellTools } = require('./shell');
const { gitTools } = require('./git');

function createTools(ctx, extra = []) {
  const tools = [...fsTools(ctx), ...shellTools(ctx), ...gitTools(ctx), ...extra];
  const byName = new Map(tools.map(t => [t.name, t]));
  return { tools, byName };
}

function toolPrompt(tools) {
  return tools.map(t => `- ${t.name} ${t.params}`).join('\n');
}

module.exports = { createTools, toolPrompt };
