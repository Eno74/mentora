#!/usr/bin/env python3
"""Writes a made-up application form as HWPX, for test-documents.sh.

    python3 test-form.py OUT.hwpx

One A4 page: a title, a table of four rows (a label and an empty cell each:
이름, 생년월일, 휴대전화, 이메일), a sentence, a date line and a line that ends
in "(서명)". It holds no personal data and comes from no contest. The parts
and their order are what Hancom Office writes (mimetype first and stored);
only what a reader needs is in them.
"""

import sys
import zipfile

NS = (
    'xmlns:ha="http://www.hancom.co.kr/hwpml/2011/app" xmlns:hp="http://www.hancom.co.kr/hwpml/2011/paragraph" '
    'xmlns:hp10="http://www.hancom.co.kr/hwpml/2016/paragraph" xmlns:hs="http://www.hancom.co.kr/hwpml/2011/section" '
    'xmlns:hc="http://www.hancom.co.kr/hwpml/2011/core" xmlns:hh="http://www.hancom.co.kr/hwpml/2011/head" '
    'xmlns:hhs="http://www.hancom.co.kr/hwpml/2011/history" xmlns:hm="http://www.hancom.co.kr/hwpml/2011/master-page" '
    'xmlns:hpf="http://www.hancom.co.kr/schema/2011/hpf" xmlns:dc="http://purl.org/dc/elements/1.1/" '
    'xmlns:opf="http://www.idpf.org/2007/opf/" xmlns:ooxmlchart="http://www.hancom.co.kr/hwpml/2016/ooxmlchart" '
    'xmlns:hwpunitchar="http://www.hancom.co.kr/hwpml/2016/HwpUnitChar" xmlns:epub="http://www.idpf.org/2007/ops" '
    'xmlns:config="urn:oasis:names:tc:opendocument:xmlns:config:1.0"'
)
XML = '<?xml version="1.0" encoding="UTF-8" standalone="yes" ?>'
LANGS = ("HANGUL", "LATIN", "HANJA", "JAPANESE", "OTHER", "SYMBOL", "USER")
LABELS = ("이름", "생년월일", "휴대전화", "이메일")
WIDTH = 42520  # the text area of A4 with the margins below, in HWPUNIT (1/7200 inch)


def fonts():
    one = (
        '<hh:font id="0" face="함초롬돋움" type="TTF" isEmbedded="0"><hh:typeInfo familyType="FCAT_GOTHIC" weight="6" proportion="4" '
        'contrast="0" strokeVariation="1" armStyle="1" letterform="1" midline="1" xHeight="1"/></hh:font>'
        '<hh:font id="1" face="함초롬바탕" type="TTF" isEmbedded="0"><hh:typeInfo familyType="FCAT_GOTHIC" weight="6" proportion="4" '
        'contrast="0" strokeVariation="1" armStyle="1" letterform="1" midline="1" xHeight="1"/></hh:font>'
    )
    return '<hh:fontfaces itemCnt="7">' + "".join(f'<hh:fontface lang="{lang}" fontCnt="2">{one}</hh:fontface>' for lang in LANGS) + "</hh:fontfaces>"


def border(ident, kind):
    sides = "".join(f'<hh:{side}Border type="{kind}" width="0.12 mm" color="#000000"/>' for side in ("left", "right", "top", "bottom"))
    return (
        f'<hh:borderFill id="{ident}" threeD="0" shadow="0" centerLine="NONE" breakCellSeparateLine="0">'
        '<hh:slash type="NONE" Crooked="0" isCounter="0"/><hh:backSlash type="NONE" Crooked="0" isCounter="0"/>'
        f'{sides}<hh:diagonal type="SOLID" width="0.1 mm" color="#000000"/></hh:borderFill>'
    )


