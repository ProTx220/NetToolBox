import { saveBlob } from './api'

// Text from devices and senders goes into these files. A spreadsheet would run a cell that starts like
// a formula, so such cells get a leading apostrophe (plain numbers and phone numbers stay as they are).
function cell(v: unknown): string {
  let s = v === undefined || v === null ? '' : String(v)
  if (/^[=+\-@\t\r]/.test(s) && !/^[+-]?\d[\d\s.,]*$/.test(s)) s = `'${s}`
  return /[",;\n\r]/.test(s) ? `"${s.replace(/"/g, '""')}"` : s
}

// Saves a table as CSV with a byte order mark, so Excel reads Cyrillic names right.
export function saveCsv(name: string, head: string[], rows: unknown[][]) {
  const text = [head, ...rows].map((r) => r.map(cell).join(',')).join('\r\n')
  const day = new Date().toLocaleDateString('sv-SE') // 2026-12-02, local time
  const file = `${name.replace(/[^\p{L}\p{N}_.-]+/gu, '-')}_${day}.csv`
  saveBlob(file, new Blob(['﻿' + text], { type: 'text/csv;charset=utf-8' }))
}
