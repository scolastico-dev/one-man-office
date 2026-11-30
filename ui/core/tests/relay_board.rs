//! Real native bridge -> encrypted records -> production Go relay/server.
use futures_util::{SinkExt, StreamExt};
use omo_ui_core::{
    Result,
    relay::{
        BoardEndpoint, BoardTransport, RelayClient, SecretStore, StreamMux, TransportStatus,
        wire::Route,
    },
};
use serde_json::{Value, json};
use std::{
    io::{BufRead, BufReader, Write},
    process::{Child, ChildStdin, ChildStdout, Command, Stdio},
    sync::{Arc, Mutex},
};
use tokio::{
    io::{AsyncBufReadExt, AsyncReadExt, AsyncWriteExt},
    net::TcpStream,
};
use tokio_tungstenite::tungstenite::{Message, client::IntoClientRequest};

#[derive(Default)]
struct Secrets(Mutex<Option<Vec<u8>>>);
impl SecretStore for Secrets {
    fn load(&self, _: &str) -> Result<Option<Vec<u8>>> {
        Ok(self.0.lock().unwrap().clone())
    }
    fn save(&self, _: &str, v: &[u8]) -> Result<()> {
        *self.0.lock().unwrap() = Some(v.to_vec());
        Ok(())
    }
}
struct Fixture {
    child: Child,
    input: Option<ChildStdin>,
    output: BufReader<ChildStdout>,
    info: Value,
}
impl Fixture {
    fn start() -> Self {
        let binary = std::env::var_os("OMO_UI_RELAY_FIXTURE")
            .expect("run node ui/scripts/relay-probe.mjs --board");
        let mut child = Command::new(binary)
            .args([
                "-test.run=^TestNativeRelayBoardFixture$",
                "-native-relay-fixture",
            ])
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .stderr(Stdio::inherit())
            .spawn()
            .unwrap();
        let input = child.stdin.take();
        let output = BufReader::new(child.stdout.take().unwrap());
        let mut f = Self {
            child,
            input,
            output,
            info: Value::Null,
        };
        f.info = f.response();
        f
    }
    fn response(&mut self) -> Value {
        let mut line = String::new();
        assert_ne!(
            self.output.read_line(&mut line).unwrap(),
            0,
            "fixture exited"
        );
        let r: Value = serde_json::from_str(&line).unwrap_or_else(|_| {
            drop(self.input.take());
            let mut details = String::new();
            std::io::Read::read_to_string(&mut self.output, &mut details).unwrap();
            panic!("fixture failed: {line}{details}")
        });
        assert_eq!(r["ok"], true, "fixture error: {}", r["error"]);
        r["data"].clone()
    }
    fn command(&mut self, c: Value) -> Value {
        let input = self.input.as_mut().unwrap();
        serde_json::to_writer(&mut *input, &c).unwrap();
        input.write_all(b"\n").unwrap();
        input.flush().unwrap();
        self.response()
    }
    fn route(&self) -> Route {
        Route::new(
            self.info["origin"].as_str().unwrap(),
            self.info["host_id"].as_str().unwrap(),
            true,
        )
        .unwrap()
    }
}
impl Drop for Fixture {
    fn drop(&mut self) {
        drop(self.input.take());
        let status = self.child.wait().unwrap();
        if !std::thread::panicking() {
            assert!(status.success());
        }
    }
}
async fn ready(board: &BoardTransport) {
    let mut status = board.subscribe();
    loop {
        if *status.borrow_and_update() == TransportStatus::Ready {
            return;
        }
        status.changed().await.unwrap();
    }
}
async fn unavailable(board: &BoardTransport) {
    let mut status = board.subscribe();
    loop {
        if matches!(
            *status.borrow_and_update(),
            TransportStatus::Reconnecting | TransportStatus::Unavailable
        ) {
            return;
        }
        status.changed().await.unwrap();
    }
}
async fn connect(endpoint: &BoardEndpoint, method: &str, path: &str, headers: &str) -> TcpStream {
    let mut socket = TcpStream::connect(endpoint.origin.trim_start_matches("http://"))
        .await
        .unwrap();
    socket
        .write_all(
            format!(
                "{method} {path} HTTP/1.1\r\nHost: {}\r\nAuthorization: {}\r\n{headers}\r\n",
                endpoint.origin.trim_start_matches("http://"),
                endpoint.authorization()
            )
            .as_bytes(),
        )
        .await
        .unwrap();
    socket
}
async fn response(
    endpoint: &BoardEndpoint,
    method: &str,
    path: &str,
    headers: &str,
    body: &[u8],
) -> (String, Vec<u8>) {
    let mut socket = connect(endpoint, method, path, headers).await;
    socket.write_all(body).await.unwrap();
    let mut bytes = Vec::new();
    socket.read_to_end(&mut bytes).await.unwrap();
    let n = bytes
        .windows(4)
        .position(|b| b == b"\r\n\r\n")
        .expect("HTTP response")
        + 4;
    (
        String::from_utf8(bytes[..n].to_vec()).unwrap(),
        bytes[n..].to_vec(),
    )
}
fn ok(header: &str) {
    assert!(header.starts_with("HTTP/1.1 200"), "{header}");
}
async fn event(reader: &mut tokio::io::BufReader<TcpStream>, needle: &str) -> String {
    let mut block = String::new();
    loop {
        let mut line = String::new();
        assert_ne!(reader.read_line(&mut line).await.unwrap(), 0, "SSE ended");
        block.push_str(&line);
        if line == "\n" || line == "\r\n" {
            if block.contains(needle) {
                return block;
            }
            block.clear();
        }
    }
}
type TerminalSocket =
    tokio_tungstenite::WebSocketStream<tokio_tungstenite::MaybeTlsStream<TcpStream>>;
