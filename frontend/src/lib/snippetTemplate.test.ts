import { describe, expect, it } from 'vitest'

import {
  BUILTIN_VARIABLES,
  analyzeVariables,
  extractVariables,
  isBuiltinVariable,
  renderTemplate,
} from './snippetTemplate'

describe('isBuiltinVariable', () => {
  it('recognizes the auto-filled names', () => {
    for (const name of BUILTIN_VARIABLES) {
      expect(isBuiltinVariable(name)).toBe(true)
    }
  })

  it('includes the terminal context names', () => {
    expect(isBuiltinVariable('cwd')).toBe(true)
    expect(isBuiltinVariable('selection')).toBe(true)
  })

  it('treats arbitrary names as user variables', () => {
    expect(isBuiltinVariable('service')).toBe(false)
    expect(isBuiltinVariable('path')).toBe(false)
  })
})

describe('analyzeVariables', () => {
  it('reports fallbacks alongside names', () => {
    expect(analyzeVariables('tail -n ${lines:-50} ${file}')).toEqual([
      { name: 'lines', fallback: '50' },
      { name: 'file', fallback: null },
    ])
  })
})

describe('extractVariables', () => {
  it('lists referenced variables in first-seen order without duplicates', () => {
    expect(extractVariables('scp ${file} ${user}@${host}:${file}')).toEqual([
      'file',
      'user',
      'host',
    ])
  })

  it('ignores fallback syntax when collecting names', () => {
    expect(extractVariables('echo ${greeting:-hello}')).toEqual(['greeting'])
  })

  it('returns nothing for bodies without variables', () => {
    expect(extractVariables('journalctl -u nginx -n 100')).toEqual([])
  })

  it('leaves shell syntax alone', () => {
    expect(extractVariables('echo $HOME $(date)')).toEqual([])
  })
})

describe('renderTemplate', () => {
  it('substitutes provided values', () => {
    expect(renderTemplate('ssh ${user}@${host}', { user: 'root', host: 'db1' })).toEqual({
      text: 'ssh root@db1',
      missing: [],
    })
  })

  it('uses the fallback when a value is unset', () => {
    expect(renderTemplate('tail -n ${lines:-50} ${file}', { file: 'app.log' })).toEqual({
      text: 'tail -n 50 app.log',
      missing: [],
    })
  })

  it('prefers a provided value over the fallback', () => {
    expect(renderTemplate('tail -n ${lines:-50}', { lines: '200' })).toEqual({
      text: 'tail -n 200',
      missing: [],
    })
  })

  it('treats an empty value as unset', () => {
    expect(renderTemplate('tail -n ${lines:-50}', { lines: '' })).toEqual({
      text: 'tail -n 50',
      missing: [],
    })
  })

  it('reports variables with neither value nor fallback and keeps the placeholder', () => {
    expect(renderTemplate('ssh ${user}@${host}', { user: 'root' })).toEqual({
      text: 'ssh root@${host}',
      missing: ['host'],
    })
  })

  it('collapses a literal double dollar into one', () => {
    expect(renderTemplate('echo $$HOME ${x}', { x: '1' })).toEqual({
      text: 'echo $HOME 1',
      missing: [],
    })
  })

  it('keeps unparsable placeholders verbatim', () => {
    expect(renderTemplate('echo ${9bad} ${}', {})).toEqual({
      text: 'echo ${9bad} ${}',
      missing: [],
    })
  })
})
