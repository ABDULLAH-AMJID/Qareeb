# Build toolchain

The build performed in this workspace used:

- Go 1.23+ (installed in the sandbox)
- Rust 1.85+ (installed in the sandbox)
- JDK 21
- Gradle 8.13 via `android/gradlew`
- Android SDK Platform 36 and Build Tools 36.0.0

In the sandbox, the JDK/Android SDK/Gradle installation lives at `/home/user/.cache/qareeb-toolchain` (a generated cache, not part of the deliverable). To rebuild there:

```sh
export ANDROID_HOME=/home/user/.cache/qareeb-toolchain/android
export ANDROID_SDK_ROOT="$ANDROID_HOME"
export JAVA_HOME=/home/user/.cache/qareeb-toolchain/jdk-21
export PATH="$JAVA_HOME/bin:$ANDROID_HOME/platform-tools:$PATH"
./scripts/build-all.sh
```

On another developer machine, install a JDK 21 and Android SDK Platform 36 / Build Tools 36, accept the SDK license in the Android SDK Manager, set `JAVA_HOME` and `ANDROID_HOME`, then run the script. The Gradle wrapper downloads its pinned 8.13 distribution on first use.
