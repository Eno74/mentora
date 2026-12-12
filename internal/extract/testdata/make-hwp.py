#!/usr/bin/env python3
"""Writes the made-up HWPX test documents of hwp_test.go.

    python3 internal/extract/testdata/make-hwp.py internal/extract/testdata

lecture.hwpx: a lecture handout of two sections. The first has a title with
a page header, a line with a tab, a table of three rows, a paragraph that
starts a new page (pageBreak="1") and one whose saved layout says it is the
first line of a page (lineseg flags bit 0). The second section is one line.
blank.hwpx: a document with paragraphs but no text, like one made only of
pictures.

lecture.hwp is lecture.hwpx saved as HWP 5 by rhwp 0.9.1 (MIT,
https://github.com/edwardkim/rhwp), the HWP engine of contest-harness:

    rhwp convert lecture.hwpx lecture.hwp

Nothing here is personal or from a real course. The parts follow
contest-harness's test-form.py (Eno74/contest-harness).
"""

import sys
import zipfile

NS = (
    'xmlns:ha="http://www.hancom.co.kr/hwpml/2011/app" xmlns:hp="http://www.hancom.co.kr/hwpml/2011/paragraph" '
    'xmlns:hs="http://www.hancom.co.kr/hwpml/2011/section" xmlns:hc="http://www.hancom.co.kr/hwpml/2011/core" '
    'xmlns:hh="http://www.hancom.co.kr/hwpml/2011/head" xmlns:hpf="http://www.hancom.co.kr/schema/2011/hpf" '
    'xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:opf="http://www.idpf.org/2007/opf/"'
)
XML = '<?xml version="1.0" encoding="UTF-8" standalone="yes" ?>'
LANGS = ("HANGUL", "LATIN", "HANJA", "JAPANESE", "OTHER", "SYMBOL", "USER")
WIDTH = 42520


def header(sections):
    one = '<hh:font id="0" face="함초롬바탕" type="TTF" isEmbedded="0"/>'
    fonts = '<hh:fontfaces itemCnt="7">' + "".join(f'<hh:fontface lang="{lang}" fontCnt="1">{one}</hh:fontface>' for lang in LANGS) + "</hh:fontfaces>"
    seven = lambda v: " ".join(f'{lang.lower()}="{v}"' for lang in LANGS)  # noqa: E731
    char = (
        f'<hh:charPr id="0" height="1000" textColor="#000000" shadeColor="none" useFontSpace="0" useKerning="0" symMark="NONE" '
        f'borderFillIDRef="1"><hh:fontRef {seven(0)}/><hh:ratio {seven(100)}/><hh:spacing {seven(0)}/><hh:relSz {seven(100)}/>'
        f'<hh:offset {seven(0)}/><hh:underline type="NONE" shape="SOLID" color="#000000"/><hh:strikeout shape="NONE" color="#000000"/>'
        '<hh:outline type="NONE"/><hh:shadow type="NONE" color="#C0C0C0" offsetX="10" offsetY="10"/></hh:charPr>'
    )
    border = (
        '<hh:borderFill id="1" threeD="0" shadow="0" centerLine="NONE" breakCellSeparateLine="0">'
        '<hh:slash type="NONE" Crooked="0" isCounter="0"/><hh:backSlash type="NONE" Crooked="0" isCounter="0"/>'
        + "".join(f'<hh:{side}Border type="SOLID" width="0.12 mm" color="#000000"/>' for side in ("left", "right", "top", "bottom"))
        + '<hh:diagonal type="SOLID" width="0.1 mm" color="#000000"/></hh:borderFill>'
    )
    para = (
        '<hh:paraPr id="0" tabPrIDRef="0" condense="0" fontLineHeight="0" snapToGrid="1" suppressLineNumbers="0" checked="0">'
        '<hh:align horizontal="JUSTIFY" vertical="BASELINE"/><hh:heading type="NONE" idRef="0" level="0"/>'
        '<hh:breakSetting breakLatinWord="KEEP_WORD" breakNonLatinWord="BREAK_WORD" widowOrphan="0" keepWithNext="0" keepLines="0" '
        'pageBreakBefore="0" lineWrap="BREAK"/><hh:autoSpacing eAsianEng="0" eAsianNum="0"/>'
        '<hh:margin><hc:intent value="0" unit="HWPUNIT"/><hc:left value="0" unit="HWPUNIT"/><hc:right value="0" unit="HWPUNIT"/>'
        '<hc:prev value="0" unit="HWPUNIT"/><hc:next value="0" unit="HWPUNIT"/></hh:margin>'
        '<hh:lineSpacing type="PERCENT" value="160" unit="HWPUNIT"/>'
        '<hh:border borderFillIDRef="1" offsetLeft="0" offsetRight="0" offsetTop="0" offsetBottom="0" connect="0" ignoreMargin="0"/></hh:paraPr>'
    )
    return (
        f'{XML}<hh:head {NS} version="1.5" secCnt="{sections}"><hh:beginNum page="1" footnote="1" endnote="1" pic="1" tbl="1" equation="1"/>'
        f'<hh:refList>{fonts}<hh:borderFills itemCnt="1">{border}</hh:borderFills>'
        f'<hh:charProperties itemCnt="1">{char}</hh:charProperties>'
        '<hh:tabProperties itemCnt="1"><hh:tabPr id="0" autoTabLeft="0" autoTabRight="0"/></hh:tabProperties>'
        f'<hh:paraProperties itemCnt="1">{para}</hh:paraProperties>'
        '<hh:styles itemCnt="1"><hh:style id="0" type="PARA" name="바탕글" engName="Normal" paraPrIDRef="0" charPrIDRef="0" '
        'nextStyleIDRef="0" langID="1042" lockForm="0"/></hh:styles></hh:refList>'
        '<hh:compatibleDocument targetProgram="HWP201X"><hh:layoutCompatibility/></hh:compatibleDocument>'
        '<hh:docOption><hh:linkinfo path="" pageInherit="0" footnoteInherit="0"/></hh:docOption></hh:head>'
    )


