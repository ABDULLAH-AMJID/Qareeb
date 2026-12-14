#!/usr/bin/env bash
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
ART="$ROOT/artifacts"
mkdir -p "$ART"

: "${ANDROID_HOME:=${ANDROID_SDK_ROOT:-}}"
: "${ANDROID_HOME:?Set ANDROID_HOME to an installed Android SDK (API 36 + build tools 36)}"
: "${JAVA_HOME:?Set JAVA_HOME to a JDK 21 installation}"
export ANDROID_HOME ANDROID_SDK_ROOT="$ANDROID_HOME" PATH="$JAVA_HOME/bin:$ANDROID_HOME/platform-tools:$PATH"

(cd "$ROOT" && cargo test --workspace)
(cd "$ROOT/windows" && go test ./... && GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags='-s -w -H=windowsgui' -o "$ART/Qareeb-Windows-x64.exe" .)
(cd "$ROOT/android" && ./gradlew --no-daemon assembleDebug && cp app/build/outputs/apk/debug/app-debug.apk "$ART/Qareeb-Android-debug.apk")
(
  cd "$ART"
  sha256sum Qareeb-Windows-x64.exe Qareeb-Android-debug.apk > SHA256SUMS.txt
)
echo "Built artifacts in $ART"
