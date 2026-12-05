#!/usr/bin/env python3
"""Tests of contest-export's document: what it copies, cleans, refuses and leaves out.

    python3 deploy/podman/contest-harness/test-export.py
"""

import importlib.machinery
import importlib.util
import json
import os
import sys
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


if __name__ == "__main__":
    unittest.main()
