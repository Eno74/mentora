#!/usr/bin/env bash
# Starts a throwaway container of the contest-harness image and makes a final,
# signed PDF from a made-up HWPX form in it, the way local-rules.md tells a
# session to: convert, render the pages, fill the personal fields in a copy,
# put a signature on the PDF. Everything personal here is made up, and the
# owner's directory (/data/owner) is the throwaway container's own, empty one.
# Runs as any user with rootless podman; needs no root and touches nothing of
# the contest account. docs/contest-harness.md, "documents".
#
#   deploy/podman/contest-harness/test-documents.sh <image>
#
# KEEP=<directory> keeps the form, the PDFs and the page images there, to look
# at. Exit status 1 when a check fails.
set -u

image=${1:?usage: test-documents.sh <image>}
here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
name=contest-harness-doc-test-$$
work=$(mktemp -d)

cleanup() {
	podman rm -f -t 2 "$name" > /dev/null 2>&1
	# The container's user owns what is in the data directory.
	podman unshare rm -rf "$work"
}
trap cleanup EXIT

# The root file system read-only and /tmp in memory, the memory limit and the
# user of contest-harness.container; test-isolation.sh tests the unit's flags.
mkdir -m 700 "$work/data"
podman run -d --name "$name" --read-only --userns=keep-id:uid=65532,gid=65532 \
	--memory=4500m --memory-swap=4500m --cap-drop=ALL --security-opt=no-new-privileges --umask=0077 \
	--no-hosts --env GH_TOKEN=not-a-token --volume "$work/data:/data" "$image" > /dev/null \
	|| { echo "test-documents: the container did not start" >&2; exit 1; }
for _ in $(seq 90); do
	podman logs "$name" 2>&1 | grep -q 'contest-harness: ready' && break
	sleep 1
done
podman logs "$name" 2>&1 | grep -q 'contest-harness: ready' || { podman logs "$name" 2>&1 | tail -20; echo "FAIL  the entry script did not get ready"; exit 1; }

podman exec "$name" mkdir -p /data/contests/Doc-Test
podman exec -i "$name" sh -c 'cat > /data/contests/Doc-Test/test-form.py' < "$here/test-form.py"
podman exec -i -w /data/contests/Doc-Test "$name" bash -s << 'INSIDE'
failed=0
ok() { printf 'ok    %s\n' "$*"; }
fail() { printf 'FAIL  %s\n' "$*"; failed=1; }
# check DESCRIPTION WANT GOT
check() { if [ "$2" = "$3" ]; then ok "$1: $3"; else fail "$1: $3 (want $2)"; fi; }
# has DESCRIPTION PATTERN TEXT / hasnot: TEXT has a line with PATTERN, or none.
has() { if printf '%s\n' "$3" | grep -q -- "$2"; then ok "$1"; else fail "$1 (no '$2')"; fi; }
hasnot() { if printf '%s\n' "$3" | grep -q -- "$2"; then fail "$1 (found '$2')"; else ok "$1"; fi; }
pages() { pdfinfo -- "$1" 2> /dev/null | sed -n 's/^Pages: *//p'; }
owner=$PWD/.private/fake-owner

echo "--- what the entry script lays out"
check "data/local-rules.md is the image's" same "$(cmp -s /opt/contest-harness/local-rules.md "$ACH_HOME/data/local-rules.md" && echo same)"
check "/data/owner" "700 600" "$(stat -c %a /data/owner /data/owner/submission.md | tr '\n' ' ' | sed 's/ $//')"
check "rhwp is the pinned release" "rhwp v0.9.1" "$(rhwp --version 2> /dev/null | head -1)"

echo "--- convert and render (HWPX and HWP, with rhwp)"
python3 test-form.py form.hwpx
out=$(doc-to-pdf form.hwpx 2>&1)
check "doc-to-pdf form.hwpx" "./form.pdf: 1 page(s)" "$out"
words=$(pdftotext -layout form.pdf - 2> /dev/null)
has "the PDF has the form's words" '참가 신청서' "$words"
has "and its last line" '(서명)' "$words"
hasnot "no glyph is missing" '□' "$words"
mkdir -p pages
pdftoppm -r 100 -png form.pdf pages/page
check "pdftoppm -r 100: one A4 page" "PNG 827 x 117" "$(python3 -c 'from PIL import Image; i = Image.open("pages/page-1.png"); print("%s %d x %d" % (i.format, i.width, round(i.height / 10)))')"
has "its Korean is drawn with a Noto font" 'Noto' "$(pdffonts form.pdf 2> /dev/null)"
rhwp convert form.hwpx old.hwp > /dev/null 2>&1
check "an HWP 5 file (rhwp made it from the form)" "d0cf11e0" "$(head -c 4 old.hwp 2> /dev/null | od -An -tx1 | tr -d ' \n')"
check "doc-to-pdf old.hwp" "./old.pdf: 1 page(s)" "$(doc-to-pdf old.hwp 2>&1)"
has "the PDF of the HWP has the form's words" '참가 신청서' "$(pdftotext -layout old.pdf - 2> /dev/null)"