def lineseg(vertpos, flags):
    return (
        f'<hp:linesegarray><hp:lineseg textpos="0" vertpos="{vertpos}" vertsize="1000" textheight="1000" baseline="850" '
        f'spacing="600" horzpos="0" horzsize="{WIDTH}" flags="{flags}"/></hp:linesegarray>'
    )


def p(content, page_break=0, first="", layout=""):
    return (
        f'<hp:p id="0" paraPrIDRef="0" styleIDRef="0" pageBreak="{page_break}" columnBreak="0" merged="0">{first}'
        f'<hp:run charPrIDRef="0">{content}</hp:run>{layout}</hp:p>'
    )


def t(text):
    return f"<hp:t>{text}</hp:t>" if text else "<hp:t/>"


def sub(text):
    return (
        '<hp:subList id="" textDirection="HORIZONTAL" lineWrap="BREAK" vertAlign="TOP" linkListIDRef="0" linkListNextIDRef="0" '
        f'textWidth="0" textHeight="0" hasTextRef="0" hasNumRef="0">{p(t(text))}</hp:subList>'
    )


def table(rows):
    width = WIDTH // len(rows[0])
    body = ""
    for r, row in enumerate(rows):
        body += "<hp:tr>"
        for c, text in enumerate(row):
            body += (
                '<hp:tc name="" header="0" hasMargin="0" protect="0" editable="0" dirty="0" borderFillIDRef="1">'
                f'{sub(text)}<hp:cellAddr colAddr="{c}" rowAddr="{r}"/><hp:cellSpan colSpan="1" rowSpan="1"/>'
                f'<hp:cellSz width="{width}" height="2000"/><hp:cellMargin left="510" right="510" top="141" bottom="141"/></hp:tc>'
            )
        body += "</hp:tr>"
    return (
        f'<hp:tbl id="1" zOrder="0" numberingType="TABLE" textWrap="TOP_AND_BOTTOM" textFlow="BOTH_SIDES" lock="0" dropcapstyle="None" '
        f'pageBreak="CELL" repeatHeader="0" rowCnt="{len(rows)}" colCnt="{len(rows[0])}" cellSpacing="0" borderFillIDRef="1" noAdjust="0">'
        f'<hp:sz width="{width * len(rows[0])}" widthRelTo="ABSOLUTE" height="{2000 * len(rows)}" heightRelTo="ABSOLUTE" protect="0"/>'
        '<hp:pos treatAsChar="1" affectLSpacing="0" flowWithText="1" allowOverlap="0" holdAnchorAndSO="0" vertRelTo="PARA" '
        'horzRelTo="PARA" vertAlign="TOP" horzAlign="LEFT" vertOffset="0" horzOffset="0"/>'
        '<hp:outMargin left="0" right="0" top="0" bottom="0"/><hp:inMargin left="510" right="510" top="141" bottom="141"/>'
        f"{body}</hp:tbl>"
    )


def first_run(page_header=""):
    sec = (
        '<hp:run charPrIDRef="0"><hp:secPr id="" textDirection="HORIZONTAL" spaceColumns="1134" tabStop="8000" tabStopVal="4000" '
        'tabStopUnit="HWPUNIT" outlineShapeIDRef="0" memoShapeIDRef="0" textVerticalWidthHead="0" masterPageCnt="0">'
        '<hp:grid lineGrid="0" charGrid="0" wonggojiFormat="0"/><hp:startNum pageStartsOn="BOTH" page="0" pic="0" tbl="0" equation="0"/>'
        '<hp:visibility hideFirstHeader="0" hideFirstFooter="0" hideFirstMasterPage="0" border="SHOW_ALL" fill="SHOW_ALL" '
        'hideFirstPageNum="0" hideFirstEmptyLine="0" showLineNumber="0"/>'
        '<hp:pagePr landscape="WIDELY" width="59528" height="84186" gutterType="LEFT_ONLY">'
        '<hp:margin header="4252" footer="4252" gutter="0" left="8504" right="8504" top="5668" bottom="4252"/></hp:pagePr></hp:secPr>'
        '<hp:ctrl><hp:colPr id="" type="NEWSPAPER" layout="LEFT" colCount="1" sameSz="1" sameGap="0"/></hp:ctrl>'
    )
    if page_header:
        sec += (
            '<hp:ctrl><hp:header id="1" applyPageType="BOTH">'
            '<hp:subList id="" textDirection="HORIZONTAL" lineWrap="BREAK" vertAlign="TOP" linkListIDRef="0" linkListNextIDRef="0" '
            f'textWidth="{WIDTH}" textHeight="4252" hasTextRef="0" hasNumRef="0">{p(t(page_header))}</hp:subList></hp:header></hp:ctrl>'
        )
    return sec + "</hp:run>"


