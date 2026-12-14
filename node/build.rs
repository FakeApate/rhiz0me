use std::path::PathBuf;

fn main() {
    emit("HS_KEY_PATH", "keys/hs_identity.key", "HS_KEY_PATH_ABS");
    emit(
        "HS_CLIENT_AUTH_PATH",
        "keys/hs_client_auth.pub",
        "HS_CLIENT_AUTH_PATH_ABS",
    );

    let node_id = std::env::var("NODE_ID").unwrap_or_else(|_| "development".to_string());
    println!("cargo:rerun-if-env-changed=NODE_ID");
    println!("cargo:rustc-env=NODE_ID={node_id}");
}

fn emit(env_var: &str, default: &str, out_var: &str) {
    let val = std::env::var(env_var).unwrap_or_else(|_| default.to_string());

    let path = PathBuf::from(&val);
    let abs = if path.is_absolute() {
        path
    } else {
        PathBuf::from(env!("CARGO_MANIFEST_DIR")).join(path)
    };

    println!("cargo:rerun-if-env-changed={env_var}");
    println!("cargo:rerun-if-changed={}", abs.display());
    println!("cargo:rustc-env={out_var}={}", abs.display());
}
