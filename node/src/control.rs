// The control API served on the management port. Each feature contributes its own
// routes, so adding one is a module plus a line in control_router.

use std::sync::Arc;

use axum::Router;
use axum::http::StatusCode;
use tokio::sync::RwLock;
use tor_hsservice::status::State as OnionState;

use crate::features;
use crate::features::config::Config;

/// What every control handler shares: the pushed port config, and a read of the onion
/// service's current state.
#[derive(Clone)]
pub(crate) struct AppState {
    pub(crate) config: Arc<RwLock<Config>>,
    pub(crate) onion_state: Arc<dyn Fn() -> OnionState + Send + Sync>,
}

pub(crate) fn control_router(state: AppState) -> Router {
    let router = Router::new()
        .merge(features::config::routes())
        .merge(features::inventory::routes());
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

/// Runs a host read off the async workers: it opens sensor files and may block.
pub(crate) async fn read_host<T: Send + 'static>(read: fn() -> T) -> Result<T, StatusCode> {
    tokio::task::spawn_blocking(read)
        .await
        .map_err(|_| StatusCode::INTERNAL_SERVER_ERROR)
}
