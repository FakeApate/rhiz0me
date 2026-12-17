#![deny(clippy::print_stdout, clippy::print_stderr)]

mod control;
mod features;
mod host;
mod tor;
mod wire;

#[cfg(not(test))]
pub(crate) const KEY_BYTES: &[u8; 64] = include_bytes!(env!("HS_KEY_PATH_ABS"));
#[cfg(test)]
pub(crate) const KEY_BYTES: &[u8; 64] = include_bytes!("../tests/fixtures/hs_identity.key");

#[cfg(not(test))]
pub(crate) const CLIENT_AUTH_PUB: &str = include_str!(env!("HS_CLIENT_AUTH_PATH_ABS"));
#[cfg(test)]
pub(crate) const CLIENT_AUTH_PUB: &str = include_str!("../tests/fixtures/hs_client_auth.pub");

pub(crate) const NODE_ID: &str = env!("NODE_ID");

pub(crate) const MGMT_PORT: u16 = 80;

fn main() {
    #[cfg(not(feature = "debug-logging"))]
    std::panic::set_hook(Box::new(|_| {}));

    install_crypto_provider();
    run_console();
}

// arti expects the application to install the rustls provider before TorClient starts.
// shortcut: ring has no post-quantum key exchange (deprecated in rustls 0.23.49); it only
// carries Tor link TLS, circuits use Tor's own handshake. Moving to aws-lc-rs needs a check
// that prod builds still scrub paths (its C embeds source file names) on both targets.
#[allow(deprecated)]
fn install_crypto_provider() {
    let _ = rustls::crypto::ring::default_provider().install_default();
}

fn run_console() {
    #[cfg(feature = "debug-logging")]
    {
        use tracing_subscriber::EnvFilter;
        tracing_subscriber::fmt()
            .with_env_filter(
                EnvFilter::try_from_default_env().unwrap_or_else(|_| EnvFilter::new("info")),
            )
            .with_writer(std::io::stderr)
            .init();
        tracing::info!("node starting (debug build)");
    }

    let rt = tokio::runtime::Builder::new_multi_thread()
        .enable_all()
        .build()
        .expect("build tokio runtime");
    if let Err(e) = rt.block_on(tor::run()) {
        report_fatal(e);
        std::process::exit(1);
    }
}

#[cfg(feature = "debug-logging")]
fn report_fatal(e: Box<dyn std::error::Error>) {
    tracing::error!("fatal: {e}");
}
#[cfg(not(feature = "debug-logging"))]
fn report_fatal(_e: Box<dyn std::error::Error>) {}

#[cfg(test)]
#[path = "main_tests.rs"]
mod tests;
