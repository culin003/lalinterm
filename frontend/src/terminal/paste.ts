// 多行粘贴/片段注入的判定与预览。粘贴内容末尾的换行会被忽略，
// 以免「单条命令 + 结尾换行」也被当成多行反复确认。

/** 去掉结尾换行后仍含换行符，才算多行内容。 */
export function isMultiline(text: string): boolean {
  return /[\r\n]/.test(text.replace(/[\r\n]+$/, ''))
}

/** 生成确认对话框里的预览：最多展示前 maxLines 行，超出时附总行数。 */
export function formatPastePreview(text: string, maxLines = 5): string {
  const lines = text.replace(/[\r\n]+$/, '').split(/\r\n|\r|\n/)
  const head = lines.slice(0, maxLines).join('\n')
  return lines.length > maxLines ? `${head}\n…（共 ${lines.length} 行）` : head
}
