import { describe, expect, it } from 'vitest'

import { applyInputLine, initialInputLine, type InputLineState } from './inputLine'

function run(
  data: string,
  state: InputLineState = initialInputLine,
  maxLength = 512,
): InputLineState {
  return applyInputLine(state, data, maxLength)
}

describe('applyInputLine', () => {
  it('appends printable characters', () => {
    expect(run('tail -f /var/log').text).toBe('tail -f /var/log')
  })

  it('appends data arriving in several chunks', () => {
    const first = run('hi')
    expect(run('story', first).text).toBe('history')
  })

  it('removes one character on backspace', () => {
    expect(run('\x7f', run('abcd')).text).toBe('abc')
    expect(run('\b', run('abc')).text).toBe('ab')
  })

  it('resets the line on Enter', () => {
    expect(run('\r', run('ls -la')).text).toBe('')
    expect(run('\n', run('ls -la')).text).toBe('')
  })

  it('resets the line on Ctrl+C', () => {
    expect(run('\x03', run('half typed')).text).toBe('')
  })

  it('clears the line on Ctrl+U and removes the last word on Ctrl+W', () => {
    expect(run('\x15', run('echo hello')).text).toBe('')
    expect(run('\x17', run('echo hello world')).text).toBe('echo hello ')
  })

  it('resumes tracking from the next typed characters after shell completion', () => {
    const afterTab = run('ec', initialInputLine)
    const completed = run('\t', afterTab)

    expect(completed.tracking).toBe(false)
    expect(run('ho', completed)).toEqual({ text: 'ho', tracking: true })
  })

  it('resumes tracking after escape sequences such as history navigation', () => {
    const afterArrow = run('\x1b[A', run('ec'))

    expect(afterArrow.tracking).toBe(false)
    expect(run('ta', afterArrow)).toEqual({ text: 'ta', tracking: true })
  })

  it('ignores control-only input while tracking is paused', () => {
    const paused = run('\t', run('ec'))
    expect(run('\x1b[A', paused)).toBe(paused)
  })

  it('stops tracking on unknown control characters', () => {
    expect(run('\x0c', run('clear')).tracking).toBe(false)
  })

  it('stops tracking on overlong input', () => {
    expect(run('x'.repeat(8), initialInputLine, 4).tracking).toBe(false)
  })

  it('resumes tracking on Enter or Ctrl+C', () => {
    const disabled = run('\t', run('ec'))

    expect(run('\r', disabled)).toEqual(initialInputLine)
    expect(run('\x03', disabled)).toEqual(initialInputLine)
  })

  it('handles pasted text arriving as one chunk', () => {
    expect(run('echo hello\x7f!').text).toBe('echo hell!')
  })

  it('counts unicode code points rather than UTF-16 units', () => {
    const state = run('中文')
    expect(run('\x7f', state).text).toBe('中')
  })

  it('does not mutate the input state', () => {
    const original = run('abc')
    run('def', original)
    expect(original.text).toBe('abc')
  })
})