echo "--- other formats, and the fonts that stand in"
cat > other.fodt << 'EOF'
<?xml version="1.0" encoding="UTF-8"?>
<office:document xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0" xmlns:style="urn:oasis:names:tc:opendocument:xmlns:style:1.0" xmlns:fo="urn:oasis:names:tc:opendocument:xmlns:xsl-fo-compatible:1.0" office:version="1.3" office:mimetype="application/vnd.oasis.opendocument.text">
<office:automatic-styles>
<style:style style:name="B" style:family="paragraph"><style:text-properties fo:font-family="바탕" style:font-family-asian="바탕"/></style:style>
<style:style style:name="M" style:family="paragraph"><style:text-properties fo:font-family="맑은 고딕" style:font-family-asian="맑은 고딕"/></style:style>
</office:automatic-styles>
<office:body><office:text><text:p text:style-name="B">바탕으로 쓴 줄</text:p><text:p text:style-name="M">맑은 고딕으로 쓴 줄</text:p></office:text></office:body>
</office:document>
EOF
check "doc-to-pdf other.fodt" "./other.pdf: 1 page(s)" "$(doc-to-pdf other.fodt 2>&1)"
soffice -env:UserInstallation=file:///tmp/doc-to-pdf-profile --headless --convert-to docx --outdir . other.fodt > /dev/null 2>&1
check "doc-to-pdf -o /tmp/docx other.docx" "/tmp/docx/other.pdf: 1 page(s)" "$(doc-to-pdf -o /tmp/docx other.docx 2>&1)"
fonts=$(pdffonts other.pdf 2> /dev/null)
has "바탕 is drawn with Noto Serif CJK KR" 'NotoSerifCJK' "$fonts"
has "맑은 고딕 is drawn with Noto Sans CJK KR" 'NotoSansCJK' "$fonts"

echo "--- one conversion at a time, each bounded in time"
flock /tmp/doc-to-pdf.lock sleep 4 &
sleep 0.5
start=$(date +%s)
doc-to-pdf -o /tmp/second form.hwpx > /dev/null 2>&1
waited=$(($(date +%s) - start))
if [ "$waited" -ge 3 ] && [ -s /tmp/second/form.pdf ]; then ok "a second conversion waits for the first ($waited s)"; else fail "a second conversion did not wait ($waited s)"; fi
mkdir -p /tmp/stuck
printf '#!/bin/sh\nsleep 60\n' > /tmp/stuck/soffice
cp /tmp/stuck/soffice /tmp/stuck/rhwp
chmod 755 /tmp/stuck/soffice /tmp/stuck/rhwp
start=$(date +%s)
PATH=/tmp/stuck:$PATH DOC_TO_PDF_SECONDS=2 doc-to-pdf -o /tmp/stuck form.hwpx > /dev/null 2>&1
status=$?
check "a conversion that hangs ends with status" 124 "$status"
if [ $(($(date +%s) - start)) -le 20 ] && [ ! -e /tmp/stuck/form.pdf ]; then ok "within its time, leaving no PDF"; else fail "the hanging conversion took too long or left a PDF"; fi
doc-to-pdf missing.hwpx > /dev/null 2>&1
check "a file that is not there ends with status" 1 "$?"

