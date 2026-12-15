use std::collections::HashMap;

use serde::{Deserialize, Serialize};

/// The node's mutable runtime config, held in memory and pushed by the Monitor as the
/// body of `POST /<id>`. The node is diskless: it forgets this on restart, and the
/// Monitor re-pushes the desired config on the next successful probe.
#[derive(Clone, Debug, Deserialize, Serialize)]
#[serde(deny_unknown_fields)]
pub struct NodeConfig {
    /// Onion virtual port (string key) to upstream target. A bare `host:port` is a
    /// raw byte splice; `http://host:port` forwards HTTP with a rewritten Host header.
    pub ports: HashMap<String, String>,
}
