"""Check each native package before publishing it as a raw Actions artifact."""
import hashlib
import os
import platform
from pathlib import Path
import re
import shutil
import struct
import subprocess
import tempfile
from zipfile import ZipFile

from smoke import smoke
from targets import ANDROID, VERSION, android_build, filenames, targets

TREE = Path("Bettbox")
WINDOWS_EXES = ("Bettbox.exe", "BettboxCore.exe", "BettboxHelperService.exe")


def require(condition, message):
    if not condition:
        raise ValueError(message)


def one(items, label):
    matches = list(items)
    require(len(matches) == 1, f"Expected one {label}, got {matches}")
    return matches[0]


def sha256(path):
    with path.open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()


def check_core(core, job, arch=None):
    arch = arch or job["arch"]
    platform = job["platform"]
    goos = "darwin" if platform == "macos" else platform
    info = subprocess.check_output(["go", "version", "-m", core], text=True)
    require("\tdep\tgithub.com/AFK-in-RL/tsubasa\tv1.312.25\t" in info, f"Missing Tsubasa in {core}")
    settings = dict(re.findall(r"^\s*build\s+([^=\s]+)=(.+)$", info, re.M))
    expected = {"GOOS": goos, "GOARCH": arch}
    if arch == "amd64" and platform in ("windows", "linux"):
        expected["GOAMD64"] = "v1" if job["cpu"] == "compatible" else "v3"
    for key, value in expected.items():
        require(settings.get(key) == value, f"{core}: expected {key}={value}, got {settings.get(key)}")
    tags = set(settings.get("-tags", "").split(","))
    standard = job["edition"] == "standard"
    require(("with_gvisor" in tags) == standard and ("no_tailscale" in tags) != standard,
            f"Incorrect edition in {core}: {tags}")
    require(("cmfa" in tags) == (platform == "android"), f"Incorrect Android build tags: {tags}")
    print(f"Verified {core.name}: Tsubasa 312.25, {goos}/{arch}, {job['edition']}, {job['cpu']}")
    # Exercise the actual executable without depending on translation layers
    # for the Intel build produced on Apple Silicon.
    host = platform_machine()
    if goos != "android" and host == arch:
        smoke(core, Path("examples/profile.yaml"))


def platform_machine():
    return {"aarch64": "arm64", "x86_64": "amd64"}.get(platform.machine().lower(), platform.machine().lower())


def check_apk(path, job, temp):
    tools = Path(os.environ["ANDROID_HOME"]) / "build-tools/36.0.0"
    cert = subprocess.check_output([tools / "apksigner", "verify", "--verbose", "--print-certs", path], text=True)
    signer = os.environ.get("SIGNER_SHA256")
    if signer:
        require(f"Signer #1 certificate SHA-256 digest: {signer}" in cert.splitlines(), "Unexpected APK signer")
    badging = subprocess.check_output([tools / "aapt", "dump", "badging", path], text=True)
    code, package, label = android_build()
    require(f"package: name='{package}'" in badging, "Unexpected Android application ID")
    require(f"versionCode='{code}'" in badging, "Unexpected Android versionCode")
    require(f"application-label:'{label}'" in badging, "Unexpected Android launcher label")
    print(f"Verified package {package} versionCode={code}")
    abis = {abi: arch for arch, abi in ANDROID.items() if arch != "universal"
            and job["arch"] in (arch, "universal")}
    with ZipFile(path) as archive:
        for so in ("libapp.so", "libmeta.so"):
            actual = {p.split("/")[1] for p in archive.namelist() if p.startswith("lib/") and p.endswith("/" + so)}
            require(actual == set(abis), f"Wrong ABIs for {so}: {actual}")
        for abi, arch in abis.items():
            core = Path(archive.extract(f"lib/{abi}/libmeta.so", temp))
            check_core(core, job, arch)


def check_pe(path, arch=None):
    with path.open("rb") as stream:
        require(stream.read(2) == b"MZ", f"Missing executable header in {path}")
        stream.seek(0x3C)
        stream.seek(struct.unpack("<I", stream.read(4))[0])
        require(stream.read(4) == b"PE\0\0", f"Invalid PE signature in {path}")
        machine = struct.unpack("<H", stream.read(2))[0]
        if arch:
            require(machine == {"amd64": 0x8664, "arm64": 0xAA64}[arch],
                    f"Wrong machine {machine:#x} for {path}")


