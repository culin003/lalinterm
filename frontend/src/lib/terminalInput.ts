import { Service as AppService } from '@bindings/github.com/cooper/lalinterm/internal/app'

// TerminalPane uses the same base64 encoding for xterm input.
export function encodeTerminalInput(value: string): string {
  const bytes = new TextEncoder().encode(value)
  let binary = ''
  for (const byte of bytes) binary += String.fromCharCode(byte)
  return btoa(binary)
}

// Writes a command to one pane without pressing Enter. Execution is always
// left to the user.
export async function insertCommand(paneID: string, command: string): Promise<void> {
  const text = command.trim()
  if (!paneID || !text) return
  await AppService.TerminalInput(paneID, encodeTerminalInput(text))
}
