// Notifications of the browser, chosen by each person for this browser. The desktop app has those of the
// system instead (a channel), so there this stays off.

import type { Alert } from '../api'
import { live } from '../live.svelte'
import { router } from '../router.svelte'
import { isEvent, pageOf } from './kinds'

const KEY = 'ntb.popups'
const TOGETHER_MS = 3000 // what comes together is told together
const NAMES = 5

export type Can = 'yes' | 'insecure' | 'never' | 'blocked'

interface Saved {
  on: boolean
  over: boolean // also when a trouble is over
  faults: boolean // only devices that do not answer
}

function saved(): Saved {
  const s: Saved = { on: false, over: true, faults: false }
  try {
    return { ...s, ...JSON.parse(localStorage.getItem(KEY) ?? '{}') }
  } catch {
    return s
  }
}

class Popups {
  set = $state<Saved>(saved())
  can = $state<Can>(this.#look())
  #news: { a: Alert; over: boolean }[] = []
  #timer = 0

  #look(): Can {
    if (!window.isSecureContext) return 'insecure'
    if (!('Notification' in window)) return 'never'
    return Notification.permission === 'denied' ? 'blocked' : 'yes'
  }

  // It may have been changed in the settings of the browser.
  look() {
    if (this.can !== 'never') this.can = this.#look()
  }

  save(s: Saved) {
    this.set = s
    localStorage.setItem(KEY, JSON.stringify(s))
  }

  // Has to be called by a click, or browsers do not ask.
  async allow(): Promise<boolean> {
    this.look()
    if (this.can === 'yes' && Notification.permission !== 'granted') {
      await Notification.requestPermission()
      this.look()
    }
    return this.can === 'yes' && Notification.permission === 'granted'
  }

  test() {
    this.#show('NetToolBox', 'Test message. Alerts will arrive here.', '/alerts', 'ntb-test')
  }

  hear(a: Alert) {
    if (!this.set.on || !a.told || (this.set.faults && a.level !== 'fault')) return
    const over = !!a.end && !isEvent(a.kind)
    if (over && !this.set.over) return
    this.#news.push({ a, over })
    this.#timer ||= window.setTimeout(() => this.#tell(), TOGETHER_MS)
  }

  #tell() {
    this.#timer = 0
    // The last word on each: one that began and is over by now is told as over.
    const news = [...new Map(this.#news.map((n) => [n.a.id, n])).values()]
    this.#news = []
    if (news.length === 1) {
      const { a, over } = news[0]
      this.#show(a.site ? `${a.device} (${a.site})` : a.device, over ? `Over: ${a.text}` : a.text, pageOf(a), `ntb-${a.id}${over ? '-over' : ''}`)
      return
    }
    const gone = news.filter((n) => n.over).length
    const begun = news.length - gone
    const title = [begun && `${begun} new ${begun === 1 ? 'alert' : 'alerts'}`, gone && `${gone} over`].filter(Boolean).join(', ')
    const lines = news.slice(0, NAMES).map(({ a, over }) => `${a.device}: ${over ? 'over: ' : ''}${a.text}`)
    if (news.length > NAMES) lines.push(`and ${news.length - NAMES} more`)
    this.#show(title, lines.join('\n'), '/alerts', `ntb-${news[0].a.id}-${news.length}`)
  }

  // The tag is the same in all tabs of this browser, so the same alert is there once.
  #show(title: string, body: string, path: string, tag: string) {
    this.look()
    if (this.can !== 'yes' || Notification.permission !== 'granted') return
    try {
      const n = new Notification(title, { body, tag, icon: '/icon-192.png' })
      n.onclick = () => {
        window.focus()
        router.go(path)
        n.close()
      }
    } catch {
      this.can = 'never' // browsers of phones know the word, but only let installed apps do it
    }
  }

  start() {
    live.onNews = (a) => this.hear(a)
  }
}

export const popups = new Popups()
