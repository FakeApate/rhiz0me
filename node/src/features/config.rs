// The config feature: it serves the node's health view and accepts a pushed port map.

use std::collections::BTreeMap;

use axum::extract::State;
use axum::http::StatusCode;
use axum::routing::get;
use axum::{Json, Router};
use serde::{Deserialize, Serialize};

use crate::control::{AppState, read_host};
use crate::features::proxy::validate_target;
use crate::tor::onion_status;
use crate::wire;
use crate::{MGMT_PORT, NODE_ID, host};

#[derive(Clone, Debug, Default, Serialize, Deserialize)]
pub(crate) struct Config {
    #[serde(default)]
    pub(crate) ports: BTreeMap<u16, String>,
}

#[derive(Clone, Debug, Serialize)]
pub(crate) struct HealthResponse {
    #[serde(flatten)]
    pub(crate) config: wire::NodeConfig,
    pub(crate) user: String,
    pub(crate) stats: host::Stats,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub(crate) onion_status: Option<&'static str>,
}

pub(crate) fn routes() -> Router<AppState> {
    Router::new().route(&format!("/{NODE_ID}"), get(get_config).post(update_config))
}

pub(crate) fn config_to_wire(cfg: &Config) -> wire::NodeConfig {
    wire::NodeConfig {
        ports: cfg
            .ports
            .iter()
            .map(|(p, t)| (p.to_string(), t.clone()))
            .collect(),
    }
}

pub(crate) fn config_from_wire(wire: wire::NodeConfig) -> Result<Config, String> {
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
