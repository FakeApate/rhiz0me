#![deny(clippy::print_stdout, clippy::print_stderr)]

use std::collections::BTreeMap;
use std::str::FromStr as _;
use std::sync::Arc;

use arti_client::config::{CfgPath, TorClientConfigBuilder};
use arti_client::{TorClient, TorClientConfig};
use axum::extract::State;
use axum::http::StatusCode;
use axum::routing::get;
use axum::{Json, Router};
use futures::StreamExt;
use hyper::server::conn::http1;
use hyper_util::rt::TokioIo;
use hyper_util::service::TowerToHyperService;
use serde::{Deserialize, Serialize};
use tokio::sync::RwLock;
use tor_cell::relaycell::msg::Connected;
use tor_config::ExplicitOrAuto;
use tor_hscrypto::pk::HsIdKeypair;
use tor_hsservice::config::restricted_discovery::HsClientNickname;
use tor_hsservice::status::State as OnionState;
use tor_hsservice::{HsIdKeypairSpecifier, HsNickname, OnionServiceConfig, handle_rend_requests};
use tor_keymgr::KeystoreSelector;
use tor_keymgr::config::ArtiKeystoreKind;
use tor_proto::stream::IncomingStreamRequest;

mod features;
mod host;
mod wire;

pub(crate) use features::proxy::{ProxyMode, parse_target, proxy_http, proxy_to, validate_target};

#[cfg(not(test))]
const KEY_BYTES: &[u8; 64] = include_bytes!(env!("HS_KEY_PATH_ABS"));
#[cfg(test)]
const KEY_BYTES: &[u8; 64] = include_bytes!("../tests/fixtures/hs_identity.key");

#[cfg(not(test))]
const CLIENT_AUTH_PUB: &str = include_str!(env!("HS_CLIENT_AUTH_PATH_ABS"));
#[cfg(test)]
const CLIENT_AUTH_PUB: &str = include_str!("../tests/fixtures/hs_client_auth.pub");

const NODE_ID: &str = env!("NODE_ID");

const MGMT_PORT: u16 = 80;

const TOR_MEMORY_LIMIT: usize = 256 << 20;

#[derive(Clone, Debug, Default, Serialize, Deserialize)]
struct Config {
    #[serde(default)]
    ports: BTreeMap<u16, String>,
}

#[derive(Clone, Debug, Serialize)]
struct HealthResponse {
    #[serde(flatten)]
    config: wire::NodeConfig,
    user: String,
    stats: host::Stats,
    #[serde(skip_serializing_if = "Option::is_none")]
    onion_status: Option<&'static str>,
}

/// The wire name of an onion service state. arti may add states, and those have no name.
fn onion_status(state: OnionState) -> Option<&'static str> {
    Some(match state {
        OnionState::Shutdown => "shutdown",
        OnionState::Bootstrapping => "bootstrapping",
        OnionState::DegradedReachable => "degraded_reachable",
        OnionState::DegradedUnreachable => "degraded_unreachable",
        OnionState::Running => "running",
        OnionState::Recovering => "recovering",
        OnionState::Broken => "broken",
        _ => return None,
    })
}

fn config_to_wire(cfg: &Config) -> wire::NodeConfig {
    wire::NodeConfig {
        ports: cfg
            .ports
            .iter()
            .map(|(p, t)| (p.to_string(), t.clone()))
            .collect(),
    }
}

fn config_from_wire(wire: wire::NodeConfig) -> Result<Config, String> {
    let mut ports = BTreeMap::new();
    let mut seen: BTreeMap<u16, String> = BTreeMap::new();
    for (key, target) in wire.ports {
        let port: u16 = key
            .parse()
            .ok()
            .filter(|p| *p != 0)
            .ok_or_else(|| format!("invalid onion port {key:?}"))?;
        if let Some(first) = seen.insert(port, key.clone()) {
            return Err(format!(
                "port {port} is listed twice: {first:?} and {key:?}"
            ));
        }
        if port == MGMT_PORT {
            return Err(format!("port {MGMT_PORT} is reserved for management"));
        }
        validate_target(&target)?;
        ports.insert(port, target);
    }
    Ok(Config { ports })
}

