"""Fetch only signed artifacts from main for the disposable install test."""
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess

from targets import ANDROID_ID, LEGACY_ANDROID_CODE, VERSION


def api(path):
    return ["gh", "api", f"repos/{os.environ['GITHUB_REPOSITORY']}/actions/{path}"]


def inputs(run_id):
    if not re.fullmatch(r"[0-9]+", run_id):
        raise ValueError("Expected a numeric build run ID")
    run = json.loads(subprocess.check_output(api(f"runs/{run_id}")))
    if (run["head_repository"]["full_name"] != os.environ["GITHUB_REPOSITORY"]
            or run["head_branch"] != "main" or run["path"] != ".github/workflows/build.yml"
            or run["event"] != "workflow_dispatch"):
        raise ValueError("Only manually triggered builds of this repo's main branch are accepted")
    data = json.loads(subprocess.check_output(api(f"runs/{run_id}/artifacts?per_page=100")))
    if not re.fullmatch(r"[0-9a-f]{40}", run["head_sha"]):
        raise ValueError("Expected a build commit")
    return run["head_sha"], [a for a in data["artifacts"] if not a["expired"]]


def fetch(artifacts, flavor, dest, mobile=False):
    prefix = f"Bettbox-Tsubasa-{VERSION}-android" + ("-mobile" if mobile else "")
    name = re.compile(re.escape(prefix) + r"(?:-r[0-9]+)?-" + re.escape(flavor) + r"\.apk")
    matches = [a for a in artifacts if name.fullmatch(a["name"])]
    if len(matches) != 1:
        raise ValueError(f"Expected one {prefix} {flavor} APK")
    item = matches[0]
    file = Path("apks") / (dest + ".apk")
    with file.open("wb") as out:
        subprocess.run(api(f"artifacts/{item['id']}/zip"), stdout=out, check=True)
    with file.open("rb") as inp:
        digest = hashlib.file_digest(inp, "sha256").hexdigest()
    if item["digest"] != "sha256:" + digest:
        raise ValueError(f"Wrong digest for {file}")
    tools = Path(os.environ["ANDROID_HOME"]) / "build-tools/36.0.0"
    cert = subprocess.check_output([tools / "apksigner", "verify", "--print-certs", file], text=True)
    if f"Signer #1 certificate SHA-256 digest: {os.environ['SIGNER']}" not in cert.splitlines():
        raise ValueError(f"Wrong certificate for {file}")
    manifest = subprocess.check_output([tools / "aapt", "dump", "badging", file], text=True)
    package = ANDROID_ID + (".mobile" if mobile else "")
    if f"package: name='{package}'" not in manifest:
        raise ValueError(f"Wrong app ID for {file}")
    code = int(re.search(r"versionCode='([0-9]+)'", manifest).group(1))
    print(f"{file.name}: {package} {code} verified")
    return code


if __name__ == "__main__":
    if not re.fullmatch(r"[0-9a-f]{64}", os.environ["SIGNER"]):
        raise ValueError("Configure the Android signing fingerprint")
    Path("apks").mkdir(exist_ok=True)
    commit, new = inputs(os.environ["BUILD_ID"])
    codes = {fetch(new, flavor, flavor) for flavor in
             ("x86_64", "standard-x86_64", "universal", "standard-universal")}
    if len(codes) != 1:
        raise ValueError("Inconsistent version codes")
    code = codes.pop()
    if previous := os.getenv("PREVIOUS_ID"):
        _, old = inputs(previous)
        if fetch(old, "x86_64", "previous") >= code:
            raise ValueError("Version code must increase for an upgrade")
    if parallel := os.getenv("PARALLEL_ID"):
        mobile_commit, mobile = inputs(parallel)
        if mobile_commit != commit or fetch(mobile, "universal", "parallel", True) != code:
            raise ValueError("The parallel package should come from the same revision")
    with open(os.environ["GITHUB_OUTPUT"], "a", encoding="utf-8") as output:
        print(f"commit={commit}", file=output)
        print(f"revision={code - LEGACY_ANDROID_CODE}", file=output)
