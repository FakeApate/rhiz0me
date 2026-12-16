use std::io;
use std::time::Duration;

use hyper_util::rt::TokioIo;
use tokio::net::TcpStream;

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub(crate) enum ProxyMode {
    Raw,
    Http,
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub(crate) struct ProxyTarget {
    pub(crate) mode: ProxyMode,
    pub(crate) addr: String,
    pub(crate) authority: String,
}

pub(crate) fn parse_target(target: &str) -> Result<ProxyTarget, String> {
    let (mode, hostport) = if let Some(rest) = target.strip_prefix("http://") {
        (ProxyMode::Http, rest)
    } else if target.contains("://") {
        return Err(format!(
            "target {target:?}: only http:// is supported for Host-rewriting forwards; \
             use a bare host:port for raw TCP/TLS"
        ));
    } else {
        (ProxyMode::Raw, target)
    };

    let (host, port) = hostport
        .rsplit_once(':')
        .ok_or_else(|| format!("target {target:?} must be host:port"))?;
    if host.is_empty() {
        return Err(format!("target {target:?} has no host"));
    }
    let port: u16 = port
        .parse()
        .map_err(|_| format!("target {target:?} has an invalid port"))?;

    let authority = if port == 80 {
        host.to_string()
    } else {
        hostport.to_string()
    };
    Ok(ProxyTarget {
        mode,
        addr: hostport.to_string(),
        authority,
    })
}

pub(crate) fn validate_target(target: &str) -> Result<(), String> {
    parse_target(target).map(|_| ())
}

/// How long a proxied connection waits for its upstream to accept.
const CONNECT_TIMEOUT: Duration = Duration::from_secs(10);

async fn connect_upstream(addr: &str) -> io::Result<TcpStream> {
    let upstream = tokio::time::timeout(CONNECT_TIMEOUT, TcpStream::connect(addr)).await??;
    // A request arrives in Tor cells. With Nagle's algorithm each small write would wait for
    // the upstream's delayed acknowledgement of the previous one.
    upstream.set_nodelay(true)?;
    Ok(upstream)
}

pub(crate) async fn proxy_to<S>(mut downstream: S, target: &str)
where
    S: tokio::io::AsyncRead + tokio::io::AsyncWrite + Unpin,
{
    if let Ok(mut upstream) = connect_upstream(target).await {
        let _ = tokio::io::copy_bidirectional(&mut downstream, &mut upstream).await;
    }
}

pub(crate) async fn proxy_http<S>(downstream: S, addr: &str, authority: &str)
where
    S: tokio::io::AsyncRead + tokio::io::AsyncWrite + Unpin + Send + 'static,
{
    use hyper::body::Incoming;
    use hyper::header::{HOST, HeaderValue};
    use hyper::service::service_fn;
    use hyper::{Request, Response};

    #[derive(Debug)]
    enum ProxyErr {
        Io(std::io::Error),
        Hyper(hyper::Error),
    }
    impl std::fmt::Display for ProxyErr {
        fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
            match self {
                ProxyErr::Io(e) => write!(f, "io: {e}"),
                ProxyErr::Hyper(e) => write!(f, "hyper: {e}"),
            }
        }
    }
    impl std::error::Error for ProxyErr {}
    impl From<std::io::Error> for ProxyErr {
        fn from(e: std::io::Error) -> Self {
            ProxyErr::Io(e)
        }
    }
    impl From<hyper::Error> for ProxyErr {
        fn from(e: hyper::Error) -> Self {
            ProxyErr::Hyper(e)
        }
    }

    let addr = addr.to_string();
    let authority = authority.to_string();
    // One upstream connection per downstream connection, reused across its keep-alive
    // requests and reopened when the upstream closes it. The server side serves one
    // request at a time, so holding the lock across a request never blocks another.
    let upstream: std::sync::Arc<
        tokio::sync::Mutex<Option<hyper::client::conn::http1::SendRequest<Incoming>>>,
    > = Default::default();

    let service = service_fn(move |mut req: Request<Incoming>| {
        let addr = addr.clone();
        let authority = authority.clone();
        let upstream = upstream.clone();
        async move {
            if let Ok(v) = HeaderValue::from_str(&authority) {
                req.headers_mut().insert(HOST, v);
            }
            let downstream_upgrade = hyper::upgrade::on(&mut req);

            let mut slot = upstream.lock().await;
            let reusable = match slot.as_mut() {
                Some(sender) => sender.ready().await.is_ok(),
                None => false,
            };
            if !reusable {
                let tcp = connect_upstream(&addr).await?;
                let (sender, conn) =
                    hyper::client::conn::http1::handshake(TokioIo::new(tcp)).await?;
                tokio::spawn(async move {
                    let _ = conn.with_upgrades().await;
                });
                *slot = Some(sender);
            }
            let sender = slot.as_mut().expect("upstream sender set above");

            let mut resp = sender.send_request(req).await?;

            if resp.status() == hyper::StatusCode::SWITCHING_PROTOCOLS {
                let upstream_upgrade = hyper::upgrade::on(&mut resp);
                tokio::spawn(async move {
                    let (down, up) = match tokio::join!(downstream_upgrade, upstream_upgrade) {
                        (Ok(down), Ok(up)) => (down, up),
                        _ => return,
                    };
                    let mut down = TokioIo::new(down);
                    let mut up = TokioIo::new(up);
                    let _ = tokio::io::copy_bidirectional(&mut down, &mut up).await;
                });
            }

            Ok::<Response<Incoming>, ProxyErr>(resp)
        }
    });

    let _ = hyper::server::conn::http1::Builder::new()
        .serve_connection(TokioIo::new(downstream), service)
        .with_upgrades()
        .await;
}

#[cfg(test)]
#[path = "proxy_tests.rs"]
mod tests;
