# Decisions log

- Working project name: **Qareeb** (provisional; user can rename).
- Target devices: Android 16.3 (reported by user) and Windows 11.
- Windows app lifecycle: user opens it manually; no auto-start/background service by default.
- Auto-accept: desired, but only for already paired and authenticated devices; new devices always require approval.
- Security principle: auto-accept must not bypass identity verification, encryption, path validation, or size limits.
- Remaining product choice: direction-specific auto-accept defaults and receive folder behavior.
