#!/usr/bin/env python3
"""Tests of contest-command: what it refuses, what it runs for each action, and what it keeps.

    python3 deploy/podman/contest-harness/test-command.py

The program runs for real, as the user who runs the tests, against stand-ins:
a `podman` that runs the command it is given here, an `ach` that keeps a
registry in a JSON file and writes down every call, and an `omp` that writes
down how it was started and sleeps. The helper the program sends into the
container runs unchanged but for the names of its two environment markers:
it looks at every process of the user, and must find only this test's.
"""

import base64
import fcntl
import hashlib
import importlib.machinery
import importlib.util
import json
import os
import pwd
import shutil
import signal
import subprocess
import sys
import tempfile
import time
import unittest
import uuid
from datetime import datetime, timedelta, timezone

sys.dont_write_bytecode = True  # no __pycache__ next to the program
_here = os.path.dirname(os.path.abspath(__file__))
_loader = importlib.machinery.SourceFileLoader("contest_command", os.path.join(_here, "contest-command"))
cc = importlib.util.module_from_spec(importlib.util.spec_from_loader("contest_command", _loader))
_loader.exec_module(cc)

ME = pwd.getpwuid(os.getuid())
MARK = uuid.uuid4().hex[:8].upper()
SESSION_ENV, ROUND_ENV = f"ACH_SESSION_T{MARK}", f"CONTEST_COMMAND_ROUND_T{MARK}"
HELPER = cc.HELPER.replace('"ACH_SESSION"', f'"{SESSION_ENV}"').replace('"CONTEST_COMMAND_ROUND"', f'"{ROUND_ENV}"')
assert SESSION_ENV in HELPER and ROUND_ENV in HELPER
TOKEN = "r3-s2-n4-g1-p1-f1-u1"

PODMAN = """#!/usr/bin/env python3
import os, sys
home = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
argv = sys.argv[1:]
if argv[:3] != ["exec", "-i", "contest-harness"] or argv[3:6] != ["timeout", "-k", "2"]:
    sys.exit(2)
if os.path.exists(os.path.join(home, "down")):
    sys.exit(125)
os.execvpe(argv[3], argv[3:], dict(os.environ, FAKE_HOME=home, PATH=os.path.join(home, "bin") + ":/usr/bin:/bin"))
"""

ACH = """#!/usr/bin/env python3
import json, os, sys, time
home = os.environ["FAKE_HOME"]
path = os.path.join(home, "harness.json")
with open(path) as f:
    h = json.load(f)
argv = sys.argv[1:]
note = None
if "--note-file" in argv:
    with open(argv[argv.index("--note-file") + 1], encoding="utf-8") as f:
        note = f.read()
with open(os.path.join(home, "calls.jsonl"), "a") as f:
    f.write(json.dumps({"argv": argv, "note": note}) + "\\n")
def save():
    with open(path + ".new", "w") as f:
        json.dump(h, f)
    os.replace(path + ".new", path)
def entry(ident):
    for e in h["entries"]:
        if e["id"] == ident:
            return e
    sys.exit(1)
time.sleep(h.get("sleep", {}).get(argv[0], 0))
if argv[0] == "list":
    rows = h["entries"]
    if "--state" in argv:
        rows = [e for e in rows if e["state"] == argv[argv.index("--state") + 1]]
    print(json.dumps(rows))
elif argv[0] == "show":
    print(json.dumps(entry(argv[1])))
elif argv[:2] == ["config", "get"]:
    print(json.dumps(h["config"]))
elif argv[:2] == ["config", "set"]:
    h["config"][argv[2]] = json.loads(argv[3])
    save()
elif argv[0] == "approval-status":
    print(json.dumps(h["approval"][argv[1]]))
elif argv[0] == "approve":
    e = entry(argv[1])
    if "--delegated" in argv or not note.strip():
        sys.exit(1)
    if e["state"] == "plan_review":
        e["state"] = "running"
    elif e["state"] == "awaiting_approval" and not set(h["approval"][argv[1]]["reasons"]) - {"delegation_not_granted"}:
        h["approval"][argv[1]]["submit_approval_valid"] = True
        if h.get("token_moves"):
            h["approval"][argv[1]]["request_token"] = "r9-s9-n9-g1-p1-f1-u1"
    else:
        sys.exit(1)
    save()
elif argv[0] == "transition":
    entry(argv[1])["state"] = argv[2]
    save()
elif argv[0] == "route":
    e = entry(argv[1])
    e["state"], e["folder"] = "routed", os.path.join(home, "contests", "Routed")
    os.makedirs(e["folder"])
    save()
elif argv[0] == "launch":
    if "--force" in argv:
        sys.exit(1)
    entry(argv[1])["state"] = "running"
    save()
elif argv[0] == "capacity":
    print(json.dumps(h["capacity"]))
elif argv[0] in ("tick", "board"):
    print("{}")
elif argv[0] == "autorun":
    time.sleep(60)
else:
    sys.exit(2)
"""

OMP = """#!/usr/bin/env python3
import json, os, sys, time
home = os.environ["FAKE_HOME"]
argv = sys.argv[1:]
if argv == ["usage", "--json"]:
    with open(os.path.join(home, "usage.json")) as f:
        sys.stdout.write(f.read())
    sys.exit(0)
attached = []
for a in argv:
    if a.startswith("@"):
        with open(a[1:], encoding="utf-8") as f:
            attached.append(f.read())
marks = {k: v for k, v in os.environ.items() if k.startswith(("ACH_SESSION", "CONTEST_COMMAND_ROUND"))}
with open(os.path.join(home, "omp.jsonl"), "a") as f:
    f.write(json.dumps({"argv": argv, "cwd": os.getcwd(), "marks": marks, "attached": attached}) + "\\n")
with open(os.path.join(home, "omp-sleep")) as f:
    time.sleep(float(f.read()))
"""

# pdfinfo, for the helper's page count: the lines of what it is given.
PDFINFO = """#!/bin/sh
[ "$1" = - ] || exit 1
printf 'Title:          x\\nPages:          %d\\n' "$(wc -l)"
"""

RELAY = """#!/usr/bin/env python3
import json, os, sys
home = os.path.dirname(os.path.abspath(__file__))
raw = sys.stdin.read()
with open(os.path.join(home, "relayed.json"), "w") as f:
    f.write(raw)
with open(os.path.join(home, "relay-answer")) as f:
    sys.stdout.write(f.read().replace("REQUEST_ID", json.loads(raw)["request_id"]))
"""


