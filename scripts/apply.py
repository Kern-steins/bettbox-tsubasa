"""Apply the small, version-specific changes to a clean Bettbox checkout."""
from pathlib import Path
import argparse
import os
import re
import subprocess

from targets import android_build, LEGACY_ANDROID_CODE, VERSION as APP_VERSION

ROOT = Path(__file__).resolve().parents[1]
MIHOMO = "core/Clash.Meta"
MODULE = "github.com/AFK-in-RL/tsubasa"
VERSION = "v1.312.25"


def apply(tree: Path) -> None:
    edits = {}

    def replace(name, before, after, count=1):
        path = tree / name
        text = edits.get(path)
        if text is None:
            text = path.read_text(encoding="utf-8")
        if text.count(before) != count:
            raise SystemExit(f"Unexpected source in {name}: expected {count} x {before!r}")
        edits[path] = text.replace(before, after)

    types = f"{MIHOMO}/constant/adapters.go"
    replace(types, "\n\tGostRelay\n)", "\n\tGostRelay\n\tTsubasa\n)")
    replace(types, '\tcase GostRelay:', '\tcase Tsubasa:\n\t\treturn "Tsubasa"\n\tcase GostRelay:')
    replace(f"{MIHOMO}/adapter/parser.go", '\tcase "wireguard":', '''\tcase "tsubasa", "tsubasa-tun":
\t\ttsubasaOption := &outbound.TsubasaOption{BasicOption: basicOption, UDP: true, Streams: true}
\t\tif err = decoder.Decode(mapping, tsubasaOption); err == nil {
\t\t\tproxy, err = outbound.NewTsubasa(*tsubasaOption)
\t\t}
\tcase "wireguard":''')
    replace(f"{MIHOMO}/common/convert/converter.go", '\t\tcase "wireguard", "wg":', '''\t\tcase "tsubasa":
\t\t\tif proxy, ok := parseTsubasaShareLine(line, names); ok {
\t\t\t\tproxies = append(proxies, proxy)
\t\t\t}

\t\tcase "wireguard", "wg":''')
    replace("core/profile/nodes_import.go", "|wireguard|wg|", "|tsubasa|wireguard|wg|")
    replace("core/profile/nodes_import.go", '"wireguard", "wg",', '"tsubasa", "wireguard", "wg",')
    # Android may warm only the selected, explicitly enabled node, and only
    # after startTUN has installed the socket protection callback.
    android = "core/lib_android.go"
    replace(android, "\thandler := tunHandler.Swap(nil)",
            "\tmobileTsubasa.setVPN(false)\n\thandler := tunHandler.Swap(nil)")
    replace(android, "\t\toverlay.ActivateAuto()\n\t}\n\treturn true",
            "\t\toverlay.ActivateAuto()\n\t\tmobileTsubasa.setVPN(true)\n\t}\n\treturn true")
    replace(android, "\tcloseIdleOutbounds(tunnel.Proxies(), tunnel.Providers())\n\tresolver.ResetConnection()\n}",
            "\tcloseIdleOutbounds(tunnel.Proxies(), tunnel.Providers())\n\tresolver.ResetConnection()\n"
            "\tmobileTsubasa.update(\"\", true)\n}")
    replace("core/common.go", "\t\ttunnel.SetMode(general.Mode)",
            '\t\ttunnel.SetMode(general.Mode)\n\t\tmobileTsubasa.update("", false)')
    replace("core/common.go", "\tpatchSelectGroup(selectedMap)",
            '\tpatchSelectGroup(selectedMap)\n\tmobileTsubasa.update("", false)')
    replace("core/hub.go", "\t\tnoteSmartGroup(groupName)",
            "\t\tnoteSmartGroup(groupName)\n\t\tmobileTsubasa.update(groupName, false)")
    for action in ("enterSuspend", "enterDozeSuspend"):
        replace("core/hub.go", f"func {action}() {{", f"func {action}() {{\n\tmobileTsubasa.suspend(true)")
    replace("core/hub.go", "\t\tcurrentSuspendMode = 0\n\t\ttoolbox.SuspendTrafficStats(false)",
            "\t\tcurrentSuspendMode = 0\n\t\tmobileTsubasa.suspend(false)\n\t\ttoolbox.SuspendTrafficStats(false)")
    replace("lib/views/profiles/edit_node.dart", "  'wireguard',",
            "  'tsubasa',\n  'tsubasa-tun',\n  'wireguard',")
    # Keep the Java/Kotlin namespace and JNI class names intact.
    code, package, label = android_build()
    replace("android/app/build.gradle.kts", 'applicationId = "com.appshub.bettbox"',
            f'applicationId = "{package}"')
    replace("android/app/src/main/AndroidManifest.xml", 'android:label="Bettbox"',
            f'android:label="{label}"', 2)
    if os.environ.get("PLATFORM", "android") == "android":
        replace("pubspec.yaml", f"version: {APP_VERSION}+{LEGACY_ANDROID_CODE}",
                f"version: {APP_VERSION}+{code}")
        print(f"Android {package} {APP_VERSION}+{code}")

    # Do not send the fork's users to builds without the Tsubasa adapter.
    repo = os.environ.get("GITHUB_REPOSITORY", "Kern-steins/bettbox-tsubasa")
    if not re.fullmatch(r"[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+", repo):
        raise SystemExit("Invalid GitHub repository")
    replace("lib/common/constant.dart", "const repository = 'appshubcc/Bettbox';",
            f"const repository = '{repo}';")
    installer = "windows/packaging/exe/make_config.yaml"
    replace(installer, "publisher: appshub.cc", "publisher: Bettbox Tsubasa")
    replace(installer, "https://github.com/appshubcc/Bettbox", f"https://github.com/{repo}")

    overlay = ROOT / "overlay"
    files = {src: src.relative_to(overlay) for src in sorted(overlay.rglob("*.go"))}
    files[ROOT / "examples/profile.yaml"] = Path("core/profile/testdata/tsubasa.yaml")
    for src, relative in files.items():
        dest = tree / relative
        if dest.exists() or not dest.parent.is_dir():
            raise SystemExit(f"Expected a new file in an existing directory: {dest}")
        edits[dest] = src.read_text(encoding="utf-8")

    for path, content in edits.items():
        path.write_text(content, encoding="utf-8", newline="\n")
    for module in (tree / MIHOMO, tree / "core"):
        subprocess.run(["go", "mod", "edit", "-go=1.27.5", f"-require={MODULE}@{VERSION}"],
                       cwd=module, check=True)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("tree", type=Path, help="Clean checkout of appshubcc/Bettbox")
    apply(parser.parse_args().tree.resolve())
