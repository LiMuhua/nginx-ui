/** Message a sandboxed static page sends to call its plugin's HTTP endpoints. */
export const PAGE_HTTP_MESSAGE = 'nginx-ui:http'

/** Message that carries the host theme, in both directions. */
export const PAGE_THEME_MESSAGE = 'nginx-ui:theme'

export type PageHttpMethod = 'GET' | 'HEAD' | 'POST' | 'PUT' | 'PATCH' | 'DELETE'

/** Request a sandboxed static page sends over `PAGE_HTTP_MESSAGE`. */
export interface PageHttpRequest {
  id: string | number
  method: PageHttpMethod
  path: string
  body?: unknown
}

const PAGE_HTTP_METHODS: readonly PageHttpMethod[] = [
  'GET',
  'HEAD',
  'POST',
  'PUT',
  'PATCH',
  'DELETE',
]

const MAX_PAGE_PATH = 2048
const MAX_PAGE_ID = 64

/** True when the string contains a C0 or DEL control character. */
function hasControlCharacter(value: string): boolean {
  for (const character of value) {
    const code = character.charCodeAt(0)
    if (code <= 0x1F || code === 0x7F)
      return true
  }
  return false
}

/** True for a path the bridge may hand to a plugin endpoint. */
function isPageHttpPath(path: unknown): path is string {
  return typeof path === 'string'
    && path.length <= MAX_PAGE_PATH
    && path.startsWith('/')
    && !path.includes('//')
    && !path.includes('\\')
    && !hasControlCharacter(path)
}

/**
 * Reads a message from a static page. Anything but the exact shape the bridge
 * accepts is ignored, so a malformed message can neither reach a plugin nor
 * make the host throw.
 */
export function parsePageHttpRequest(data: unknown): PageHttpRequest | undefined {
  if (!data || typeof data !== 'object')
    return undefined

  const message = data as Record<string, unknown>
  if (message.type !== PAGE_HTTP_MESSAGE)
    return undefined

  const { id, method, path, body } = message

  const validID = (typeof id === 'string' && id.length >= 1 && id.length <= MAX_PAGE_ID)
    || (typeof id === 'number' && Number.isFinite(id))
  if (!validID)
    return undefined

  if (typeof method !== 'string' || !PAGE_HTTP_METHODS.includes(method as PageHttpMethod))
    return undefined

  if (!isPageHttpPath(path))
    return undefined

  return {
    id: id as string | number,
    method: method as PageHttpMethod,
    path,
    body,
  }
}

/**
 * Resolves `path` under the HTTP endpoints of the plugin with `pluginId`.
 *
 * The page has an opaque origin and cannot build an absolute host URL, so the
 * host resolves it from its own location. The origin and the path prefix check
 * keep the result inside the plugin's own endpoints.
 */
export function resolvePluginHttpUrl(pluginId: string, path: string, baseHref: string): string | undefined {
  if (!isPageHttpPath(path))
    return undefined

  let base: URL
  try {
    base = new URL(`./api/plugins/${encodeURIComponent(pluginId)}/http/`, baseHref)
  }
  catch {
    return undefined
  }

  let resolved: URL
  try {
    resolved = new URL(path.slice(1), base)
  }
  catch {
    return undefined
  }

  if (resolved.origin !== base.origin || !resolved.pathname.startsWith(base.pathname))
    return undefined

  return resolved.href
}