#[derive(Clone)]
struct AppState {
    config: Arc<RwLock<Config>>,
    onion_state: Arc<dyn Fn() -> OnionState + Send + Sync>,
}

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
    if let Err(e) = rt.block_on(run()) {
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

// By default arti sizes this from the host's memory, up to 8 GiB. Above the limit it closes the
// connections that hold the oldest data.
fn limit_tor_memory(config: &mut TorClientConfigBuilder) {
    config.system().memory().max(TOR_MEMORY_LIMIT);
}

async fn run() -> Result<(), Box<dyn std::error::Error>> {
    let expanded = keyfmt::identity_from_secret_bytes(KEY_BYTES)
        .expect("invalid key bytes in hs_identity.key");
    let keypair = HsIdKeypair::from(expanded);

    let nickname = HsNickname::new("node".to_string())?;

    host::resolve_user();
    let (ram_dir, _lock) = host::runtime_dir(NODE_ID)?;
    let mut config_builder = TorClientConfig::builder();
    limit_tor_memory(&mut config_builder);
    let storage = config_builder.storage();
    storage.cache_dir(CfgPath::new_literal(ram_dir.join("cache")));
    storage.state_dir(CfgPath::new_literal(ram_dir.join("state")));
    storage.permissions().dangerously_trust_everyone();
    storage
        .keystore()
        .primary()
        .kind(ExplicitOrAuto::Explicit(ArtiKeystoreKind::Ephemeral));
    // arti keeps spare exit circuits ready below this many open circuits. The node never opens
    // an exit stream.
    config_builder.preemptive_circuits().disable_at_threshold(0);
    let config = config_builder.build()?;

    let client = TorClient::create_bootstrapped(config).await?;

    let spec = HsIdKeypairSpecifier::new(nickname.clone());
    let _ = client
        .keymgr()?
        .insert(keypair, &spec, KeystoreSelector::Primary, true)?;

    let auth_pub = keyfmt::parse_client_auth_public(CLIENT_AUTH_PUB)
        .expect("invalid client auth public key in hs_client_auth.pub");
    let auth_nick = HsClientNickname::from_str(keyfmt::CLIENT_NICKNAME)?;

    let mut svc_builder = OnionServiceConfig::builder();
    svc_builder.nickname(nickname);
    svc_builder
        .restricted_discovery()
        .enabled(true)
        .static_keys()
        .access()
        .push((auth_nick, auth_pub));
    let svc_config = svc_builder.build()?;

    let (service, rend_requests) = client
        .launch_onion_service(svc_config)?
        .expect("onion service was disabled in config");

    let state = AppState {
        config: Arc::new(RwLock::new(Config::default())),
        onion_state: Arc::new(move || service.status().state()),
    };
    let control_app = control_router(state.clone());

    let stream_requests = handle_rend_requests(rend_requests);
    futures::pin_mut!(stream_requests);

    while let Some(stream_request) = stream_requests.next().await {
        let port = match stream_request.request() {
            IncomingStreamRequest::Begin(begin) => begin.port().get(),
            _ => continue,
        };

        let app = control_app.clone();
        let config = state.config.clone();

        if port == MGMT_PORT {
            tokio::spawn(async move {
                let Ok(stream) = stream_request.accept(Connected::new_empty()).await else {
                    return;
                };
                let io = TokioIo::new(stream);
                let service = TowerToHyperService::new(app);
                let _ = http1::Builder::new().serve_connection(io, service).await;
            });
            continue;
        }

        let target = config.read().await.ports.get(&port).cloned();
        let Some(target) = target else {
            continue;
        };
        tokio::spawn(async move {
            let Ok(stream) = stream_request.accept(Connected::new_empty()).await else {
                return;
            };
            if let Ok(t) = parse_target(&target) {
                match t.mode {
                    ProxyMode::Raw => proxy_to(stream, &t.addr).await,
                    ProxyMode::Http => proxy_http(stream, &t.addr, &t.authority).await,
                }
            }
        });
    }

    Ok(())
}

fn control_router(state: AppState) -> Router {
    let control = format!("/{NODE_ID}");
    let inventory = format!("/{NODE_ID}/inventory");
    let router = Router::new()
        .route(&control, get(get_config).post(update_config))
        .route(&inventory, get(get_inventory));
    #[cfg(feature = "debug-logging")]
    let router = router.layer(axum::middleware::from_fn(log_request));
    router.with_state(state)
}

#[cfg(feature = "debug-logging")]
async fn log_request(
    req: axum::extract::Request,
    next: axum::middleware::Next,
) -> axum::response::Response {
    let method = req.method().clone();
    let uri = req.uri().clone();
    let resp = next.run(req).await;
    tracing::info!(%method, %uri, status = %resp.status(), "request");
    resp
}

async fn get_config(State(state): State<AppState>) -> Result<Json<HealthResponse>, StatusCode> {
    let wire = {
        let cfg = state.config.read().await;
        config_to_wire(&cfg)
    };
    Ok(Json(HealthResponse {
        config: wire,
        user: host::user(),
        stats: read_host(host::stats).await?,
        onion_status: onion_status((state.onion_state)()),
    }))
}

/// Runs a host read off the async workers: it opens sensor files and may block.
async fn read_host<T: Send + 'static>(read: fn() -> T) -> Result<T, StatusCode> {
    tokio::task::spawn_blocking(read)
        .await
        .map_err(|_| StatusCode::INTERNAL_SERVER_ERROR)
}

async fn get_inventory() -> Result<Json<host::Inventory>, StatusCode> {
    read_host(host::inventory).await.map(Json)
}

async fn update_config(
    State(state): State<AppState>,
    Json(wire): Json<wire::NodeConfig>,
) -> Result<Json<wire::NodeConfig>, (StatusCode, String)> {
    #[cfg(feature = "debug-logging")]
    tracing::info!(?wire, "config push received");
    let cfg = config_from_wire(wire).map_err(|e| {
        #[cfg(feature = "debug-logging")]
        tracing::warn!(error = %e, "config push rejected");
        (StatusCode::BAD_REQUEST, e)
    })?;
    #[cfg(feature = "debug-logging")]
    tracing::info!(?cfg, "config applied");
    *state.config.write().await = cfg.clone();
    Ok(Json(config_to_wire(&cfg)))
}

#[cfg(test)]
#[path = "main_tests.rs"]
mod tests;
