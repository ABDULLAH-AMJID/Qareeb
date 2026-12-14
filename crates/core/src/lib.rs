//! Qareeb shared transfer-core primitives.
//!
//! Security boundaries are explicit: this crate does not perform pairing,
//! encryption, network discovery, or authentication. Platform adapters must
//! supply a peer identity that has already been authenticated by the secure
//! transport. Do not treat a display name or IP address as an identity.

use std::io::{Read, Write};
use std::path::{Component, Path, PathBuf};

/// Default bounded copy buffer: limits memory use independently of file size.
pub const COPY_BUFFER_BYTES: usize = 128 * 1024;

/// A peer identity derived from an authenticated transport certificate/key.
/// The raw fingerprint should be stable for a paired device and never be
/// derived from an unverified name, IP address, or QR text alone.
#[derive(Clone, Debug, Eq, PartialEq, Hash)]
pub struct PeerFingerprint(pub String);

#[derive(Clone, Debug, Eq, PartialEq)]
pub struct IncomingOffer {
    pub peer: PeerFingerprint,
    pub display_name: String,
    pub file_count: usize,
    pub total_bytes: u64,
}

#[derive(Clone, Copy, Debug, Eq, PartialEq)]
pub enum OfferDecision {
    /// Must be shown to the user for explicit accept/reject.
    AskUser,
    /// May be accepted only because this exact authenticated peer was trusted
    /// and auto-accept was enabled for it.
    AutoAcceptTrustedPeer,
}

/// Trust is per authenticated device. Auto-accept is an independent opt-in
/// and is never inherited by newly discovered peers.
#[derive(Clone, Debug, Eq, PartialEq)]
pub struct TrustedPeer {
    pub fingerprint: PeerFingerprint,
    pub auto_accept: bool,
}

#[derive(Clone, Debug, Default)]
pub struct TrustPolicy {
    peers: Vec<TrustedPeer>,
}

impl TrustPolicy {
    pub fn new(peers: Vec<TrustedPeer>) -> Self {
        Self { peers }
    }

    pub fn peers(&self) -> &[TrustedPeer] {
        &self.peers
    }

    pub fn decide(&self, offer: &IncomingOffer) -> OfferDecision {
        match self.peers.iter().find(|p| p.fingerprint == offer.peer) {
            Some(peer) if peer.auto_accept => OfferDecision::AutoAcceptTrustedPeer,
            _ => OfferDecision::AskUser,
        }
    }

    pub fn set_auto_accept(&mut self, fingerprint: &PeerFingerprint, enabled: bool) -> bool {
        if let Some(peer) = self.peers.iter_mut().find(|p| &p.fingerprint == fingerprint) {
            peer.auto_accept = enabled;
            true
        } else {
            false
        }
    }

    pub fn revoke(&mut self, fingerprint: &PeerFingerprint) -> bool {
        let before = self.peers.len();
        self.peers.retain(|p| &p.fingerprint != fingerprint);
        self.peers.len() != before
    }
}

/// A validated relative path that cannot escape the chosen receive directory.
#[derive(Clone, Debug, Eq, PartialEq)]
pub struct SafeRelativePath(PathBuf);

impl SafeRelativePath {
    /// Parse a slash-separated path from the transfer protocol. Reject absolute
    /// paths, parent traversal, drive prefixes, empty segments, control chars,
    /// and Windows device names. This is intentionally conservative.
    pub fn parse(raw: &str) -> Result<Self, PathError> {
        if raw.is_empty() || raw.len() > 1024 || raw.contains('\\') || raw.starts_with('/') {
            return Err(PathError::InvalidSyntax);
        }
        let mut out = PathBuf::new();
        for segment in raw.split('/') {
            if segment.is_empty() || segment == "." || segment == ".." {
                return Err(PathError::InvalidSegment);
            }
            if segment.chars().any(|c| c.is_control() || c == ':' || c == '\0') {
                return Err(PathError::InvalidSegment);
            }
            if is_windows_device_name(segment) {
                return Err(PathError::ReservedName);
            }
            out.push(segment);
        }
        if out.components().any(|c| !matches!(c, Component::Normal(_))) {
            return Err(PathError::InvalidSyntax);
        }
        Ok(Self(out))
    }

    pub fn as_path(&self) -> &Path {
        &self.0
    }

    /// Join under `root` after validating the relative path. The caller must
    /// still use safe file creation (create-new / no-follow) to defend against
    /// symlink races in a directory writable by another local process.
    pub fn under(&self, root: &Path) -> PathBuf {
        root.join(&self.0)
    }
}

#[derive(Clone, Copy, Debug, Eq, PartialEq)]
pub enum PathError {
    InvalidSyntax,
    InvalidSegment,
    ReservedName,
}

fn is_windows_device_name(segment: &str) -> bool {
    let stem = segment.split('.').next().unwrap_or("").trim_end_matches(' ');
    let upper = stem.to_ascii_uppercase();
    matches!(upper.as_str(), "CON" | "PRN" | "AUX" | "NUL")
        || (upper.len() == 4
            && (upper.starts_with("COM") || upper.starts_with("LPT"))
            && upper.as_bytes()[3].is_ascii_digit()
            && upper.as_bytes()[3] != b'0')
}

#[derive(Clone, Copy, Debug, Eq, PartialEq)]
pub enum CopyError {
    Io,
    SizeLimitExceeded,
}

