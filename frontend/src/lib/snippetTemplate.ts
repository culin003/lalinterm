// Renders command snippet bodies locally. The backend only validates and
// stores the template; substitution never leaves the client so that secrets
// typed into the variable form are not persisted.
//
// Supported syntax:
//   ${name}            required variable
//   ${name:-default}   variable with an fallback used when no value is set
//   $$                 a literal dollar sign
// Anything that does not parse as one of the above is emitted verbatim, so a
// body containing shell syntax such as $HOME or $(date) is stored untouched.

const VAR_NAME = /^[A-Za-z_][A-Za-z0-9_]*$/

/**
 * Built-in variables are filled automatically from the current host/pane
 * context instead of prompting the user. Any reference whose name is not listed
 * here is treated as a user-supplied variable.
 *
 * `${cwd}` and `${selection}` come from the terminal (OSC 7 and the current
 * selection) and fall back to a user-supplied variable whenever the context
 * has no value yet.
 */
export const BUILTIN_VARIABLES = ['host', 'user', 'hostname', 'date', 'cwd', 'selection'] as const

const BUILTIN_SET = new Set<string>(BUILTIN_VARIABLES)

/** Reports whether a variable name is auto-filled from context. */
export function isBuiltinVariable(name: string): boolean {
  return BUILTIN_SET.has(name)
}

export interface RenderedTemplate {
  /** The body with every resolvable variable substituted. */
  text: string
  /** Referenced variables that had no value and no fallback, in first-seen order. */
  missing: string[]
}

interface VarToken {
  kind: 'var'
  name: string
  fallback: string | null
}

interface LiteralToken {
  kind: 'literal'
  value: string
}

type Token = VarToken | LiteralToken

function parseVar(inner: string): VarToken | null {
  const sep = inner.indexOf(':-')
  let name = inner
  let fallback: string | null = null
  if (sep >= 0) {
    name = inner.slice(0, sep)
    fallback = inner.slice(sep + 2)
  }
  name = name.trim()
  if (!VAR_NAME.test(name)) return null
  return { kind: 'var', name, fallback }
}

function tokenize(body: string): Token[] {
  const tokens: Token[] = []
  let literal = ''
  const flush = (): void => {
    if (literal) {
      tokens.push({ kind: 'literal', value: literal })
      literal = ''
    }
  }

  let index = 0
  while (index < body.length) {
    const char = body[index]
    if (char !== '$') {
      literal += char
      index += 1
      continue
    }
    const next = body[index + 1]
    if (next === '$') {
      literal += '$'
      index += 2
      continue
    }
    if (next === '{') {
      const end = body.indexOf('}', index + 2)
      if (end !== -1) {
        const parsed = parseVar(body.slice(index + 2, end))
        if (parsed) {
          flush()
          tokens.push(parsed)
          index = end + 1
          continue
        }
      }
    }
    // Not a variable or escape: keep the dollar sign as written.
    literal += char
    index += 1
  }
  flush()
  return tokens
}

export interface VariableRef {
  name: string
  /** Fallback written as ${name:-fallback}, or null when the variable is mandatory. */
  fallback: string | null
}

/** Returns every referenced variable and its fallback, in first-seen order. */
export function analyzeVariables(body: string): VariableRef[] {
  const refs: VariableRef[] = []
  const seen = new Set<string>()
  for (const token of tokenize(body)) {
    if (token.kind === 'var' && !seen.has(token.name)) {
      seen.add(token.name)
      refs.push({ name: token.name, fallback: token.fallback })
    }
  }
  return refs
}

/** Returns the variable names referenced by a body, in first-seen order. */
export function extractVariables(body: string): string[] {
  return analyzeVariables(body).map((ref) => ref.name)
}

/**
 * Substitutes values into a body. A value counts as provided only when it is a
 * non-empty string; an empty value falls through to the fallback, exactly like
 * the shell's ${name:-default} expansion.
 */
export function renderTemplate(body: string, values: Record<string, string>): RenderedTemplate {
  let text = ''
  const missing: string[] = []
  const missingSeen = new Set<string>()

  for (const token of tokenize(body)) {
    if (token.kind === 'literal') {
      text += token.value
      continue
    }
    const raw = values[token.name]
    if (raw !== undefined && raw !== '') {
      text += raw
      continue
    }
    if (token.fallback !== null && token.fallback !== '') {
      text += token.fallback
      continue
    }
    text += '${' + token.name + '}'
    if (!missingSeen.has(token.name)) {
      missingSeen.add(token.name)
      missing.push(token.name)
    }
  }

  return { text, missing }
}
