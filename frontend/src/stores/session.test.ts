import { describe, expect, it } from 'vitest'

import { promptAnswers, type AuthPromptView } from './session'

describe('promptAnswers', () => {
  it('returns no answers for host key prompts without prompts', () => {
    const prompt: AuthPromptView = {
      id: 'r1',
      kind: 'host-key',
      title: 'Unknown host key',
      message: 'fingerprint',
      host: 'example.com',
    }
    expect(promptAnswers(prompt, {})).toEqual([])
  })

  it('maps typed answers by prompt id and text', () => {
    const prompt: AuthPromptView = {
      id: 'r2',
      kind: 'password',
      title: 'Password',
      message: '',
      host: 'example.com',
      prompts: [
        { text: 'Password', echo: false },
        { text: 'Code', echo: true },
      ],
    }
    expect(promptAnswers(prompt, { 'r2:Password': 'secret', 'r2:Code': '123456' })).toEqual([
      'secret',
      '123456',
    ])
    expect(promptAnswers(prompt, {})).toEqual(['', ''])
  })
})
