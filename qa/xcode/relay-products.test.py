#!/usr/bin/env python3
"""Offline controls for the read-only simulator product qualification report."""
from contextlib import redirect_stdout
import io
import json
import plistlib
import subprocess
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
    def test_require_the_read_only_jobs_of_the_attempt_that_produced_the_proof(self):
        run = dict(gate(3), run_attempt=2, head_sha="e" * 40, display_title="Native iOS benchmark " + REV)
        common = dict(status="completed", run_id=3, run_attempt=2, head_sha=run["head_sha"])
        admission = dict(name="Verify the checked main source and OTA eligibility", conclusion="success")
        steps = [admission, dict(name="Queue an Xcode Cloud Mac for up to four minutes", conclusion="skipped")]
        steps.extend(dict(name=name, conclusion="success") for name in (
            "Lease an owned LayerFleet Mac for the OTA native tests",
            "Run PhoneLink smoke and PhoneCalls tests bound to the app JavaScript",
            "Release this job's lease", "Retain native proof and original xcresult"))
        build = dict(common, name="xcr native iOS OTA", conclusion="success", steps=steps)
        recheck = dict(common, name="Recheck the pinned replay and existing acceptance after testing",
                       conclusion="success", steps=[admission])
        report = dict(common, name="Record the successful xcr result on the tested SHA", conclusion="skipped")

        def verify(first=build, last=report, middle=recheck):
            payload = dict(total_count=3, jobs=[first, middle, last])
            with patch.object(qa, "api", return_value=json.dumps(payload)) as request:
                qa.verify_replay_jobs(run)
                request.assert_called_once_with("runs/3/attempts/2/jobs?per_page=100")

        verify()
        for change in (dict(run_attempt=1), dict(head_sha=REV), dict(run_id=2),
                       dict(steps=steps[:-2]), dict(steps=steps + [steps[-1]]),
                       dict(steps=[admission, dict(steps[1], conclusion="success"), *steps[2:]])):
            with self.assertRaises(qa.StreakEnded):
                verify(dict(build, **change))
        with self.assertRaises(qa.StreakEnded):
            verify(last=dict(report, conclusion="success"))
        with self.assertRaises(qa.StreakEnded):
            verify(middle=dict(recheck, steps=[]))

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

    def test_accept_only_main_when_the_workflow_path_includes_a_ref(self):
        run = gate(1)
        for ref, expected in [("heads/main", 1), ("heads/other", 0), ("tags/main", 0)]:
            qualified = dict(run, path=run["path"] + "@refs/" + ref)
            self.assertEqual(self.count([qualified]), expected)

    def test_read_only_replay_requires_the_same_source_and_fresh_proof(self):
        replay = dict(gate(2), display_title="Native iOS replay " + REV)
        self.assertEqual(self.count([replay, gate(1)]), 2)
        for title in ["Native iOS replay " + "e" * 40, "Native iOS replay " + REV + " retry",
                      "Native iOS " + REV]:
            self.assertEqual(self.count([dict(replay, display_title=title)]), 0)
        self.assertEqual(self.count([replay, gate(1)], lambda f: f.update(root="same")), 1)

    def test_pinned_benchmark_requires_exact_source_and_counts_reporter_failures(self):
        run = dict(gate(2), display_title="Native iOS benchmark " + REV)
        self.assertEqual(self.count([run, gate(1)]), 2)
        for override in [dict(display_title="Native iOS benchmark " + "e" * 40),
                         dict(conclusion="failure"), dict(updated_at="2026-12-29T11:04:00Z")]:
            self.assertEqual(self.count([dict(run, **override), gate(1)]), 0)
        self.assertEqual(self.count([run, gate(1)], lambda f: f.update(root="same")), 1)

    def test_retry_uses_its_own_queue_and_reporting_window(self):
        run = dict(gate(3), run_attempt=2, updated_at="2026-12-29T11:04:50Z")
        attempt = dict(run, created_at="2026-12-29T11:01:30Z", run_started_at="2026-12-29T11:01:50Z")
        with patch.object(qa, "api", return_value=json.dumps(attempt)) as api:
            self.assertEqual(self.count([run, gate(2)]), 1)
            api.assert_called_once_with("runs/3/attempts/2")
        for invalid in [dict(attempt, updated_at="2026-12-29T11:05:30Z"),
                        dict(attempt, run_started_at="2026-12-29T11:00:50Z"),
                        dict(attempt, run_attempt=1), dict(attempt, id=1),
                        dict(attempt, created_at=None), dict(attempt, created_at=run["created_at"])]:
            with patch.object(qa, "api", return_value=json.dumps(invalid)):
                self.assertEqual(self.count([run]), 0)

    def test_unavailable_artifact_preserves_newer_verified_count(self):
        def metadata(i, data):
            item = dict(name=f"native-ios-proof-ota-{i}-1", workflow_run=dict(id=i), expired=False,
                        id=i, size_in_bytes=len(data), digest="sha256:" + qa.sha(data))
            return json.dumps(dict(total_count=1, artifacts=[item]))

        data = evidence(gate(3))
        for error in (subprocess.TimeoutExpired("gh", 45), subprocess.CalledProcessError(1, "gh")):
            responses = [metadata(3, data), data, metadata(2, data), error]
            output = io.StringIO()
            with patch.object(subprocess, "check_output", side_effect=responses), redirect_stdout(output), \
                    patch.object(qa, "SUITE", qa.sha(b'[["Phone","one"]]')):
                self.assertEqual(qa.streak([gate(3), gate(2), gate(1)]), 1)
            self.assertIn("2 evidence unavailable", output.getvalue())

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
