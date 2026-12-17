// The inventory feature: it reports the host's hardware and OS.

use axum::http::StatusCode;
use axum::routing::get;
use axum::{Json, Router};

use crate::control::{AppState, read_host};
use crate::{NODE_ID, host};

pub(crate) fn routes() -> Router<AppState> {
    Router::new().route(&format!("/{NODE_ID}/inventory"), get(get_inventory))
}

async fn get_inventory() -> Result<Json<host::Inventory>, StatusCode> {
    read_host(host::inventory).await.map(Json)
}
