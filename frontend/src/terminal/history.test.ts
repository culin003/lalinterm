import { describe, expect, it } from 'vitest'

import {
  appendOutputTail,
  commandFromRenderedLine,
  detectPasswordPrompt,
  isRecordableCommand,
} from './history'

describe('isRecordableCommand', () => {
  it('accepts normal shell commands', () => {
    expect(isRecordableCommand('tail -f /var/log/syslog')).toBe(true)
    expect(isRecordableCommand('systemctl status nginx')).toBe(true)
    expect(isRecordableCommand('sudo -u root journalctl -xe')).toBe(true)
  })

  it('rejects empty input', () => {
    expect(isRecordableCommand('')).toBe(false)
    expect(isRecordableCommand('   ')).toBe(false)
  })

  it('rejects password-related input', () => {
    expect(isRecordableCommand('passwd')).toBe(false)
    expect(isRecordableCommand('mysecretpassword')).toBe(false)
    expect(isRecordableCommand('export API_KEY=abc')).toBe(false)
    expect(isRecordableCommand('echo $TOKEN')).toBe(false)
    expect(isRecordableCommand('openssl passwd -6')).toBe(false)
  })
})

describe('detectPasswordPrompt', () => {
  it('detects common password prompts', () => {
    expect(detectPasswordPrompt('Password: ')).toBe(true)
    expect(detectPasswordPrompt('[sudo] password for cooper: ')).toBe(true)
    expect(detectPasswordPrompt('Enter passphrase for key: ')).toBe(true)
    expect(detectPasswordPrompt('last login: today\nSecret: ')).toBe(true)
  })

  it('does not treat ordinary output as a password prompt', () => {
    expect(detectPasswordPrompt('cooper@host:~$ ')).toBe(false)
    expect(detectPasswordPrompt('systemctl status nginx')).toBe(false)
    expect(detectPasswordPrompt('')).toBe(false)
  })
})

describe('commandFromRenderedLine', () => {
  it('strips common shell prompts', () => {
    expect(
      commandFromRenderedLine('cooper@host:~$ tail -f /nubomed/service/logs/smart-cabinet.log'),
    ).toBe('tail -f /nubomed/service/logs/smart-cabinet.log')
    expect(commandFromRenderedLine('root@host# systemctl status nginx')).toBe(
      'systemctl status nginx',
    )
    expect(commandFromRenderedLine('[cooper@host ~]$ pwd')).toBe('pwd')
  })

  it('keeps the line when no prompt is present', () => {
    expect(commandFromRenderedLine('tail -f app.log')).toBe('tail -f app.log')
  })

  it('does not strip dollar signs inside the command', () => {
    expect(commandFromRenderedLine('~$ echo $HOME')).toBe('echo $HOME')
  })
})

describe('appendOutputTail', () => {
  it('keeps only the bounded tail of the output', () => {
    expect(appendOutputTail('abcdef', 'ghi', 5)).toBe('efghi')
    expect(appendOutputTail('', 'hello', 256)).toBe('hello')
  })
})