def lines(path):
    try:
        with open(path, encoding="utf-8") as f:
            return [json.loads(line) for line in f]
    except FileNotFoundError:
        return []


def alive(pid):
    try:
        with open(f"/proc/{pid}/stat") as f:
            return f.read().rsplit(")", 1)[1].split()[0] != "Z"
    except OSError:
        return False


def body(action, ident="c-1", **more):
    out = {"version": 1, "request_id": str(uuid.uuid4()), "id": ident, "action": action, "by": "discord:1234567890"}
    out.update(more)
    return out


def usage(five_hours, week=0.1):
    def limit(window, used):
        return {"id": "anthropic:" + window, "window": {"id": window}, "amount": {"usedFraction": used}}

    return {"reports": [{"provider": "anthropic", "limits": [limit("5h", five_hours), limit("7d", week)]}]}


class Fixture(unittest.TestCase):
    """A harness of stand-ins in a directory of its own; the program's paths point into it."""

    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.home = os.path.realpath(self.tmp.name)
        self.saved = {name: getattr(cc, name) for name in (
            "PODMAN", "STATE_DIR", "AUDIT_LOG", "RUNTIME", "CONTESTS_ROOT", "HARNESS_HOME", "ROUND_LOCK", "HELPER",
            "RELAY", "WORK_SECONDS", "KEPT_RESULTS", "MAX_FILE",
        )}
        os.makedirs(self.path("bin"))
        for name, text in (("podman", PODMAN), ("ach", ACH), ("omp", OMP), ("pdfinfo", PDFINFO)):
            with open(self.path("bin", name), "w") as f:
                f.write(text)
            os.chmod(self.path("bin", name), 0o755)
        for name in ("state", "run", "contests/Contest-Harness"):
            os.makedirs(self.path(name))
        cc.PODMAN = self.path("bin", "podman")
        cc.STATE_DIR, cc.RUNTIME, cc.AUDIT_LOG = self.path("state"), self.path("run"), self.path("audit.log")
        cc.CONTESTS_ROOT, cc.HARNESS_HOME = self.path("contests"), self.path("contests", "Contest-Harness")
        cc.ROUND_LOCK, cc.HELPER = self.path("round.lock"), HELPER
        self.harness = {
            "config": {"runner": "omp", "workspace": "headless", "new_work_frozen": False, "model_by_level": {},
                       "runner_args": {"omp": []}},
            "entries": [], "approval": {}, "capacity": {"slots_by_level": {str(n): 1 for n in range(1, 6)}},
        }
        self.write("usage.json", json.dumps(usage(0.1)))
        self.write("omp-sleep", "60")
        self.save()

    def tearDown(self):
        for name, value in self.saved.items():
            setattr(cc, name, value)
        for pid in [int(p) for p in os.listdir("/proc") if p.isdigit()]:  # what the stand-ins left running
            try:
                with open(f"/proc/{pid}/environ", "rb") as f:
                    if f"FAKE_HOME={self.home}".encode() in f.read().split(b"\0"):
                        os.kill(pid, signal.SIGKILL)
            except OSError:
                pass
        self.tmp.cleanup()

    def path(self, *parts):
        return os.path.join(self.home, *parts)

    def write(self, name, text):
        with open(self.path(name), "w", encoding="utf-8") as f:
            f.write(text)

    def save(self):
        self.write("harness.json", json.dumps(self.harness))

    def load(self):
        with open(self.path("harness.json")) as f:
            self.harness = json.load(f)
        return self.harness

    def entry(self, ident, state, folder="Some-Contest", **more):
        item = {"id": ident, "state": state, "level": 1, "folder": None, "session": None}
        if folder:
            item["folder"] = self.path("contests", folder)
            os.makedirs(self.path("contests", folder, ".harness"), exist_ok=True)
            self.write(f"contests/{folder}/.harness/launch-prompt.md", "the launch instructions\n")
        item.update(more)
        self.harness["entries"].append(item)
        self.save()
        return item

    def send(self, request):
        return cc.serve(json.dumps(request).encode(), ME)

    def calls(self, *first):
        return [c for c in lines(self.path("calls.jsonl")) if tuple(c["argv"][: len(first)]) == first]

    def runs(self):
        return lines(self.path("omp.jsonl"))

    def until(self, check, seconds=15):
        end = time.monotonic() + seconds
        while time.monotonic() < end:
            got = check()
            if got:
                return got
            time.sleep(0.05)
        self.fail("it did not happen in time")

    def sessions(self, ident=None):
        """The live processes that carry the session mark (of IDENT)."""
        found = []
        for pid in [int(p) for p in os.listdir("/proc") if p.isdigit()]:
            try:
                with open(f"/proc/{pid}/environ", "rb") as f:
                    env = f.read().split(b"\0")
            except OSError:
                continue
            if f"FAKE_HOME={self.home}".encode() in env and alive(pid) and any(
                e.startswith(f"{SESSION_ENV}=".encode()) and ident in (None, e.split(b"=", 1)[1].decode()) for e in env
            ):
                found.append(pid)
        return found

    def orphan(self, *argv):
        """ARGV as a session of its own that nobody waits for, as in the container. Its pid."""
        tag = f"ORPHAN={uuid.uuid4().hex}".encode()
        subprocess.run(["setsid", "--fork", *argv], env=dict(os.environ, FAKE_HOME=self.home, ORPHAN=tag[7:].decode()), check=True)

        def find():
            for pid in [int(p) for p in os.listdir("/proc") if p.isdigit()]:
                try:
                    with open(f"/proc/{pid}/environ", "rb") as f:
                        if tag in f.read().split(b"\0"):
                            return pid
                except OSError:
                    continue
            return None

        return self.until(find)


