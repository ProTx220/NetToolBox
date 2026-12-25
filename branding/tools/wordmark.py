"""Builds the NetToolBox wordmark and lockups as plain SVG paths (no live text).

Font: IBM Plex Sans SemiBold (SIL OFL 1.1, logo use allowed), from ui/node_modules/@fontsource.
Kerning is read from the font's GPOS pair adjustments (no shaping engine needed for Latin).

    python branding/tools/wordmark.py
"""
from pathlib import Path

from fontTools.pens.svgPathPen import SVGPathPen
from fontTools.pens.transformPen import TransformPen
from fontTools.ttLib import TTFont

ROOT = Path(__file__).resolve().parents[2]
FONT = ROOT / "ui/node_modules/@fontsource/ibm-plex-sans/files/ibm-plex-sans-latin-600-normal.woff"
OUT = ROOT / "branding"
TEXT = "NetToolBox"
INK = "#000"


def pair_kerning(font, left, right):
    gpos = font["GPOS"].table if "GPOS" in font else None
    if not gpos or not gpos.LookupList:
        return 0
    total = 0
    for lookup in gpos.LookupList.Lookup:
        for sub in lookup.SubTable:
            if lookup.LookupType == 9:  # extension
                sub = sub.ExtSubTable
            if getattr(sub, "LookupType", lookup.LookupType) != 2:
                continue
            cov = sub.Coverage.glyphs
            if left not in cov:
                continue
            if sub.Format == 1:
                pset = sub.PairSet[cov.index(left)]
                for rec in pset.PairValueRecord:
                    if rec.SecondGlyph == right and rec.Value1 is not None:
                        total += getattr(rec.Value1, "XAdvance", 0) or 0
            elif sub.Format == 2:
                c1 = sub.ClassDef1.classDefs.get(left, 0)
                c2 = sub.ClassDef2.classDefs.get(right, 0)
                rec = sub.Class1Record[c1].Class2Record[c2]
                if rec.Value1 is not None:
                    total += getattr(rec.Value1, "XAdvance", 0) or 0
    return total


def wordmark_paths(font, text, cap_px):
    """Returns (svg path d, width px, cap height px) with the baseline at y = cap height."""
    upm = font["head"].unitsPerEm
    cap = font["OS/2"].sCapHeight
    s = cap_px / cap
    cmap = font.getBestCmap()
    gs = font.getGlyphSet()
    names = [cmap[ord(ch)] for ch in text]
    pen = SVGPathPen(gs)
    x = 0
    for i, g in enumerate(names):
        tp = TransformPen(pen, (s, 0, 0, -s, x * s, cap_px))
        gs[g].draw(tp)
        x += gs[g].width
        if i + 1 < len(names):
            x += pair_kerning(font, g, names[i + 1])
    return pen.getCommands(), x * s, cap_px


def svg(w, h, body, title):
    return (f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 {w:g} {h:g}">\n'
            f"  <title>{title}</title>\n{body}\n</svg>\n")


def main():
    font = TTFont(FONT)
    symbol = (OUT / "nettoolbox-symbol.svg").read_text()
    sym_d = symbol.split(' d="', 1)[1].split('"', 1)[0]

    # Wordmark alone: cap height 100, padded to a 256-tall box like the symbol? No: tight box.
    d, w, cap = wordmark_paths(font, TEXT, 100)
    (OUT / "nettoolbox-wordmark.svg").write_text(
        svg(round(w, 2), cap, f'  <path fill="{INK}" d="{d}"/>', "NetToolBox"))

    # Horizontal lockup: symbol 256; cap height 0.42 of it, optically centred on the tile; gap 0.25 symbol.
    cap_h = 108
    d, w, _ = wordmark_paths(font, TEXT, cap_h)
    gap = 64
    y = (256 - cap_h) / 2
    total_w = 256 + gap + w
    body = (f'  <path fill="{INK}" fill-rule="evenodd" d="{sym_d}"/>\n'
            f'  <path fill="{INK}" transform="translate({256 + gap} {y:g})" d="{d}"/>')
    (OUT / "nettoolbox-horizontal.svg").write_text(svg(round(total_w, 2), 256, body, "NetToolBox"))

    # Stacked lockup: symbol centred above the wordmark, gap 0.25 symbol.
    cap_s = 60
    d, w, _ = wordmark_paths(font, TEXT, cap_s)
    width = max(w, 256)
    body = (f'  <path fill="{INK}" fill-rule="evenodd" transform="translate({(width - 256) / 2:g} 0)" d="{sym_d}"/>\n'
            f'  <path fill="{INK}" transform="translate({(width - w) / 2:g} {256 + gap})" d="{d}"/>')
    (OUT / "nettoolbox-stacked.svg").write_text(svg(round(width, 2), 256 + gap + cap_s, body, "NetToolBox"))
    print(f"wordmark {w:.1f} px wide at cap {cap_s}; files in {OUT}")


if __name__ == "__main__":
    main()
