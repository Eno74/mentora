#!/usr/bin/env python3
"""Tests of contest-export's document: what it copies, cleans, refuses and leaves out.

    python3 deploy/podman/contest-harness/test-export.py
"""

import hashlib
import importlib.machinery
import importlib.util
import json
import os
import subprocess
import sys
import tempfile
import unittest
from datetime import datetime, timedelta, timezone

sys.dont_write_bytecode = True  # no __pycache__ next to the program
_path = os.path.join(os.path.dirname(os.path.abspath(__file__)), "contest-export")
_loader = importlib.machinery.SourceFileLoader("contest_export", _path)
ce = importlib.util.module_from_spec(importlib.util.spec_from_loader("contest_export", _loader))
_loader.exec_module(ce)

NOW = datetime(2026, 12, 4, 18, 0, tzinfo=timezone(timedelta(hours=9)))
KEYS = {
    "id", "title", "organizer", "url", "deadline", "state", "type", "level", "priority",
    "questions", "reasons", "latest_score", "updated_at",
}


def raw(ident="wevity-1", state="discovered", **more):
    item = {
        "id": ident, "title": "공모전", "organizer": "주최", "url": "https://example.com/a",
        "deadline": "2026-12-31T23:59+09:00", "discovered_at": "2026-12-01T10:00+09:00", "state": state,
        "type": None, "level": None, "priority": 0, "gate": None, "scores": [],
        "history": [{"at": "2026-12-02T10:00+09:00", "from": None, "to": state, "by": "x", "note": "secret note"}],
        "folder": "/data/contests/X", "repo": "org/X", "session": {"handle": "pid:1"}, "submissions": [{"receipt": "R-1"}],
    }
    item.update(more)
    return item


def doc(listing, board=""):
    return json.loads(ce.build(listing, board, NOW))


TOKEN = "r3-s2-n4-g1-p1-f1-u1"


