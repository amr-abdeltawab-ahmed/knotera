export type Problem = { node_id?: string; field?: string; message: string }

export class ApiError extends Error {
  constructor(
    public status: number,
    message: string,
    public details: Problem[] = [],
  ) {
    super(message)
  }
}

export async function api<T>(method: string, path: string, body?: unknown): Promise<T> {
  const res = await fetch(`/api${path}`, {
    method,
    headers: body === undefined ? undefined : { 'Content-Type': 'application/json' },
    body: body === undefined ? undefined : JSON.stringify(body),
  }).catch(() => {
    throw new ApiError(0, 'Knotera cannot be reached. Check your connection and try again.')
  })
  if (res.status === 204) return undefined as T
  const data = await res.json().catch(() => null)
  if (!res.ok) {
    throw new ApiError(res.status, data?.error?.message ?? 'The server is not responding', data?.error?.details)
  }
  return data
}

export type Page<T> = { items: T[]; next_cursor: string | null }

export function pagePath(path: string, params: Record<string, string | null>) {
  const query = new URLSearchParams()
  for (const [name, value] of Object.entries(params)) if (value) query.set(name, value)
  return query.size ? `${path}?${query}` : path
}