async fn terminal(endpoint: &BoardEndpoint, id: &str) -> TerminalSocket {
    let target = format!(
        "{}/api/agents/{}/terminal",
        endpoint.origin.replacen("http://", "ws://", 1),
        id
    );
    let mut request = target.into_client_request().unwrap();
    request
        .headers_mut()
        .insert("Authorization", endpoint.authorization().parse().unwrap());
    request
        .headers_mut()
        .insert("Origin", endpoint.origin.parse().unwrap());
    request
        .headers_mut()
        .insert("Sec-WebSocket-Protocol", "omo".parse().unwrap());
    let (mut ws, reply) = tokio_tungstenite::connect_async(request).await.unwrap();
    assert_eq!(reply.headers()["Sec-WebSocket-Protocol"], "omo");
    loop {
        let r = ws.next().await.unwrap().unwrap();
        if r.to_text().is_ok_and(|s| s.contains("replay-end")) {
            break;
        }
    }
    ws
}
async fn paired(f: &mut Fixture, store: Arc<Secrets>) -> (RelayClient, BoardTransport) {
    let client = RelayClient::open(
        store,
        "board",
        f.route(),
        Some(f.info["admission"].as_str().unwrap().into()),
    )
    .unwrap();
    f.command(json!({"op":"begin"}));
    let pairing = client.begin_pair().await.unwrap();
    f.command(json!({"op":"pending"}));
    f.command(json!({"op":"accept","aid":pairing.info().aid,"pin":pairing.info().pin}));
    let board = BoardTransport::start(client.clone(), Some(pairing.accepted().await.unwrap()))
        .await
        .unwrap();
    ready(&board).await;
    (client, board)
}

