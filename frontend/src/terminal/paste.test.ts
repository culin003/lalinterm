import { describe, expect, it } from 'vitest'

import { formatPastePreview, isMultiline } from './paste'

describe('isMultiline', () => {
  it('treats single-line text as not multiline', () => {
    expect(isMultiline('systemctl restart nginx')).toBe(false)
  })

  it('ignores a trailing newline', () => {
    expect(isMultiline('ls -al\n')).toBe(false)
    expect(isMultiline('ls -al\r\n')).toBe(false)
  })

  it('detects genuine multi-line content', () => {
    expect(isMultiline('cd /srv\nls -al')).toBe(true)
    expect(isMultiline('a\rb')).toBe(true)
  })
})

describe('formatPastePreview', () => {
  it('keeps short content unchanged', () => {
    expect(formatPastePreview('a\nb')).toBe('a\nb')
  })

  it('drops the trailing newline before previewing', () => {
    expect(formatPastePreview('a\nb\n')).toBe('a\nb')
  })

  it('truncates long content and reports the total line count', () => {
    const text = ['1', '2', '3', '4', '5', '6', '7'].join('\n')
    expect(formatPastePreview(text)).toBe('1\n2\n3\n4\n5\n…（共 7 行）')
  })
})