def char(ident, height, bold=False):
    seven = lambda v: " ".join(f'{lang.lower()}="{v}"' for lang in LANGS)  # noqa: E731
    return (
        f'<hh:charPr id="{ident}" height="{height}" textColor="#000000" shadeColor="none" useFontSpace="0" useKerning="0" '
        f'symMark="NONE" borderFillIDRef="1"><hh:fontRef {seven(1)}/><hh:ratio {seven(100)}/><hh:spacing {seven(0)}/>'
        f'<hh:relSz {seven(100)}/><hh:offset {seven(0)}/>{"<hh:bold/>" if bold else ""}'
        '<hh:underline type="NONE" shape="SOLID" color="#000000"/><hh:strikeout shape="NONE" color="#000000"/>'
        '<hh:outline type="NONE"/><hh:shadow type="NONE" color="#C0C0C0" offsetX="10" offsetY="10"/></hh:charPr>'
    )


def para(ident, align):
    margin = (
        '<hh:margin><hc:intent value="0" unit="HWPUNIT"/><hc:left value="0" unit="HWPUNIT"/><hc:right value="0" unit="HWPUNIT"/>'
        '<hc:prev value="0" unit="HWPUNIT"/><hc:next value="0" unit="HWPUNIT"/></hh:margin>'
        '<hh:lineSpacing type="PERCENT" value="160" unit="HWPUNIT"/>'
    )
    return (
        f'<hh:paraPr id="{ident}" tabPrIDRef="0" condense="0" fontLineHeight="0" snapToGrid="1" suppressLineNumbers="0" checked="0" textDir="LTR">'
        f'<hh:align horizontal="{align}" vertical="BASELINE"/><hh:heading type="NONE" idRef="0" level="0"/>'
        '<hh:breakSetting breakLatinWord="KEEP_WORD" breakNonLatinWord="BREAK_WORD" widowOrphan="0" keepWithNext="0" keepLines="0" '
        'pageBreakBefore="0" lineWrap="BREAK"/><hh:autoSpacing eAsianEng="0" eAsianNum="0"/>'
        f'<hp:switch><hp:case hp:required-namespace="http://www.hancom.co.kr/hwpml/2016/HwpUnitChar">{margin}</hp:case>'
        f"<hp:default>{margin}</hp:default></hp:switch>"
        '<hh:border borderFillIDRef="1" offsetLeft="0" offsetRight="0" offsetTop="0" offsetBottom="0" connect="0" ignoreMargin="0"/></hh:paraPr>'
    )


def header():
    return (
        f'{XML}<hh:head {NS} version="1.5" secCnt="1"><hh:beginNum page="1" footnote="1" endnote="1" pic="1" tbl="1" equation="1"/>'
        f"<hh:refList>{fonts()}"
        f'<hh:borderFills itemCnt="2">{border(1, "NONE")}{border(2, "SOLID")}</hh:borderFills>'
        f'<hh:charProperties itemCnt="2">{char(0, 1100)}{char(1, 1800, bold=True)}</hh:charProperties>'
        '<hh:tabProperties itemCnt="1"><hh:tabPr id="0" autoTabLeft="0" autoTabRight="0"/></hh:tabProperties>'
        f'<hh:paraProperties itemCnt="3">{para(0, "JUSTIFY")}{para(1, "CENTER")}{para(2, "RIGHT")}</hh:paraProperties>'
        '<hh:styles itemCnt="1"><hh:style id="0" type="PARA" name="바탕글" engName="Normal" paraPrIDRef="0" charPrIDRef="0" '
        'nextStyleIDRef="0" langID="1042" lockForm="0"/></hh:styles></hh:refList>'
        '<hh:compatibleDocument targetProgram="HWP201X"><hh:layoutCompatibility/></hh:compatibleDocument>'
        '<hh:docOption><hh:linkinfo path="" pageInherit="0" footnoteInherit="0"/></hh:docOption>'
        '<hh:trackchageConfig flags="56"/></hh:head>'
    )


def p(text, para_pr=0, char_pr=0, first=""):
    words = f"<hp:t>{text}</hp:t>" if text else "<hp:t/>"
    return (
        f'<hp:p id="0" paraPrIDRef="{para_pr}" styleIDRef="0" pageBreak="0" columnBreak="0" merged="0">{first}'
        f'<hp:run charPrIDRef="{char_pr}">{words}</hp:run></hp:p>'
    )