#[tokio::test]
async fn real_board_assets_api_streamed_upload_sse_and_terminal_share_encryption() {
    let mut f = Fixture::start();
    let (_client, board) = paired(&mut f, Arc::new(Secrets::default())).await;
    let endpoint = board.endpoint();
    let (head, body) = response(endpoint, "GET", "/", "", b"").await;
    ok(&head);
    let html = String::from_utf8(body).unwrap();
    assert!(html.contains("<script type=\"module\""));
    let asset = html
        .split("src=\"")
        .find_map(|part| {
            part.starts_with("/assets/")
                .then(|| part.split('"').next().unwrap())
        })
        .unwrap();
    let (head, body) = response(endpoint, "GET", asset, "", b"").await;
    ok(&head);
    assert!(body.len() > 1000);
    let (head, body) = response(endpoint, "GET", "/api/me", "", b"").await;
    ok(&head);
    assert_eq!(
        serde_json::from_slice::<Value>(&body).unwrap()["actor"]["role"],
        "user"
    );

    // A valid raw PNG, sent using real chunked framing, crosses many stream
    // credit windows. No buffered HTTP adapter can substitute for this path.
    let png = include_bytes!("../../src-tauri/icons/icon.png");
    let mut upload=connect(endpoint,"POST",&format!("/api/tickets/{}/images",f.info["ticket"]),"Transfer-Encoding: chunked\r\nContent-Type: application/octet-stream\r\nOmo-Image-Name: native.png\r\n").await;
    let mut upload_body = Vec::new();
    // PNG accepts trailing bytes; preserve those too, beyond 64 KiB.
    upload_body.extend_from_slice(png);
    upload_body.extend(vec![0x53; 150_000]);
    for chunk in upload_body.chunks(4096) {
        upload
            .write_all(format!("{:x}\r\n", chunk.len()).as_bytes())
            .await
            .unwrap();
        upload.write_all(chunk).await.unwrap();
        upload.write_all(b"\r\n").await.unwrap();
    }
    upload.write_all(b"0\r\n\r\n").await.unwrap();
    let mut uploaded = Vec::new();
    upload.read_to_end(&mut uploaded).await.unwrap();
    assert!(
        uploaded.starts_with(b"HTTP/1.1 201"),
        "{}",
        String::from_utf8_lossy(&uploaded)
    );
    let n = uploaded.windows(4).position(|b| b == b"\r\n\r\n").unwrap() + 4;
    let image: Value = serde_json::from_slice(&uploaded[n..]).unwrap();
    let (head, body) = response(
        endpoint,
        "GET",
        &format!("/api/images/{}/content", image["id"].as_str().unwrap()),
        "",
        b"",
    )
    .await;
    ok(&head);
    assert_eq!(body, upload_body);

    let mut sse = tokio::io::BufReader::new(connect(endpoint, "GET", "/api/events", "").await);
    event(&mut sse, "retry: 3000").await;
    let (head, _) = response(
        endpoint,
        "PUT",
        "/api/server/paused",
        "Content-Type: application/json\r\nContent-Length: 15\r\n",
        br#"{"paused":true}"#,
    )
    .await;
    ok(&head);
    let live = event(&mut sse, "event: server.paused").await;
    let id = live
        .lines()
        .find_map(|line| line.strip_prefix("id: "))
        .unwrap();
    drop(sse);
    let (head, _) = response(
        endpoint,
        "PUT",
        "/api/server/paused",
        "Content-Type: application/json\r\nContent-Length: 16\r\n",
        br#"{"paused":false}"#,
    )
    .await;
    ok(&head);
    let mut sse = tokio::io::BufReader::new(
        connect(
            endpoint,
            "GET",
            "/api/events",
            &format!("Last-Event-ID: {id}\r\n"),
        )
        .await,
    );
    event(&mut sse, "event: server.paused").await;
    let mut resync = tokio::io::BufReader::new(
        connect(endpoint, "GET", "/api/events?since=999999999999", "").await,
    );
    event(&mut resync, "event: resync").await;

    let mut ws = terminal(endpoint, f.info["terminal"].as_str().unwrap()).await;
    ws.send(Message::Binary(b"typed".to_vec().into()))
        .await
        .unwrap();
    loop {
        let r = ws.next().await.unwrap().unwrap();
        if r.to_text().is_ok_and(|s| s.contains("input-ack")) {
            break;
        }
    }
    assert_eq!(f.command(json!({"op":"typed"})), "typed");
    ws.send(Message::Text(
        r#"{"type":"message","id":7,"text":"hello","keys":"\r"}"#.into(),
    ))
    .await
    .unwrap();
    loop {
        let r = ws.next().await.unwrap().unwrap();
        if r.to_text().is_ok_and(|s| s.contains("message-ack")) {
            assert!(safely_text(&r).contains("\"id\":7"));
            break;
        }
    }
    assert_eq!(f.command(json!({"op":"typed"})), "typedhello\r");
    f.command(json!({"op":"output"}));
    loop {
        let r = ws.next().await.unwrap().unwrap();
        if let Message::Binary(bytes) = r {
            if bytes.windows(19).any(|b| b == b"native relay output") {
                break;
            }
        }
    }
    ws.close(None).await.unwrap();
    drop(ws);
    drop(sse);
    drop(resync);
    board.close().await;
    assert_eq!(board.status(), TransportStatus::Stopped);
    assert!(
        TcpStream::connect(endpoint.origin.trim_start_matches("http://"))
            .await
            .is_err()
    );
}
fn safely_text(r: &Message) -> &str {
    r.to_text().unwrap()
}

