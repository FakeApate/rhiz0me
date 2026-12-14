//! Generate the key material for a restricted-discovery onion service.
//!
//! Mints two credentials in one shot, both written next to OUTPUT_PATH:
//!
//!   1. The onion-service **identity key** (`OUTPUT_PATH`, default
//!      `hs_identity.key`): the 64-byte expanded ed25519 secret that fixes the
//!      `.onion` address. Embedded by the `node` binary.
//!
//!   2. A **client-authorization keypair** (x25519), for restricted discovery:
//!        * `hs_client_auth.pub`: the public key, in
//!          `descriptor:x25519:<base32>` form. Embedded by the `node` binary.
//!        * `hs_client_auth.auth_private`: the matching private key, in C Tor
//!          `<onion>:descriptor:x25519:<base32>` form. The access credential,
//!          handed to an authorized client out of band; NOT embedded.
//!
//!   It also writes `hs_onion`: the derived `.onion` address as plain text.
//!
//! The key formats themselves live in the shared `keyfmt` crate, so credgen and
//! node cannot drift.
//!
//! Usage: `credgen [OUTPUT_PATH]`  (default: `hs_identity.key`)
//!
//! Refuses to overwrite any existing file: a key *is* an address/credential.

use std::fs::OpenOptions;
use std::io::Write;
use std::os::unix::fs::OpenOptionsExt;
use std::path::{Path, PathBuf};

use keyfmt::{CLIENT_NICKNAME, client_auth_private_line, client_auth_public_line, mint_identity};
use rand::Rng;

fn main() -> Result<(), Box<dyn std::error::Error>> {
    let id_path = std::env::args()
        .nth(1)
        .unwrap_or_else(|| "hs_identity.key".into());
    let id_path = PathBuf::from(id_path);

    let dir = id_path.parent().unwrap_or_else(|| Path::new("."));
    let pub_path = dir.join("hs_client_auth.pub");
    let priv_path = dir.join("hs_client_auth.auth_private");
    let onion_path = dir.join("hs_onion");

    for path in [&id_path, &pub_path, &priv_path, &onion_path] {
        if path.exists() {
            return Err(format!(
                "refusing to overwrite existing key {}: delete it first if you really mean to mint new credentials",
                path.display()
            )
            .into());
        }
    }

    let mut seed = [0u8; 32];
    rand::rng().fill_bytes(&mut seed);
    let (secret_bytes, onion) = mint_identity(&seed);

    let mut auth_seed = [0u8; 32];
    rand::rng().fill_bytes(&mut auth_seed);
    let pub_line = client_auth_public_line(&auth_seed);
    let priv_line = client_auth_private_line(&onion, &auth_seed);

    write_new(&id_path, &secret_bytes)?;
    write_new(&pub_path, pub_line.as_bytes())?;
    write_new(&priv_path, format!("{priv_line}\n").as_bytes())?;
    write_new(&onion_path, format!("{onion}\n").as_bytes())?;

    println!("Wrote identity key to       {}", id_path.display());
    println!(
        "Wrote client auth (public)  {}  [{CLIENT_NICKNAME}]",
        pub_path.display()
    );
    println!("Wrote client auth (private) {}", priv_path.display());
    println!("Wrote onion address to      {}", onion_path.display());
    println!();
    println!("Onion address: {onion}");
    println!();
    println!("The .auth_private file is the access credential for one authorized");
    println!("client. Keep it secret and distribute it out-of-band; it is NOT");
    println!("embedded in the binary.");
    Ok(())
}

fn write_new(path: &Path, bytes: &[u8]) -> std::io::Result<()> {
    let mut file = OpenOptions::new()
        .write(true)
        .create_new(true)
        .mode(0o600)
        .open(path)?;
    file.write_all(bytes)?;
    file.sync_all()
}
