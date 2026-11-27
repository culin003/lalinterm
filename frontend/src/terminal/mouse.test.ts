import { describe, expect, it } from 'vitest'

import { stripMouseReports } from './mouse'

describe('stripMouseReports', () => {
  it('leaves keyboard input untouched', () => {
    expect(stripMouseReports('ls -al\r')).toBe('ls -al\r')
  })

  it('removes press and release reports', () => {
    expect(stripMouseReports('\x1b[<0;12;4M\x1b[<0;12;4m')).toBe('')
  })

  it('keeps text typed in the same chunk', () => {
    expect(stripMouseReports('a\x1b[<64;1;2M')).toBe('a')
  })
})