class Document(unittest.TestCase):
    def test_only_the_contract_fields_leave(self):
        d = doc([raw(extra_field="x", approvals=[{"note": "private"}])])
        self.assertEqual(set(d), {"version", "generated_at", "counts", "entries", "attention"})
        self.assertEqual(set(d["entries"][0]), KEYS)
        self.assertEqual(d["generated_at"], "2026-12-04T18:00:00+09:00")
        self.assertNotIn("secret note", json.dumps(d, ensure_ascii=False))
        self.assertNotIn("R-1", json.dumps(d))

    def test_times_get_seconds_and_bad_times_are_null(self):
        e = doc([raw(deadline="2026-11-02T24:00+09:00")])["entries"][0]
        self.assertEqual(e["deadline"], "2026-11-02T23:59:00+09:00")
        self.assertEqual(e["updated_at"], "2026-12-02T10:00:00+09:00")
        for bad in ("2026-13-40T10:00+09:00", "soon", "2026-12-31", 5, None):
            self.assertIsNone(doc([raw(deadline=bad)])["entries"][0]["deadline"])
        self.assertEqual(doc([raw(history=[])])["entries"][0]["updated_at"], "2026-12-01T10:00:00+09:00")

    def test_strings_are_cleaned_and_cut(self):
        e = doc([raw(title="a\x00b\u202ec\nd\ud800" + "가" * 400, organizer=["x"])])["entries"][0]
        self.assertTrue(e["title"].startswith("abc d가"))
        self.assertEqual(len(e["title"]), 300)
        self.assertEqual(e["organizer"], "")

    def test_only_whole_http_addresses(self):
        for bad in ("javascript:alert(1)", "https://example.com/" + "a" * 300, "https://a b", "https://a\nb", 3):
            self.assertEqual(doc([raw(url=bad)])["entries"][0]["url"], "")

    def test_entries_with_a_bad_id_or_state_are_dropped(self):
        d = doc([raw("Bad_ID"), raw("ok-1", "nonsense"), raw("../x"), raw(7), "text", raw("ok-2", "hold")])
        self.assertEqual([e["id"] for e in d["entries"]], ["ok-2"])
        self.assertEqual(d["counts"]["hold"], 1)
        self.assertEqual(sum(d["counts"].values()), 1)
        self.assertEqual(set(d["counts"]), set(ce.STATES))

    def test_gate_and_score_fields(self):
        gate = {"questions": ["q1", "q2", "q3", "q4"], "reasons": ["r"] * 9 + [3], "eligibility": {"age": 1}}
        scores = [{"stage": "plan", "total": 1, "target": 2, "verdict": "x"},
                  {"stage": "final", "total": 88.5, "target": 90, "verdict": "ready", "note": "private", "file": "/p"}]
        e = doc([raw(state="hold", gate=gate, scores=scores, level=3, type="idea", priority=70)])["entries"][0]
        self.assertEqual(e["questions"], ["q1", "q2", "q3"])
        self.assertEqual(e["reasons"], ["r"] * 5)
        self.assertEqual(e["latest_score"], {"stage": "final", "total": 88.5, "target": 90, "verdict": "ready"})
        self.assertEqual((e["level"], e["type"], e["priority"]), (3, "idea", 70))
        e = doc([raw(state="gate_pass", gate=gate, level=9, priority=True, scores=[{"stage": "final", "total": "9"}])])["entries"][0]
        self.assertEqual(e["questions"], [])
        self.assertEqual((e["level"], e["priority"], e["latest_score"]), (None, None, None))
        self.assertIsNone(doc([raw(priority=10**400)])["entries"][0]["priority"])

    def test_attention_rows_come_from_the_first_table_only(self):
        board = "\n".join([
            "# 공모전 보드", "",
            "## 사용자 확인 필요 (3)", "",
            "| id | 상태 | 이유 | 다음 조치 | 기한 |", "|---|---|---|---|---|",
            "| `ok-1` | awaiting_approval | readiness_missing, runtime:missing | user_submit_approval | - |",
            "| `ok-2` | running | - | user_input | 2026-12-05T10:00+09:00 |",
            "| `unknown-9` | running | - | user_input | - |",
            "| `ok-1` | running | <script>alert(1)</script> | user_input | - |",
            "", "## 진행 중 (1)", "",
            "| `ok-2` | running | later_table | user_input | - |",
        ])
        d = doc([raw("ok-1", "awaiting_approval"), raw("ok-2", "running")], board)
        self.assertEqual(d["attention"], [
            {"id": "ok-1", "code": "readiness_missing, runtime:missing", "next": "user_submit_approval"},
            {"id": "ok-2", "code": "none", "next": "user_input"},
        ])

    def test_the_cap_drops_old_quiet_entries_first(self):
        big = "가" * 300
        old = [{"at": "2026-10-01T10:00+09:00"}]
        listing = [raw(f"old-{i}", "discovered", title=big, organizer=big, history=old) for i in range(600)]
        listing += [raw(f"new-{i}", "discovered", title=big, organizer=big) for i in range(300)]
        listing += [raw("hold-1", "hold", history=old), raw("run-1", "running", history=old)]
        out = ce.build(listing, "", NOW)
        self.assertLessEqual(len(out), ce.MAX_OUTPUT)
        d = json.loads(out)
        ids = {e["id"] for e in d["entries"]}
        self.assertEqual(d["counts"]["discovered"], 900)
        self.assertTrue({"hold-1", "run-1"} <= ids)
        self.assertEqual(sum(i.startswith("new-") for i in ids), 300)
        self.assertLess(sum(i.startswith("old-") for i in ids), 600)
        # Still too many after the old ones: the newest stay.
        out = ce.build([raw(f"new-{i:04}", title=big, organizer=big, reasons=1,
                            history=[{"at": f"2026-12-01T{i // 60:02}:{i % 60:02}+09:00"}]) for i in range(1200)], "", NOW)
        self.assertLessEqual(len(out), ce.MAX_OUTPUT)
        ids = [e["id"] for e in json.loads(out)["entries"]]
        self.assertIn("new-1199", ids)
        self.assertNotIn("new-0000", ids)

    def test_a_listing_that_is_no_list_fails(self):
        with self.assertRaises(ce.Failure) as caught:
            ce.build({"contests": {}}, "", NOW)
        self.assertEqual(caught.exception.code, "list_invalid")

    def test_an_entry_that_waits_for_approval_carries_its_token(self):
        listing = [raw("ok-1", "awaiting_approval"), raw("ok-2", "awaiting_approval"), raw("ok-3", "running")]
        d = json.loads(ce.build(listing, "", NOW, {"ok-1": (TOKEN, True), "ok-3": (TOKEN, True)}))
        one, two, three = d["entries"]
        self.assertEqual(set(one), KEYS | {"request_token", "approval_eligible"})
        self.assertEqual((one["request_token"], one["approval_eligible"]), (TOKEN, True))
        self.assertEqual((two["request_token"], two["approval_eligible"]), ("", False))
        self.assertEqual(set(three), KEYS)

    def test_what_approval_status_says(self):
        # "eligible" there is about a delegated approval; the owner's own is not held up by a missing delegation.
        self.assertEqual(ce.approval({"request_token": TOKEN, "eligible": False, "reasons": ["delegation_not_granted"]}), (TOKEN, True))
        self.assertEqual(ce.approval({"request_token": TOKEN, "eligible": True, "reasons": []}), (TOKEN, True))
        self.assertEqual(ce.approval({"request_token": TOKEN, "eligible": True, "reasons": ["delegation_not_granted", "readiness_missing"]}), (TOKEN, False))
        for reasons in ("none", None, [1], [["x"]]):
            self.assertEqual(ce.approval({"request_token": TOKEN, "eligible": True, "reasons": reasons}), (TOKEN, False))
        for status in (None, [], {"reasons": []}, {"request_token": None, "reasons": []}, {"request_token": "a b", "reasons": []},
                       {"request_token": "<script>", "reasons": []}, {"request_token": "x" * 129, "reasons": []}):
            self.assertEqual(ce.approval(status), ("", False))

    def test_only_waiting_entries_are_asked_and_a_timeout_ends_the_asking(self):
        asked = []

        def harness(argv, deadline, env, step, limit):
            asked.append(argv)
            if argv[2] == "slow-1":
                raise ce.Failure("timeout")
            if argv[2] == "odd-1":
                raise ce.Failure("approval_failed")
            return b"not json" if argv[2] == "odd-2" else json.dumps({"request_token": TOKEN, "reasons": []}).encode()

        listing = [raw("run-1", "running"), raw("ok-1", "awaiting_approval"), raw("odd-1", "awaiting_approval"),
                   raw("odd-2", "awaiting_approval"), raw("Bad_ID", "awaiting_approval"), "text", raw("ok-2", "awaiting_approval"),
                   raw("slow-1", "awaiting_approval"), raw("ok-3", "awaiting_approval")]
        saved, ce.harness = ce.harness, harness
        try:
            found = ce.approvals(listing, 0, {})
            self.assertEqual(ce.approvals({"contests": {}}, 0, {}), {})
        finally:
            ce.harness = saved
        self.assertEqual(found, {"ok-1": (TOKEN, True), "ok-2": (TOKEN, True)})
        self.assertEqual(asked, [["ach", "approval-status", i, "--json"] for i in ("ok-1", "odd-1", "odd-2", "ok-2", "slow-1")])