#[tokio::test]
async fn crossed_full_closes_reuse_native_and_real_go_host_slots() {
    let mut f = Fixture::start();
    let client = RelayClient::open(
        Arc::new(Secrets::default()),
        "crossed-closes",
        f.route(),
        Some(f.info["admission"].as_str().unwrap().into()),
    )
    .unwrap();
    f.command(json!({"op":"begin"}));
    let pairing = client.begin_pair().await.unwrap();
    f.command(json!({"op":"pending"}));
    f.command(json!({"op":"accept","aid":pairing.info().aid,"pin":pairing.info().pin}));
    let mux = StreamMux::new(pairing.accepted().await.unwrap());
    let request = b"GET /api/me HTTP/1.1\r\nHost: omo-relay.invalid\r\nConnection: close\r\n\r\n";
    // Leave a response unread on an unrelated stream throughout the churn.
    let mut other = mux.open().await.unwrap();
    other.write_all(request).await.unwrap();
    for iteration in 0..160 {
        let mut stream = mux.open().await.expect("same authenticated session");
        stream.write_all(request).await.unwrap();
        let mut response = Vec::new();
        stream.read_to_end(&mut response).await.unwrap();
        assert!(response.starts_with(b"HTTP/1.1 200"));
        // Receiving EOF is the exact barrier: production net/http has fully
        // closed its Conn and its FIN has reached the native stream machine.
        stream.write_all(b"crossed close").await.unwrap();
        if iteration % 2 == 0 {
            // No yield between queueing these bytes and Drop: cancellation
            // must discard pending output instead of queuing a blocked FIN.
            drop(stream);
        } else {
            // Commit data and FIN before Drop. The closed host must drain the
            // crossed bytes and return credit; a late reset could target an
            // already gracefully retired id. More than 64 of EACH lifecycle
            // must complete without reconnecting or exhausting either mux.
            stream.flush().await.unwrap();
            stream.shutdown().await.unwrap();
            drop(stream);
        }
    }
    let mut response = Vec::new();
    other.read_to_end(&mut response).await.unwrap();
    assert!(response.starts_with(b"HTTP/1.1 200"));
    drop(other);
    mux.close().await;
}

