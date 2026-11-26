import { describe, expect, it } from 'vitest'

import { isSudoOnlyInput, moveSuggestionIndex, stripSudo, suggestCommands } from './suggestions'

describe('suggestCommands', () => {
  it('matches Linux command prefixes', () => {
    expect(suggestCommands('tai')[0]?.command).toBe('tail -f')
    expect(suggestCommands('history')[0]?.command).toBe('history')
  })

  it('includes common operations commands such as systemctl', () => {
    expect(suggestCommands('systemctl')[0]?.command).toBe('systemctl status')
    expect(suggestCommands('journalctl')[0]?.command).toBe('journalctl -u')
    expect(suggestCommands('ss')[0]?.command).toBe('ss -tulnp')
  })

  it('stops suggesting once a space has been typed', () => {
    expect(suggestCommands('tail ')).toEqual([])
    expect(suggestCommands('tail -f /var/log/syslog')).toEqual([])
    expect(suggestCommands('systemctl status nginx')).toEqual([])
    expect(suggestCommands('sudo systemctl sta')).toEqual([])
    expect(suggestCommands('ls /nubomed/d')).toEqual([])
    expect(suggestCommands('ls')).not.toEqual([])
  })

  it('matches case-insensitively', () => {
    expect(suggestCommands('SYSTEMCTL', 10).map((item) => item.command)).toContain(
      'systemctl restart',
    )
  })

  it('falls back to substring matches on the first word', () => {
    expect(suggestCommands('ct')[0]?.command).toBe('systemctl status')
    expect(suggestCommands('status')).toEqual([])
  })

  it('returns nothing for empty, whitespace-only or unmatched input', () => {
    expect(suggestCommands('')).toEqual([])
    expect(suggestCommands('   ')).toEqual([])
    expect(suggestCommands('zzzz-not-a-command')).toEqual([])
  })

  it('honors the result limit', () => {
    expect(suggestCommands('s', 3)).toHaveLength(3)
  })

  it('suggests commands after sudo and its flags', () => {
    expect(suggestCommands('sudo systemctl')[0]?.command).toBe('systemctl status')
    expect(suggestCommands('sudo -u root tai')[0]?.command).toBe('tail -f')
    expect(suggestCommands('sudo -i tai')[0]?.command).toBe('tail -f')
  })

  it('offers common operations commands when only sudo has been typed', () => {
    expect(suggestCommands('sudo ')[0]?.command).toBe('systemctl status')
    expect(suggestCommands('sudo -u root ')[0]?.command).toBe('systemctl status')
  })

  it('does not mutate the catalog between calls', () => {
    const first = suggestCommands('ls')
    const second = suggestCommands('ls')
    expect(first.map((item) => item.command)).toEqual(second.map((item) => item.command))
  })
})

describe('stripSudo', () => {
  it('keeps a plain command unchanged', () => {
    expect(stripSudo('ls -la')).toEqual({ prefix: '', command: 'ls -la' })
    expect(stripSudo('tail -f /var/log')).toEqual({ prefix: '', command: 'tail -f /var/log' })
  })

  it('strips sudo and keeps its prefix', () => {
    expect(stripSudo('sudo systemctl status')).toEqual({
      prefix: 'sudo ',
      command: 'systemctl status',
    })
    expect(stripSudo(' sudo ls')).toEqual({ prefix: ' sudo ', command: 'ls' })
  })

  it('strips sudo flags and their values', () => {
    expect(stripSudo('sudo -u root tail -f')).toEqual({
      prefix: 'sudo -u root ',
      command: 'tail -f',
    })
    expect(stripSudo('sudo -i systemctl restart nginx')).toEqual({
      prefix: 'sudo -i ',
      command: 'systemctl restart nginx',
    })
  })

  it('does not strip bare sudo without a trailing space', () => {
    expect(stripSudo('sudo')).toEqual({ prefix: '', command: 'sudo' })
  })
})

describe('isSudoOnlyInput', () => {
  it('recognizes sudo and its flags only', () => {
    expect(isSudoOnlyInput('sudo')).toBe(true)
    expect(isSudoOnlyInput('sudo -u root')).toBe(true)
    expect(isSudoOnlyInput('sudo ls')).toBe(false)
    expect(isSudoOnlyInput('ls')).toBe(false)
    expect(isSudoOnlyInput('')).toBe(false)
  })
})

describe('moveSuggestionIndex', () => {
  it('moves one step at a time and wraps around', () => {
    expect(moveSuggestionIndex(0, 1, 3)).toBe(1)
    expect(moveSuggestionIndex(1, 1, 3)).toBe(2)
    expect(moveSuggestionIndex(2, 1, 3)).toBe(0)
    expect(moveSuggestionIndex(0, -1, 3)).toBe(2)
  })

  it('handles an empty list', () => {
    expect(moveSuggestionIndex(0, 1, 0)).toBe(0)
  })
})
