# Qareeb architecture and security notes (alpha)

## Implemented now

- **Windows:** Go standard-library server packaged as a portable x64 `.exe`. It opens a local control page in the default browser and has a separate TLS listener for phone traffic. The Windows listener runs only after the EXE is started; use the page's **Quit Qareeb** button to stop it.
- **Android:** native Kotlin app (minimum Android 10 / API 29, target API 36). It asks for nearby-Wi-Fi permission and polls for files only while foregrounded.
- **Pairing:** manually enter the PC's LAN address. First connection shows a short SHA-256 certificate fingerprint code on both screens; the user compares it before the phone pins the certificate. The phone then shows a random pairing code; the PC user approves that request. The server issues a random bearer token over the pinned TLS connection.
- **Transfers:** phone uploads to the PC over HTTPS; PC queues a file on its local process for the paired phone to download over HTTPS. No external server/relay. Streams use bounded buffers. Files land in `Downloads/Qareeb`, are not auto-opened, and name collisions create a new name.
- **Auto-accept:** independent per-pair toggles for PC receiving from this phone and Android receiving from this PC. The token is required for either operation; unknown phones do not receive a token without explicit PC approval.
- **Storage:** Android pairing token is encrypted by Android Keystore AES-GCM. Windows device tokens are stored in the current user's Qareeb configuration directory. The full trust store is local to each install.

## Current implementation limitations / security caveats

This is an alpha build and has not had an independent security audit or on-device validation. Use non-sensitive files for initial testing.

- Discovery is manual IP; no mDNS, QR scanner, or automatic nearby list yet.
- Android's initial certificate check is trust-on-first-use gated by a displayed 10-hex-digit fingerprint code. It is only safe if the user compares it with the code on the intended Windows PC before saving the pin.
- Pairing requires a 12-character code shown on both devices and user approval on Windows. Pairing requests are capped, but this initial version does not include a full rate-limiting/abuse-control system.
- Paired Android clients can upload files to a temporary file before the Windows user approves saving it when auto-accept is off. The upload still requires the paired token; the approval controls moving it into `Downloads/Qareeb`. A future protocol revision should present metadata and request approval before payload bytes are sent.
- A PC may show a Windows Firewall prompt. Allow only on **Private networks**; do not use the listener on public/guest networks.
- The Windows EXE is unsigned and uses the browser for its UI. The Android artifact is a debug-signed APK. Neither is a production store release.
- The Windows server stores pairing tokens in its user configuration file; local OS account protection applies. Production should use Windows DPAPI and a proper signed installer.
- There is no transfer resume, folder tree transfer, mDNS, installer/update mechanism, or hardware benchmark yet.

## Security invariants in the code

- A display name or IP is not treated as proof. After pairing, API requests require a random bearer token.
- Android pins the full SHA-256 certificate fingerprint after user comparison and refuses a changed certificate.
- Unknown devices cannot use auto-accept.
- Received filenames are normalized; Windows special names and path/control characters are sanitized; duplicate filenames are not silently overwritten.
- Files do not auto-open. File data travels under TLS. No plaintext network mode is implemented.
- Android bearer token is encrypted using an Android Keystore AES-GCM key.

## Project layout

- `android/` — native Android client and Gradle project.
- `windows/` — Go Windows server, browser-based desktop control page, and server tests.
- `crates/core/` — Rust shared safety primitives and unit tests (path validation, trust policy model, bounded streams); the current Windows/Android transports do not yet call the Rust library.
- `artifacts/` — built installable test artifacts and checksums.

## Test gates run for this alpha

- `cargo test --workspace`: 8 Rust core tests pass.
- `go test ./...`: pairing, token authorization, manual receive approval, auto-accept, filename safety, and certificate identity tests pass.
- Manual local integration smoke test: TLS endpoint, explicit pairing, phone→PC upload/approval, and PC→phone queue/download all passed in the sandbox.
- Android debug APK builds and signature verification passes.
- Windows x64 PE executable cross-build succeeds.
- Not run: physical Android/Windows installation, Wi-Fi firewall behavior on the user's network, performance/battery tests, pen test, or production code-signing.
