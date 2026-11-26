// 终端命令记录的过滤规则：只记录用户主动输入的命令，
// 跳过密码提示后输入的内容以及明显与凭据相关的命令。

const sensitiveCommand =
  /password|passwd|passphrase|secret|token|api[_-]?key|private[_-]?key|credential/i

// 密码提示通常出现在输出末尾，例如 "[sudo] password for cooper: "。
const passwordPrompt = /(?:password|passphrase|secret|token)[^\n]{0,80}?[:：]\s*$/i

export function isRecordableCommand(command: string): boolean {
  const value = command.trim()
  return value.length > 0 && !sensitiveCommand.test(value)
}

export function detectPasswordPrompt(text: string): boolean {
  return passwordPrompt.test(text)
}

// 从 xterm 渲染出的整行里去掉 shell 提示符，拿到真正提交的命令。
// 用于输入行跟踪失效（例如用过 Tab 路径补全、方向键历史）时的兜底。
export function commandFromRenderedLine(line: string): string {
  const match = /^.*?[$#>%]\s+/.exec(line)
  return (match ? line.slice(match[0].length) : line).trimEnd()
}

// 输出分块可能把提示拆开，保留有界的末尾片段用于识别。
export function appendOutputTail(tail: string, chunk: string, maxLength = 256): string {
  return (tail + chunk).slice(-maxLength)
}
