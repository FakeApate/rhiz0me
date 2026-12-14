#[allow(clippy::module_inception)]
pub mod proxy;

pub(crate) use proxy::{ProxyMode, parse_target, proxy_http, proxy_to, validate_target};
