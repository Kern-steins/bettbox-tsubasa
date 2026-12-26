"""List downloadable files using the SHA-256 digests of raw Actions artifacts."""
import json
import os
from pathlib import Path
import re
import subprocess
import time


def artifacts(repo, run_id, expected):
    endpoint = f"repos/{repo}/actions/runs/{run_id}/artifacts?per_page=100"
    for attempt in range(5):
        if attempt:
            time.sleep(3 * attempt)
        result = subprocess.run(["gh", "api", endpoint], text=True, stdout=subprocess.PIPE)
        if result.returncode:
            continue
        found = {a["name"]: a for a in json.loads(result.stdout)["artifacts"]
                 if not a["expired"] and a["name"] in expected}
        if expected == found.keys():
            return found
    raise SystemExit("Some requested packages are missing from Actions")


def main():
    env = os.environ
    repo, run_id = env["GITHUB_REPOSITORY"], env["GITHUB_RUN_ID"]
    url = f"{env['GITHUB_SERVER_URL']}/{repo}/actions/runs/{run_id}/artifacts"
    files = artifacts(repo, run_id, set(json.loads(env["EXPECTED_FILES"])))
    summary = [f"### Bettbox Tsubasa · {len(files)} 个文件", "",
               "登录 GitHub 后可直接下载。文件保留 3 天。", "",
               "| 安装包 | 大小 |", "| --- | ---: |"]
    sums = []
    for name, item in sorted(files.items()):
        digest = item.get("digest", "")
        if not re.fullmatch(r"sha256:[0-9a-f]{64}", digest) or not item["size_in_bytes"]:
            raise SystemExit(f"Missing file digest or empty artifact: {name}")
        sums.append(f"{digest[7:]}  {name}")
        size = item["size_in_bytes"] / (1024 * 1024)
        summary.append(f"| [{name}]({url}/{item['id']}) | {size:.1f} MiB |")
    Path("sha256sums.txt").write_text("\n".join(sums) + "\n", encoding="utf-8")
    with open(env["GITHUB_STEP_SUMMARY"], "a", encoding="utf-8") as out:
        print("\n".join(summary), file=out)


if __name__ == "__main__":
    main()
