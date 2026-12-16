use super::*;
use tokio::io::{AsyncReadExt as _, AsyncWriteExt as _};

#[test]
fn parse_target_raw_is_unchanged() {
    let t = parse_target("127.0.0.1:8080").unwrap();
    assert_eq!(t.mode, ProxyMode::Raw);
    assert_eq!(t.addr, "127.0.0.1:8080");
}

#[test]
fn parse_target_http_keeps_nondefault_port() {
    let t = parse_target("http://127.0.0.1:3000").unwrap();
    assert_eq!(t.mode, ProxyMode::Http);
    assert_eq!(t.addr, "127.0.0.1:3000");
    assert_eq!(t.authority, "127.0.0.1:3000");
}

#[test]
fn parse_target_http_omits_default_port() {
    let t = parse_target("http://intranet:80").unwrap();
    assert_eq!(t.mode, ProxyMode::Http);
    assert_eq!(t.addr, "intranet:80");
    assert_eq!(t.authority, "intranet");
}

#[test]
fn parse_target_http_handles_ipv6() {
    let t = parse_target("http://[::1]:3000").unwrap();
    assert_eq!(t.mode, ProxyMode::Http);
    assert_eq!(t.addr, "[::1]:3000");
    assert_eq!(t.authority, "[::1]:3000");
}

#[test]
fn parse_target_rejects_https() {
    assert!(parse_target("https://x:443").is_err());
}

#[test]
fn parse_target_rejects_other_scheme() {
    assert!(parse_target("ftp://x:21").is_err());
}

#[test]
fn parse_target_rejects_missing_port() {
    assert!(parse_target("http://nohost").is_err());
}

#[tokio::test]
async fn proxy_http_rewrites_host() {
    use std::time::Duration;

    let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
    let upstream_addr = listener.local_addr().unwrap();
    let authority = upstream_addr.to_string();
    let server = tokio::spawn(async move {
        let (mut sock, _) = listener.accept().await.unwrap();
        let mut buf = vec![0u8; 1024];
        let n = sock.read(&mut buf).await.unwrap();
        let head = String::from_utf8_lossy(&buf[..n]).into_owned();
        sock.write_all(b"HTTP/1.1 204 No Content\r\nContent-Length: 0\r\n\r\n")
            .await
            .unwrap();
        head
    });

    let (mut client, server_side) = tokio::io::duplex(4096);
    let connect = upstream_addr.to_string();
    let auth = authority.clone();
    tokio::spawn(async move { proxy_http(server_side, &connect, &auth).await });

    client
        .write_all(b"GET / HTTP/1.1\r\nHost: evil.onion\r\n\r\n")
        .await
        .unwrap();

    let head = tokio::time::timeout(Duration::from_secs(5), server)
        .await
        .expect("upstream received the request")
        .unwrap();
    let host_line = head
        .lines()
        .find(|l| l.to_ascii_lowercase().starts_with("host:"))
        .expect("a Host header reached the upstream");
    assert_eq!(host_line[5..].trim(), authority);
    assert!(!head.to_ascii_lowercase().contains("evil.onion"));

    let mut status = [0u8; 12];
    tokio::time::timeout(Duration::from_secs(5), client.read_exact(&mut status))
        .await
        .expect("response forwarded to client")
        .unwrap();
    assert_eq!(&status, b"HTTP/1.1 204");
}

