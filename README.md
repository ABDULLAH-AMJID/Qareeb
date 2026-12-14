<div align="center">

# Qareeb

**Android ↔ Windows local file transfer — nearby, encrypted, and yours.**

Move files directly between your phone and PC over the same Wi-Fi or hotspot.
No cloud. No account. No tracking. No internet required.

`alpha` · Windows 11 · Android 10+ · Wi-Fi / hotspot only

</div>

<br>

![Qareeb Windows control page](docs/screenshots/windows-control-page.png)

<div align="center">

**Table of Contents** · [Screenshots](#-screenshots) · [Features](#-features) · [Downloads](#-alpha-build-downloads) · [Test install](#-test-install-instructions) · [How it works](#-how-it-works) · [Repository layout](#-repository-layout) · [Build from source](#-build-from-source) · [Verification](#-verification-status) · [Limitations](#-current-limitations) · [Security](#-security-notes) · [Docs](#-documentation) · [Roadmap](#-roadmap)

</div>

---

## 📸 Screenshots

| Send & receive | Trusted devices |
| :-: | :-: |
| ![Send & receive](docs/screenshots/ui-prototype.png) | ![Trusted devices](docs/screenshots/ui-prototype-trusted.png) |

> Interactive UI prototype (`index.html`) — the live Windows control page is shown at the top of this README.

---

## ✨ Features

- **Local-only transfers** — phone → PC uploads and PC → phone offers, streamed directly over your LAN/hotspot. Nothing touches the internet.
- **TLS with certificate pinning** — the phone shows a short fingerprint code for the PC and pins the certificate after you compare it on both screens.
- **One-time manual pairing** — a random pairing code is shown on both devices and approved on Windows; afterwards the server issues a random bearer token over the pinned TLS channel.
- **Per-device auto-accept** — trusted phones/PCs can skip the prompt; unknown devices *always* require approval and never receive a token without it.
- **Safe by default** — files are streamed with bounded buffers, saved under `Downloads/Qareeb`, never auto-opened, and filenames are sanitized and collision-safe on Windows.
- **Keystore-protected tokens** — the Android pairing token is encrypted with Android Keystore AES-GCM; Windows tokens live in the per-user Qareeb configuration directory.
- **Manual lifecycle** — the Windows listener runs only while the app is open (use **Quit Qareeb**); Android polls only while the app is in the foreground.

---

## 📦 Alpha build downloads

Prebuilt alpha artifacts live in [`artifacts/`](artifacts/):

| File | Description |
| --- | --- |
| [`Qareeb-Windows-x64.exe`](artifacts/Qareeb-Windows-x64.exe) | Portable Windows x64 app. Opens the Qareeb control page in your browser. |
| [`Qareeb-Android-debug.apk`](artifacts/Qareeb-Android-debug.apk) | Installable Android testing APK (debug-signed). |
| [`SHA256SUMS.txt`](artifacts/SHA256SUMS.txt) | SHA-256 checksums for both files. |

> ⚠️ **Alpha software — not security-audited.** Test with non-sensitive files first. The EXE is unsigned (SmartScreen may warn) and the APK is debug-signed for testing only.

---

## 🚀 Test-install instructions

1. **Windows 11** — download and run `Qareeb-Windows-x64.exe`. It opens the Qareeb control page in your browser. If Windows Firewall asks, allow it on **Private networks only**. Do not expose the listener on public Wi-Fi.
2. On the Qareeb page, copy one `https://<PC-IP>:53318` address. Both devices must be on the same Wi-Fi or hotspot.
3. Install `Qareeb-Android-debug.apk` (you may need to allow installing apps from your browser/file manager). Open Qareeb and grant **Nearby Wi-Fi** permission when asked.
4. Enter the PC address in the app. Compare the 10-character PC fingerprint code on the phone with the code on the Windows page, then tap **I checked the code — trust this PC**.
5. The phone shows a pairing code. Compare it with the code under **Pairing requests** on the Windows page and approve the device there.
6. **Phone → PC:** choose files on Android; the Windows page shows the incoming transfer — choose **Save**, or turn on auto-accept for that paired phone.
   **PC → phone:** choose the paired phone and files on Windows; accept on Android or enable its per-PC auto-accept toggle.
7. Use **Quit Qareeb** on Windows when finished — closing the browser tab alone does not stop the EXE.

---

## 🏗️ How it works

```
        ┌─────────────────────┐          TLS + pinned cert          ┌──────────────────────┐
        │   Android (Kotlin)  │ ◄──────────────────────────────────► │   Windows (Go)       │
        │  Qareeb-Android.apk │      same Wi-Fi / phone hotspot      │  Qareeb-Windows.exe  │
        └─────────────────────┘        bearer token after pairing    └──────────────────────┘
                      ▲                                                           ▲
                      │              shared safety primitives                     │
                      └───────────────── Rust core (crates/core) ─────────────────┘
```

- **Windows** — Go standard-library server packaged as a portable x64 `.exe`. A TLS listener serves phone traffic; the control page runs in the default browser.
- **Android** — native Kotlin app (min API 29, target API 36) with foreground-only polling.
- **Rust core** — platform-neutral safety and streaming primitives (path validation, trust policy, bounded streams) with unit tests.
- **Trust model** — a device name or IP is never treated as proof. After pairing, every API request requires the random bearer token; a changed certificate is refused.

Deep dive: [`docs/architecture.md`](docs/architecture.md).

---

## 📁 Repository layout

```
Qareeb/
├── android/            # Native Android client (Kotlin, Gradle)
├── windows/            # Go Windows server, browser control page, tests
├── crates/core/        # Rust safety/streaming primitives + tests
├── artifacts/          # Prebuilt alpha APK/EXE + SHA-256 checksums
├── docs/               # Architecture, decisions, research brief, screenshots
├── prototype/          # Interactive UI prototype (standalone copy)
├── scripts/            # build-all.sh + toolchain notes
└── index.html          # Interactive UI prototype (open in any browser)
```

---

## 🛠️ Build from source

**Rust safety-core tests:**

```sh
cargo test --workspace
```

**Windows executable (Go 1.23+):**

```sh
cd windows
go test ./...
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags='-s -w -H=windowsgui' -o ../artifacts/Qareeb-Windows-x64.exe .
```

**Android APK (JDK 21, Android SDK Platform 36, Gradle 8.13):**

```sh
cd android
./gradlew assembleDebug
```

**Everything at once** (see [`scripts/README.md`](scripts/README.md) for toolchain setup):

```sh
./scripts/build-all.sh
```

---

## ✅ Verification status

| Gate | Status |
| --- | --- |
| `cargo test --workspace` — Rust core (path validation, trust policy, bounded streams) | ✅ 8 tests pass |
| `go test ./...` — pairing, token auth, approval flow, filename safety, cert identity | ✅ pass |
| Manual integration smoke test — TLS endpoint, pairing, phone→PC, PC→phone | ✅ pass |
| Android debug APK build + signature verification | ✅ pass |
| Windows x64 PE cross-build | ✅ pass |
| Physical device install, firewall behavior, performance/battery, pen test, code-signing | ❌ not run |

---

## ⚠️ Current limitations

- This is an **alpha** and has not been exercised on physical devices or security-audited. Use non-sensitive files for initial testing.
- Device discovery is manual IP entry — QR scan / mDNS automatic discovery are not implemented yet.
- First connection requires manually comparing the fingerprint and pairing codes on both screens.
- The Windows UI opens in the browser rather than a dedicated native window; the EXE is unsigned (SmartScreen may warn).
- The APK is debug-signed — a production release needs a release signing key.
- File transfers only: no folder trees, transfer resume, history persistence, installer, auto-updates, or iOS support yet.
- Both apps must be open for transfers; Android receives only while in the foreground.
- Windows must be allowed through the firewall on the **Private** profile only.

---

## 🔒 Security notes

- TLS everywhere; no plaintext network mode exists.
- Android pins the full SHA-256 certificate fingerprint after user comparison and refuses a changed certificate.
- Unknown devices cannot use auto-accept and never receive a bearer token without explicit PC approval.
- Received filenames are normalized; Windows special names and control characters are sanitized; duplicates are never silently overwritten.
- Received files are never auto-opened.
- Android tokens are encrypted with Android Keystore AES-GCM.

Full invariants and caveats: [`docs/architecture.md`](docs/architecture.md).

---

## 📚 Documentation

| Document | Contents |
| --- | --- |
| [`docs/architecture.md`](docs/architecture.md) | Architecture, security invariants, project layout, test gates |
| [`docs/decisions.md`](docs/decisions.md) | Product/technical decision log |
| [`docs/research-brief.md`](docs/research-brief.md) | Research brief (Roman Urdu) — tool comparison and product direction |
| [`scripts/README.md`](scripts/README.md) | Build toolchain versions and setup notes |

---

## 🗺️ Roadmap

- [ ] QR-code and mDNS automatic device discovery
- [ ] Folder-tree transfers and transfer resume
- [ ] Dedicated native Windows window
- [ ] Signed installer and production signing keys
- [ ] Transfer history persistence
- [ ] Speed/battery benchmarks on real hardware

---

<div align="center">

<sub>Built for Android 16 + Windows 11 · Apache-2.0 · Qareeb 0.1.0-alpha</sub>

</div>
