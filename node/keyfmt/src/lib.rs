//! Shared key-material format for rhiz0me's restricted-discovery onion service.
//!
//! credgen mints the keys and node embeds + reads them; both must agree, byte for
//! byte, on:
//!   * the 64-byte expanded-ed25519 **identity** secret,
//!   * the `descriptor:x25519:<base32>` **client-auth** public form,
//!   * the `.onion` derivation, and
//!   * the authorized-client **nickname**.
//!
//! This crate is the single definition of that agreement, shared by both. The
//! `mint` feature gates the credgen-only helpers that need base32.

use safelog::DisplayRedacted as _;
use tor_hscrypto::pk::{HsClientDescEncKey, HsClientDescEncKeypair, HsIdKey, HsIdKeypair};
use tor_llcrypto::pk::curve25519;
use tor_llcrypto::pk::ed25519::{ExpandedKeypair, Keypair};

/// Nickname labelling the single authorized client. It only labels the entry;
/// credgen records it and node configures restricted discovery under it, so the
/// two must use the same string.
pub const CLIENT_NICKNAME: &str = "authorized";

/// Expand an ed25519 keypair from a 32-byte seed, returning the expanded keypair
/// and the 64-byte secret (`scalar || hash_prefix`) that is written to
/// `hs_identity.key` and read back by [`identity_from_secret_bytes`].
pub fn identity_from_seed(seed: &[u8; 32]) -> (ExpandedKeypair, [u8; 64]) {
    let keypair = Keypair::from_bytes(seed);
    let expanded = ExpandedKeypair::from(&keypair);
    let secret = expanded.to_secret_key_bytes();
    (expanded, secret)
}

/// Mint an identity from a 32-byte seed: returns the 64-byte secret to persist as
/// `hs_identity.key` and the derived `.onion` address.
pub fn mint_identity(seed: &[u8; 32]) -> ([u8; 64], String) {
    let (expanded, secret) = identity_from_seed(seed);
    let onion = onion_address(&HsIdKeypair::from(expanded));
    (secret, onion)
}

/// Reconstruct the identity keypair node embeds from the 64-byte secret.
pub fn identity_from_secret_bytes(bytes: &[u8; 64]) -> Option<ExpandedKeypair> {
    ExpandedKeypair::from_secret_key_bytes(*bytes)
}

/// Derive the `.onion` address (with suffix) from an identity keypair.
pub fn onion_address(keypair: &HsIdKeypair) -> String {
    HsIdKey::from(keypair).id().display_unredacted().to_string()
}

/// Derive the `.onion` address node would serve from the 64-byte secret it embeds.
pub fn onion_from_secret_bytes(bytes: &[u8; 64]) -> Option<String> {
    let expanded = identity_from_secret_bytes(bytes)?;
    Some(onion_address(&HsIdKeypair::from(expanded)))
}

/// The client-auth **public** line node embeds and uses to enforce restricted
/// discovery: `descriptor:x25519:<base32>`.
pub fn client_auth_public_line(seed: &[u8; 32]) -> String {
    let secret = curve25519::StaticSecret::from(*seed);
    let public = curve25519::PublicKey::from(&secret);
    let keypair = HsClientDescEncKeypair::from(curve25519::StaticKeypair { secret, public });
    HsClientDescEncKey::from(&keypair).to_string()
}

/// Parse a `descriptor:x25519:<base32>` public line back into a key.
pub fn parse_client_auth_public(line: &str) -> Result<HsClientDescEncKey, String> {
    line.trim()
        .parse::<HsClientDescEncKey>()
        .map_err(|e| format!("invalid client-auth public key: {e}"))
}

/// The client-auth **private** line an authorized client configures (C Tor form):
/// `<onion-without-suffix>:descriptor:x25519:<base32(seed)>`. This is the
/// out-of-band access credential, never embedded in the binary.
#[cfg(feature = "mint")]
pub fn client_auth_private_line(onion: &str, seed: &[u8; 32]) -> String {
    let no_suffix = onion.strip_suffix(".onion").unwrap_or(onion);
    format!(
        "{no_suffix}:descriptor:x25519:{}",
        data_encoding::BASE32_NOPAD.encode(seed)
    )
}

#[cfg(test)]
mod tests {
    use super::*;

    // The identity round-trip credgen->node relies on: serialize 64 bytes, read
    // them back, and the derived onion must be identical.
    #[test]
    fn identity_roundtrip_preserves_onion() {
        let seed = [7u8; 32];
        let (expanded, secret) = identity_from_seed(&seed);
        let onion_minted = onion_address(&HsIdKeypair::from(expanded));

        let reconstructed = identity_from_secret_bytes(&secret).expect("valid secret bytes");
        let onion_read = onion_address(&HsIdKeypair::from(reconstructed));

        assert_eq!(onion_minted, onion_read, "onion diverged after round-trip");
        assert!(onion_minted.ends_with(".onion"));
    }

    // The client-auth public line node embeds must parse back to the same key.
    #[test]
    fn client_auth_public_roundtrips() {
        let seed = [9u8; 32];
        let line = client_auth_public_line(&seed);
        assert!(line.starts_with("descriptor:x25519:"));
        let parsed = parse_client_auth_public(&line).expect("parses");
        assert_eq!(parsed.to_string(), line);
    }

    #[cfg(feature = "mint")]
    #[test]
    fn private_line_pairs_onion_and_seed() {
        let seed = [3u8; 32];
        let line = client_auth_private_line("abcd.onion", &seed);
        assert!(line.starts_with("abcd:descriptor:x25519:"));
        assert!(!line.contains(".onion"));
    }
}
