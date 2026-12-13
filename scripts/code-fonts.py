"""Builds the code fonts of the web page (web/src/fonts) from their releases.

    uv run --with fonttools --with brotli scripts/code-fonts.py JetBrainsMono-Regular.ttf D2Coding-Ver1.3.2-20180524.ttf

- JetBrains Mono 2.304 (https://github.com/JetBrains/JetBrainsMono/releases, fonts/ttf/JetBrainsMono-Regular.ttf):
  Latin, punctuation, arrows, math signs and box drawing. Its ligatures (calt) are left out: code shows the
  characters it is made of.
- D2Coding 1.3.2 (https://github.com/naver/d2codingfont/releases, D2Coding/D2Coding-Ver1.3.2-20180524.ttf): Hangul
  and full-width signs, for Korean in comments and strings. A Hangul glyph is made two JetBrains Mono cells wide
  (1200 units), so the columns of a line with Korean still line up: it is centred in them and drawn a tenth larger,
  to stand as tall as JetBrains Mono's large lower case and to leave no wide gaps between syllables. Its line
  metrics are JetBrains Mono's, so a line with Korean is no taller. Being modified, it may not carry D2Coding's
  Reserved Font Name (SIL OFL 1.1, condition 3): it is named "Mentora Code Hangul".
- The same Hangul at its own width (a tenth larger, 1100 units, nothing added around it), named "Mentora Text
  Hangul": for boxes in the code face where Korean is written as sentences (the output of a program and why, an
  answer to a past exam question), where two cells a syllable would spread the words apart.

Both are under the SIL Open Font License 1.1; their licenses are in web/src/fonts. The copyright and license
records of each font's name table are kept.
"""

import sys

from fontTools import subset
from fontTools.pens.recordingPen import DecomposingRecordingPen
from fontTools.pens.ttGlyphPen import TTGlyphPen
from fontTools.ttLib import TTFont

OUT = "web/src/fonts"

LATIN = [
    *range(0x20, 0x7F),
    *range(0xA0, 0x100),
    0x131,
    0x152,
    0x153,
    0x2C6,
    0x2DA,
    0x2DC,
    *range(0x2000, 0x2070),
    0x20AC,
    0x20A9,
    0x2122,
    *range(0x2190, 0x2200),
    *range(0x2200, 0x2300),
    *range(0x2500, 0x2600),
    0xFFFD,
]

def ks_x_1001_syllables() -> list[int]:
    """The 2,350 Hangul syllables of KS X 1001 (EUC-KR): nearly all Korean text uses no other. The other 8,822 would
    make the font four times as large; a page falls back to another font for them."""
    return [ord(bytes([lead, trail]).decode("euc-kr")) for lead in range(0xB0, 0xC9) for trail in range(0xA1, 0xFF)]


HANGUL = [
    *range(0x3000, 0x3040),  # CJK signs and punctuation
    *range(0x3131, 0x318F),  # compatibility jamo
    *ks_x_1001_syllables(),
    *range(0xFF01, 0xFF61),  # full-width forms
]

CELL = 600  # JetBrains Mono's advance
WIDE = 2 * CELL
SCALE = 1.1


def options(features: list[str]) -> subset.Options:
    o = subset.Options()
    o.flavor = "woff2"
    o.layout_features = features
    o.name_IDs = ["*"]
    o.name_languages = ["*"]
    o.hinting = False
    o.notdef_outline = True
    return o


def latin(path: str) -> None:
    font = TTFont(path)
    s = subset.Subsetter(options(["ccmp", "locl", "mark", "mkmk", "kern"]))
    s.populate(unicodes=LATIN)
    s.subset(font)
    font.save(f"{OUT}/jetbrains-mono-latin.woff2")


def hangul(path: str, metrics: TTFont, cell: int | None, family: str, out: str) -> None:
    """The Hangul of D2Coding drawn a tenth larger: centred in `cell` units, or at its own width when it is None."""
    font = TTFont(path)
    s = subset.Subsetter(options(["ccmp", "locl", "ljmo", "vjmo", "tjmo"]))
    s.populate(unicodes=HANGUL)
    s.subset(font)
    glyf, hmtx = font["glyf"], font["hmtx"]
    glyphs = font.getGlyphSet()
    full = font["head"].unitsPerEm
    # A composite glyph is drawn whole first: its parts may be moved too, and would be moved twice.
    decomposed = {}
    for name in font.getGlyphOrder():
        if glyf[name].isComposite():
            recording = DecomposingRecordingPen(glyphs)
            glyphs[name].draw(recording)
            pen = TTGlyphPen(glyphs)
            recording.replay(pen)
            decomposed[name] = pen.glyph()
    for name, glyph in decomposed.items():
        glyf[name] = glyph
    for name in font.getGlyphOrder():
        width, lsb = hmtx[name]
        if width != full:
            continue
        advance = cell or round(full * SCALE)
        glyph = glyf[name]
        if glyph.numberOfContours:
            glyph.coordinates.scale((SCALE, SCALE))
            glyph.coordinates.translate((round((advance - full * SCALE) / 2), 0))
            glyph.coordinates.toInt()
            glyph.recalcBounds(glyf)
            lsb = glyph.xMin
        hmtx[name] = (advance, lsb)
    # A line with Korean in it is as tall as one without.
    hhea, os2, ref_hhea, ref_os2 = font["hhea"], font["OS/2"], metrics["hhea"], metrics["OS/2"]
    hhea.ascent, hhea.descent, hhea.lineGap = ref_hhea.ascent, ref_hhea.descent, ref_hhea.lineGap
    os2.sTypoAscender, os2.sTypoDescender, os2.sTypoLineGap = (
        ref_os2.sTypoAscender,
        ref_os2.sTypoDescender,
        ref_os2.sTypoLineGap,
    )
    os2.usWinAscent, os2.usWinDescent = ref_os2.usWinAscent, ref_os2.usWinDescent
    os2.xAvgCharWidth = cell or round(full * SCALE)
    rename(font, family)
    font.save(f"{OUT}/{out}")


def rename(font: TTFont, family: str) -> None:
    """Gives the font a name of its own (the family, full and PostScript names), keeping its copyright and license."""
    names = font["name"]
    postscript = family.replace(" ", "") + "-Regular"
    for record in list(names.names):
        if record.nameID in (1, 16):
            names.setName(family, record.nameID, record.platformID, record.platEncID, record.langID)
        elif record.nameID in (2, 17):
            names.setName("Regular", record.nameID, record.platformID, record.platEncID, record.langID)
        elif record.nameID == 3:
            names.setName(f"{postscript};modified from D2Coding 1.3.2", 3, record.platformID, record.platEncID, record.langID)
        elif record.nameID == 4:
            names.setName(f"{family} Regular", 4, record.platformID, record.platEncID, record.langID)
        elif record.nameID == 6:
            names.setName(postscript, 6, record.platformID, record.platEncID, record.langID)
        elif record.nameID not in (0, 5, 13, 14):
            names.removeNames(nameID=record.nameID)


if __name__ == "__main__":
    jetbrains, d2coding = sys.argv[1:3]
    latin(jetbrains)
    hangul(d2coding, TTFont(jetbrains), WIDE, "Mentora Code Hangul", "mentora-code-hangul.woff2")
    hangul(d2coding, TTFont(jetbrains), None, "Mentora Text Hangul", "mentora-text-hangul.woff2")
