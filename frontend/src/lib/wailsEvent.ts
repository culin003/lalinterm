// Wails delivers custom events as { name, data }; listeners must unwrap data
// before reading the payload.
export function eventData<T>(event: unknown): T | null {
  if (!event || typeof event !== 'object') return null
  const payload = (event as { data?: unknown }).data
  return (payload ?? null) as T | null
}
