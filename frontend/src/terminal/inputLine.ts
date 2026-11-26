// 终端并不是本地编辑输入行的：命令行由远端 Shell 的 readline 维护。
// 这里只跟踪用户“看得见”的输入前缀，用于在输入时过滤提示；
// 遇到无法可靠跟踪的按键（方向键、历史、Tab 补全等）就暂停跟踪，
// 下一次可打印输入到达时从该字符重新开始，避免提示功能一直失效。

export interface InputLineState {
  text: string
  tracking: boolean
}

export const initialInputLine: InputLineState = { text: '', tracking: true }

function isPrintable(char: string): boolean {
  const code = char.codePointAt(0) ?? 0
  return code >= 0x20 && code !== 0x7f
}

// 从一段 onData 数据中取出真正由用户键入的可打印字符，跳过 CSI/OSC 转义序列。
function printableInput(data: string): string {
  const chars = Array.from(data)
  let result = ''
  let index = 0

  while (index < chars.length) {
    const code = chars[index]?.codePointAt(0) ?? 0
    if (code === 0x1b) {
      // ESC 后的第一个字节是引导符（如 CSI 的 '['、OSC 的 ']'），一并跳过。
      index += 2
      while (index < chars.length) {
        const next = chars[index]?.codePointAt(0) ?? 0
        index += 1
        // CSI 的最后一个字节在 0x40–0x7e；OSC 通常止于 BEL(0x07)。
        if ((next >= 0x40 && next <= 0x7e) || next === 0x07 || next === 0x1b) break
      }
      continue
    }
    if (isPrintable(chars[index] ?? '')) result += chars[index]
    index += 1
  }

  return result
}

function removeLast(text: string): string {
  const chars = Array.from(text)
  chars.pop()
  return chars.join('')
}

function removeLastWord(text: string): string {
  const chars = Array.from(text)
  while (chars.length > 0 && chars[chars.length - 1] === ' ') chars.pop()
  while (chars.length > 0 && chars[chars.length - 1] !== ' ') chars.pop()
  return chars.join('')
}

function resync(data: string, maxLength: number): InputLineState {
  const printable = printableInput(data)
  if (printable.length === 0) return { text: '', tracking: false }

  let text = ''
  for (const char of printable) {
    text += char
    if (Array.from(text).length > maxLength) return { text: '', tracking: false }
  }
  return { text, tracking: true }
}

export function applyInputLine(
  state: InputLineState,
  data: string,
  maxLength = 512,
): InputLineState {
  const { tracking } = state
  let text = state.text

  if (!tracking) {
    if (data.includes('\r') || data.includes('\n') || data.includes('\x03')) {
      return initialInputLine
    }
    const printable = printableInput(data)
    return printable.length === 0 ? state : resync(data, maxLength)
  }

  const chars = Array.from(data)
  for (let index = 0; index < chars.length; index += 1) {
    const char = chars[index] ?? ''
    if (char === '\r' || char === '\n' || char === '\x03') {
      return initialInputLine
    }
    if (char === '\x7f' || char === '\b') {
      text = removeLast(text)
      continue
    }
    if (char === '\x15') {
      text = ''
      continue
    }
    if (char === '\x17') {
      text = removeLastWord(text)
      continue
    }
    // Tab 补全、方向键等会改变行内容但不在 onData 中完整表达，暂停跟踪；
    // 同一段数据里转义序列之后的字符仍可用于重新同步。
    if (char === '\t' || char === '\x1b' || !isPrintable(char)) {
      return resync(data, maxLength)
    }

    text += char
    if (Array.from(text).length > maxLength) return { text, tracking: false }
  }

  return { text, tracking }
}
