'use strict';
const fs = require('fs');
const path = require('path');
const { loadConfig } = require('./config');

const DEFAULT_POLICY = {
  read: 'allow',
  write: 'ask',
  delete: 'ask',
  shell: 'ask',
  admin: 'ask',
  external: 'ask',
  network: 'ask',
  install: 'ask',
  git_read: 'allow',
  git_write: 'ask',
  mcp: 'ask',
  subagent: 'allow',
};

const PROTECTED_NAMES = new Set([
  '.env', '.env.local', '.env.production', '.env.development', '.env.test',
  'id_rsa', 'id_ed25519', 'id_ecdsa', 'id_dsa', 'credentials', '.netrc', '.npmrc', '.git-credentials', '.pgpass',
  'shadow', 'sam', 'secrets.json', 'service-account.json',
]);
const PROTECTED_EXT = new Set(['.pem', '.key', '.pfx', '.p12', '.keystore', '.jks']);
const PROTECTED_DIRS = new Set(['.ssh', '.aws', '.gnupg', '.kube', '.docker', '.azure']);

function commandTouchesProtected(cmd) {
  const c = String(cmd || '');
  const patterns = [
    /(^|[\s'"=<>|;&(])\.env(\.[\w.-]+)?($|[\s'"<>|;&)])/i,
    /(^|[\s'"=<>|;&(])(~|\$HOME|%USERPROFILE%|\/home\/[^/\s]+|\/Users\/[^/\s]+|C:\\Users\\[^\\\s]+)[\\/]\.ssh\b/i,
    /\bid_(rsa|ed25519|ecdsa|dsa)\b/i,
    /[\\/]\.aws[\\/]credentials\b/i,
    /[\\/]\.(npmrc|netrc|git-credentials|pgpass)\b/i,
    /client_secret_[\w.-]+\.json/i,
    /[^\s'"<>|;&]+\.(pem|pfx|p12)\b/i,
  ];
  return patterns.some(re => re.test(c));
}

function isProtectedPath(absPath) {
  const parts = String(absPath).split(/[\\/]+/).filter(Boolean);
  const base = parts[parts.length - 1] || '';
  const lower = base.toLowerCase();
  if (PROTECTED_NAMES.has(lower)) return true;
  if (PROTECTED_EXT.has(path.extname(lower))) return true;
  if (lower.startsWith('.env')) return true;
  if (parts.some(p => PROTECTED_DIRS.has(p.toLowerCase()))) return true;
  if (/^client_secret_.*\.json$/i.test(base)) return true;
  if (lower === 'config.json' && parts.some(p => p === '.zynx')) return true;
  return false;
}

function classifyCommand(cmd) {
  const c = String(cmd || '');
  if (/^\s*(sudo|runas|Start-Process\b.*-Verb\s+RunAs|net\s+user|reg\s+(add|delete)|shutdown|reboot|systemctl\s+(start|stop|restart|enable|disable)|launchctl|diskpart|bcdedit|sc\s+(config|stop|start|delete))\b/i.test(c)) return 'admin';
  if (/\b(npm|pnpm|yarn)\s+(i|install|add|upgrade)\b|\bpip3?\s+install\b|\buv\s+(pip\s+)?(install|add)\b|\bwinget\s+install\b|\bchoco\s+install\b|\bapt(-get)?\s+install\b|\bcargo\s+install\b|\bgo\s+install\b|\bbrew\s+install\b|\bnpx\s+--yes\s+(?!wrangler)/i.test(c)) return 'install';
  if (/\brm\s+-[a-z]*[rf]|\brmdir\b|\bdel\s+\/[fsq]|\berase\b|\bformat\s+[a-z]:|\bmkfs\b|\bdd\s+if=|Remove-Item\b[^\n]*-Recurse|>\s*\/dev\/sd/i.test(c)) return 'delete';
  if (/\b(curl|wget|ssh|scp|sftp|ftp|nc|ncat|telnet)\b|\bInvoke-WebRequest\b|\bInvoke-RestMethod\b|\b(irm|iwr)\b/i.test(c)) return 'network';
  if (/\bgit\s+(push|reset|checkout|switch|clean|rebase|merge|commit|add|stash|restore|rm|mv|tag|pull|cherry-pick|revert)\b/i.test(c)) return 'git_write';
  return 'shell';
}

function loadPolicy(root) {
  const policy = { ...DEFAULT_POLICY, ...(loadConfig().permissions || {}) };
  const projectFile = path.join(root, '.zynx', 'permissions.json');
  try {
    const project = JSON.parse(fs.readFileSync(projectFile, 'utf8'));
    for (const [k, v] of Object.entries(project)) {
      if (['allow', 'ask', 'deny'].includes(v)) policy[k] = v;
    }
  } catch {}
  return policy;
}

class PermissionEngine {
  constructor({ root, yes = false, allowSecrets = false, prompt = null }) {
    this.root = root;
    this.yes = yes;
    this.allowSecrets = allowSecrets;
    this.promptFn = prompt;
    this.policy = loadPolicy(root);
    this.decisions = [];
  }
  isProtected(absPath) { return isProtectedPath(absPath); }
  async check(category, detail, opts = {}) {
    const absPath = opts.path ? path.resolve(this.root, opts.path) : null;
    if (absPath && isProtectedPath(absPath) && !this.allowSecrets) {
      const d = { category, detail, decision: 'deny', reason: 'protected credential path' };
      this.decisions.push(d);
      return { allowed: false, reason: 'Protected credential file. Refusing to access it.', level: 'deny' };
    }
    if (!absPath && commandTouchesProtected(detail) && !this.allowSecrets) {
      this.decisions.push({ category, detail, decision: 'deny', reason: 'command references credentials' });
      return { allowed: false, reason: 'That command references a credential file, which is protected. Use --allow-secrets only if you really intend it.', level: 'deny' };
    }
    const level = this.policy[category] || 'ask';
    if (level === 'deny') {
      this.decisions.push({ category, detail, decision: 'deny' });
      return { allowed: false, reason: `Blocked by policy (${category}: deny).`, level };
    }
    if (level === 'allow' || this.yes) {
      this.decisions.push({ category, detail, decision: 'allow', auto: level === 'allow' });
      return { allowed: true, level };
    }
    if (!this.promptFn) {
      this.decisions.push({ category, detail, decision: 'deny', reason: 'non-interactive' });
      return { allowed: false, reason: 'Approval required but no prompt is available. Re-run with --yes or in interactive mode.', level };
    }
    const ans = await this.promptFn(category, detail);
    if (ans === 'a') {
      this.policy[category] = 'allow';
      this.decisions.push({ category, detail, decision: 'allow', always: true });
      return { allowed: true, level: 'ask' };
    }
    const allowed = ans === 'y' || ans === 'yes';
    this.decisions.push({ category, detail, decision: allowed ? 'allow' : 'deny' });
    return { allowed, level: 'ask' };
  }
  describe() {
    return Object.entries(this.policy).map(([k, v]) => `${k}: ${v}`).join('\n');
  }
}

module.exports = { PermissionEngine, classifyCommand, isProtectedPath, commandTouchesProtected, DEFAULT_POLICY, loadPolicy };
