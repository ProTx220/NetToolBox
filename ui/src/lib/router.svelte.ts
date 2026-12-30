// Minimal client-side routing on the History API. Deep links work after a reload because the
// backend answers every unknown path with index.html.

export type Route =
  | { page: 'devices' }
  | { page: 'found' }
  | { page: 'device'; id: string; tab: string; rest: string[] }
  | { page: 'map'; tab: string } // links, or places on the land
  | { page: 'alerts'; tab: string }
  | { page: 'backups'; tab: string }
  | { page: 'jobs'; id: string }
  | { page: 'templates'; id: string; edit: boolean } // id 'new': one that is being made
  | { page: 'updates'; tab: string; id: string } // id: a device or a CVE, among the vulnerabilities and open services
  | { page: 'reports'; tab: string }
  | { page: 'logs'; tab: string; id: string } // id: the messages of one device
  | { page: 'system'; tab: string }

function parse(path: string): Route {
  const m = path.match(/^\/devices\/([^/]+)(?:\/([a-z]+)((?:\/[^/]+)*))?\/?$/)
  if (m)
    return {
      page: 'device',
      id: decodeURIComponent(m[1]),
      tab: m[2] ?? 'overview',
      rest: (m[3] ?? '').split('/').filter(Boolean).map(decodeURIComponent),
    }
  if (/^\/found\/?$/.test(path)) return { page: 'found' }
  const p = path.match(/^\/map(?:\/(places))?\/?$/)
  if (p) return { page: 'map', tab: p[1] ?? '' }
  const a = path.match(/^\/alerts(?:\/([a-z]+))?\/?$/)
  if (a) return { page: 'alerts', tab: a[1] ?? 'journal' }
  const b = path.match(/^\/backups(?:\/([a-z]+))?\/?$/)
  if (b) return { page: 'backups', tab: b[1] ?? 'devices' }
  const j = path.match(/^\/jobs(?:\/([^/]+))?\/?$/)
  if (j) return { page: 'jobs', id: j[1] ?? '' }
  const t = path.match(/^\/templates(?:\/([a-z0-9]+)(\/edit)?)?\/?$/)
  if (t) return { page: 'templates', id: t[1] ?? '', edit: t[1] === 'new' || !!t[2] }
  const u = path.match(/^\/updates(?:\/([a-z]+)(?:\/([\w-]+))?)?\/?$/)
  if (u) return { page: 'updates', tab: u[1] ?? 'devices', id: u[2] ?? '' }
  const r = path.match(/^\/reports(?:\/([a-z]+))?\/?$/)
  if (r) return { page: 'reports', tab: r[1] ?? '' }
  const l = path.match(/^\/logs(?:\/([a-z]+)(?:\/(\w+))?)?\/?$/)
  if (l) return { page: 'logs', tab: l[1] ?? 'messages', id: l[2] ?? '' }
  const s = path.match(/^\/system(?:\/([a-z]+))?\/?$/)
  if (s) return { page: 'system', tab: s[1] ?? 'status' }
  return { page: 'devices' }
}

class Router {
  route = $state<Route>(parse(location.pathname))

  constructor() {
    window.addEventListener('popstate', () => (this.route = parse(location.pathname)))
  }

  go(path: string, replace = false) {
    if (path === location.pathname) return
    if (replace) history.replaceState(null, '', path)
    else history.pushState(null, '', path)
    this.route = parse(path)
  }
}

export const router = new Router()

// Use on <a href> so links still open in a new tab with a middle click.
export function link(e: MouseEvent) {
  if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return
  const a = e.currentTarget as HTMLAnchorElement
  e.preventDefault()
  router.go(a.getAttribute('href') ?? '/')
}