#[tokio::test]
async fn bridge_recovers_after_host_and_relay_loss_without_pairing_and_revocation_stays_visible() {
    let mut f = Fixture::start();
    let store = Arc::new(Secrets::default());
    let (client, board) = paired(&mut f, store.clone()).await;
    let id = client.identity_id().unwrap();
    let origin = board.endpoint().origin.clone();
    let mut ws = terminal(board.endpoint(), f.info["terminal"].as_str().unwrap()).await;
    ws.send(Message::Binary(b"before-loss".to_vec().into()))
        .await
        .unwrap();
    loop {
        let r = ws.next().await.unwrap().unwrap();
        if r.to_text().is_ok_and(|s| s.contains("input-ack")) {
            break;
        }
    }
    assert_eq!(f.command(json!({"op":"typed"})), "before-loss");
    let body = br#"{"body":"uncertain-once"}"#;
    let mut uncertain = connect(
        board.endpoint(),
        "POST",
        &format!("/api/tickets/{}/comments", f.info["ticket"]),
        &format!(
            "Content-Type: application/json\r\nContent-Length: {}\r\n",
            body.len()
        ),
    )
    .await;
    uncertain.write_all(body).await.unwrap();
    // Observe committed storage through the control pipe, leaving the caller's
    // HTTP response unread. Reconnect must not resend an uncertain mutation.
    let (returned, count) = tokio::task::spawn_blocking(move || {
        let count = f.command(json!({"op":"wait-write"}));
        (f, count)
    })
    .await
    .unwrap();
    f = returned;
    assert_eq!(count, 1);
    f.command(json!({"op":"stop-host"}));
    unavailable(&board).await;
    // A failed reconnect before host re-registration must keep retrying.
    let mut status = board.subscribe();
    loop {
        if *status.borrow_and_update() == TransportStatus::Unavailable {
            break;
        }
        status.changed().await.unwrap();
    }
    let (head, _) = response(
        board.endpoint(),
        "POST",
        "/api/tickets",
        "Content-Type: application/json\r\nContent-Length: 2\r\n",
        b"{}",
    )
    .await;
    assert!(head.starts_with("HTTP/1.1 503"));
    f.info = f.command(json!({"op":"start-host"}));
    ready(&board).await;
    assert_eq!(board.endpoint().origin, origin);
    assert_eq!(f.command(json!({"op":"write-count"})), 1);
    assert_eq!(f.command(json!({"op":"typed"})), "");
    drop(ws);
    drop(uncertain);

    let (head, _) = response(board.endpoint(), "GET", "/api/me", "", b"").await;
    ok(&head);
    assert_eq!(f.command(json!({"op":"write-count"})), 1);
    f.command(json!({"op":"stop-relay"}));
    unavailable(&board).await;
    f.command(json!({"op":"start-relay"}));
    ready(&board).await;
    let (head, _) = response(board.endpoint(), "GET", "/api/me", "", b"").await;
    ok(&head);
    board.close().await;
    let client = RelayClient::restore(store, "board", f.route()).unwrap();
    assert_eq!(client.identity_id().unwrap(), id);
    let board = BoardTransport::start(client, None).await.unwrap();
    ready(&board).await;
    f.command(json!({"op":"revoke","ui_id":id}));
    unavailable(&board).await;
    let (head, _) = response(board.endpoint(), "GET", "/api/me", "", b"").await;
    assert!(head.starts_with("HTTP/1.1 503"));
    board.close().await;
}

#[tokio::test]
async fn native_setup_owner_accepts_then_loads_and_restores_saved_trust() {
    use omo_ui_core::relay::{RelayConnection, RelayPhase};
    let mut f = Fixture::start();
    let store = Arc::new(Secrets::default());
    let client = RelayClient::open(
        store.clone(),
        "setup",
        f.route(),
        Some(f.info["admission"].as_str().unwrap().into()),
    )
    .unwrap();
    let identity = client.identity_id().unwrap();
    f.command(json!({"op":"begin"}));
    let owner = RelayConnection::start(client, true);
    let mut state = owner.subscribe();
    loop {
        if state.borrow_and_update().phase == RelayPhase::AwaitingAccept {
            break;
        }
        state.changed().await.unwrap();
    }
    let info = state.borrow().pairing.clone().unwrap();
    assert_eq!(info.pin.len(), 6);
    assert_eq!(
        omo_ui_core::relay::wire::unb64(&info.public_key)
            .unwrap()
            .len(),
        1184
    );
    f.command(json!({"op":"pending"}));
    f.command(json!({"op":"accept","aid":info.aid,"pin":info.pin}));
    loop {
        if state.borrow_and_update().phase == RelayPhase::Ready {
            break;
        }
        state.changed().await.unwrap();
    }
    assert!(state.borrow().pairing.is_none());
    let endpoint = owner.endpoint().unwrap();
    let (head, body) = response(&endpoint, "GET", "/", "", b"").await;
    ok(&head);
    assert!(
        String::from_utf8(body)
            .unwrap()
            .contains("<script type=\"module\"")
    );
    owner.close().await;
    assert!(
        TcpStream::connect(endpoint.origin.trim_start_matches("http://"))
            .await
            .is_err()
    );
    drop(owner);
    let saved = RelayClient::restore(store, "setup", f.route()).unwrap();
    assert_eq!(saved.identity_id().unwrap(), identity);
    let owner = RelayConnection::start(saved, false);
    let mut state = owner.subscribe();
    loop {
        if state.borrow_and_update().phase == RelayPhase::Ready {
            break;
        }
        state.changed().await.unwrap();
    }
    let endpoint = owner.endpoint().unwrap();
    let (head, _) = response(&endpoint, "GET", "/api/me", "", b"").await;
    ok(&head);
    owner.close().await;
}