def section(body):
    return f"{XML}<hs:sec {NS}>{body}</hs:sec>"


def package(path, sections):
    items = "".join(f'<opf:item id="section{i}" href="Contents/section{i}.xml" media-type="application/xml"/>' for i in range(len(sections)))
    spine = "".join(f'<opf:itemref idref="section{i}" linear="yes"/>' for i in range(len(sections)))
    parts = [
        ("mimetype", "application/hwp+zip"),
        ("version.xml", f'{XML}<hv:HCFVersion xmlns:hv="http://www.hancom.co.kr/hwpml/2011/version" tagetApplication="WORDPROCESSOR" '
                        'major="5" minor="1" micro="1" buildNumber="0" os="1" xmlVersion="1.5" application="make-hwp.py" appVersion="1"/>'),
        ("Contents/header.xml", header(len(sections))),
    ]
    parts += [(f"Contents/section{i}.xml", s) for i, s in enumerate(sections)]
    parts += [
        ("Contents/content.hpf", f'{XML}<opf:package {NS} version="" unique-identifier="" id=""><opf:metadata><opf:title/>'
                                 '<opf:language>ko</opf:language></opf:metadata><opf:manifest>'
                                 f'<opf:item id="header" href="Contents/header.xml" media-type="application/xml"/>{items}</opf:manifest>'
                                 f'<opf:spine><opf:itemref idref="header" linear="yes"/>{spine}</opf:spine></opf:package>'),
        ("META-INF/container.xml", f'{XML}<ocf:container xmlns:ocf="urn:oasis:names:tc:opendocument:xmlns:container"><ocf:rootfiles>'
                                   '<ocf:rootfile full-path="Contents/content.hpf" media-type="application/hwpml-package+xml"/>'
                                   "</ocf:rootfiles></ocf:container>"),
        ("META-INF/manifest.xml", f'{XML}<odf:manifest xmlns:odf="urn:oasis:names:tc:opendocument:xmlns:manifest:1.0"/>'),
    ]
    with zipfile.ZipFile(path, "w", zipfile.ZIP_DEFLATED) as z:
        for name, text in parts:
            info = zipfile.ZipInfo(name, date_time=(2026, 12, 12, 0, 0, 0))
            z.writestr(info, text.encode("utf-8"), zipfile.ZIP_STORED if name == "mimetype" else zipfile.ZIP_DEFLATED)


def main():
    if len(sys.argv) != 2:
        print("usage: make-hwp.py DIRECTORY", file=sys.stderr)
        return 2
    out = sys.argv[1].rstrip("/")
    lecture = (
        p(t("운영체제 3주차: CPU 스케줄링"), first=first_run("운영체제 강의 자료"), layout=lineseg(0, 393217))
        + p(t("스케줄러는 준비 큐에서 다음에 실행할 프로세스를 고른다."), layout=lineseg(1600, 393216))
        + p('<hp:t>선점<hp:tab width="4000" leader="0" type="1"/>실행 중인 프로세스를 멈추고 CPU를 빼앗는 것</hp:t>', layout=lineseg(3200, 393216))
        + p(table([("알고리즘", "선점", "특징"), ("FCFS", "아니오", "먼저 온 순서대로"), ("RR", "예", "시간 할당량마다 교대")]) + t(""),
            layout=lineseg(4800, 393216))
        + p(t("문맥 교환"), page_break=1, layout=lineseg(0, 393217))
        + p(t("문맥 교환은 실행 중인 프로세스의 상태를 저장하고 다음 프로세스의 상태를 불러오는 일이다."), layout=lineseg(1600, 393216))
        + p(t("응답 시간과 처리량은 서로 맞바꾸는 관계다."), layout=lineseg(0, 393217))
        + p(t(""))
    )
    appendix = p(t("부록: 용어 정리"), first=first_run())
    package(f"{out}/lecture.hwpx", [section(lecture), section(appendix)])
    package(f"{out}/blank.hwpx", [section(p(t(""), first=first_run()) + p(t("")) + p(t("   ")))])
    return 0


if __name__ == "__main__":
    sys.exit(main())