def cell(row, col, width, text):
    return (
        '<hp:tc name="" header="0" hasMargin="0" protect="0" editable="0" dirty="0" borderFillIDRef="2">'
        '<hp:subList id="" textDirection="HORIZONTAL" lineWrap="BREAK" vertAlign="CENTER" linkListIDRef="0" linkListNextIDRef="0" '
        f'textWidth="0" textHeight="0" hasTextRef="0" hasNumRef="0">{p(text, 1 if col == 0 else 0)}</hp:subList>'
        f'<hp:cellAddr colAddr="{col}" rowAddr="{row}"/><hp:cellSpan colSpan="1" rowSpan="1"/>'
        f'<hp:cellSz width="{width}" height="2400"/><hp:cellMargin left="510" right="510" top="141" bottom="141"/></hp:tc>'
    )


def table():
    rows = "".join(f"<hp:tr>{cell(n, 0, 10000, label)}{cell(n, 1, WIDTH - 10000, '')}</hp:tr>" for n, label in enumerate(LABELS))
    return (
        '<hp:p id="0" paraPrIDRef="0" styleIDRef="0" pageBreak="0" columnBreak="0" merged="0"><hp:run charPrIDRef="0">'
        f'<hp:tbl id="1" zOrder="0" numberingType="TABLE" textWrap="TOP_AND_BOTTOM" textFlow="BOTH_SIDES" lock="0" dropcapstyle="None" '
        f'pageBreak="CELL" repeatHeader="0" rowCnt="{len(LABELS)}" colCnt="2" cellSpacing="0" borderFillIDRef="2" noAdjust="0">'
        f'<hp:sz width="{WIDTH}" widthRelTo="ABSOLUTE" height="{2400 * len(LABELS)}" heightRelTo="ABSOLUTE" protect="0"/>'
        '<hp:pos treatAsChar="1" affectLSpacing="0" flowWithText="1" allowOverlap="0" holdAnchorAndSO="0" vertRelTo="PARA" '
        'horzRelTo="PARA" vertAlign="TOP" horzAlign="LEFT" vertOffset="0" horzOffset="0"/>'
        '<hp:outMargin left="0" right="0" top="0" bottom="0"/><hp:inMargin left="510" right="510" top="141" bottom="141"/>'
        f"{rows}</hp:tbl><hp:t/></hp:run></hp:p>"
    )


def section():
    note = (
        '<hp:autoNumFormat type="DIGIT" userChar="" prefixChar="" suffixChar=")" supscript="0"/>'
        '<hp:noteLine length="-1" type="SOLID" width="0.12 mm" color="#000000"/>'
        '<hp:noteSpacing betweenNotes="283" belowLine="567" aboveLine="850"/><hp:numbering type="CONTINUOUS" newNum="1"/>'
    )
    fills = "".join(
        f'<hp:pageBorderFill type="{kind}" borderFillIDRef="1" textBorder="PAPER" headerInside="0" footerInside="0" fillArea="PAPER">'
        '<hp:offset left="1417" right="1417" top="1417" bottom="1417"/></hp:pageBorderFill>'
        for kind in ("BOTH", "EVEN", "ODD")
    )
    first = (
        '<hp:run charPrIDRef="0"><hp:secPr id="" textDirection="HORIZONTAL" spaceColumns="1134" tabStop="8000" tabStopVal="4000" '
        'tabStopUnit="HWPUNIT" outlineShapeIDRef="0" memoShapeIDRef="0" textVerticalWidthHead="0" masterPageCnt="0">'
        '<hp:grid lineGrid="0" charGrid="0" wonggojiFormat="0"/><hp:startNum pageStartsOn="BOTH" page="0" pic="0" tbl="0" equation="0"/>'
        '<hp:visibility hideFirstHeader="0" hideFirstFooter="0" hideFirstMasterPage="0" border="SHOW_ALL" fill="SHOW_ALL" '
        'hideFirstPageNum="0" hideFirstEmptyLine="0" showLineNumber="0"/>'
        '<hp:lineNumberShape restartType="0" countBy="0" distance="0" startNumber="0"/>'
        '<hp:pagePr landscape="WIDELY" width="59528" height="84186" gutterType="LEFT_ONLY">'
        '<hp:margin header="4252" footer="4252" gutter="0" left="8504" right="8504" top="5668" bottom="4252"/></hp:pagePr>'
        f'<hp:footNotePr>{note}<hp:placement place="EACH_COLUMN" beneathText="0"/></hp:footNotePr>'
        f'<hp:endNotePr>{note}<hp:placement place="END_OF_DOCUMENT" beneathText="0"/></hp:endNotePr>{fills}</hp:secPr>'
        '<hp:ctrl><hp:colPr id="" type="NEWSPAPER" layout="LEFT" colCount="1" sameSz="1" sameGap="0"/></hp:ctrl></hp:run>'
    )
    body = (
        p("공모전 참가 신청서 (시험용)", 1, 1, first) + p("") + table() + p("")
        + p("위와 같이 참가를 신청하며, 기재한 내용이 사실임을 확인합니다.") + p("")
        + p("2026년 12월 11일", 1) + p("") + p("신청인:                          (서명)", 2)
    )
    return f"{XML}<hs:sec {NS}>{body}</hs:sec>"