// The Android app reaches omo's apps through the relay: the private SOCKS listener carries a
// `.omo` connection through the board transport to the real Go server's registered-forward tunnel.
#[tokio::test]
async fn registered_app_is_reached_through_the_relay_by_the_apps_listener() {
    use omo_ui_core::{Auth, Config, ForwardConnector, ForwardListener, Mode, NotificationMode};
    let mut f = Fixture::start();
    let (_client, board) = paired(&mut f, Arc::new(Secrets::default())).await;
    let endpoint = board.endpoint();
    let upstream = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
    let port = upstream.local_addr().unwrap().port();
    let app = tokio::spawn(async move {
        let (mut tcp, _) = upstream.accept().await.unwrap();
        let mut seen = vec![0; 4096];
        let n = tcp.read(&mut seen).await.unwrap();
        let request = String::from_utf8_lossy(&seen[..n]).to_string();
        let body = format!("app saw: {}", request.lines().next().unwrap());
        tcp.write_all(
            format!(
                "HTTP/1.1 200 OK\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{body}",
                body.len()
            )
            .as_bytes(),
        )
        .await
        .unwrap();
    });
    let json_headers = |body: &str| {
        format!(
            "Content-Type: application/json\r\nContent-Length: {}\r\n",
            body.len()
        )
    };
    let create =
        json!({"host":"127.0.0.1","port":port,"name":"Demo App","start_path":"/start?q=1"})
            .to_string();
    let (head, body) = response(
        endpoint,
        "POST",
        "/api/proxy/forwards",
        &json_headers(&create),
        create.as_bytes(),
    )
    .await;
    assert!(head.starts_with("HTTP/1.1 201"), "{head}");
    let forward: Value = serde_json::from_slice(&body).unwrap();
    let id = forward["id"].as_str().unwrap().to_string();

    // Open names the tunnel address, which the app opens instead of the relay-virtual browser address.
    let (head, body) = response(
        endpoint,
        "POST",
        &format!("/api/proxy/forwards/{id}/open"),
        &json_headers("{}"),
        b"{}",
    )
    .await;
    ok(&head);
    let opened: Value = serde_json::from_slice(&body).unwrap();
    let host = format!("demo-app-{id}.omo");
    assert_eq!(opened["tunnel_url"], format!("http://{host}/start?q=1"));

    let connector = ForwardConnector::new(
        &Config {
            id: Config::new_id(),
            mode: Mode::Direct,
            origin: endpoint.origin.clone(),
            host_id: String::new(),
            relay_provider: String::new(),
            relay_allow_loopback_http: false,
            auth: Auth::Basic,
            username: endpoint.username.clone(),
            notifications: false,
            notification_mode: NotificationMode::Background,
            remember: false,
            stop_with_window: false,
            auto_connect: true,
            device_name: String::new(),
            ports: Default::default(),
            terminal: false,
        },
        &endpoint.password,
    )
    .unwrap();
    let listener = ForwardListener::apps(connector).await.unwrap();
    let mut socks = TcpStream::connect(listener.address()).await.unwrap();
    socks.write_all(&[5, 1, 0]).await.unwrap();
    let mut method = [0; 2];
    socks.read_exact(&mut method).await.unwrap();
    assert_eq!(method, [5, 0]);
    let mut connect = vec![5, 1, 0, 3, host.len() as u8];
    connect.extend(host.as_bytes());
    connect.extend(80u16.to_be_bytes());
    socks.write_all(&connect).await.unwrap();
    let mut reply = [0; 10];
    socks.read_exact(&mut reply).await.unwrap();
    assert_eq!(reply[1], 0, "SOCKS refused the app");
    socks
        .write_all(
            format!("GET /start?q=1 HTTP/1.1\r\nHost: {host}\r\nConnection: close\r\n\r\n")
                .as_bytes(),
        )
        .await
        .unwrap();
    let mut answer = Vec::new();
    socks.read_to_end(&mut answer).await.unwrap();
    let answer = String::from_utf8_lossy(&answer);
    assert!(answer.starts_with("HTTP/1.1 200"), "{answer}");
    assert!(
        answer.ends_with("app saw: GET /start?q=1 HTTP/1.1"),
        "{answer}"
    );
    app.await.unwrap();
    listener.stop().await.unwrap();
}

