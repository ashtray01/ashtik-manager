export class ApiError extends Error {
  status: number
  code: string
  details?: unknown

  constructor(status: number, code: string, message: string, details?: unknown) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
    this.details = details
  }
}

let csrfToken = ''

export function setCSRFToken(token: string) {
  csrfToken = token
}

export function getCSRFToken(): string {
  return csrfToken
}

function notifyUnauthorized() {
  window.dispatchEvent(new CustomEvent('ashtik:unauthorized'))
}

interface RequestOptions {
  method?: string
  body?: unknown
  headers?: Record<string, string>
  raw?: BodyInit
  signal?: AbortSignal
}

/**
 * Small typed wrapper around fetch: JSON bodies, CSRF header, unified errors.
 * Cookies are HttpOnly and sent automatically (same-origin).
 */
export async function api<T>(path: string, options: RequestOptions = {}): Promise<T> {
  const method = options.method || 'GET'
  const headers: Record<string, string> = {
    Accept: 'application/json',
    ...(options.headers || {}),
  }
  let body: BodyInit | undefined
  if (options.raw !== undefined) {
    body = options.raw
  } else if (options.body !== undefined) {
    headers['Content-Type'] = 'application/json'
    body = JSON.stringify(options.body)
  }
  if (method !== 'GET' && method !== 'HEAD' && csrfToken) {
    headers['X-CSRF-Token'] = csrfToken
  }
  const response = await fetch(`/api${path}`, {
    method,
    headers,
    body,
    credentials: 'same-origin',
    signal: options.signal,
  })
  if (response.status === 401) {
    notifyUnauthorized()
  }
  if (!response.ok) {
    let code = 'request_failed'
    let message = response.statusText
    let details: unknown
    try {
      const payload = await response.json()
      if (payload?.error) {
        code = payload.error.code || code
        message = payload.error.message || message
        details = payload.error.details
      }
    } catch {
      // ignore non-JSON errors
    }
    throw new ApiError(response.status, code, message, details)
  }
  if (response.status === 204) {
    return undefined as T
  }
  const contentType = response.headers.get('content-type') || ''
  if (!contentType.includes('application/json')) {
    return (await response.text()) as unknown as T
  }
  return (await response.json()) as T
}
