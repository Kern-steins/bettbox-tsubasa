#!/usr/bin/env bash
# Run from the checked-out Bettbox tree on a native GitHub-hosted runner.
set -euo pipefail

flags=(--env stable)
[[ "$EDITION" == standard ]] && flags+=(--standard)
[[ "$CPU" == compatible ]] && flags+=(--compatible)

flutter pub get
dart run build_runner build
if [[ "$PLATFORM" != windows ]]; then
  dart setup.dart "$PLATFORM" --arch "$ARCH" "${flags[@]}"
  exit
fi

# --out core builds the helper after hashing the exact core being packaged.
dart setup.dart windows --arch "$ARCH" --out core "${flags[@]}"
hash="$(sha256sum libclash/windows/BettboxCore.exe | cut -d' ' -f1)"
suffix="$ARCH"
[[ "$CPU" == compatible ]] && suffix+="-compatible"
[[ "$EDITION" == standard ]] && suffix+="-standard"
flutter build windows --release \
  --dart-define="CORE_SHA256=$hash" --dart-define=APP_ENV=stable \
  --dart-define="APP_ASSET_SUFFIX=windows-$suffix-setup.exe" \
  --dart-define="APP_STANDARD=$([[ "$EDITION" == standard ]] && echo true || echo false)"
dart windows/packaging/exe/package_windows.dart --arch "$ARCH" "${flags[@]}"