echo "--- the owner's details (made up) into a copy"
mkdir -p -m 700 "$owner" .private/approved
cat > "$owner/submission.md" << 'EOF'
# 시험용. 실제 사람의 정보가 아니다.
- 이름: 가나다시험
- 영문 이름: Test Person
- 생년월일(YYYY-MM-DD): 1999-01-02
- 휴대전화: 010-0000-0000
- 이메일: nobody@example.invalid
- 주소:
EOF
python3 - "$owner" << 'EOF'
import sys
from PIL import Image, ImageDraw
sign = Image.new("RGBA", (300, 120), (0, 0, 0, 0))
pen = ImageDraw.Draw(sign)
pen.line([(10, 90), (60, 20), (90, 100), (140, 30), (180, 95), (230, 40), (290, 80)], fill=(20, 20, 90, 255), width=5)
sign.save(sys.argv[1] + "/signature.png")
seal = Image.new("RGB", (100, 100), (255, 255, 255))  # a scan: no transparency
ImageDraw.Draw(seal).ellipse([8, 8, 92, 92], outline=(200, 30, 30), width=6)
seal.save(sys.argv[1] + "/seal.png")
EOF
out=$(formfill --owner "$owner" fields 2>&1)
has "formfill fields names the labels" '이름: filled' "$out"
has "and the short form of a label" '생년월일: filled' "$out"
has "and the empty ones" '주소: EMPTY' "$out"
has "and the signature's size" 'signature.png: 300x120 RGBA' "$out"
hasnot "and no value" '가나다시험\|010-0000\|nobody@' "$out"

# The way for HWP and HWPX: the cells by their place in the table, with rhwp.
grid=$(rhwp export-tables form.hwpx --json 2> /dev/null | python3 -c '
import json, sys
table = json.load(sys.stdin)["tables"][0]
print(table["rows"], table["cols"], *[c["text"] for c in table["cells"] if c["col"] == 0])')
check "rhwp export-tables: the form's table" "4 2 이름 생년월일 휴대전화 이메일" "$grid"
cat > .private/approved/form.fill.json << 'EOF'
{"steps": [
  {"action": "set_cell", "table": 0, "row": 0, "col": 1, "field": "이름"},
  {"action": "set_cell", "table": 0, "row": 1, "col": 1, "field": "생년월일"},
  {"action": "set_cell", "table": 0, "row": 2, "col": 1, "field": "휴대전화"},
  {"action": "set_cell", "table": 0, "row": 3, "col": 1, "field": "이메일"},
  {"action": "replace_text", "find": "2026년 12월 11일", "replace": "2026년 12월 31일"}
]}
EOF
out=$(formfill --owner "$owner" fill form.hwpx .private/approved/form.hwpx .private/approved/form.fill.json 2>&1)
has "formfill fill: every step, and the copy reads back the same" 'form.hwpx: 5 step(s), read back the same' "$out"
has "it names the label of each step" 'step 3: set_cell table 0 row 2 col 1 <- field 휴대전화' "$out"
hasnot "and prints no value" '가나다시험\|1999-01-02\|010-0000\|nobody@' "$out"
check "the original form is as it was" same "$(python3 test-form.py /tmp/again.hwpx && cmp -s form.hwpx /tmp/again.hwpx && echo same)"
check "nothing of the plan is left in /tmp" "" "$(ls /tmp | grep '^formfill-' || true)"
out=$(doc-to-pdf .private/approved/form.hwpx 2>&1)
check "doc-to-pdf of the filled form" ".private/approved/form.pdf: 1 page(s)" "$out"
words=$(pdftotext -layout .private/approved/form.pdf - 2> /dev/null | tr -d ' ')
for value in 가나다시험 1999-01-02 010-0000-0000 nobody@example.invalid 2026년12월31일; do has "the filled PDF has $value" "$value" "$words"; done
sed 's/"row": 0, "col": 1/"row": 0, "col": 0/; s/"field": "이메일"/"field": "주소"/' .private/approved/form.fill.json > /tmp/bad.fill.json
out=$(formfill --owner "$owner" fill form.hwpx /tmp/none.hwpx /tmp/bad.fill.json 2>&1)
check "a label without a value stops the filling" "1 no" "$? $([ -e /tmp/none.hwpx ] && echo yes || echo no)"
has "and is named" "no value for '주소'" "$out"
sed 's/"row": 0, "col": 1/"row": 0, "col": 0/; s/"row": 3/"row": 9/' .private/approved/form.fill.json > /tmp/bad.fill.json
out=$(formfill --owner "$owner" fill form.hwpx /tmp/none.hwpx /tmp/bad.fill.json 2>&1)
check "a cell that is not there stops every step" "1 no" "$? $([ -e /tmp/none.hwpx ] && echo yes || echo no)"
has "and its step is named" 'step 4 (set_cell)' "$out"
hasnot "without a value" '가나다시험\|nobody@' "$out"
sed 's/"row": 0, "col": 1/"row": 0, "col": 0/' .private/approved/form.fill.json > /tmp/label.fill.json
out=$(formfill --owner "$owner" fill form.hwpx /tmp/label.hwpx /tmp/label.fill.json 2>&1)
has "a label that was overwritten shows in what the cell held" 'step 1: set_cell table 0 row 0 col 0 <- field 이름, was "이름"' "$out"

# The way for the zipped formats rhwp does not edit (DOCX, ODT), here on the HWPX.
formfill unpack form.hwpx .private/approved/form.d > /dev/null
python3 - .private/approved/form.d/Contents/section0.xml << 'EOF'
import sys
path = sys.argv[1]
text = open(path, encoding="utf-8").read()
for label in ("이름", "생년월일", "휴대전화", "이메일"):
    at = text.index("<hp:t>%s</hp:t>" % label)
    cell = text.index("<hp:t/>", at)
    text = text[:cell] + "<hp:t>{{%s}}</hp:t>" % label + text[cell + len("<hp:t/>"):]
open(path, "w", encoding="utf-8").write(text)
EOF
out=$(formfill --owner "$owner" pack .private/approved/form.d /tmp/packed.hwpx 2>&1)
has "formfill pack fills {{이름}}" '{{이름}}: filled in 1 place(s)' "$out"
hasnot "and prints no value" '가나다시험\|1999-01-02\|010-0000\|nobody@' "$out"
check "the packed form: mimetype first and stored, the parts in their old order" same "$(python3 - << 'EOF'
import zipfile
a, b = zipfile.ZipFile("form.hwpx"), zipfile.ZipFile("/tmp/packed.hwpx")
first = b.infolist()[0]
print("same" if a.namelist() == b.namelist() and first.filename == "mimetype" and first.compress_type == 0
      and [i.compress_type for i in a.infolist()] == [i.compress_type for i in b.infolist()]
      and "가나다시험" in b.read("Contents/section0.xml").decode() and "{{" not in b.read("Contents/section0.xml").decode() else "different")
EOF
)"
has "and converts" '가나다시험' "$(doc-to-pdf -o /tmp/packed /tmp/packed.hwpx > /dev/null 2>&1; pdftotext /tmp/packed/packed.pdf - 2> /dev/null)"
sed -i 's/{{이름}}/{{주소}}/' .private/approved/form.d/Contents/section0.xml
out=$(formfill --owner "$owner" pack .private/approved/form.d /tmp/empty.hwpx 2>&1)
check "a label without a value stops the packing" "1 no" "$? $([ -e /tmp/empty.hwpx ] && echo yes || echo no)"
has "and is named" "no value for '주소'" "$out"

