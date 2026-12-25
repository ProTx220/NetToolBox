// How many SMS a text takes. GSM-7 holds 160 characters (153 in each part of a longer one); one character
// outside its alphabet turns the whole message into Unicode with 70 (67). Operators charge per part.

const basic = new Set(
  '@£$¥èéùìòÇ\nØø\rÅåΔ_ΦΓΛΩΠΨΣΘΞÆæßÉ !"#¤%&\'()*+,-./0123456789:;<=>?¡ABCDEFGHIJKLMNOPQRSTUVWXYZÄÖÑÜ§¿abcdefghijklmnopqrstuvwxyzäöñüà',
)
const extended = new Set('^{}\\[~]|€\f') // take two places each

export interface SmsParts {
  chars: number
  parts: number
  left: number // in the last part
  unicode: boolean
}

export function smsParts(text: string): SmsParts {
  let chars = 0
  let unicode = false
  for (const c of text) {
    if (basic.has(c)) chars += 1
    else if (extended.has(c)) chars += 2
    else {
      unicode = true
      break
    }
  }
  if (unicode) chars = text.length // UTF-16 units, which is what is sent
  const [one, many] = unicode ? [70, 67] : [160, 153]
  const parts = chars === 0 ? 0 : chars <= one ? 1 : Math.ceil(chars / many)
  return { chars, parts, left: (parts > 1 ? parts * many : one) - chars, unicode }
}
