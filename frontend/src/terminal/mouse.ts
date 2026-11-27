// xterm 通过 SGR 转义序列上报鼠标事件（ESC [ < b ; x ; y M/m）。
// 关闭「鼠标上报」时，在输入路径上移除这些序列，键盘输入保持原样。
const ESC = String.fromCharCode(27)
const SGR_MOUSE_REPORT = new RegExp(`${ESC}\\[<\\d+;\\d+;\\d+[Mm]`, 'g')

export function stripMouseReports(data: string): string {
  if (!data.includes(ESC)) return data
  return data.replace(SGR_MOUSE_REPORT, '')
}
