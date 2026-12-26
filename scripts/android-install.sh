#!/usr/bin/env bash
# Only use the disposable emulator launched by android-install.yml.
set -euo pipefail
[[ "$GITHUB_ACTIONS" == true && "$(adb -e shell getprop ro.kernel.qemu | tr -d '\r')" == 1 ]]
app=com.appshub.bettbox.tsubasa
adb -e shell cmd connectivity airplane-mode enable
adb -e shell svc wifi disable
adb -e shell wm dismiss-keyguard
printf '### Android 15 · x86_64\n\n' >> "$GITHUB_STEP_SUMMARY"
for flavor in x86_64 standard-x86_64 universal standard-universal; do
  echo "Checking $flavor"
  adb -e logcat -c
  if [[ "$flavor" == x86_64 ]]; then
    adb -e install "apks/$flavor.apk"
  else
    adb -e install -r "apks/$flavor.apk"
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
  echo "- $flavor · 已安装并进入前台" >> "$GITHUB_STEP_SUMMARY"
  adb -e shell am force-stop "$app"
done