#[tokio::test]
async fn proxy_http_tunnels_websocket_upgrade() {
    use std::time::Duration;

    let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
    let upstream_addr = listener.local_addr().unwrap();
    let authority = upstream_addr.to_string();
    let want_host = authority.clone();
    let server = tokio::spawn(async move {
        let (mut sock, _) = listener.accept().await.unwrap();

        let mut head = Vec::new();
        let mut byte = [0u8; 1];
        while !head.ends_with(b"\r\n\r\n") {
            let n = sock.read(&mut byte).await.unwrap();
            assert_ne!(n, 0, "upstream lost the connection before the head ended");
            head.push(byte[0]);
        }
        let head = String::from_utf8_lossy(&head).into_owned();
        let host_line = head
            .lines()
            .find(|l| l.to_ascii_lowercase().starts_with("host:"))
            .expect("a Host header reached the upstream");
        assert_eq!(host_line[5..].trim(), want_host);
        assert!(!head.to_ascii_lowercase().contains("evil.onion"));

        sock.write_all(
                b"HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n",
            )
            .await
            .unwrap();

        let mut buf = [0u8; 64];
        let n = sock.read(&mut buf).await.unwrap();
        sock.write_all(&buf[..n]).await.unwrap();
    });

    let (mut client, server_side) = tokio::io::duplex(4096);
    let connect = upstream_addr.to_string();
    let auth = authority.clone();
    tokio::spawn(async move { proxy_http(server_side, &connect, &auth).await });

    client
            .write_all(
                b"GET /ws HTTP/1.1\r\nHost: evil.onion\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nSec-WebSocket-Version: 13\r\n\r\n",
            )
            .await
            .unwrap();

    let mut resp_head = Vec::new();
    let mut byte = [0u8; 1];
    let read_head = async {
        while !resp_head.ends_with(b"\r\n\r\n") {
            let n = client.read(&mut byte).await.unwrap();
            assert_ne!(n, 0, "connection closed before the response head ended");
            resp_head.push(byte[0]);
        }
    };
    tokio::time::timeout(Duration::from_secs(5), read_head)
        .await
        .expect("response head forwarded to client");
    assert!(
        resp_head.starts_with(b"HTTP/1.1 101"),
        "expected a 101 response, got: {}",
        String::from_utf8_lossy(&resp_head)
    );

    let probe = b"ping-through-tunnel";
    client.write_all(probe).await.unwrap();
    let mut echoed = [0u8; 19];
    tokio::time::timeout(Duration::from_secs(5), client.read_exact(&mut echoed))
        .await
        .expect("tunneled bytes echoed back through the splice")
        .unwrap();
    assert_eq!(&echoed, probe);

    server.await.unwrap();
}

#[tokio::test]
async fn proxy_splices_to_target() {
    let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
    let addr = listener.local_addr().unwrap();
    tokio::spawn(async move {
        let (mut sock, _) = listener.accept().await.unwrap();
        let mut buf = [0u8; 64];
        let n = sock.read(&mut buf).await.unwrap();
        sock.write_all(buf[..n].to_ascii_uppercase().as_slice())
            .await
            .unwrap();
    });

    let (mut client, server_side) = tokio::io::duplex(1024);
    let target = addr.to_string();
    tokio::spawn(async move { proxy_to(server_side, &target).await });

    client.write_all(b"ping").await.unwrap();
    let mut out = [0u8; 4];
    client.read_exact(&mut out).await.unwrap();
    assert_eq!(&out, b"PING");
}

#[tokio::test]
async fn proxy_http_reuses_upstream_connection() {
    use std::sync::Arc;
    use std::sync::atomic::{AtomicUsize, Ordering};
    use std::time::Duration;

    let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
    let upstream_addr = listener.local_addr().unwrap().to_string();
    let accepted = Arc::new(AtomicUsize::new(0));
    let count = accepted.clone();
    tokio::spawn(async move {
        loop {
            let (sock, _) = listener.accept().await.unwrap();
            count.fetch_add(1, Ordering::SeqCst);
            tokio::spawn(async move {
                let svc = hyper::service::service_fn(|_req| async {
                    Ok::<_, std::convert::Infallible>(hyper::Response::new(String::new()))
                });
                let _ = hyper::server::conn::http1::Builder::new()
                    .serve_connection(hyper_util::rt::TokioIo::new(sock), svc)
                    .await;
            });
        }
    });

    let (mut client, server_side) = tokio::io::duplex(4096);
    let auth = upstream_addr.clone();
    tokio::spawn(async move { proxy_http(server_side, &upstream_addr, &auth).await });

    for _ in 0..2 {
        client
            .write_all(b"GET / HTTP/1.1\r\nHost: x\r\n\r\n")
            .await
            .unwrap();
        let mut buf = vec![0u8; 256];
        let n = tokio::time::timeout(Duration::from_secs(5), client.read(&mut buf))
            .await
            .expect("response forwarded")
            .unwrap();
        assert!(buf[..n].starts_with(b"HTTP/1.1 200"));
    }
    assert_eq!(
        accepted.load(Ordering::SeqCst),
        1,
        "two requests opened two upstream connections"
    );
}

#[tokio::test]
async fn upstream_sends_small_writes_at_once() {
    let l = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
    let addr = l.local_addr().unwrap().to_string();
    let upstream = connect_upstream(&addr).await.unwrap();
    assert!(upstream.nodelay().unwrap());
}

