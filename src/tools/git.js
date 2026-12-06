'use strict';
const { spawnSync } = require('child_process');

function gitRun(cwd, args) {
  const r = spawnSync('git', args, { cwd, encoding: 'utf8', timeout: 120000, maxBuffer: 10 * 1024 * 1024, windowsHide: true });
  if (r.error) throw new Error('git not available: ' + r.error.message);
  const out = ((r.stdout || '') + (r.stderr || '')).trim();
  if (r.status !== 0) throw new Error(out || ('git ' + args.join(' ') + ' failed'));
  return out || '(no output)';
}

function gitTools(ctx) {
  const { ws } = ctx;
  const tool = (name, description, params, readOnly, perm, run) => ({ name, description, params, readOnly, permission: perm, run });
  const read = (detail) => () => ({ category: 'git_read', detail });
  const write = (detail) => () => ({ category: 'git_write', detail });
  const run = (args) => gitRun(ws.root, args);

  return [
    tool('git_status', 'Show working tree status.', '{}', true, read('git status'),
      () => run(['status', '--short', '--branch'])),
    tool('git_diff', 'Show unstaged or staged changes.', '{"staged":false,"path":"src"}', true, read('git diff'),
      (a) => {
        const args = ['diff', '--stat'];
        if (a.staged) args.push('--staged');
        if (a.path) args.push('--', String(a.path));
        const stat = run(args);
        const full = run(['diff', ...(a.staged ? ['--staged'] : []), ...(a.path ? ['--', String(a.path)] : [])]);
        return stat + '\n\n' + full;
      }),
    tool('git_log', 'Show recent commits.', '{"n":10}', true, read('git log'),
      (a) => run(['log', '--oneline', '--decorate', '-n', String(Math.max(1, Math.min(50, Number(a.n) || 10)))])),
    tool('git_branch', 'List branches.', '{}', true, read('git branch'),
      () => run(['branch', '-a', '-vv'])),
    tool('git_blame', 'Show line authors for a file.', '{"file":"src/app.js"}', true, read('git blame'),
      (a) => run(['blame', '--date=short', String(a.file)]).split('\n').slice(0, 200).join('\n')),
    tool('git_checkout', 'Switch branch (or create it).', '{"branch":"feature-x","create":true}', false, write('git checkout'),
      (a) => run(a.create ? ['checkout', '-b', String(a.branch)] : ['checkout', String(a.branch)])),
    tool('git_add', 'Stage files.', '{"paths":["src/app.js"]}', false, write('git add'),
      (a) => run(['add', '--', ...(Array.isArray(a.paths) ? a.paths.map(String) : ['.'])]).trim() || 'Staged.'),
    tool('git_commit', 'Create a commit.', '{"message":"feat: ..."}', false, write('git commit'),
      (a) => {
        const msg = String(a.message || '').trim();
        if (!msg) throw new Error('git_commit needs a message');
        return run(['commit', '-m', msg]);
      }),
    tool('git_merge', 'Merge a branch.', '{"branch":"main"}', false, write('git merge'),
      (a) => run(['merge', String(a.branch)])),
    tool('git_stash', 'Stash changes (push/pop/list).', '{"action":"push"}', false, write('git stash'),
      (a) => {
        const action = String(a.action || 'push');
        if (!['push', 'pop', 'list', 'apply', 'drop'].includes(action)) throw new Error('Invalid stash action');
        return run(['stash', action]);
      }),
    tool('git_restore', 'Discard changes in files (destructive).', '{"paths":["src/app.js"]}', false, write('git restore'),
      (a) => run(['restore', '--', ...(Array.isArray(a.paths) ? a.paths.map(String) : [])])),
  ];
}

module.exports = { gitTools, gitRun };