/// Copy a stream with bounded memory and an enforced declared size. Returns
/// the number of bytes copied. It deliberately does not hash, encrypt, or
/// commit a destination; those belong to the authenticated transfer adapter.
pub fn copy_stream_bounded<R: Read, W: Write>(
    reader: &mut R,
    writer: &mut W,
    declared_size: u64,
    max_size: u64,
) -> Result<u64, CopyError> {
    if declared_size > max_size {
        return Err(CopyError::SizeLimitExceeded);
    }
    let mut buffer = [0_u8; COPY_BUFFER_BYTES];
    let mut total = 0_u64;
    loop {
        let count = reader.read(&mut buffer).map_err(|_| CopyError::Io)?;
        if count == 0 {
            break;
        }
        total = total.checked_add(count as u64).ok_or(CopyError::SizeLimitExceeded)?;
        if total > declared_size || total > max_size {
            return Err(CopyError::SizeLimitExceeded);
        }
        writer.write_all(&buffer[..count]).map_err(|_| CopyError::Io)?;
    }
    if total != declared_size {
        return Err(CopyError::Io);
    }
    Ok(total)
}

/// Remove control characters and cap a remote display name before rendering.
pub fn clean_display_name(raw: &str) -> String {
    let cleaned: String = raw
        .chars()
        .filter(|c| !c.is_control() && !matches!(*c, '\u{202a}'..='\u{202e}' | '\u{2066}'..='\u{2069}'))
        .take(64)
        .collect();
    if cleaned.trim().is_empty() { "Nearby device".to_owned() } else { cleaned }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::io::Cursor;

    fn offer(peer: &str) -> IncomingOffer {
        IncomingOffer {
            peer: PeerFingerprint(peer.into()),
            display_name: "Phone".into(),
            file_count: 1,
            total_bytes: 12,
        }
    }

    #[test]
    fn unknown_peers_never_auto_accept() {
        let policy = TrustPolicy::new(vec![TrustedPeer {
            fingerprint: PeerFingerprint("pc-key-1".into()),
            auto_accept: true,
        }]);
        assert_eq!(policy.decide(&offer("unknown")), OfferDecision::AskUser);
        assert_eq!(policy.decide(&offer("pc-key-1")), OfferDecision::AutoAcceptTrustedPeer);
    }

    #[test]
    fn trusted_device_without_toggle_still_asks() {
        let policy = TrustPolicy::new(vec![TrustedPeer {
            fingerprint: PeerFingerprint("phone-key".into()),
            auto_accept: false,
        }]);
        assert_eq!(policy.decide(&offer("phone-key")), OfferDecision::AskUser);
    }

    #[test]
    fn auto_accept_toggle_and_revoke_are_per_device() {
        let mut policy = TrustPolicy::new(vec![
            TrustedPeer { fingerprint: PeerFingerprint("a".into()), auto_accept: false },
            TrustedPeer { fingerprint: PeerFingerprint("b".into()), auto_accept: true },
        ]);
        assert!(policy.set_auto_accept(&PeerFingerprint("a".into()), true));
        assert_eq!(policy.decide(&offer("a")), OfferDecision::AutoAcceptTrustedPeer);
        assert!(policy.revoke(&PeerFingerprint("a".into())));
        assert_eq!(policy.decide(&offer("a")), OfferDecision::AskUser);
        assert_eq!(policy.decide(&offer("b")), OfferDecision::AutoAcceptTrustedPeer);
    }

    #[test]
    fn rejects_path_traversal_and_windows_special_paths() {
        for bad in ["../secret", "a/../../secret", "/etc/passwd", "C:/Windows", "a\\..\\b", "CON.txt", "folder/NUL"] {
            assert!(SafeRelativePath::parse(bad).is_err(), "accepted {bad:?}");
        }
    }

    #[test]
    fn accepts_normal_nested_paths() {
        let p = SafeRelativePath::parse("Camera/2026/photo 01.jpg").unwrap();
        assert_eq!(p.as_path(), Path::new("Camera/2026/photo 01.jpg"));
    }

    #[test]
    fn bounded_stream_copy_checks_exact_size() {
        let data = vec![42_u8; 256 * 1024 + 17];
        let mut input = Cursor::new(data.clone());
        let mut output = Vec::new();
        let n = copy_stream_bounded(&mut input, &mut output, data.len() as u64, 1024 * 1024).unwrap();
        assert_eq!(n, data.len() as u64);
        assert_eq!(output, data);
    }

    #[test]
    fn stream_copy_rejects_oversized_and_truncated_data() {
        let mut input = Cursor::new(vec![1_u8; 10]);
        let mut output = Vec::new();
        assert_eq!(copy_stream_bounded(&mut input, &mut output, 10, 9), Err(CopyError::SizeLimitExceeded));
        let mut input = Cursor::new(vec![1_u8; 9]);
        assert_eq!(copy_stream_bounded(&mut input, &mut output, 10, 20), Err(CopyError::Io));
    }

    #[test]
    fn display_name_strips_controls_and_caps_length() {
        assert_eq!(clean_display_name("My\nPhone"), "MyPhone");
        assert_eq!(clean_display_name("\u{202e}abc"), "abc");
        assert_eq!(clean_display_name("x".repeat(100).as_str()).len(), 64);
    }
}