def check_windows(path, job, _temp):
    arch = job["arch"]
    bundle = TREE / "build/windows" / ("x64" if arch == "amd64" else arch) / "runner/Release"
    if path.suffix == ".exe":
        check_pe(path)  # Inno Setup's bootstrapper is independent of the installed architecture.
        for name in WINDOWS_EXES:
            check_pe(bundle / name, arch)
        core = bundle / "BettboxCore.exe"
        require(sha256(core) == sha256(TREE / "libclash/windows/BettboxCore.exe"), "Core hash mismatch")
        check_core(core, job)
    else:
        with ZipFile(path) as archive:
            require("Bettbox/portable/.keep" in archive.namelist(), "Missing portable marker")
            for name in WINDOWS_EXES:
                with archive.open("Bettbox/" + name) as stream:
                    require(hashlib.file_digest(stream, "sha256").hexdigest() == sha256(bundle / name),
                            f"Portable {name} does not match installation source")


def check_linux(path, job, temp):
    if path.suffix == ".deb":
        subprocess.run(["dpkg-deb", "-x", path, temp], check=True)
    elif path.suffix == ".rpm":
        # RPM does not own /usr/bin. Read its launcher link from the
        # manifest and extract just the two real binaries into the tempdir.
        links = subprocess.check_output(
            ["rpm", "-qp", "--queryformat", "[%{FILENAMES} %{FILELINKTOS}\\n]", path], text=True)
        require("/usr/bin/Bettbox ../share/Bettbox/Bettbox" in links.splitlines(), "Broken RPM launcher")
        with tempfile.TemporaryFile() as archive:
            subprocess.run(["rpm2cpio", path], stdout=archive, check=True)
            archive.seek(0)
            subprocess.run(["cpio", "-idm", "--no-absolute-filenames",
                            "*/share/Bettbox/Bettbox", "*/share/Bettbox/BettboxCore"],
                           stdin=archive, cwd=temp, check=True)
    else:
        path.chmod(0o755)
        subprocess.run([path.resolve(), "--appimage-extract"], cwd=temp, check=True, stdout=subprocess.DEVNULL)
    core = one((p for p in temp.rglob("BettboxCore") if p.is_file() and not p.is_symlink()), "Linux core")
    require(os.access(core, os.X_OK), f"Core is not executable in {path.name}")
    require(any(p.is_file() and os.access(p, os.X_OK) for p in temp.rglob("Bettbox")), "Missing Linux GUI")
    check_core(core, job)


def check_macos(path, job, temp):
    mount = temp / "image"
    mount.mkdir()
    subprocess.run(["hdiutil", "attach", path, "-nobrowse", "-readonly", "-quiet", "-mountpoint", mount],
                   check=True)
    try:
        contents = mount / "Bettbox.app/Contents"
        gui = contents / "MacOS/Bettbox"
        core = one(contents.rglob("BettboxCore"), "macOS core")
        for executable in (gui, core):
            subprocess.run(["lipo", executable, "-verify_arch", "x86_64" if job["arch"] == "amd64" else "arm64"],
                           check=True)
        check_core(core, job)
    finally:
        subprocess.run(["hdiutil", "detach", mount, "-force", "-quiet"], check=True)


def verify():
    selection = {key: os.environ[key.upper()] for key in ("platform", "arch", "edition", "cpu")}
    job = one(targets(**selection), "build target")
    checks = {"android": check_apk, "windows": check_windows, "macos": check_macos, "linux": check_linux}
    output = Path("dist")
    output.mkdir(exist_ok=True)
    for index, name in enumerate(filenames(**job), start=1):
        dest = output / name
        package = one((TREE / "dist").glob("*" + dest.suffix), name)
        require(VERSION in package.name and package.stat().st_size > 1024 * 1024, f"Invalid package {package}")
        with tempfile.TemporaryDirectory() as temp:
            checks[job["platform"]](package, job, Path(temp))
        shutil.copy2(package, dest)
        print(f"{sha256(dest)}  {dest.name}")
        with open(os.environ["GITHUB_OUTPUT"], "a", encoding="utf-8") as result:
            print(f"file{index}={dest.as_posix()}", file=result)


if __name__ == "__main__":
    verify()