class Host(unittest.TestCase):
    """The VM's own figures: read from files and podman, each part None when it cannot be read."""

    def setUp(self):
        self.dir = tempfile.TemporaryDirectory()
        self.addCleanup(self.dir.cleanup)

    def file(self, name, content):
        path = os.path.join(self.dir.name, name)
        with open(path, "w", encoding="utf-8") as f:
            f.write(content)
        return path

    def podman(self, out, status=0):
        """A stand-in podman that prints OUT and exits with STATUS."""
        path = self.file("podman", f"#!/bin/sh\ncat <<'EOF'\n{out}\nEOF\nexit {status}\n")
        os.chmod(path, 0o755)
        return path

    def test_the_host_part_rides_on_the_document(self):
        host = {"uptime": 1.5, "cpu": None, "memory": None, "disk": None, "container": None}
        d = json.loads(ce.build([raw()], "", NOW, None, host))
        self.assertEqual(list(d)[-1], "host")
        self.assertEqual(d["host"], host)

    def test_proc_files(self):
        stat = "cpu  10 2 3 100 5 0 1 0 0 0\ncpu0 5 1 1 50 2 0 1 0 0 0\ncpu1 5 1 2 50 3 0 0 0 0 0\nintr 1 2\n"
        got = ce.cpu(self.file("stat", stat))
        self.assertEqual((got["cores"], got["total"], got["idle"]), (2, 121, 105))
        self.assertEqual(len(got["load"]), 3)
        for bad in ("", "intr 1\n", "cpu  1 2 x 4 5\ncpu0 1 2 3 4 5\n", "cpu  1 2 3 4 5\n"):
            self.assertIsNone(ce.cpu(self.file("stat", bad)), bad)
        meminfo = "MemTotal:       6000 kB\nMemFree:  10 kB\nMemAvailable:   5000 kB\nSwapTotal: 0 kB\nSwapFree: 0 kB\n"
        self.assertEqual(ce.memory(self.file("meminfo", meminfo)),
                         {"total": 6000 * 1024, "available": 5000 * 1024, "swap_total": 0, "swap_free": 0})
        self.assertIsNone(ce.memory(self.file("meminfo", "MemTotal: 6000 kB\n")))
        self.assertEqual(ce.uptime(self.file("uptime", "3600.57 100.00\n")), 3600.6)
        self.assertIsNone(ce.uptime(self.file("uptime", "nan 1\n")))
        self.assertIsNone(ce.uptime(os.path.join(self.dir.name, "missing")))

    def test_root_disk(self):
        d = ce.disk("/")
        self.assertTrue(0 <= d["available"] <= d["free"] <= d["total"], d)
        self.assertIsNone(ce.disk(os.path.join(self.dir.name, "missing")))

    def test_the_container_as_podman_lists_it(self):
        listed = [
            {"Names": ["other"], "State": "running", "Status": "Up", "StartedAt": 5},
            {"Names": ["contest-harness"], "State": "running", "Status": "Up 3 hours (healthy)", "StartedAt": 1796400000,
             "Labels": {"secret": "x"}, "Command": ["ach", "--token", "x"]},
        ]
        self.assertEqual(ce.container({}, self.podman(json.dumps(listed))),
                         {"state": "running", "health": "healthy", "started_at": 1796400000})
        odd = [{"Names": ["contest-harness"], "State": "Running!", "Status": "Exited (1) (unhealthy)", "StartedAt": -1}]
        self.assertEqual(ce.container({}, self.podman(json.dumps(odd))), {"state": "unknown", "health": "unhealthy", "started_at": None})
        self.assertEqual(ce.container({}, self.podman("[]")), {"state": "not-found", "health": "", "started_at": None})
        self.assertIsNone(ce.container({}, self.podman("[]", 125)))
        self.assertIsNone(ce.container({}, self.podman("not json")))
        self.assertIsNone(ce.container({}, self.podman('{"Names": []}')))
        self.assertIsNone(ce.container({}, os.path.join(self.dir.name, "missing")))


