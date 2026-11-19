/**
 * Normalizes a build version for display.
 *
 * Build versions may be empty, tagged (`v1.2.3`), or commit-derived
 * (`a1b2c3d-dirty`). The UI always shows a non-empty value.
 */
export function formatVersion(version: string | undefined | null): string {
  const value = (version ?? '').trim()
  if (value === '') {
    return 'dev'
  }
  return value.startsWith('v') ? value.slice(1) : value
}
