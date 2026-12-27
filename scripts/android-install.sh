#!/usr/bin/env bash
# Only use the disposable emulator launched by android-install.yml.
set -euo pipefail
[[ "$GITHUB_ACTIONS" == true && "$(adb -e shell getprop ro.kernel.qemu | tr -d '\r')" == 1 ]]
base=com.appshub.bettbox.tsubasa
variants=()
if [[ -f apks/previous.apk ]]; then variants+=(previous); fi
variants+=(x86_64 standard-x86_64 universal standard-universal)
if [[ -f apks/parallel.apk ]]; then variants+=(parallel); fi
adb -e shell cmd connectivity airplane-mode enable
adb -e shell svc wifi disable
adb -e shell wm dismiss-keyguard
printf '### Android 15 · x86_64\n\n' >> "$GITHUB_STEP_SUMMARY"
base_uid=
for flavor in "${variants[@]}"; do
  echo "Checking $flavor"
  app=$base
  if [[ "$flavor" == parallel ]]; then app=$base.mobile; fi
  adb -e logcat -c
  if [[ -z "$base_uid" || "$flavor" == parallel ]]; then
    adb -e install "apks/$flavor.apk"
  else
    adb -e install -r "apks/$flavor.apk"
  fi
  app_uid="$(adb -e shell cmd package list packages -U "$app" | tr -d '\r' |
    awk -v app="package:$app" '$1 == app {print $2}')"
  [[ "$app_uid" =~ ^uid:[0-9]+$ ]]
  if [[ "$flavor" == parallel ]]; then
    [[ "$app_uid" != "$base_uid" ]]
    adb -e shell pm path "$base" | grep -F 'package:'
  else
    [[ -z "$base_uid" || "$base_uid" == "$app_uid" ]]
    base_uid=$app_uid
  fi
  component="$(adb -e shell cmd package resolve-activity --brief -a android.intent.action.MAIN \
    -c android.intent.category.LAUNCHER "$app" | tr -d '\r' | tail -1)"
  [[ "$component" == "$app/"* ]]
  adb -e shell am start -W -n "$component" | tee "$RUNNER_TEMP/launch.txt"
  grep -F 'Status: ok' "$RUNNER_TEMP/launch.txt"
  sleep 10
  if ! adb -e shell pidof "$app" || ! adb -e shell dumpsys activity activities |
      grep -E '(mResumedActivity|topResumedActivity|ResumedActivity)' | grep -F "$app/"; then
    adb -e logcat -d -b crash | tail -80
    echo "::error::$flavor did not remain in the foreground"
    exit 1
  fi
  echo "- $flavor · $app_uid · 已安装并进入前台" >> "$GITHUB_STEP_SUMMARY"
  adb -e shell am force-stop "$app"
done

# Exercise a separate test binary compiled from the same revision as the APK.
# Only the synthetic loopback server is reachable in this offline emulator.
if [[ -f apks/tsubasa.test ]]; then
  adb -e push apks/tsubasa.test /data/local/tmp/tsubasa.test
  adb -e shell 'cd /data/local/tmp && chmod 700 tsubasa.test &&
    TMPDIR=/data/local/tmp ./tsubasa.test -test.v -test.timeout=150s -test.run "^TestTsubasa"' |
    tr -d '\r' | tee "$RUNNER_TEMP/tsubasa-tests.log"
  grep -Fx PASS "$RUNNER_TEMP/tsubasa-tests.log"
  grep -F -- '--- PASS: TestTsubasaTunnel ' "$RUNNER_TEMP/tsubasa-tests.log"
  echo '- Android 原生 Tsubasa 回环测试通过' >> "$GITHUB_STEP_SUMMARY"
fi
