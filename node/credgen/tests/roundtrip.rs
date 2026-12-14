// The credgen -> node contract, exercised through the shared `keyfmt` crate both
// sides use. credgen mints; node embeds + reads back.

use keyfmt::{
    client_auth_private_line, client_auth_public_line, mint_identity, onion_from_secret_bytes,
    parse_client_auth_public,
};
use rand::Rng as _;

#[test]
fn credgen_node_identity_roundtrip() {
    for _ in 0..50 {
        let seed = rand_bytes();
        let (secret, onion_credgen) = mint_identity(&seed);
        let onion_node = onion_from_secret_bytes(&secret).expect("node-side reconstruction failed");
        assert_eq!(onion_credgen, onion_node);
        assert!(onion_credgen.ends_with(".onion"));
    }
}

#[test]
fn credgen_node_client_auth_roundtrip() {
    for _ in 0..50 {
        let seed = rand_bytes();
        let pub_line = client_auth_public_line(&seed);
        let parsed = parse_client_auth_public(&pub_line).expect("embedded pub key failed to parse");
        assert_eq!(parsed.to_string(), pub_line, "pub key diverged after parse");

        let (_, onion) = mint_identity(&rand_bytes());
        let priv_line = client_auth_private_line(&onion, &seed);
        let onion_no_suffix = onion.strip_suffix(".onion").unwrap();
        assert!(priv_line.starts_with(&format!("{onion_no_suffix}:descriptor:x25519:")));
    }
}

#[test]
fn credgen_binary_writes_files_and_refuses_overwrite() {
    use std::time::SystemTime;

    let tmp = std::env::temp_dir().join(format!(
        "credgen-test-{}-{}",
        std::process::id(),
        SystemTime::now()
            .duration_since(SystemTime::UNIX_EPOCH)
            .unwrap()
            .subsec_nanos()
    ));
    std::fs::create_dir_all(&tmp).expect("create temp dir");

    let id_path = tmp.join("hs_identity.key");
    let bin = env!("CARGO_BIN_EXE_credgen");

    let first = std::process::Command::new(bin)
        .arg(&id_path)
        .status()
        .expect("run credgen");
    assert!(first.success());

    for name in [
        "hs_identity.key",
        "hs_client_auth.pub",
        "hs_client_auth.auth_private",
        "hs_onion",
    ] {
        assert!(tmp.join(name).exists(), "{name} must be written");
    }
    let onion = std::fs::read_to_string(tmp.join("hs_onion")).unwrap();
    assert!(onion.trim().ends_with(".onion"));
    let pub_line = std::fs::read_to_string(tmp.join("hs_client_auth.pub")).unwrap();
    parse_client_auth_public(&pub_line).expect("written public line parses");

    let second = std::process::Command::new(bin)
        .arg(&id_path)
        .output()
        .expect("rerun credgen");
    assert!(!second.status.success(), "second run must refuse overwrite");
    let stderr = String::from_utf8_lossy(&second.stderr);
    assert!(stderr.contains("refusing to overwrite"), "stderr: {stderr}");

    let _ = std::fs::remove_dir_all(&tmp);
}

fn rand_bytes() -> [u8; 32] {
    let mut b = [0u8; 32];
    rand::rng().fill_bytes(&mut b);
    b
}