echo "--- the signature onto the PDF"
# Where "(서명)" is on the page, in points from the top left; the signature goes left of it.
read -r x y < <(pdftotext -bbox .private/approved/form.pdf - | sed -n 's/.*<word xMin="\([0-9.]*\)" yMin="\([0-9.]*\)"[^>]*>(서명)<.*/\1 \2/p' | head -1)
[ -n "${x:-}" ] || { fail "pdftotext -bbox did not find (서명)"; x=400 y=400; }
python3 - "$x" "$y" << 'EOF'
import json, sys
x, y = float(sys.argv[1]), float(sys.argv[2])
json.dump({"stamps": [{"page": 1, "box": [x - 95, y - 14, 90, 36], "image": "signature"},
                      {"page": 1, "box": [x + 40, y - 12, 30, 30], "image": "seal"}]},
          open(".private/approved/sign.stamp.json", "w"))
# And boxes measured on the page image, 100 pixels to the inch.
json.dump({"dpi": 100, "stamps": [{"page": 1, "box": [118, 1050, 300, 30], "field": "영문 이름"},
                                  {"page": 1, "box": [118, 1085, 590, 30], "text": "시험으로 얹은 줄 TEST-LINE", "align": "right", "size": 9}]},
          open(".private/approved/text.stamp.json", "w"))