#[tokio::test]
async fn proxy_browser_reaches_core_localhost_through_the_encrypted_relay() {
    use omo_ui_core::{Auth, Config, ForwardConnector, ForwardListener, Mode, NotificationMode};
    let mut f = Fixture::start();
    let (_client, board) = paired(&mut f, Arc::new(Secrets::default())).await;
    let endpoint = board.endpoint();
    let upstream = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
    let port = upstream.local_addr().unwrap().port();
    let app = tokio::spawn(async move {
        let (mut tcp, _) = upstream.accept().await.unwrap();
        let mut request = Vec::new();
        while !request.ends_with(b"\r\n\r\n") {
            request.push(tcp.read_u8().await.unwrap());
        }
        assert_eq!(
            request,
            b"GET /asset?q=%2F HTTP/1.1\r\nHost: core-only.test\r\nConnection: close\r\n\r\n"
        );
        tcp.write_all(
            b"HTTP/1.1 200 OK\r\nContent-Length: 11\r\nConnection: close\r\n\r\ncore target",
        )
        .await
        .unwrap();
    });
    let connector = ForwardConnector::new(
        &Config {
            id: Config::new_id(),
            mode: Mode::Direct,
            origin: endpoint.origin.clone(),
            host_id: String::new(),
            relay_allow_loopback_http: false,
            relay_provider: String::new(),
            auth: Auth::Basic,
            username: endpoint.username.clone(),
            notifications: false,
            notification_mode: NotificationMode::Background,
            remember: false,
            stop_with_window: false,
            auto_connect: true,
            device_name: String::new(),
            ports: Default::default(),
            terminal: false,
        },
        &endpoint.password,
    )
    .unwrap();
    let listener = ForwardListener::browser(connector).await.unwrap();
    let mut socks = TcpStream::connect(listener.address()).await.unwrap();
    socks.write_all(&[5, 1, 0]).await.unwrap();
    let mut method = [0; 2];
    socks.read_exact(&mut method).await.unwrap();
    assert_eq!(method, [5, 0]);
    let mut connect = vec![5, 1, 0, 3, 9];
    connect.extend(b"localhost");
    connect.extend(port.to_be_bytes());
    socks.write_all(&connect).await.unwrap();
    let mut reply = [0; 10];
    socks.read_exact(&mut reply).await.unwrap();
    assert_eq!(reply[1], 0);
    socks
        .write_all(
            b"GET /asset?q=%2F HTTP/1.1\r\nHost: core-only.test\r\nConnection: close\r\n\r\n",
        )
        .await
        .unwrap();
    let mut response = Vec::new();
    socks.read_to_end(&mut response).await.unwrap();
    assert_eq!(
        response,
        b"HTTP/1.1 200 OK\r\nContent-Length: 11\r\nConnection: close\r\n\r\ncore target"
    );
    listener.stop().await.unwrap();
    app.await.unwrap();
}
