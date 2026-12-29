#!/usr/bin/env python3
"""Read the current Relay simulator reuse streak from retained main gate evidence."""
from datetime import datetime
import hashlib
import io
import json
import math
import plistlib
import re
import subprocess
import sys
import zipfile

REPO = "relayphone/relay"
GATE = "native-ios-gate.yml"
TARGET = 10
# Sorted (target, id) pairs from the reviewed 137-test suite in artifact 18139161527.
SUITE = "a1c0c2ebacf3c479f2943a3ebc99ebe2c60e8c76d3e612beaeb70480273883f4"
LIMIT = 32 * 1024 * 1024


class StreakEnded(Exception):
    """The next older result cannot extend this streak."""


def require(condition, reason):
    if not condition:
        raise StreakEnded(reason)


def api(path):
    try:
        return subprocess.check_output(["gh", "api", f"repos/{REPO}/actions/{path}"], timeout=45)
    except (subprocess.SubprocessError, OSError) as exc:
        raise StreakEnded("evidence unavailable") from exc


def gate_seconds(run):
    def stamp(value):
        return datetime.fromisoformat(value.replace("Z", "+00:00"))

    created = stamp(run["created_at"])
    if run["run_attempt"] == 1:
        return (stamp(run["updated_at"]) - created).total_seconds()

    # The runs list keeps the original dispatch time. On retries GitHub can
    # record the start just before creating the attempt, or after queueing.
    attempt = json.loads(api(f"runs/{run['id']}/attempts/{run['run_attempt']}"))
    require(attempt["id"] == run["id"] and attempt["run_attempt"] == run["run_attempt"]
            and attempt["status"] == "completed" and attempt["conclusion"] == "success",
            "unexpected retry")
    start = min(stamp(attempt["created_at"]), stamp(attempt["run_started_at"]))
    require(start > created, "unverifiable retry timing")
    return (stamp(attempt["updated_at"]) - start).total_seconds()


def sha(data):
    return hashlib.sha256(data).hexdigest()


def archive(data):
    z = zipfile.ZipFile(io.BytesIO(data))
    require(len(set(z.namelist())) == len(z.infolist()) and
            sum(f.file_size for f in z.infolist()) <= LIMIT, "ambiguous or oversized archive")
    return z


def verify_replay_jobs(run):
    title = run["display_title"]
    if not title.startswith(("Native iOS replay ", "Native iOS benchmark ")):
        return
    subject = "pinned replay" if title.startswith("Native iOS benchmark ") else "current OTA"
    recheck = f"Recheck the {subject} and existing acceptance after testing"
    native = "xcr native iOS OTA"
    report = "Record the successful xcr result on the tested SHA"
    result = json.loads(api(f"runs/{run['id']}/attempts/{run['run_attempt']}/jobs?per_page=100"))
    jobs = result["jobs"]
    require(result["total_count"] == len(jobs) == 3 and
            all(j["run_id"] == run["id"] and j["run_attempt"] == run["run_attempt"]
                and j["head_sha"] == run["head_sha"] and j["status"] == "completed" for j in jobs) and
            {j["name"]: j["conclusion"] for j in jobs} ==
            {native: "success", recheck: "success", report: "skipped"}, "unexpected replay jobs")

    def step(job, name, expected="success"):
        matches = [s["conclusion"] for j in jobs if j["name"] == job
                   for s in j["steps"] if s["name"] == name]
        require(matches == [expected], "unexpected replay step: " + name)

    for job in (native, recheck):
        step(job, "Verify the checked main source and OTA eligibility")
    step(native, "Lease an owned LayerFleet Mac for the OTA native tests")
    step(native, "Queue an Xcode Cloud Mac for up to four minutes", "skipped")
    step(native, "Run PhoneLink smoke and PhoneCalls tests bound to the app JavaScript")
    step(native, "Release this job's lease")
    step(native, "Retain native proof and original xcresult")


def load_proof(run):
    verify_replay_jobs(run)
    name = f"native-ios-proof-ota-{run['id']}-{run['run_attempt']}"
    artifacts = json.loads(api(f"runs/{run['id']}/artifacts?name={name}"))
    require(artifacts["total_count"] == 1, "missing or ambiguous evidence")
    item = artifacts["artifacts"][0]
    require(item["name"] == name and item["workflow_run"]["id"] == run["id"] and
            not item["expired"] and 0 < item["size_in_bytes"] <= LIMIT, "unusable evidence")
    data = api(f"artifacts/{item['id']}/zip")
    require("sha256:" + sha(data) == item["digest"], "artifact digest mismatch")
    return archive(data)


