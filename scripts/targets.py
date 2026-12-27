"""Keep runtime, build flags and downloadable filenames in one place."""
import argparse
import json
import os
from pathlib import Path
import subprocess

VERSION = "1.20.7"
LEGACY_ANDROID_CODE = 2026122401
ANDROID_ID = "com.appshub.bettbox.tsubasa"
ANDROID = {"arm64": "arm64-v8a", "arm": "armeabi-v7a", "amd64": "x86_64", "universal": "universal"}
RUNNERS = {
    "windows": {"amd64": "windows-2022", "arm64": "windows-11-arm"},
    "linux": {"amd64": "ubuntu-22.04", "arm64": "ubuntu-24.04-arm"},
    # Xcode can package both targets on either host. Keep the runner
    # selectable in case the hosted Apple Silicon queue is saturated.
    "macos": {"arm64": "macos-26-intel", "amd64": "macos-26-intel"},
    "android": dict.fromkeys(ANDROID, "ubuntu-24.04"),
}


def android_build():
    """One version per source revision across ABIs and workflow entry points."""
    app = os.environ.get("ANDROID_APP", "update")
    if app not in ("update", "parallel"):
        raise ValueError("Invalid Android app variant")
    rev = os.environ.get("ANDROID_REVISION")
    if not rev:
        rev = subprocess.check_output(["git", "rev-list", "--first-parent", "--count", "HEAD"],
                                      cwd=Path(__file__).resolve().parents[1], text=True).strip()
    code = LEGACY_ANDROID_CODE + int(rev)
    if not LEGACY_ANDROID_CODE < code <= 2100000000:
        raise ValueError("Invalid Android version code")
    parallel = app == "parallel"
    return (code, ANDROID_ID + (".mobile" if parallel else ""),
            "Bettbox Tsubasa Mobile" if parallel else "Bettbox Tsubasa")


def targets(platform="all", arch="all", edition="all", cpu="all"):
    for system, arches in RUNNERS.items():
        for machine, runner in arches.items():
            compatibility = system in ("linux", "windows") and machine == "amd64"
            for flavor in ("lite", "standard"):
                for build in (("normal", "compatible") if compatibility else ("normal",)):
                    selected = (platform, arch, edition, cpu)
                    actual = (system, machine, flavor, build)
                    if all(f in ("all", a) for f, a in zip(selected, actual)):
                        yield dict(platform=system, arch=machine, edition=flavor, cpu=build, os=runner)


def filenames(platform, arch, edition, cpu, **_):
    stem = f"Bettbox-Tsubasa-{VERSION}-{platform}"
    standard = "-standard" if edition == "standard" else ""
    if platform == "android":
        code, package, _ = android_build()
        install = "-mobile" if package != ANDROID_ID else ""
        return [f"{stem}{install}-r{code - LEGACY_ANDROID_CODE}{standard}-{ANDROID[arch]}.apk"]
    stem += f"-{arch}" + ("-compatible" if cpu == "compatible" else "") + standard
    if platform == "windows":
        files = [stem + "-setup.exe"]
        if arch == "amd64" and not standard:
            files.append(stem + "-portable.zip")
        return files
    if platform == "macos":
        return [stem + ".dmg"]
    return [stem + ext for ext in ((".deb", ".rpm", ".AppImage") if arch == "amd64" else (".deb",))]


def plan():
    parser = argparse.ArgumentParser()
    parser.add_argument("--platform", default="all", choices=["all", *RUNNERS])
    parser.add_argument("--arch", default="all", choices=["all", *ANDROID])
    parser.add_argument("--edition", default="all", choices=["all", "lite", "standard"])
    parser.add_argument("--cpu", default="all", choices=["all", "normal", "compatible"])
    parser.add_argument("--mac-runner", choices=["macos-26-intel", "macos-26"], default="macos-26-intel")
    args = parser.parse_args()
    jobs = list(targets(args.platform, args.arch, args.edition, args.cpu))
    for job in jobs:
        if job["platform"] == "macos":
            job["os"] = args.mac_runner
    if not jobs:
        parser.error("No matching build. Compatible is x64 Windows/Linux only. arm and universal are Android only.")
    names = [name for job in jobs for name in filenames(**job)]
    if len(set(names)) != len(names):
        raise ValueError("Duplicate package name")
    print(f"Building {len(names)} packages in {len(jobs)} jobs")
    for name in names:
        print(name)
    if "GITHUB_OUTPUT" in os.environ:
        with open(os.environ["GITHUB_OUTPUT"], "a", encoding="utf-8") as output:
            print("matrix=" + json.dumps({"include": jobs}, separators=(",", ":")), file=output)
            print("files=" + json.dumps(names), file=output)


if __name__ == "__main__":
    plan()
