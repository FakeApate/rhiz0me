use super::{NODE_ID, host, install_crypto_provider, wire};
use crate::control::{AppState, control_router};
use crate::features::config::{Config, HealthResponse, config_from_wire};
use crate::tor::{limit_tor_memory, onion_status};
use arti_client::TorClientConfig;
use axum::body::{Body, to_bytes};
use axum::http::{Method, Request, StatusCode};
use std::sync::Arc;
use tokio::sync::RwLock;
use tor_hsservice::status::State as OnionState;
use tower::ServiceExt as _;

// TorClient panics at startup when no rustls CryptoProvider is installed.
#[test]
fn rustls_crypto_provider_is_installed() {
    install_crypto_provider();
    assert!(rustls::crypto::CryptoProvider::get_default().is_some());
}

#[test]
fn tor_buffers_are_limited() {
    let mut builder = TorClientConfig::builder();
    limit_tor_memory(&mut builder);
    let config = format!("{:?}", builder.build().unwrap());
    assert!(config.contains("268435456"), "{config}");
}

fn temp_state() -> AppState {
    AppState {
        config: Arc::new(RwLock::new(Config::default())),
        onion_state: Arc::new(|| OnionState::DegradedReachable),
    }
}

fn control_uri() -> String {
    format!("/{NODE_ID}")
}

async fn get_json(app: &axum::Router, path: &str) -> serde_json::Value {
    let resp = app
        .clone()
        .oneshot(Request::builder().uri(path).body(Body::empty()).unwrap())
        .await
        .unwrap();
    let bytes = to_bytes(resp.into_body(), usize::MAX).await.unwrap();
    serde_json::from_slice(&bytes).unwrap()
}

async fn post_json(app: &axum::Router, path: &str, body: &str) -> (StatusCode, serde_json::Value) {
    let resp = app
        .clone()
        .oneshot(
            Request::builder()
                .method(Method::POST)
                .uri(path)
                .header("content-type", "application/json")
                .body(Body::from(body.to_string()))
                .unwrap(),
        )
        .await
        .unwrap();
    let status = resp.status();
    let bytes = to_bytes(resp.into_body(), usize::MAX).await.unwrap();
    let json = serde_json::from_slice(&bytes).unwrap_or(serde_json::Value::Null);
    (status, json)
}

#[tokio::test]
async fn get_returns_default_config() {
    let app = control_router(temp_state());
    let body = get_json(&app, &control_uri()).await;
    assert_eq!(body["ports"], serde_json::json!({}));
    assert!(body["user"].is_string());
    assert!(body["stats"]["uptime_s"].is_number());
    assert_eq!(body["onion_status"], "degraded_reachable");
    assert!(body.get("host").is_none());
    assert!(body.get("nonce").is_none());
}

#[tokio::test]
async fn post_round_trips_config() {
    let app = control_router(temp_state());
    let body = r#"{"ports":{"8080":"127.0.0.1:3000"}}"#;
    let (status, saved) = post_json(&app, &control_uri(), body).await;
    assert_eq!(status, StatusCode::OK);
    assert_eq!(saved["ports"]["8080"], "127.0.0.1:3000");
    let got = get_json(&control_router(temp_state()), &control_uri()).await;
    assert_eq!(got["ports"], serde_json::json!({}));

    let app = control_router(temp_state());
    let (_, saved) = post_json(&app, &control_uri(), body).await;
    assert_eq!(saved["ports"]["8080"], "127.0.0.1:3000");
}

#[tokio::test]
async fn post_persists_for_next_get() {
    let app = control_router(temp_state());
    let body = r#"{"ports":{"8080":"127.0.0.1:3000"}}"#;
    let (status, _) = post_json(&app, &control_uri(), body).await;
    assert_eq!(status, StatusCode::OK);
    let got = get_json(&app, &control_uri()).await;
    assert_eq!(got["ports"]["8080"], "127.0.0.1:3000");
}