EOF
out=$(formfill --owner "$owner" stamp .private/approved/form.pdf /tmp/signed.pdf .private/approved/sign.stamp.json 2>&1)
has "formfill stamp puts the signature on" '/tmp/signed.pdf: 1 page(s), 2 stamp(s)' "$out"
out=$(formfill --owner "$owner" stamp /tmp/signed.pdf .private/approved/신청서.pdf .private/approved/text.stamp.json 2>&1)
has "and text, by label and as given" '신청서.pdf: 1 page(s), 2 stamp(s)' "$out"
hasnot "and prints no value" 'Test Person' "$out"
final=.private/approved/신청서.pdf
check "the final PDF: pages" 1 "$(pages "$final")"
check "the final PDF: images (signature and seal, each with its transparency)" 4 "$(pdfimages -list "$final" 2> /dev/null | grep -c -E ' (image|smask) ')"
words=$(pdftotext -layout "$final" - 2> /dev/null)
for value in 가나다시험 'Test Person' 'TEST-LINE' '(서명)'; do has "the final PDF has $value" "$value" "$words"; done
check "the final PDF: mode" 600 "$(stat -c %a "$final")"
mkdir -p .private/approved/pages
pdftoppm -r 100 -png "$final" .private/approved/pages/page
# The signature's ink is where it was put: dark blue pixels left of "(서명)".
check "the page image shows the signature in its box" yes "$(python3 - "$x" "$y" << 'EOF'
import sys
from PIL import Image
x, y = float(sys.argv[1]) * 100 / 72, float(sys.argv[2]) * 100 / 72
page = Image.open(".private/approved/pages/page-1.png").convert("RGB")
box = page.crop((int(x - 132), int(y - 20), int(x - 7), int(y + 31)))
ink = sum(1 for r, g, b in box.getdata() if b > r + 40 and r < 90)
print("yes" if ink > 150 else "no (%d pixels)" % ink)
EOF
)"
out=$(formfill --owner "$owner" stamp "$final" /tmp/bad.pdf /dev/stdin 2>&1 << 'EOF'
{"stamps": [{"page": 2, "box": [0, 0, 10, 10], "image": "signature"}]}
EOF
)
check "a stamp on a page that is not there is refused" "1 no" "$? $([ -e /tmp/bad.pdf ] && echo yes || echo no)"
check "nothing was written into /data/owner" "submission.md" "$(ls -A /data/owner | tr '\n' ' ' | sed 's/ $//')"
check "rhwp fetched no font from the network" none "$([ -e /data/.cache/rhwp ] && echo fetched || echo none)"

peak=$(cat /sys/fs/cgroup/memory.peak 2> /dev/null || echo 0)
echo "note  the container's memory at its highest: $((peak / 1048576)) MB of 4500"
exit "$failed"
INSIDE
failed=$?

echo "--- a second start: what the owner wrote stays, the rules are the image's again"
# shellcheck disable=SC2016  # $ACH_HOME is the container's
podman exec "$name" sh -c 'printf "%s\n" "- 이름: 가나다시험" > /data/owner/submission.md && printf made-up > /data/owner/signature.png &&
	echo changed >> "$ACH_HOME/data/local-rules.md"'
owned() { podman exec "$name" sh -c 'cd /data/owner && sha256sum submission.md signature.png && stat -c "%a %Y %n" submission.md signature.png' 2> /dev/null; }
before=$(owned)
podman restart -t 2 "$name" > /dev/null
for _ in $(seq 90); do
	[ "$(podman logs "$name" 2>&1 | grep -c 'contest-harness: ready')" -ge 2 ] && break
	sleep 1
done
if [ -n "$before" ] && [ "$before" = "$(owned)" ]; then
	echo "ok    /data/owner: both files as they were, to the modification time"
else
	echo "FAIL  /data/owner changed over a restart"
	failed=1
fi
# shellcheck disable=SC2016
if podman exec "$name" sh -c 'cmp -s /opt/contest-harness/local-rules.md "$ACH_HOME/data/local-rules.md"'; then
	echo "ok    data/local-rules.md is the image's again"
else
	echo "FAIL  data/local-rules.md is not the image's after a restart"
	failed=1
fi

if [ -n "${KEEP:-}" ]; then
	mkdir -p "$KEEP"
	podman exec "$name" tar -c -C /data/contests/Doc-Test form.hwpx form.pdf pages .private/approved 2> /dev/null | tar -x -C "$KEEP"
	echo "kept in $KEEP"
fi
if [ "$failed" = 0 ]; then echo "all checks passed"; else echo "some checks FAILED"; fi
exit "$failed"
