#!/usr/bin/env python3
"""Offline controls for the read-only simulator product qualification report."""
from contextlib import redirect_stdout
import io
import json
import plistlib
import sys
import unittest
from unittest.mock import patch
import zipfile

sys.dont_write_bytecode = True
import relay_products as qa

REV = "a" * 40
JS = "b" * 64
APP = "c" * 64
TESTS = "d" * 64


def zip_bytes(files):
    stream = io.BytesIO()
    with zipfile.ZipFile(stream, "w") as archive:
        for name, value in files.items():
            archive.writestr(zipfile.ZipInfo(name), value)
    return stream.getvalue()


def gate(i):
    repo = {"full_name": qa.REPO}
    return dict(id=i, run_attempt=1, path=".github/workflows/" + qa.GATE, event="workflow_dispatch",
                head_branch="main", repository=repo, head_repository=repo, status="completed",
                conclusion="success", display_title="Native iOS OTA " + REV,
                created_at="2026-12-29T11:00:00Z", updated_at="2026-12-29T11:03:59Z")


def evidence(run, change=lambda files: None):
    i = str(run["id"])
    base = "builds/relay/lse_" + i + "-archive"
    app = dict(bundleId="com.ziahamza.phoneapp", zipSha256=APP, boundJsBundleSha256=JS,
               digestMatch=True, jsBundleSha256Before=JS, jsBundleSha256After=JS)
    files = {
        "build": dict(state="succeeded", sdk="iphonesimulator", leaseId="lse_" + i,
                      uploadedTo=base + ".zip", testsUploadedTo=base + "-tests.zip",
                      bundleId=app["bundleId"], commit=REV, appJsBundleSha256=JS,
                      appZipSha256=APP, testsZipSha256=TESTS,
                      sourceIdentity=dict(revision=REV, authoredCommit=REV, checkoutCommit=REV),
                      caches=dict(ReleaseApp="hit", XCTestProducts="hit"),
                      timings=dict(productDownload=29, productRefresh=58, productJavaScript=59)),
        "proof": dict(state="passed", passed=True, allTests=True, onlyTesting=[], testRunId="t" + i, app=app,
                      tests=[dict(target="Phone", id="one", result="Passed")],
                      backend=dict(provider="owned", hostId="mac"), device=dict(udid=i),
                      testsZipSha256=TESTS),
        "test-selection": dict(allTests=True),
        "lease": dict(lease="lse_" + i, project="relay", host="mac", udid=i),
        "source": dict(sourceSha=REV, builtSnapshot=REV),
        "root": i,
    }
    change(files)
    info = plistlib.dumps(dict(rootId=dict(hash=files.pop("root"))))
    parts = {k + ".json": json.dumps(v) for k, v in files.items()}
    parts["result.xcresult.zip"] = zip_bytes({"result.xcresult/Info.plist": info,
                                             "result.xcresult/database.sqlite3": i})
    return zip_bytes(parts)


class RelayProducts(unittest.TestCase):
    def count(self, runs, change=lambda files: None):
        def load(run):
            return qa.archive(evidence(run, change))

        with redirect_stdout(io.StringIO()), patch.object(qa, "SUITE", qa.sha(b'[["Phone","one"]]')):
            return qa.streak(runs, load)

    def test_ten_fresh_gates_and_no_counting_past_a_failure(self):
        runs = [gate(i) for i in range(10)]
        self.assertEqual(self.count(runs), 10)
        for override in [dict(conclusion="failure"), dict(conclusion="cancelled"),
                         dict(head_branch="topic"), dict(updated_at="2026-12-29T11:04:00Z")]:
            self.assertEqual(self.count(runs[:2] + [dict(runs[2], **override)] + runs[3:]), 2)
        runs[3]["run_attempt"] = 2
        self.assertEqual(self.count(runs), 4)

    def test_strict_boundaries_and_retained_proof(self):
        for change in [
            lambda f: f["build"]["caches"].update(ReleaseApp="miss"),
            lambda f: f["build"]["caches"].update(XCTestProducts="failed"),
            lambda f: f["build"]["timings"].update(productDownload=30),
            lambda f: f["build"]["timings"].update(productJavaScript=60),
            lambda f: f["build"]["timings"].update(productRefresh=60),
            lambda f: f["build"]["timings"].update(productRefresh=float("nan")),
            lambda f: f["build"]["timings"].pop("productJavaScript"),
            lambda f: f["proof"]["app"].update(jsBundleSha256After=APP),
            lambda f: f["proof"].update(testsZipSha256=APP),
            lambda f: f["proof"].update(tests=[]),
            lambda f: f["proof"].update(onlyTesting=["Phone/one"]),
            lambda f: f["proof"]["tests"][0].update(result="Skipped"),
            lambda f: f["proof"]["backend"].update(provider="rented"),
            lambda f: f["lease"].update(host="another"),
            lambda f: f["source"].update(sourceSha="e" * 40),
        ]:
            with self.subTest(line=change.__code__.co_firstlineno):
                self.assertEqual(self.count([gate(1)], change), 0)

    def test_duplicate_evidence(self):
        runs = [gate(2), gate(1)]
        self.assertEqual(self.count(runs, lambda f: f.update(root="same")), 1)
        self.assertEqual(self.count(runs, lambda f: f["proof"].update(testRunId="same")), 1)

    def test_download_checks_digest_before_reading(self):
        item = dict(name="native-ios-proof-ota-2-1", workflow_run=dict(id=2), expired=False,
                    id=42, size_in_bytes=3, digest="sha256:" + JS)
        with patch.object(qa, "api", side_effect=[json.dumps(dict(total_count=1, artifacts=[item])), b"bad"]):
            with self.assertRaisesRegex(qa.StreakEnded, "digest mismatch"):
                qa.load_proof(gate(2))


if __name__ == "__main__":
    unittest.main()