#[tokio::test]
async fn a_silent_upstream_times_out() {
    use std::time::Duration;
    // The kernel drops new connections to a listener whose queue is full.
    let socket = tokio::net::TcpSocket::new_v4().unwrap();
    socket.bind("127.0.0.1:0".parse().unwrap()).unwrap();
    let listener = socket.listen(1).unwrap();
    let addr = listener.local_addr().unwrap();
    let mut queued = Vec::new();
    while let Ok(conn) =
        tokio::time::timeout(Duration::from_millis(200), TcpStream::connect(addr)).await
    {
        queued.push(conn.unwrap());
    }

    tokio::time::pause(); // timers now fire as soon as nothing else runs
    let addr = addr.to_string();
    let got = tokio::time::timeout(Duration::from_secs(60), connect_upstream(&addr)).await;
    let err = got.expect("still waiting after a minute").unwrap_err();
    assert_eq!(err.kind(), io::ErrorKind::TimedOut);
}

async fn dead_addr() -> String {
    let l = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
    l.local_addr().unwrap().to_string()
}

// Reads until EOF or error, failing if that takes longer than 5s.
async fn read_to_end_bounded(client: &mut tokio::io::DuplexStream) -> Vec<u8> {
    let mut out = Vec::new();
    let _ = tokio::time::timeout(
        std::time::Duration::from_secs(5),
        client.read_to_end(&mut out),
    )
    .await
    .expect("client connection ended promptly");
    out
}

#[tokio::test]
async fn proxy_to_unreachable_upstream_closes_client() {
    let target = dead_addr().await;
    let (mut client, server_side) = tokio::io::duplex(1024);
    let task = tokio::spawn(async move { proxy_to(server_side, &target).await });
    assert!(read_to_end_bounded(&mut client).await.is_empty());
    task.await.expect("proxy_to did not panic");
}

// Current behavior: no 502 is written; the connection just ends without a response.
#[tokio::test]
async fn proxy_http_unreachable_upstream_closes_client() {
    let addr = dead_addr().await;
    let (mut client, server_side) = tokio::io::duplex(4096);
    let task = tokio::spawn(async move { proxy_http(server_side, &addr, "x").await });
    client
        .write_all(b"GET / HTTP/1.1\r\nHost: x\r\n\r\n")
        .await
        .unwrap();
    assert!(read_to_end_bounded(&mut client).await.is_empty());
    task.await.expect("proxy_http did not panic");
}

#[tokio::test]
async fn proxy_to_upstream_close_ends_client() {
    let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
    let target = listener.local_addr().unwrap().to_string();
    tokio::spawn(async move {
        let (mut sock, _) = listener.accept().await.unwrap();
        sock.write_all(b"partial").await.unwrap();
    });
    let (mut client, server_side) = tokio::io::duplex(1024);
    let task = tokio::spawn(async move { proxy_to(server_side, &target).await });
    assert_eq!(read_to_end_bounded(&mut client).await, b"partial");
    // The splice is half-closed: it stays up until the client also closes its side.
    drop(client);
    tokio::time::timeout(std::time::Duration::from_secs(5), task)
        .await
        .expect("proxy_to returned once the client closed")
        .expect("proxy_to did not panic");
}

// The upstream promises 100 body bytes, sends 5, and closes. The client sees the head and
// the partial body, then the connection ends; no error response is synthesized.
#[tokio::test]
async fn proxy_http_upstream_closes_mid_body_ends_client() {
    let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
    let addr = listener.local_addr().unwrap().to_string();
    tokio::spawn(async move {
        let (mut sock, _) = listener.accept().await.unwrap();
        let mut buf = [0u8; 1024];
        let _ = sock.read(&mut buf).await.unwrap();
        sock.write_all(b"HTTP/1.1 200 OK\r\nContent-Length: 100\r\n\r\nhello")
            .await
            .unwrap();
    });
    let (mut client, server_side) = tokio::io::duplex(4096);
    let auth = addr.clone();
    let task = tokio::spawn(async move { proxy_http(server_side, &addr, &auth).await });
    client
        .write_all(b"GET / HTTP/1.1\r\nHost: x\r\n\r\n")
        .await
        .unwrap();
    let got = read_to_end_bounded(&mut client).await;
    assert!(got.starts_with(b"HTTP/1.1 200"), "{got:?}");
    assert!(got.ends_with(b"hello"), "{got:?}");
    tokio::time::timeout(std::time::Duration::from_secs(5), task)
        .await
        .expect("proxy_http returned")
        .expect("proxy_http did not panic");
}