PARTS = (
    ("mimetype", "application/hwp+zip"),
    ("version.xml", f'{XML}<hv:HCFVersion xmlns:hv="http://www.hancom.co.kr/hwpml/2011/version" tagetApplication="WORDPROCESSOR" '
                    'major="5" minor="1" micro="1" buildNumber="0" os="1" xmlVersion="1.5" application="test-form.py" appVersion="1"/>'),
    ("Contents/header.xml", header()),
    ("Contents/section0.xml", section()),
    ("settings.xml", f'{XML}<ha:HWPApplicationSetting xmlns:ha="http://www.hancom.co.kr/hwpml/2011/app" '
                     'xmlns:config="urn:oasis:names:tc:opendocument:xmlns:config:1.0"><ha:CaretPosition listIDRef="0" paraIDRef="0" pos="0"/>'
                     "</ha:HWPApplicationSetting>"),
    ("Contents/content.hpf", f'{XML}<opf:package {NS} version="" unique-identifier="" id=""><opf:metadata><opf:title/>'
                             "<opf:language>ko</opf:language></opf:metadata><opf:manifest>"
                             '<opf:item id="header" href="Contents/header.xml" media-type="application/xml"/>'
                             '<opf:item id="section0" href="Contents/section0.xml" media-type="application/xml"/>'
                             '<opf:item id="settings" href="settings.xml" media-type="application/xml"/></opf:manifest>'
                             '<opf:spine><opf:itemref idref="header" linear="yes"/><opf:itemref idref="section0" linear="yes"/>'
                             "</opf:spine></opf:package>"),
    ("META-INF/container.xml", f'{XML}<ocf:container xmlns:ocf="urn:oasis:names:tc:opendocument:xmlns:container" '
                               'xmlns:hpf="http://www.hancom.co.kr/schema/2011/hpf"><ocf:rootfiles>'
                               '<ocf:rootfile full-path="Contents/content.hpf" media-type="application/hwpml-package+xml"/>'
                               "</ocf:rootfiles></ocf:container>"),
    ("META-INF/manifest.xml", f'{XML}<odf:manifest xmlns:odf="urn:oasis:names:tc:opendocument:xmlns:manifest:1.0"/>'),
)


def main():
    if len(sys.argv) != 2:
        print("usage: test-form.py OUT.hwpx", file=sys.stderr)
        return 2
    with zipfile.ZipFile(sys.argv[1], "w", zipfile.ZIP_DEFLATED) as z:
        for name, text in PARTS:
            z.writestr(zipfile.ZipInfo(name), text.encode("utf-8"), zipfile.ZIP_STORED if name == "mimetype" else zipfile.ZIP_DEFLATED)
    return 0


if __name__ == "__main__":
    sys.exit(main())