class Request(unittest.TestCase):
    @staticmethod
    def raw(request):
        try:
            return json.dumps(request, ensure_ascii=False).encode("utf-8")
        except UnicodeEncodeError:  # half a surrogate pair: only an escape can carry it
            return json.dumps(request).encode()

    def good(self, request):
        return cc.parse(self.raw(request))

    def bad(self, request, why):
        raw = request if isinstance(request, bytes) else self.raw(request)
        with self.assertRaises(cc.Bad) as caught:
            cc.parse(raw)
        self.assertEqual(caught.exception.why, why)

    def test_every_action_has_a_request_that_passes(self):
        for request in (
            body("answer", text="A안으로 갑니다"), body("choose_concept", concept=2), body("choose_concept", concept=1, text="메모"),
            body("approve_plan", text="승인"), body("approve_submit", text="승인", expected_request=TOKEN),
            body("skip", text="안 함"), body("launch"), body("stop"), body("gate", "all"), body("stop_all", "all"),
            body("resume_all", "all"), body("answer", text="x", by="dashboard:owner.name+tag@example.co.kr"),
            body("fetch_final", sha256="0123456789abcdef" * 4),
        ):
            self.assertEqual(self.good(request), request)

    def test_what_is_no_request_is_refused(self):
        self.bad(b"", "json")
        self.bad(b"{", "json")
        self.bad(b"\xff\xfe", "json")
        self.bad(b"[" * 100000, "size")
        self.bad(b"[" * 5000 + b"]" * 5000, "json")
        self.bad([body("launch")], "json")
        one = body("launch")
        self.bad(json.dumps(one).encode()[:-1] + b',"id":"c-2"}', "json")  # a key twice
        self.bad(dict(one, text="가" * 6000), "size")  # 18 kB of UTF-8
        self.bad(dict(one, extra=1), "fields")
        self.bad(dict(one, dry_run=True), "fields")

    def test_each_field_is_checked(self):
        for name, values in {
            "version": (2, "1", True, 1.0, None),
            "request_id": ("", "not-a-uuid", str(uuid.uuid1()), str(uuid.uuid4()).upper(), 7, None),
            "id": ("", "C-1", "c_1", "c 1", "../x", "c-1\n", "a" * 101, 5, None),
            "action": ("", "approve", "ANSWER", "delete", ["answer"], None),
            "by": ("", "root", "discord:", "discord:abc", "dashboard:owner", "dashboard:a@b", "slack:1", "discord:1 x", None),
        }.items():
            for value in values:
                self.bad(dict(body("launch"), **{name: value}), name)
        for action in ("gate", "stop_all", "resume_all"):
            self.bad(body(action, "c-1"), "id")
        for value in ("", "  \n", "가" * 4001, "a\x00b", "a\x1bb", "\ud800", 5, None, ["x"]):
            self.bad(dict(body("answer"), text=value), "text")
        self.bad(body("answer"), "text")
        self.bad(body("skip"), "text")
        self.bad(body("launch", text="a\x00b"), "text")
        self.good(body("answer", text="가" * 4000))
        self.good(body("answer", text="줄\n바꿈\t탭 \"따옴표\" $(id) `id` ; rm -rf / 😀"))
        for value in (0, 4, "1", 1.0, True, None):
            self.bad(body("choose_concept", concept=value), "concept")
        self.bad(body("choose_concept"), "concept")
        self.bad(body("answer", text="x", concept=1), "concept")
        for value in ("", "a b", "a/b", "x" * 129, 5, None):
            self.bad(body("approve_submit", text="x", expected_request=value), "expected_request")
        self.bad(body("approve_submit", text="x"), "expected_request")
        self.bad(body("approve_plan", text="x", expected_request=TOKEN), "expected_request")
        for value in ("", "a" * 63, "a" * 65, "A" * 64, "g" * 64, "a" * 64 + "\n", 5, None):
            self.bad(body("fetch_final", sha256=value), "sha256")
        self.bad(body("fetch_final"), "sha256")
        self.bad(body("launch", sha256="a" * 64), "sha256")

    def test_usage_is_the_fullest_five_hour_window(self):
        self.assertEqual(cc.usage_fraction(usage(0.69, 0.99)), 0.69)
        two = usage(0.2)
        two["reports"].append(usage(0.8)["reports"][0])
        self.assertEqual(cc.usage_fraction(two), 0.8)
        for nothing in ({}, [], {"reports": [{"limits": [{"window": {"id": "7d"}, "amount": {"usedFraction": 0.9}}]}]},
                        usage("0.1"), usage(True), usage(float("nan"))):
            self.assertIsNone(cc.usage_fraction(nothing))


class Front(Fixture):
    """The half that runs as contest-command: the check, the hand-over, the audit line."""

    def setUp(self):
        super().setUp()
        self.write("relay.py", RELAY)
        self.write("audit.log", "")
        cc.RELAY = [sys.executable, self.path("relay.py")]
        self.answer({"ok": True, "code": "ok", "message": "m", "state": "running", "detail": "answer_started"})

    def answer(self, fields):
        self.write("relay-answer", json.dumps(dict({"version": 1, "request_id": "REQUEST_ID"}, **fields)))

    def test_a_checked_request_goes_on_and_the_text_stays_out_of_the_log(self):
        request = body("answer", text="비밀스러운 답")
        response = cc.front(json.dumps(request).encode() + b"\n")
        self.assertEqual(response, {"version": 1, "request_id": request["request_id"], "ok": True, "code": "ok",
                                    "message": "m", "state": "running", "detail": "answer_started"})
        with open(self.path("relayed.json"), encoding="utf-8") as f:
            self.assertEqual(json.load(f), request)
        with open(self.path("audit.log"), encoding="utf-8") as f:
            log = f.read()
        self.assertNotIn("비밀", log)
        (line,) = [json.loads(row) for row in log.splitlines()]
        self.assertEqual({k: line[k] for k in ("request_id", "id", "action", "by", "ok", "code", "detail", "state")}, {
            "request_id": request["request_id"], "id": "c-1", "action": "answer", "by": "discord:1234567890",
            "ok": True, "code": "ok", "detail": "answer_started", "state": "running",
        })

    def test_a_bad_request_is_answered_here(self):
        response = cc.front(b'{"version":1,"request_id":"x"')
        self.assertEqual((response["ok"], response["code"], response["request_id"]), (False, "bad_request", None))
        request = body("answer", text="x", by="nobody")
        response = cc.front(json.dumps(request).encode())
        self.assertEqual((response["code"], response["request_id"]), ("bad_request", request["request_id"]))
        self.assertTrue(response["message"].endswith(": by"))
        self.assertFalse(os.path.exists(self.path("relayed.json")))
        codes = [(row["code"], row["detail"], row["by"]) for row in lines(self.path("audit.log"))]
        self.assertEqual(codes, [("bad_request", "bad_json", None), ("bad_request", "bad_by", None)])

    def test_an_answer_that_is_not_the_programs_is_an_error(self):
        request = body("launch")
        for wrong in ({"ok": True, "code": "fine", "message": "m", "state": None, "detail": "x"},
                      {"ok": "yes", "code": "ok", "message": "m", "state": None, "detail": "x"},
                      {"ok": True, "code": "ok", "message": "m", "state": "flying", "detail": "x"},
                      {"ok": True, "code": "ok", "message": "m", "state": None}):
            self.answer(wrong)
            self.assertEqual(cc.front(json.dumps(request).encode())["code"], "harness_error")
        self.write("relay-answer", json.dumps({"version": 1, "request_id": str(uuid.uuid4()), "ok": True, "code": "ok",
                                               "message": "m", "state": None, "detail": "x"}))
        self.assertEqual(cc.front(json.dumps(request).encode())["code"], "harness_error")
        cc.RELAY = ["/nonexistent/sudo"]
        self.assertEqual(cc.front(json.dumps(request).encode())["code"], "harness_error")

    def test_a_file_passes_only_with_the_answer_to_its_request(self):
        digest = "a" * 64
        file = {"name": "신청서.pdf", "sha256": digest, "size": 3, "pages": None, "content_base64": "JVBE"}
        fetched = {"ok": True, "code": "ok", "message": "m", "state": "awaiting_approval", "detail": "fetched"}
        self.answer(dict(fetched, file=file))
        request = body("fetch_final", sha256=digest)
        response = cc.front(json.dumps(request).encode())
        self.assertEqual((response["code"], response["file"]), ("ok", file))
        (line,) = lines(self.path("audit.log"))
        self.assertEqual((line["action"], line["file"], line["code"]), ("fetch_final", digest, "ok"))
        self.assertNotIn("JVBE", json.dumps(line))
        for wrong in (dict(file, sha256="b" * 64), dict(file, extra=1), dict(file, size="3"), dict(file, content_base64=None),
                      {k: v for k, v in file.items() if k != "pages"}, "JVBE"):
            self.answer(dict(fetched, file=wrong))
            self.assertEqual(cc.front(json.dumps(request).encode())["code"], "harness_error")
        self.answer(dict(fetched, file=file, ok=False, code="stale_request"))
        self.assertEqual(cc.front(json.dumps(request).encode())["code"], "harness_error")
        self.answer(dict(fetched, file=file))
        self.assertEqual(cc.front(json.dumps(body("stop")).encode())["code"], "harness_error")  # no file was asked for
        self.assertIsNone(lines(self.path("audit.log"))[-1]["file"])

    def test_without_the_audit_log_nothing_is_carried_out(self):
        os.remove(self.path("audit.log"))
        response = cc.front(json.dumps(body("launch")).encode())
        self.assertEqual((response["code"], response["detail"]), ("harness_error", "audit"))
        self.assertFalse(os.path.exists(self.path("relayed.json")))


