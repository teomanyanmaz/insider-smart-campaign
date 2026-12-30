// PreToolUse hook for shell commands.
// Blocks commands that would show the API key in .env (exit 2). The deny rules in
// settings.json cover the file tools, this covers what they can't see.
// It prevents accidents. A script that opens the file itself still gets through.
import { readFileSync } from 'node:fs'

const RULES = [
  // .env, .env.local or .env*, but not .env.example or process.env.
  [/(?<![\w-])\.env(?![\w-])(?!\.example(?![\w.-]))/i, 'it names an .env file'],
  [/\bdocker(?:\.exe)?[\s-]+compose\b[^|;&\n]*\s(?:config|convert)\b/i, 'docker compose config prints the key'],
  [/\bdocker\b[^|;&\n]*\sinspect\b/i, 'docker inspect prints the key'],
  [/\bdocker\b[^|;&\n]*\s(?:exec|run)\s[^]*(?:\bprintenv\b|(?<![\w.-])env(?![\w=-])|\/environ\b|-c\s+["']?(?:set|export)\b)/i,
    "it prints a container's environment"],
  [/\$\{?(?:env:)?ANTHROPIC_API_KEY/i, 'it reads the key'],
  [/-Recurse\b[^]*\b(?:Select-String|sls|Get-Content|gc|cat|type)\b|\bfindstr\b[^|;&\n]*\s\/s\b/i,
    'a search through all files also reads .env'],
]

// "grep -r word ." reads .env without naming it. A search in one folder is fine.
function searchesEverything(command) {
  // Quoted text can hold pipes and spaces, so only quoted paths are kept.
  const plain = command.replace(/(["'])(.*?)\1/gs, (_, quote, text) => (/^[\w.:/\\-]+$/.test(text) ? text : 'text'))
  return plain.split(/[|;&\n]/).some((part) => {
    const grep = part.match(/(?:^|\s)grep\s+(.*)/)
    if (!grep || /\bgit\s+grep\b/.test(part)) return false
    const words = grep[1].trim().split(/\s+/)
    if (!words.some((word) => /^(?:-[a-z]*r[a-z]*|--(?:dereference-)?recursive)$/i.test(word))) return false
    const [, ...folders] = words.filter((word) => !word.startsWith('-') && !/^\d*[<>]/.test(word))
    return folders.length === 0 || folders.some((folder) => /^\.{1,2}[/\\]?$|insider-campaign[/\\]?$/i.test(folder))
  })
}

function problem(command) {
  if (typeof command !== 'string') return 'no command found'
  const rule = RULES.find(([pattern]) => pattern.test(command))
  if (rule) return rule[1]
  return searchesEverything(command) ? 'a search through all files also reads .env' : null
}

let reason
try {
  reason = problem(JSON.parse(readFileSync(0, 'utf8')).tool_input?.command)
} catch {
  reason = 'could not read the hook input'
}
if (reason) {
  console.error(
    `Blocked: ${reason}. Don't work around this. Use the Grep tool or git grep to search, .env.example to see the settings, and ask the user for anything that needs .env itself.`,
  )
  process.exit(2)
}
