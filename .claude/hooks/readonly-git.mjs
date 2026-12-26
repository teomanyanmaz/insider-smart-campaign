// PreToolUse hook for the code-reviewer subagent.
// Allows one plain, read-only git command and blocks everything else (exit 2).
import { readFileSync } from 'node:fs'

const SUBCOMMANDS = ['status', 'diff', 'log', 'show']

function problem(command) {
  if (typeof command !== 'string') return 'no command found'
  // No quotes, pipes, redirects, chaining, substitution or new lines.
  if (!/^[A-Za-z0-9 _.,\/:=@^~%+-]+$/.test(command)) return 'unsupported characters'
  const [program, subcommand, ...args] = command.trim().split(/ +/)
  if (program !== 'git' || !SUBCOMMANDS.includes(subcommand)) return 'not a read-only git command'
  // --output writes files and --ext-diff runs programs. Git accepts short forms such as --outp.
  if (args.some((arg) => /^--(ou|ext)/.test(arg))) return 'option can write files or run programs'
  return null
}

let reason
try {
  reason = problem(JSON.parse(readFileSync(0, 'utf8')).tool_input?.command)
} catch {
  reason = 'could not read the hook input'
}
if (reason) {
  console.error(
    `Blocked: ${reason}. Use a single command: git ${SUBCOMMANDS.join('|')}, without quotes, pipes or redirects. Use Read, Grep and Glob for files.`,
  )
  process.exit(2)
}