class Actions(Fixture):
    """The half that runs as contest."""

    def expect(self, response, code, state="same", detail=None):
        self.assertEqual(response["code"], code, response)
        self.assertEqual(response["ok"], code == "ok")
        self.assertIn(response["message"], cc.MESSAGES.values())
        if state != "same":
            self.assertEqual(response["state"], state)
        if detail:
            self.assertEqual(response["detail"], detail)

    def replies(self, folder="Some-Contest"):
        return lines(self.path("contests", folder, ".private", "user-replies.jsonl"))

    def test_an_answer_reaches_the_folder_and_starts_a_run(self):
        self.entry("c-1", "running")
        text = "A안.\n\"따옴표\" $(touch pwned) `id`; ' -- --force\t끝"
        request = body("answer", text=text, by="dashboard:owner@example.com")
        self.expect(self.send(request), "ok", "running", "answer_started")
        (reply,) = self.replies()
        self.assertEqual(reply, {"request_id": request["request_id"], "at": reply["at"], "by": request["by"],
                                 "action": "answer", "text": text})
        datetime.fromisoformat(reply["at"])
        (run,) = self.until(self.runs)
        folder = self.path("contests", "Some-Contest")
        self.assertEqual(run["argv"][:-1], ["--cwd", folder, "-p", "@" + folder + "/.harness/launch-prompt.md"])
        self.assertEqual((run["cwd"], run["marks"]), (folder, {SESSION_ENV: "c-1"}))
        self.assertIn(request["request_id"], run["argv"][-1])
        self.assertIn("user-replies.jsonl", run["argv"][-1])
        # The owner's words are in the folder and nowhere on a command line.
        everything = json.dumps([run["argv"], [c["argv"] for c in self.calls()]], ensure_ascii=False)
        for piece in ("따옴표", "pwned", "--force"):
            self.assertNotIn(piece, everything)
        self.assertFalse(os.path.exists("pwned"))
        self.assertEqual(self.calls("config", "set") + self.calls("approve") + self.calls("transition"), [])
        self.assertEqual(os.stat(self.path("contests", "Some-Contest", ".private")).st_mode & 0o777, 0o700)

        # While that run lives, the next answer is only written down.
        self.expect(self.send(body("answer", text="하나 더")), "ok", "running", "answer_running")
        self.assertEqual([r["text"] for r in self.replies()], [text, "하나 더"])
        self.assertEqual(len(self.runs()), 1)

        # stop ends it, and the state stays; then nothing is running.
        (pid,) = self.sessions("c-1")
        self.expect(self.send(body("stop")), "ok", "running", "stopped")
        self.assertFalse(alive(pid))
        self.expect(self.send(body("stop")), "ok", "running", "not_running")
        self.assertEqual(self.load()["entries"][0]["state"], "running")

    def test_an_answer_needs_a_contest_with_a_session(self):
        self.entry("c-1", "hold", folder=None)
        self.entry("c-2", "routed", folder="Routed-Only")
        self.expect(self.send(body("answer", text="x")), "wrong_state", "hold", "no_session")
        self.expect(self.send(body("answer", "c-2", text="x")), "wrong_state", "routed")
        self.expect(self.send(body("answer", "c-9", text="x")), "unknown_id", None)
        self.expect(self.send(body("answer", "all", text="x")), "unknown_id", None)
        self.assertEqual(self.replies("Routed-Only") + self.runs(), [])

    def test_the_run_is_started_as_the_harness_would(self):
        self.harness["config"].update(model_by_level={"3": "anthropic/some-model:high"}, runner_args={"omp": ["--no-extra", "a b"]})
        self.entry("c-1", "awaiting_approval", level=3)
        self.entry("c-2", "plan_review", folder="With-Preset", level=3, session={"preset": "Research", "handle": None})
        self.write("contests/With-Preset/.harness/omp-preset.yml", "{}\n")
        os.remove(self.path("contests/With-Preset/.harness/launch-prompt.md"))
        self.expect(self.send(body("answer", text="x")), "ok", "awaiting_approval", "answer_started")
        self.expect(self.send(body("answer", "c-2", text="x")), "ok", "plan_review", "answer_started")
        one, two = self.until(lambda: len(self.runs()) == 2 and sorted(self.runs(), key=lambda r: r["marks"][SESSION_ENV]))
        self.assertEqual(one["argv"][3:7], ["--model", "anthropic/some-model:high", "--no-extra", "a b"])
        preset = self.path("contests/With-Preset/.harness/omp-preset.yml")
        self.assertEqual(two["argv"][3:7], ["--config", preset, "--no-extra", "a b"])
        self.assertEqual(len(two["argv"]), 8)  # no instructions to attach: the message alone

    def test_settings_the_program_cannot_put_on_a_command_line(self):
        self.entry("c-1", "running")
        good = self.harness["config"]
        for config in ({"runner": "claude"}, {"workspace": "tmux"}, {"runner_args": {"omp": ["ok", "line\nbreak"]}},
                       {"model_by_level": {"1": "a model"}}):
            self.harness["config"] = dict(good, **config)
            self.save()
            self.expect(self.send(body("answer", text="x")), "harness_error")
        self.assertEqual(self.runs(), [])

    def test_a_folder_that_is_not_a_contest_folder(self):
        outside = self.path("elsewhere")
        os.makedirs(outside)
        os.symlink(outside, self.path("contests", "Linked"))
        for ident, folder in (("c-1", outside), ("c-2", cc.HARNESS_HOME), ("c-3", self.path("contests", "a", "..", "b")),
                              ("c-4", self.path("contests", "Linked")), ("c-5", self.path("contests", "Missing")), ("c-6", None)):
            self.entry(ident, "running", folder=None)
            self.harness["entries"][-1]["folder"] = folder
        self.entry("c-7", "running", folder="Private-Linked")
        os.symlink(outside, self.path("contests", "Private-Linked", ".private"))
        self.save()
        for n in range(1, 8):
            self.expect(self.send(body("answer", f"c-{n}", text="x")), "harness_error")
        self.assertEqual(os.listdir(outside) + self.runs(), [])

    def test_a_concept_is_a_fixed_sentence(self):
        self.entry("c-1", "running")
        self.expect(self.send(body("choose_concept", concept=2, text="이유는 이렇다")), "ok", "running", "answer_started")
        (reply,) = self.replies()
        self.assertEqual((reply["action"], reply["text"], reply["concept"], reply["note"]),
                         ("choose_concept", "사용자가 콘셉트 2번을 골랐다", 2, "이유는 이렇다"))
        self.until(self.runs)

    def test_a_plan_is_approved_only_in_plan_review(self):
        self.entry("c-1", "plan_review")
        self.entry("c-2", "running", folder="Other")
        request = body("approve_plan", text="계획대로 진행해 주세요")
        self.expect(self.send(request), "ok", "running", "plan_started")
        (call,) = self.calls("approve")
        self.assertEqual(call["argv"], ["approve", "c-1", "--note-file", "/dev/stdin", "--by", "discord:1234567890"])
        self.assertTrue(call["note"].startswith("계획대로 진행해 주세요\n\n(contest-command: by discord:1234567890, request " + request["request_id"]))
        (reply,) = self.replies()
        self.assertEqual((reply["action"], reply["text"], reply["note"]), ("approve_plan", cc.PLAN_TEXT, "계획대로 진행해 주세요"))
        self.until(self.runs)
        self.expect(self.send(body("approve_plan", "c-2", text="x")), "wrong_state", "running")
        self.assertEqual(len(self.calls("approve")), 1)

    def submission(self, **status):
        self.entry("c-1", "awaiting_approval")
        self.harness["approval"]["c-1"] = dict({"request_token": TOKEN, "eligible": False, "submit_approval_valid": False,
                                                "reasons": ["delegation_not_granted"]}, **status)
        self.save()

    def test_a_submission_is_approved_for_the_token_the_owner_saw(self):
        self.submission()
        self.expect(self.send(body("approve_submit", text="제출 승인", expected_request="r3-s1-n4-g1-p1-f1-u1")), "stale_request", "awaiting_approval")
        self.assertEqual(self.calls("approve"), [])
        request = body("approve_submit", text="제출 승인", expected_request=TOKEN)
        self.expect(self.send(request), "ok", "awaiting_approval", "submit_started")
        (call,) = self.calls("approve")
        self.assertEqual(call["argv"], ["approve", "c-1", "--note-file", "/dev/stdin", "--by", "discord:1234567890"])
        self.assertIn("제출 승인", call["note"])
        self.assertTrue(self.load()["approval"]["c-1"]["submit_approval_valid"])
        self.assertEqual([(r["action"], r["text"], r["note"]) for r in self.replies()], [("approve_submit", cc.SUBMIT_TEXT, "제출 승인")])
        self.until(self.runs)

    def test_a_submission_that_may_not_be_approved(self):
        self.submission(reasons=["delegation_not_granted", "readiness_missing"])
        self.entry("c-2", "running", folder="Other")
        self.expect(self.send(body("approve_submit", text="x", expected_request=TOKEN)), "wrong_state", "awaiting_approval", "not_eligible")
        self.expect(self.send(body("approve_submit", "c-2", text="x", expected_request=TOKEN)), "wrong_state", "running")
        self.assertEqual(self.calls("approve") + self.calls("approval-status", "c-2") + self.replies(), [])
        self.harness["approval"]["c-1"] = {"request_token": TOKEN, "reasons": "none"}
        self.save()
        self.expect(self.send(body("approve_submit", text="x", expected_request=TOKEN)), "harness_error")

    def test_a_submission_that_changed_while_it_was_approved(self):
        self.submission()
        self.harness["token_moves"] = True
        self.save()
        self.expect(self.send(body("approve_submit", text="x", expected_request=TOKEN)), "stale_request", "awaiting_approval", "stale_after")
        self.assertEqual(self.replies() + self.runs(), [])

    def test_an_approval_stands_when_the_session_cannot_be_told(self):
        self.entry("c-1", "plan_review")
        self.harness["entries"][0]["folder"] = "/somewhere/else"
        self.save()
        self.expect(self.send(body("approve_plan", text="x")), "harness_error", "running", "folder")
        self.assertEqual(self.load()["entries"][0]["state"], "running")

    def final(self, name, data, folder="Some-Contest"):
        """DATA as a file of the contest folder, and its line for a readiness record."""
        path = self.path("contests", folder, name)
        os.makedirs(os.path.dirname(path), exist_ok=True)
        with open(path, "wb") as f:
            f.write(data)
        return {"path": name, "sha256": hashlib.sha256(data).hexdigest()}

    def test_a_final_file_leaves_by_its_hash_before_and_after_the_approval(self):
        self.submission()
        signed = b"%PDF-1.7\nsigned\n%%EOF\n"
        one = self.final(".private/approved/신청서.pdf", signed)
        two = self.final("submission/proposal.pdf", b"%PDF-1.7\nthe proposal\n")
        self.harness["approval"]["c-1"]["readiness"] = {"artifacts": [dict(one, source="forms/신청서.hwpx"), two]}
        self.save()
        request = body("fetch_final", sha256=one["sha256"])
        response = self.send(request)
        self.expect(response, "ok", "awaiting_approval", "fetched")
        self.assertEqual(response["file"], {"name": "신청서.pdf", "sha256": one["sha256"], "size": len(signed), "pages": 3,
                                            "content_base64": base64.b64encode(signed).decode()})
        # The file is not kept, and the same request does not get it again.
        with open(self.path("state", "results.json"), encoding="utf-8") as f:
            kept = f.read()
        self.assertNotIn(response["file"]["content_base64"], kept)
        again = self.send(request)
        self.assertEqual((again["ok"], again["code"], again["detail"], "file" in again), (False, "duplicate", "first_ok", False))
        # Approved: the same files, still.
        self.expect(self.send(body("approve_submit", text="승인", expected_request=TOKEN)), "ok", "awaiting_approval")
        response = self.send(body("fetch_final", sha256=two["sha256"]))
        self.expect(response, "ok", "awaiting_approval", "fetched")
        self.assertEqual((response["file"]["name"], base64.b64decode(response["file"]["content_base64"])), ("proposal.pdf", b"%PDF-1.7\nthe proposal\n"))
        # Fetching recorded nothing: the one approval is the owner's.
        self.assertEqual(len(self.calls("approve")), 1)

    def test_a_file_that_is_not_a_final_file_of_the_record_stays(self):
        self.submission()
        outside = self.path("elsewhere.pdf")
        with open(outside, "wb") as f:
            f.write(b"%PDF-1.7\nnot the contest's\n")
        with open(outside, "rb") as f:
            elsewhere = hashlib.sha256(f.read()).hexdigest()
        os.makedirs(self.path("contests", "Some-Contest", "submission"))
        os.symlink(outside, self.path("contests", "Some-Contest", "submission", "linked.pdf"))
        good = self.final("submission/a.pdf", b"%PDF-1.7\na\n")
        unlisted = self.final("submission/unlisted.pdf", b"%PDF-1.7\nunlisted\n")
        changed = self.final("submission/changed.pdf", b"%PDF-1.7\nas recorded\n")
        self.final("submission/changed.pdf", b"%PDF-1.7\nchanged since\n")
        text = self.final("submission/text.pdf", b"no PDF at all\n")
        video = self.final("submission/video.mp4", b"%PDF-1.7\nnamed as a video\n")
        large = self.final("submission/large.pdf", b"%PDF-1.7\n" + b"x" * 200)
        self.harness["approval"]["c-1"]["readiness"] = {"artifacts": [
            good, changed, text, video, large, {"path": "submission/missing.pdf", "sha256": "d" * 64},
            {"path": "submission/linked.pdf", "sha256": elsewhere}, {"path": "../../elsewhere.pdf", "sha256": "e" * 64},
        ]}
        self.entry("c-2", "running", folder="Other")
        self.harness["approval"]["c-2"] = {"request_token": TOKEN, "reasons": [], "readiness": {"artifacts": [self.final("a.pdf", b"%PDF-1.7\n", "Other")]}}
        self.save()
        cc.MAX_FILE = 100

        def fetch(digest, ident="c-1"):
            response = self.send(body("fetch_final", ident, sha256=digest))
            self.assertNotIn("file", response)
            return response

        self.expect(fetch(unlisted["sha256"]), "stale_request", "awaiting_approval", "stale_file")
        self.expect(fetch(video["sha256"]), "stale_request", "awaiting_approval", "stale_file")
        self.expect(fetch(changed["sha256"]), "stale_request", "awaiting_approval", "file_changed")
        self.expect(fetch(text["sha256"]), "stale_request", "awaiting_approval", "file_changed")
        self.expect(fetch("d" * 64), "stale_request", "awaiting_approval", "file_changed")
        self.expect(fetch(elsewhere), "stale_request", "awaiting_approval", "file_changed")
        self.expect(fetch("e" * 64), "stale_request", "awaiting_approval", "file_changed")
        self.expect(fetch(large["sha256"]), "wrong_state", "awaiting_approval", "file_too_large")
        self.expect(fetch(self.harness["approval"]["c-2"]["readiness"]["artifacts"][0]["sha256"], "c-2"), "wrong_state", "running", "not_awaiting")
        self.expect(fetch(good["sha256"], "c-9"), "unknown_id", None)
        self.assertEqual(self.send(body("fetch_final", sha256=good["sha256"]))["file"]["size"], 11)
        self.harness["approval"]["c-1"] = {"request_token": TOKEN, "reasons": ["readiness_missing"], "readiness": None}
        self.save()
        self.expect(fetch(good["sha256"]), "stale_request", "awaiting_approval", "stale_file")
        self.assertEqual(self.runs() + self.calls("approve") + self.replies(), [])

    def test_skip_before_work_started_only(self):
        for n, state in enumerate(("discovered", "gate_pass", "hold", "routed"), 1):
            self.entry(f"c-{n}", state, folder=None)
        for n, state in enumerate(("running", "plan_review", "awaiting_approval", "submitted", "rejected", "skipped"), 5):
            self.entry(f"c-{n}", state, folder=None)
        for n in range(1, 5):
            self.expect(self.send(body("skip", f"c-{n}", text=f"이유 {n}")), "ok", "skipped", "skipped")
        for n in range(5, 11):
            self.expect(self.send(body("skip", f"c-{n}", text="x")), "wrong_state")
        made = self.calls("transition")
        self.assertEqual([c["argv"] for c in made],
                         [["transition", f"c-{n}", "skipped", "--note-file", "/dev/stdin", "--by", "discord:1234567890"] for n in range(1, 5)])
        self.assertTrue(made[2]["note"].startswith("이유 3\n"))

    def test_launch_routes_first_when_it_must(self):
        self.entry("c-1", "gate_pass", folder=None)
        self.entry("c-2", "routed")
        self.expect(self.send(body("launch")), "ok", "running", "launched")
        self.expect(self.send(body("launch", "c-2")), "ok", "running", "launched")
        made = [c["argv"] for c in self.calls() if c["argv"][0] in ("route", "launch")]
        self.assertEqual(made, [["route", "c-1"], ["launch", "c-1"], ["launch", "c-2"]])

    def test_launch_refusals(self):
        self.entry("c-1", "routed")
        self.entry("c-2", "discovered", folder=None)
        self.entry("c-3", "routed", folder="Level-Four", level=4)
        self.expect(self.send(body("launch", "c-2")), "wrong_state", "discovered")
        self.write("usage.json", json.dumps(usage(0.70)))
        self.expect(self.send(body("launch")), "capacity", "routed", "usage")
        self.write("usage.json", "not json")
        self.expect(self.send(body("launch")), "harness_error", detail="usage_invalid")
        self.write("usage.json", json.dumps(usage(0.69)))
        self.harness["capacity"]["slots_by_level"]["4"] = 0
        self.harness["config"]["new_work_frozen"] = True
        self.save()
        self.expect(self.send(body("launch")), "wrong_state", "routed", "frozen")
        self.harness["config"]["new_work_frozen"] = False
        self.save()
        self.expect(self.send(body("launch", "c-3")), "capacity", "routed", "no_slot")
        self.assertEqual(self.calls("launch") + self.calls("route"), [])
        self.expect(self.send(body("launch")), "ok", "running")

    def test_launch_continues_a_contest_whose_run_ended(self):
        self.entry("c-1", "running")
        self.expect(self.send(body("launch", text="메모는 쓰이지 않는다")), "ok", "running", "continued")
        (run,) = self.until(self.runs)
        self.assertNotIn("request_id가", run["argv"][-1])
        self.assertEqual(self.replies() + self.calls("launch"), [])
        self.expect(self.send(body("launch")), "wrong_state", "running", "already_running")
        self.write("usage.json", json.dumps(usage(0.9)))
        self.expect(self.send(body("launch")), "capacity", "running")

    def test_stop_ends_the_session_the_harness_recorded_and_no_other_process(self):
        ns = {"__name__": "helper"}
        exec(compile(HELPER, "helper", "exec"), ns)
        ours, other = self.orphan("sleep", "60"), self.orphan("sleep", "60")
        self.entry("c-1", "running", session={"handle": f"pid:{ours}/{ns['lstart'](ours)}:/x/session.log"})
        self.entry("c-2", "awaiting_approval", folder="Other", session={"handle": f"pid:{other}/Mon_Jan_1_00.00.00_2001:/x/session.log"})
        self.entry("c-3", "skipped", folder=None, session={"handle": "pid:1/x:/x"})
        self.entry("c-4", "skipped", folder="Cleaned-Away")
        shutil.rmtree(self.path("contests", "Cleaned-Away"))
        self.expect(self.send(body("stop", "c-2")), "ok", "awaiting_approval", "not_running")  # a pid given out again
        self.expect(self.send(body("stop", "c-3")), "ok", "skipped", "not_running")
        self.expect(self.send(body("stop", "c-4")), "ok", "skipped", "not_running")
        self.assertTrue(alive(ours) and alive(other) and alive(1))
        self.expect(self.send(body("answer", text="x")), "ok", "running", "answer_running")  # and no second run next to it
        self.expect(self.send(body("stop")), "ok", "running", "stopped")
        self.assertFalse(alive(ours))
        self.assertTrue(alive(other))
        self.assertEqual(self.runs(), [])

    def test_a_gate_round_runs_on_its_own_and_only_one_at_a_time(self):
        now = datetime.now(timezone(timedelta(hours=9)))

        def due(days):
            return (now + timedelta(days=days)).strftime("%Y-%m-%dT%H:%M+09:00")

        for ident, state, deadline in (
            ("late-1", "discovered", due(30)), ("soon-1", "discovered", due(1)), ("past-1", "discovered", due(-1)),
            ("open-1", "discovered", None), ("mid-1", "discovered", due(5)), ("mid-2", "discovered", due(6)),
            ("held-1", "hold", due(0.5)), ("BAD id", "discovered", due(0.1)), ("far-1", "discovered", due(90)),
        ):
            self.entry(ident, state, folder=None, deadline=deadline)
        request = body("gate", "all")
        self.expect(self.send(request), "ok", None, "gate_started")
        (run,) = self.until(self.runs)
        home = cc.HARNESS_HOME
        self.assertEqual((run["argv"][:3], run["cwd"], run["marks"]), (["--cwd", home, "-p"], home, {ROUND_ENV: request["request_id"]}))
        self.assertIn("게이트한다: `soon-1`, `mid-1`, `mid-2`, `late-1`. 이", run["attached"][0])
        for other in ("past-1", "open-1", "held-1", "BAD id", "far-1", "{ids}"):
            self.assertNotIn(other, run["attached"][0])
        self.assertEqual([c["argv"] for c in self.calls() if c["argv"][0] in ("tick", "board")], [["tick", "--json"]])
        self.expect(self.send(body("gate", "all")), "wrong_state", None, "round_running")
        self.assertEqual(len(self.runs()), 1)

        # stop_all freezes first, then ends the round and every session.
        self.entry("c-1", "running")
        self.expect(self.send(body("answer", text="x")), "ok", "running", "answer_started")
        self.until(lambda: len(self.runs()) == 2)
        scheduled = self.orphan(self.path("bin", "ach"), "autorun")
        bystander = self.orphan("sleep", "60")
        self.expect(self.send(body("stop_all", "all")), "ok", None, "stopped_all")
        self.assertTrue(self.load()["config"]["new_work_frozen"])
        self.assertEqual(self.sessions(), [])
        self.assertFalse(alive(scheduled))
        self.assertTrue(alive(bystander))
        lock = os.open(cc.ROUND_LOCK, os.O_RDWR)
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)  # the round let go of it
        os.close(lock)
        (log,) = [n for n in os.listdir(os.path.join(home, "data", "logs")) if n.startswith("gate-")]

        # Frozen: no gate, no launch. resume_all thaws and starts nothing.
        self.expect(self.send(body("gate", "all")), "wrong_state", None, "frozen")
        self.expect(self.send(body("resume_all", "all")), "ok", None, "resumed_all")
        self.assertFalse(self.load()["config"]["new_work_frozen"])
        self.assertEqual([c["argv"] for c in self.calls("config", "set")],
                         [["config", "set", "new_work_frozen", "true"], ["config", "set", "new_work_frozen", "false"]])
        self.assertEqual(len(self.runs()), 2)
        self.write("usage.json", json.dumps(usage(0.71)))
        self.expect(self.send(body("gate", "all")), "capacity", None, "usage")

    def test_a_round_with_nothing_to_gate_only_collects(self):
        self.write("omp-sleep", "0")
        self.entry("old-1", "discovered", folder=None, deadline="2020-01-01T23:59+09:00")
        self.expect(self.send(body("gate", "all")), "ok", None, "gate_started")
        self.until(lambda: self.calls("board"))
        self.assertEqual([c["argv"][0] for c in self.calls()][-3:], ["tick", "list", "board"])
        self.assertEqual(self.runs(), [])

    def test_a_request_id_is_carried_out_once(self):
        self.entry("c-1", "running")
        request = body("answer", text="한 번만")
        first = self.send(request)
        self.expect(first, "ok", "running", "answer_started")
        again = self.send(request)
        self.assertEqual((again["ok"], again["code"], again["state"], again["detail"]), (True, "duplicate", "running", "first_ok"))
        self.assertEqual(again["message"], cc.MESSAGES["duplicate"] + first["message"])
        self.assertEqual(len(self.replies()), 1)
        # The same id for something else: neither carried out nor reported as done.
        other = self.send(dict(request, text="다른 말"))
        self.assertEqual((other["ok"], other["code"], other["detail"]), (False, "duplicate", "duplicate_other"))
        # A failure is kept too.
        failed = body("skip", text="x")
        self.expect(self.send(failed), "wrong_state", "running")
        again = self.send(failed)
        self.assertEqual((again["ok"], again["code"], again["detail"]), (False, "duplicate", "first_wrong_state"))
        self.assertEqual(len(self.replies()) + len(self.calls("transition")), 1)

    def test_a_request_that_was_cut_off_is_not_carried_out_again(self):
        self.entry("c-1", "running")
        self.harness["sleep"] = {"list": 30}
        self.save()
        cc.WORK_SECONDS = 5
        request = body("answer", text="x")
        started = time.monotonic()
        self.expect(self.send(request), "timeout", None)
        self.assertLess(time.monotonic() - started, 8)
        self.harness["sleep"] = {}
        self.save()
        again = self.send(request)
        self.assertEqual((again["ok"], again["code"], again["detail"]), (False, "duplicate", "first_timeout"))
        # And one that never got to write its result down.
        with open(self.path("state", "results.json")) as f:
            kept = json.load(f)
        kept["results"][-1]["response"] = None
        self.write("state/results.json", json.dumps(kept))
        again = self.send(request)
        self.assertEqual((again["ok"], again["code"], again["detail"]), (False, "duplicate", "duplicate_cut"))
        self.assertEqual(self.replies(), [])

    def test_one_at_a_time_with_the_export_too(self):
        self.entry("c-1", "running")
        request = body("answer", text="x")
        held = os.open(self.path("run", "contest-export.lock"), os.O_CREAT | os.O_RDWR, 0o600)  # as contest-export holds it
        fcntl.flock(held, fcntl.LOCK_EX)
        self.expect(self.send(request), "busy", None)
        self.assertEqual(self.calls() + self.replies(), [])
        os.close(held)
        self.expect(self.send(request), "ok", "running")  # busy was not kept as the request's result

    def test_only_the_last_results_are_kept(self):
        cc.KEPT_RESULTS = 3
        self.entry("c-1", "discovered", folder=None)
        sent = [body("stop") for _ in range(5)]
        for request in sent:
            self.expect(self.send(request), "ok", "discovered", "not_running")
        with open(self.path("state", "results.json")) as f:
            kept = json.load(f)["results"]
        self.assertEqual([row["request_id"] for row in kept], [r["request_id"] for r in sent[2:]])
        self.assertEqual(os.stat(self.path("state", "results.json")).st_mode & 0o777, 0o600)
        self.assertEqual(self.send(sent[4])["code"], "duplicate")
        self.assertEqual(self.send(sent[0])["code"], "ok")  # forgotten

    def test_a_harness_that_does_not_answer_as_expected(self):
        self.entry("c-1", "running")
        self.write("down", "")
        self.expect(self.send(body("answer", text="x")), "harness_error", None, "container")
        os.remove(self.path("down"))
        self.write("harness.json", "{")
        self.expect(self.send(body("answer", text="x")), "harness_error", None, "list_failed")
        self.write("harness.json", json.dumps(dict(self.harness, entries={"c-1": {}})))
        self.expect(self.send(body("answer", text="x")), "harness_error", None, "list_invalid")
        self.write("harness.json", json.dumps(dict(self.harness, entries=[{"id": "c-1", "state": "flying"}])))
        self.expect(self.send(body("answer", text="x")), "harness_error", None, "list_invalid")
        shutil.rmtree(self.path("state"))
        self.save()
        self.expect(self.send(body("answer", text="x")), "harness_error", None, "results")
        self.assertEqual(self.replies(), [])