#[tokio::test]
async fn post_rejects_management_port() {
    let app = control_router(temp_state());
    let (status, _) = post_json(&app, &control_uri(), r#"{"ports":{"80":"127.0.0.1:9"}}"#).await;
    assert_eq!(status, StatusCode::BAD_REQUEST);
}

#[tokio::test]
async fn post_rejects_bad_target() {
    let app = control_router(temp_state());
    let (status, _) = post_json(&app, &control_uri(), r#"{"ports":{"8080":"https://x"}}"#).await;
    assert_eq!(status, StatusCode::BAD_REQUEST);
}

#[tokio::test]
async fn post_rejects_unknown_field() {
    let app = control_router(temp_state());
    let (status, _) = post_json(&app, &control_uri(), r#"{"ports":{},"unknown_field":"x"}"#).await;
    assert_eq!(status, StatusCode::UNPROCESSABLE_ENTITY);
}

#[test]
fn config_from_wire_validates_targets() {
    let wire = wire::NodeConfig {
        ports: [("8080".to_string(), "http://127.0.0.1:3000".to_string())]
            .into_iter()
            .collect(),
    };
    let cfg = config_from_wire(wire).expect("valid");
    assert_eq!(cfg.ports.get(&8080).unwrap(), "http://127.0.0.1:3000");

    let bad = wire::NodeConfig {
        ports: [("8080".to_string(), "127.0.0.1".to_string())]
            .into_iter()
            .collect(),
    };
    assert!(config_from_wire(bad).is_err());
}

fn wire_ports(pairs: &[(&str, &str)]) -> wire::NodeConfig {
    wire::NodeConfig {
        ports: pairs
            .iter()
            .map(|(k, v)| (k.to_string(), v.to_string()))
            .collect(),
    }
}

#[test]
fn config_from_wire_rejects_duplicate_ports() {
    let err = config_from_wire(wire_ports(&[
        ("8080", "127.0.0.1:1"),
        ("08080", "127.0.0.1:2"),
    ]))
    .unwrap_err();
    assert!(err.contains("listed twice"), "{err}");
    assert!(
        err.contains("\"8080\"") && err.contains("\"08080\""),
        "{err}"
    );
}

#[test]
fn config_from_wire_rejects_port_zero_and_out_of_range() {
    for key in ["0", "00", "65536", "-1", "", "x"] {
        let err = config_from_wire(wire_ports(&[(key, "127.0.0.1:1")])).expect_err(key);
        assert!(err.contains("invalid onion port"), "{key}: {err}");
    }
}

// Go's strconv.Atoi, which the Monitor uses, accepts a leading zero and a leading "+";
// the node must too so a config the Monitor accepts is never refused here.
#[test]
fn config_from_wire_accepts_leading_zero_and_plus() {
    let cfg = config_from_wire(wire_ports(&[
        ("08081", "127.0.0.1:1"),
        ("+8082", "127.0.0.1:2"),
    ]))
    .unwrap();
    assert!(cfg.ports.contains_key(&8081) && cfg.ports.contains_key(&8082));
}

fn schema_def(def: &str) -> serde_json::Value {
    let path = concat!(
        env!("CARGO_MANIFEST_DIR"),
        "/../contracts/node-protocol/messages.schema.json"
    );
    let schema: serde_json::Value =
        serde_json::from_str(&std::fs::read_to_string(path).unwrap()).unwrap();
    schema["$defs"][def].clone()
}

/// Checks that value, with every field set, has exactly the properties of a schema def.
fn assert_shape(def: &str, value: &serde_json::Value) {
    let keys = |v: &serde_json::Value| -> Vec<String> {
        let mut k: Vec<String> = v.as_object().expect(def).keys().cloned().collect();
        k.sort();
        k
    };
    assert_eq!(keys(value), keys(&schema_def(def)["properties"]), "{def}");
}

#[test]
fn health_matches_schema() {
    let body = serde_json::to_value(HealthResponse {
        config: wire::NodeConfig {
            ports: [("8080".to_string(), "127.0.0.1:1".to_string())].into(),
        },
        user: "node".to_string(),
        stats: host::Stats {
            uptime_s: Some(1),
            cpu_used_pct: Some(1.0),
            load1: Some(1.0),
            load5: Some(1.0),
            load15: Some(1.0),
            mem_total_bytes: Some(1),
            mem_used_bytes: Some(1),
            swap_total_bytes: Some(1),
            swap_used_bytes: Some(1),
            temperatures: vec![host::Temperature::default()],
        },
        onion_status: Some("running"),
    })
    .unwrap();
    assert_shape("HealthResponse", &body);
    assert_shape("HostStats", &body["stats"]);
    assert_shape("Temperature", &body["stats"]["temperatures"][0]);
}

#[test]
fn onion_status_names_match_schema() {
    use OnionState::*;
    let names = [
        Shutdown,
        Bootstrapping,
        DegradedReachable,
        DegradedUnreachable,
        Running,
        Recovering,
        Broken,
    ]
    .map(|s| onion_status(s).unwrap());
    let def = schema_def("HealthResponse");
    assert_eq!(
        serde_json::json!(names),
        def["properties"]["onion_status"]["enum"]
    );
}

#[test]
fn inventory_matches_schema() {
    let s = || Some("x".to_string());
    let board = || host::Board {
        vendor: s(),
        name: s(),
        version: s(),
        serial: s(),
    };
    let body = serde_json::to_value(host::Inventory {
        os: host::Os {
            name: s(),
            version: s(),
            kernel: s(),
            arch: s(),
        },
        cpu: host::Cpu {
            model: s(),
            cores: Some(1),
            threads: Some(1),
        },
        mem_total_bytes: Some(1),
        mainboard: board(),
        product: board(),
        disks: vec![host::Disk {
            kind: s(),
            ..Default::default()
        }],
        interfaces: vec![host::Interface::default()],
    })
    .unwrap();
    assert_shape("HostInventory", &body);
    assert_shape("HostOs", &body["os"]);
    assert_shape("HostCpu", &body["cpu"]);
    assert_shape("HostBoard", &body["mainboard"]);
    assert_shape("HostBoard", &body["product"]);
    assert_shape("HostDisk", &body["disks"][0]);
    assert_shape("HostInterface", &body["interfaces"][0]);
}

#[tokio::test]
async fn inventory_returns_hardware() {
    let app = control_router(temp_state());
    let body = get_json(&app, &format!("/{NODE_ID}/inventory")).await;
    assert!(body["cpu"]["threads"].is_number(), "{body}");
}

#[tokio::test]
async fn no_endpoint_reads_operator_supplied_paths() {
    let app = control_router(temp_state());
    let req = Request::builder()
        .uri(format!("/{NODE_ID}/sysinfo"))
        .body(Body::empty())
        .unwrap();
    let resp = app.oneshot(req).await.unwrap();
    assert_eq!(resp.status(), StatusCode::NOT_FOUND);
}

// No JSON-schema validator crate is a dependency, so this checks the schema's
// NodeConfig constraints (required, additionalProperties) against serde's behavior.
#[test]
fn node_config_matches_schema() {
    let def = schema_def("NodeConfig");
    assert_eq!(def["additionalProperties"], false);
    assert_eq!(def["required"], serde_json::json!(["ports"]));
    let props: Vec<&str> = def["properties"]
        .as_object()
        .unwrap()
        .keys()
        .map(String::as_str)
        .collect();
    assert_eq!(props, ["ports"]);

    let parse = |v: serde_json::Value| serde_json::from_value::<wire::NodeConfig>(v);
    assert!(parse(serde_json::json!({"ports": {"8080": "h:1"}})).is_ok());
    assert!(parse(serde_json::json!({"ports": {}, "inventory": ["/a"]})).is_err());
    assert!(parse(serde_json::json!({"ports": {}, "extra": 1})).is_err());
    assert!(parse(serde_json::json!({})).is_err());
    assert!(parse(serde_json::json!({"ports": {"1": 2}})).is_err());
}

// Without its vanguards feature arti builds onion circuits with the protection off and says nothing.
#[test]
fn onion_circuits_use_vanguards() {
    use arti_client::config::vanguards::VanguardConfig;
    let config = TorClientConfig::default();
    let vanguards: &VanguardConfig = config.as_ref();
    let mode = format!("{:?}", vanguards.mode());
    assert!(!mode.contains("Disabled"), "{mode}");
}