RID = "b1edc9f2-bf05-4461-8550-acadd12e89fc"


class Replies(unittest.TestCase):
    """The last reply of a contest's session: what READER finds, how it is cleaned, and where it goes."""

    def setUp(self):
        self.dir = tempfile.TemporaryDirectory()
        self.addCleanup(self.dir.cleanup)
        self.root = os.path.join(self.dir.name, "contests")
        os.mkdir(self.root)

    def folder(self, name, log=None, replies=None):
        for sub in (".harness", ".private"):
            os.makedirs(os.path.join(self.root, name, sub), exist_ok=True)
        if log is not None:
            with open(os.path.join(self.root, name, ".harness", "session.log"), "wb") as f:
                f.write(log)
        if replies is not None:
            with open(os.path.join(self.root, name, ".private", "user-replies.jsonl"), "wb") as f:
                f.write(replies)

    def read(self, wanted):
        done = subprocess.run([sys.executable, "-I", "-c", ce.READER, self.root, json.dumps(wanted)],
                              stdout=subprocess.PIPE, check=True, timeout=30)
        return json.loads(done.stdout)

    def test_reader_takes_the_last_run(self):
        log = "Working...\n첫 답\nWorking...\n둘째 답\n\n| 표 |\nError: x\n".encode() + b"\xff\n"
        self.folder("A", log, ('{"request_id":"x"}\n{"request_id":"%s","text":"secret"}\n\n' % RID).encode())
        self.folder("B", b"Working...\nold\nWorking...\n")  # a run that goes on
        self.folder("C", b"no marker at all\n")
        self.folder("D")  # no log
        os.symlink(self.dir.name, os.path.join(self.root, "E"))
        os.mkdir(os.path.join(self.dir.name, ".harness"))
        with open(os.path.join(self.dir.name, ".harness", "session.log"), "wb") as f:
            f.write(b"Working...\noutside\n")
        got = self.read([["a-1", "A"], ["b-1", "B"], ["c-1", "C"], ["d-1", "D"], ["e-1", "E"], ["f-1", "../contests/A"]])
        self.assertEqual(set(got), {"a-1", "b-1", "c-1"})
        self.assertEqual(got["a-1"]["text"], "둘째 답\n\n| 표 |\nError: x\n\ufffd\n")
        self.assertEqual(got["a-1"]["offset"], len("Working...\n첫 답\nWorking...\n".encode()))
        self.assertEqual(got["a-1"]["answered"], RID)
        self.assertEqual((got["b-1"]["text"], got["b-1"]["answered"]), ("", None))
        self.assertEqual((got["c-1"]["text"], got["c-1"]["offset"]), ("no marker at all\n", 0))

    def test_reader_searches_the_end_of_a_long_log(self):
        self.folder("A", b"Working...\n" + b"x" * (2 << 20) + b"\nWorking...\nlast\n")
        self.folder("B", b"Working...\n" + b"y" * (2 << 20) + b"\nline\n")
        got = self.read([["a-1", "A"], ["b-1", "B"]])
        self.assertEqual(got["a-1"]["text"], "last\n")
        self.assertEqual(got["b-1"]["text"], "line\n")  # from a line's start within the span

    def test_text_is_cleaned(self):
        self.assertEqual(ce.reply_text("\n\n\x1b[31mred\x1b[0m a\x00b\u202ec\r\n\tx \u2028y\ud800\ue000\n\n"), "red abc\n\tx\ny")
        self.assertEqual(ce.reply_text("@everyone <https://x> **b**"), "@everyone <https://x> **b**")  # escaping is the dashboard's
        for nothing in (None, 3, "", "\n \n\x07"):
            self.assertEqual(ce.reply_text(nothing), "")

    def test_a_long_text_is_cut_at_a_line_end(self):
        line = "가" * 99 + "\n"
        cut = ce.reply_text(line * 100)
        self.assertLessEqual(len(cut), ce.MAX_REPLY)
        self.assertTrue(cut.endswith("가\n" + ce.MORE))
        self.assertEqual(cut[: -len(ce.MORE) - 1], (line * 34).rstrip())
        one = ce.reply_text("x" * 5000)  # no line end to cut at
        self.assertEqual(len(one), ce.MAX_REPLY)
        self.assertTrue(one.endswith("x\n" + ce.MORE))
        self.assertEqual(ce.reply_text("x" * ce.MAX_REPLY), "x" * ce.MAX_REPLY)

    def test_last_reply(self):
        found = {"text": "답\n", "offset": 11, "mtime": 1796400000.5, "answered": RID}
        reply = ce.last_reply("a-1", found)
        self.assertEqual(set(reply), {"run_id", "at", "text", "answered_request_id"})
        self.assertEqual(reply["run_id"], hashlib.sha256("a-1\n11\n답\n".encode()).hexdigest())
        self.assertEqual(datetime.fromisoformat(reply["at"]).timestamp(), 1796400000)
        self.assertEqual((reply["text"], reply["answered_request_id"]), ("답", RID))
        self.assertEqual(ce.last_reply("a-1", dict(found))["run_id"], reply["run_id"])
        self.assertNotEqual(ce.last_reply("a-1", dict(found, offset=12))["run_id"], reply["run_id"])
        self.assertNotEqual(ce.last_reply("b-1", found)["run_id"], reply["run_id"])
        for answered in (None, "x", RID.upper(), 5):
            self.assertNotIn("answered_request_id", ce.last_reply("a-1", dict(found, answered=answered)))
        for bad in (None, [], dict(found, text=""), dict(found, text=" \n"), dict(found, text=3), dict(found, offset=-1),
                    dict(found, offset=1.5), dict(found, offset=True), dict(found, mtime="1"), dict(found, mtime=float("nan")),
                    dict(found, mtime=0)):
            self.assertIsNone(ce.last_reply("a-1", bad), bad)

    def test_replies_asks_once_for_entries_with_a_session(self):
        asked = []
        answer = {"run-1": {"text": "hi", "offset": 0, "mtime": 1796400000}, "hold-1": {"text": ""}, "other": {"text": "x", "offset": 0, "mtime": 1}}

        def harness(argv, deadline, env, step, limit):
            asked.append(argv)
            return json.dumps(answer).encode()

        listing = [raw("run-1", "running", folder="/data/contests/R"), raw("hold-1", "hold", folder="/data/contests/H"),
                   raw("new-1", "discovered", folder="/data/contests/N"), raw("odd-1", "running", folder="/data/contests/../x"),
                   raw("home-1", "running", folder=ce.HARNESS_HOME), raw("Bad_ID", "running"), "text"]
        saved, ce.harness = ce.harness, harness
        try:
            found = ce.replies(listing, ce.time.monotonic() + 60, {})
            self.assertEqual(ce.replies([raw("new-1")], 0, {}), {})
        finally:
            ce.harness = saved
        self.assertEqual(list(found), ["run-1"])
        self.assertEqual(len(asked), 1)
        self.assertEqual(asked[0][:4], ["python3", "-I", "-c", ce.READER])
        self.assertEqual(json.loads(asked[0][5]), [["run-1", "R"], ["hold-1", "H"]])

    def test_a_failing_reader_leaves_no_replies(self):
        for result in (ce.Failure("timeout"), b"not json", b"[1]"):
            def harness(argv, deadline, env, step, limit, result=result):
                if isinstance(result, Exception):
                    raise result
                return result

            saved, ce.harness = ce.harness, harness
            try:
                self.assertEqual(ce.replies([raw("run-1", "running")], ce.time.monotonic() + 60, {}), {})
            finally:
                ce.harness = saved

    def test_entries_carry_their_reply(self):
        reply = {"run_id": "0" * 64, "at": "2026-12-04T17:00:00+09:00", "text": "답"}
        listing = [raw("run-1", "running"), raw("new-1", "discovered"), raw("hold-1", "hold")]
        d = json.loads(ce.build(listing, "", NOW, None, None, {"run-1": reply, "new-1": reply}))
        one, two, three = d["entries"]
        self.assertEqual(one["last_reply"], reply)
        self.assertEqual(set(two), KEYS)
        self.assertEqual(set(three), KEYS)

    def test_the_cap_drops_old_replies_before_entries(self):
        big = "가" * 300
        listing = [raw(f"run-{i:03}", "running", title=big, organizer=big) for i in range(300)]
        said = {f"run-{i:03}": {"run_id": "0" * 64, "at": f"2026-12-04T{i // 60:02}:{i % 60:02}:00+09:00", "text": "답" * 3500}
                for i in range(300)}
        out = ce.build(listing, "", NOW, None, None, said)
        self.assertLessEqual(len(out), ce.MAX_OUTPUT)
        entries = json.loads(out)["entries"]
        self.assertEqual(len(entries), 300)
        kept = [e["id"] for e in entries if "last_reply" in e]
        self.assertTrue(0 < len(kept) < 300)
        self.assertIn("run-299", kept)
        self.assertNotIn("run-000", kept)
        self.assertEqual(len(said), 300)  # what it was given stays as it was
        self.assertTrue(all("text" in r for r in said.values()))


if __name__ == "__main__":
    unittest.main()
