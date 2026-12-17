// The onion service: it bootstraps arti with the embedded identity key, launches the
// service with restricted discovery, and dispatches each incoming stream either to the
// control API (the management port) or to the proxy target the pushed config names.

use std::str::FromStr as _;
use std::sync::Arc;

use arti_client::config::{CfgPath, TorClientConfigBuilder};
use arti_client::{TorClient, TorClientConfig};
use futures::StreamExt;
use hyper::server::conn::http1;
use hyper_util::rt::TokioIo;
use hyper_util::service::TowerToHyperService;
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

use crate::control::{AppState, control_router};
use crate::features::config::Config;
use crate::features::proxy::{ProxyMode, parse_target, proxy_http, proxy_to};
use crate::host;
use crate::{CLIENT_AUTH_PUB, KEY_BYTES, MGMT_PORT};

const TOR_MEMORY_LIMIT: usize = 256 << 20;

/// The wire name of an onion service state. arti may add states, and those have no name.
pub(crate) fn onion_status(state: OnionState) -> Option<&'static str> {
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

// By default arti sizes this from the host's memory, up to 8 GiB. Above the limit it closes the
// connections that hold the oldest data.
pub(crate) fn limit_tor_memory(config: &mut TorClientConfigBuilder) {
    config.system().memory().max(TOR_MEMORY_LIMIT);
}

pub(crate) async fn run() -> Result<(), Box<dyn std::error::Error>> {
    let expanded = keyfmt::identity_from_secret_bytes(KEY_BYTES)
        .expect("invalid key bytes in hs_identity.key");
    let keypair = HsIdKeypair::from(expanded);

    let nickname = HsNickname::new("node".to_string())?;

    host::resolve_user();
    let (ram_dir, _lock) = host::runtime_dir(crate::NODE_ID)?;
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