class Helper(unittest.TestCase):
    def test_a_round_picks_the_nearest_deadlines_that_are_not_past(self):
        ns = {"__name__": "helper"}
        exec(compile(cc.HELPER, "helper", "exec"), ns)
        now = datetime(2026, 12, 5, 12, 0, tzinfo=timezone(timedelta(hours=9)))
        rows = [
            {"id": "c", "state": "discovered", "deadline": "2026-12-20T23:59+09:00"},
            {"id": "a", "state": "discovered", "deadline": "2026-12-05T12:01+09:00"},
            {"id": "gone", "state": "discovered", "deadline": "2026-12-05T11:59+09:00"},
            {"id": "utc", "state": "discovered", "deadline": "2026-12-05T02:59:00Z"},
            {"id": "b", "state": "discovered", "deadline": "2026-12-06"},
            {"id": "none", "state": "discovered", "deadline": None},
            {"id": "odd", "state": "discovered", "deadline": "soon"},
            {"id": "x", "state": "gate_pass", "deadline": "2026-12-05T12:01+09:00"},
            {"id": "Bad", "state": "discovered"}, {"id": 5, "state": "discovered"}, "text", None,
        ]
        self.assertEqual(ns["pick"](rows, 10, now), ["a", "b", "c", "none", "odd"])
        self.assertEqual(ns["pick"](rows, 2, now), ["a", "b"])
        self.assertEqual(ns["pick"]({"id": "a"}, 4, now), [])


if __name__ == "__main__":
    unittest.main()