def verify(run, z):
    def read(name):
        return json.loads(z.read(name + ".json"))

    b, p, lease, source = map(read, ("build", "proof", "lease", "source"))
    require(b["caches"].get("ReleaseApp") == b["caches"].get("XCTestProducts") == "hit",
            "product miss or fallback")
    src, app = b["sourceIdentity"], p["app"]
    require(all(re.fullmatch("[0-9a-f]{40}", source[key]) for key in ("sourceSha", "builtSnapshot")) and
            run["display_title"] in ("Native iOS OTA " + source["sourceSha"],
                                     "Native iOS replay " + source["sourceSha"],
                                     "Native iOS benchmark " + source["sourceSha"]) and
            src["revision"] == src["authoredCommit"] == source["sourceSha"] and
            src["checkoutCommit"] == source["builtSnapshot"] == b["commit"], "source mismatch")
    require(b["state"] == "succeeded" and b["sdk"] == "iphonesimulator" and
            all(isinstance(lease[k], str) and lease[k] for k in ("lease", "host", "udid")) and
            b["bundleId"] == app["bundleId"] == "com.ziahamza.phoneapp" and
            p["backend"]["provider"] == "owned" and lease["project"] == "relay" and
            lease["host"] == p["backend"]["hostId"] and lease["udid"] == p["device"]["udid"] and
            lease["lease"] == b["leaseId"], "build or lease mismatch")
    require(all(re.fullmatch("[0-9a-f]{64}", b[k]) for k in
                ("appZipSha256", "testsZipSha256", "appJsBundleSha256")) and
            b["appZipSha256"] == app["zipSha256"] and b["testsZipSha256"] == p["testsZipSha256"] and
            app["digestMatch"] is True and b["appJsBundleSha256"] == app["boundJsBundleSha256"] ==
            app["jsBundleSha256Before"] == app["jsBundleSha256After"], "product digest mismatch")
    require(p["state"] == "passed" and p["passed"] is True and p["allTests"] is True
            and p["onlyTesting"] == [] and read("test-selection")["allTests"] is True
            and all(t["result"] == "Passed" for t in p["tests"]), "incomplete test pass")
    ids = sorted((t["target"], t["id"]) for t in p["tests"])
    require(sha(json.dumps(ids, separators=(",", ":")).encode()) == SUITE, "test selection changed")
    result = z.read("result.xcresult.zip")
    with archive(result) as xc:
        require(xc.testzip() is None and xc.getinfo("result.xcresult/database.sqlite3").file_size > 0,
                "invalid xcresult")
        # Repacking identical results can change the outer ZIP bytes.
        root = plistlib.loads(xc.read("result.xcresult/Info.plist"))["rootId"]["hash"]
    require(all(isinstance(v, str) and v for v in (p["testRunId"], root)),
            "missing run identity")
    require(b["uploadedTo"].startswith("builds/relay/" + lease["lease"] + "-") and
            b["uploadedTo"].endswith(".zip") and b["testsUploadedTo"] == b["uploadedTo"][:-4] + "-tests.zip",
            "lease archive mismatch")

    def seconds(key):
        value = b["timings"][key]
        require(type(value) in (float, int) and math.isfinite(value) and value > 0, "invalid timing")
        return value

    times = (seconds("productDownload"), max(seconds("productJavaScript"), seconds("productRefresh")),
             gate_seconds(run))
    return times, (lease["lease"], p["testRunId"], root)


def streak(runs, load=load_proof):
    seen = (set(), set(), set(), set())
    count = 0
    workflow = ".github/workflows/" + GATE
    for run in runs[:TARGET]:
        try:
            require(run["path"] in (workflow, workflow + "@refs/heads/main")
                    and run["event"] == "workflow_dispatch"
                    and run["head_branch"] == "main" and
                    run["repository"]["full_name"] == run["head_repository"]["full_name"] == REPO,
                    "unexpected workflow")
            require(run["status"] == "completed" and run["conclusion"] == "success", "gate did not pass")
            with load(run) as proof:
                times, identities = verify(run, proof)
            identities = (run["id"], *identities)
            require(all(v not in s for s, v in zip(seen, identities)), "repeated lease, test run or xcresult")
            for s, v in zip(seen, identities):
                s.add(v)
            print(run["id"], "restore %.3fs  preparation %.3fs  gate %.3fs" % times)
            require(all(0 < t < limit for t, limit in zip(times, (30, 60, 240))), "timing target missed")
            count += 1
            if run["run_attempt"] > 1:
                print("Stopped at the previous attempt of this run.")
                break
        except StreakEnded as error:
            print(run["id"], error)
            break
        except (KeyError, TypeError, ValueError, IndexError, AttributeError, OverflowError,
                zipfile.BadZipFile, plistlib.InvalidFileException):
            print(run["id"], "invalid or incomplete evidence")
            break
    return count


if __name__ == "__main__":
    try:
        runs = json.loads(api(f"workflows/{GATE}/runs?branch=main&event=workflow_dispatch&per_page={TARGET}"))
    except StreakEnded:
        sys.exit("Unable to list Relay gate runs. Check GitHub CLI access and connectivity.")
    count = streak(runs["workflow_runs"])
    print(f"{count}/{TARGET} consecutive qualifying gates")
    sys.exit(0 if count == TARGET else 1)
