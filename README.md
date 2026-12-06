# Zynx Code CLI

An autonomous terminal coding agent powered by [Zynx](https://zynx.blueflutex.in) (Blueflutex).
It inspects your project, reads and edits files, searches code, runs real commands and git operations - with your approval.

## Requirements

- Node.js 18+

## Install

macOS / Linux:

```sh
curl -fsSL https://zynx.blueflutex.in/downloads/install.sh | sh
```

Windows (PowerShell):

```powershell
irm https://zynx.blueflutex.in/downloads/install.ps1 | iex
```

Or install the tarball directly:

```sh
npm install -g https://zynx.blueflutex.in/downloads/zynx-code.tgz
```

## Log in

1. Open https://zynx.blueflutex.in and log in.
2. Click the terminal icon (Code CLI) and create an API token.
3. Run:

```sh
zynx login
```

Paste the token when asked.

## Commands

```sh
zynx                        # interactive session
zynx run "fix the tests"     # one-shot task
zynx plan "how is auth done" # read-only analysis
zynx build "add dark mode"   # implement a task
zynx doctor                 # environment + connectivity checks
zynx status                 # account, usage, project
zynx usage                  # free-plan quotas
zynx tools                  # list tools
zynx permissions            # show the permission policy
zynx sessions               # saved sessions
zynx models | agents | mcp | skills
zynx index                  # build/show the project index
```

Subagents: the agent can call `delegate` with `explore` (read-only search), `plan` (read-only design) or `general` (can modify), each with isolated context and role-filtered tools.

Options: `-y/--yes` (auto-approve), `--cwd <dir>`, `--shell powershell|cmd|bash|zsh|wsl`,
`-c/--continue`, `--session <id>`, `--allow-secrets`.

In a session: `/new`, `/sessions`, `/rename <t>`, `/mode [plan|build]`, `/model`, `/yes`, `/tools`, `/permissions`, `/cwd [dir]`, `/shell [name]`, `/ps`, `/logs <id>`, `/stop <id>`, `/status`, `/usage`, `/mcp`, `/skills`, `/help`, `/exit`.

Shortcuts: `Ctrl+P` command palette · `Ctrl+N` new session · `Tab` complete · `Esc` close palette · `Ctrl+C` cancel/exit. Multiline input: end a line with `\` (or paste with Shift+Enter in terminals that support it).

## Tools

- **Filesystem:** read_file, read_directory, write_file, edit_file, apply_patch, create_directory, move_file, rename_file, delete_file, glob_search, grep_search, file_metadata, file_diff
- **Terminal:** run_command (streaming), start_process, list_processes, read_process_logs, stop_process
- **Git:** status, diff, log, branch, blame, checkout, add, commit, merge, stash, restore
- **Skills:** read_skill (loads a skill's instructions)
- **Project intelligence:** project_overview, find_symbol, find_references, dependency_graph
- **Subagents:** delegate (explore / plan / general, isolated context)
- **MCP:** every tool exposed by your configured MCP servers (`mcp__server__tool`)

## Permissions

Every action goes through a policy engine (`allow` / `ask` / `deny`):

- Project reads and git inspection: allowed
- File writes, deletes, shell commands, installs, network and git writes: ask
- Credential files (`.env`, SSH keys, cloud credentials, certificates): blocked by default

Override in `~/.zynx/config.json` under `"permissions"`, or per project in `.zynx/permissions.json`.

## Sessions and logs

Conversations and tool results are saved to `~/.zynx/sessions/`. Resume with `zynx -c` (latest in this directory) or `zynx --session <id>`. Interrupted sessions are recovered with their history.

Every tool decision is written to an audit log in `~/.zynx/logs/audit-YYYY-MM-DD.jsonl`; view recent entries with `zynx logs`.

Project instructions are read from `AGENTS.md` and `ZYNX.md` in the project root.

## Skills

Add a folder with a `SKILL.md` (optional frontmatter: `name`, `description`) in `~/.zynx/skills/` or `.zynx/skills/`. The agent sees the skill list and can load one with `read_skill`. List them with `zynx skills`.

## MCP servers

Configure MCP servers in `~/.zynx/mcp.json` (or `.zynx/mcp.json` in a project):

```json
{
  "mcpServers": {
    "filesystem": { "command": "npx", "args": ["-y", "@modelcontextprotocol/server-filesystem", "."] },
    "remote": { "url": "https://example.com/mcp", "headers": { "Authorization": "Bearer ..." } }
  }
}
```

STDIO and Streamable HTTP transports are supported. `zynx mcp` lists servers; `zynx mcp tools` connects and lists discovered tools. Each MCP tool goes through the `mcp` permission category.

## Free plan

Website and CLI share one account quota (5-hour session window + weekly cap). Check it with `zynx usage`.
