// Changes of settings on a device that can take them back by itself when they cut it off (MikroTik).
// Such a change takes longer: the device saves its settings before, and is connected to anew after.

import { api, ApiError } from '../api'

class Undo {
  off = $state<Record<string, boolean>>({}) // by device: a person wants to go without
  slow = $state(false) // a change is taking longer than a plain one would
}

export const undo = new Undo()

export async function write(deviceId: string, method: 'POST' | 'PUT' | 'DELETE', path: string, data?: unknown): Promise<unknown> {
  const timer = setTimeout(() => (undo.slow = true), 1500)
  try {
    return await api.settingsWrite(deviceId, method, path, data, !!undo.off[deviceId])
  } catch (e) {
    if (e instanceof ApiError && e.noUndo) e.message += '. To change it all the same, untick the automatic undo above'
    throw e
  } finally {
    clearTimeout(timer)
    undo.slow = false
  }
}

export const undone = (e: unknown) => e instanceof ApiError && e.undone
