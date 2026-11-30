#![cfg(not(target_os = "android"))]
//! The device channel against a scripted host: the wire contract of `ui.device.v1`.

use futures_util::{SinkExt, StreamExt};
use omo_ui_core::*;
use serde_json::{Value, json};
use std::{
    sync::{Arc, Mutex},
    time::Duration,
};
use tokio::{
    io::{AsyncReadExt, AsyncWriteExt},
    net::{TcpListener, TcpStream},
    sync::mpsc,
};
use tokio_tungstenite::{
    WebSocketStream, accept_hdr_async,
    tungstenite::{
        Message,
        handshake::server::{Request, Response},
    },
};

type Ws = WebSocketStream<TcpStream>;

struct Host {
    address: std::net::SocketAddr,
    controls: mpsc::UnboundedReceiver<Ws>,
    streams: mpsc::UnboundedReceiver<(String, Ws)>,
}
async fn host() -> Host {
    let listener = TcpListener::bind("127.0.0.1:0").await.unwrap();
    let address = listener.local_addr().unwrap();
    let (controls_tx, controls) = mpsc::unbounded_channel();
    let (streams_tx, streams) = mpsc::unbounded_channel();
    tokio::spawn(async move {
        loop {
            let (tcp, _) = listener.accept().await.unwrap();
            let (controls_tx, streams_tx) = (controls_tx.clone(), streams_tx.clone());
            tokio::spawn(async move {
                let seen = Arc::new(Mutex::new(String::new()));
                let record = seen.clone();
                let ws = accept_hdr_async(tcp, move |request: &Request, mut response: Response| {
                    let path = request.uri().path().to_string();
                    let protocol = if path == "/api/ui/device" {
                        "ui.device.v1"
                    } else {
                        "ui.device.stream.v1"
                    };
                    assert_eq!(request.headers()["sec-websocket-protocol"], protocol);
                    assert!(!request.headers().contains_key("origin"));
                    assert_eq!(request.headers()["authorization"], "Basic dXNlcjpwYXNz");
                    response
                        .headers_mut()
                        .insert("sec-websocket-protocol", protocol.parse().unwrap());
                    *record.lock().unwrap() = path;
                    Ok(response)
                })
                .await
                .unwrap();
                let path = seen.lock().unwrap().clone();
                if path == "/api/ui/device" {
                    let _ = controls_tx.send(ws);
                } else {
                    let _ = streams_tx.send((path, ws));
                }
            });
        }
    });
    Host {
        address,
        controls,
        streams,
    }
}
fn connector(address: std::net::SocketAddr) -> ForwardConnector {
    let config = Config {
        id: Config::new_id(),
        mode: Mode::Direct,
        origin: format!("http://{address}"),
        host_id: String::new(),
        relay_allow_loopback_http: false,
        auth: Auth::Basic,
        username: "user".into(),
        notifications: false,
        notification_mode: NotificationMode::Background,
        remember: false,
        stop_with_window: false,
        auto_connect: true,
        device_name: String::new(),
        ports: Default::default(),
    };
    ForwardConnector::new(&config, "pass").unwrap()
}
async fn text(ws: &mut Ws) -> Value {
    loop {
        match ws
            .next()
            .await
            .expect("control closed")
            .expect("control error")
        {
            Message::Text(t) => return serde_json::from_str(t.as_str()).unwrap(),
            Message::Ping(_) | Message::Pong(_) => continue,
            other => panic!("unexpected {other:?}"),
        }
    }
}
async fn say(ws: &mut Ws, value: Value) {
    ws.send(Message::Text(value.to_string().into()))
        .await
        .unwrap();
}
fn target(host: &str, port: u16) -> PortTarget {
    PortTarget::new(host, port).unwrap()
}
fn ports(mode: PortMode, targets: Vec<PortTarget>) -> Ports {
    Ports { mode, targets }
}
struct Answer(bool, Mutex<Vec<String>>, Mutex<Vec<String>>);
impl Approver for Answer {
    fn ask(
        &self,
        request: ApprovalRequest,
    ) -> std::pin::Pin<Box<dyn std::future::Future<Output = bool> + Send>> {
        self.1.lock().unwrap().push(request.target.display());
        self.2.lock().unwrap().push(request.owner);
        let answer = self.0;
        Box::pin(async move { answer })
    }
    fn withdraw(&self, _id: &str) {}
}
fn approver(answer: bool) -> Arc<Answer> {
    Arc::new(Answer(
        answer,
        Mutex::new(Vec::new()),
        Mutex::new(Vec::new()),
    ))
}
const RETRY: Duration = Duration::from_millis(5);
async fn start(
    host: &mut Host,
    setting: Ports,
    approver: Arc<Answer>,
) -> (DeviceChannel, Ws, String) {
    let channel = DeviceChannel::start_with(
        connector(host.address),
        "work laptop".into(),
        setting,
        approver,
        RETRY,
    );
    let mut control = host.controls.recv().await.unwrap();
    let announce = text(&mut control).await;
    assert_eq!(announce["type"], "announce");
    say(&mut control, json!({"type":"announced","device":{"id":"dev-1","name":"work laptop","port_mode":announce["port_mode"],"targets":[],"terminal":false,"forwards":[]}})).await;
    (channel, control, "dev-1".into())
}
async fn echo() -> (std::net::SocketAddr, tokio::task::JoinHandle<()>) {
    let listener = TcpListener::bind("127.0.0.1:0").await.unwrap();
    let address = listener.local_addr().unwrap();
    (
        address,
        tokio::spawn(async move {
            loop {
                let (mut tcp, _) = listener.accept().await.unwrap();
                tokio::spawn(async move {
                    let mut buffer = [0; 1024];
                    while let Ok(n) = tcp.read(&mut buffer).await {
                        if n == 0 || tcp.write_all(&buffer[..n]).await.is_err() {
                            break;
                        }
                    }
                });
            }
        }),
    )
}
async fn binary(ws: &mut Ws) -> Option<Vec<u8>> {
    loop {
        match ws.next().await {
            Some(Ok(Message::Binary(b))) => return Some(b.to_vec()),
            Some(Ok(Message::Ping(_) | Message::Pong(_))) => continue,
            Some(Ok(Message::Close(_))) | None | Some(Err(_)) => return None,
            other => panic!("unexpected {other:?}"),
        }
    }
}

#[tokio::test]
async fn announces_the_name_and_the_named_targets_only() {
    let mut host = host().await;
    let (channel, mut control, _) = {
        let channel = DeviceChannel::start_with(
            connector(host.address),
            "work laptop".into(),
            ports(
                PortMode::Agents,
                vec![target("", 3000), target("NAS.local", 8080)],
            ),
            approver(false),
            RETRY,
        );
        let mut control = host.controls.recv().await.unwrap();
        let announce = text(&mut control).await;
        assert_eq!(
            announce,
            json!({"type":"announce","name":"work laptop","port_mode":"agents","terminal":false,
                   "targets":[{"host":"127.0.0.1","port":3000},{"host":"nas.local","port":8080}]})
        );
        (channel, control, ())
    };
    // A changed setting is announced again as a complete snapshot.
    channel.update(ports(PortMode::Manual, vec![target("", 3001)]));
    let announce = text(&mut control).await;
    assert_eq!(announce["port_mode"], "manual");
    assert_eq!(
        announce["targets"],
        json!([{"host":"127.0.0.1","port":3001}])
    );
    channel.close().await;
}

#[tokio::test]
async fn a_long_device_name_is_cut_to_the_hosts_limit() {
    let mut host = host().await;
    let long = "é".repeat(60);
    let channel = DeviceChannel::start_with(
        connector(host.address),
        long,
        ports(PortMode::Manual, vec![]),
        approver(false),
        RETRY,
    );
    let mut control = host.controls.recv().await.unwrap();
    let name = text(&mut control).await["name"]
        .as_str()
        .unwrap()
        .to_string();
    assert!(name.len() <= 80 && !name.is_empty() && name.chars().all(|c| c == 'é'));
    channel.close().await;
}

#[tokio::test]
async fn a_named_target_streams_both_ways_and_a_dial_failure_is_refused() {
    let mut host = host().await;
    let (server, _task) = echo().await;
    let closed = TcpListener::bind("127.0.0.1:0").await.unwrap();
    let closed_port = closed.local_addr().unwrap().port();
    drop(closed);
    let (channel, mut control, device) = start(
        &mut host,
        ports(
            PortMode::Manual,
            vec![target("", server.port()), target("", closed_port)],
        ),
        approver(false),
    )
    .await;
    say(
        &mut control,
        json!({"type":"connect","id":"s1","target":{"host":"127.0.0.1","port":server.port()}}),
    )
    .await;
    let (path, mut stream) = host.streams.recv().await.unwrap();
    assert_eq!(path, format!("/api/ui/device/{device}/streams/s1"));
    stream
        .send(Message::Binary(b"ping".to_vec().into()))
        .await
        .unwrap();
    assert_eq!(binary(&mut stream).await.unwrap(), b"ping");
    stream
        .send(Message::Binary(vec![7; 65536].into()))
        .await
        .unwrap();
    let mut got = 0;
    while got < 65536 {
        got += binary(&mut stream).await.unwrap().len();
    }
    // The dial of a target nobody listens on fails: refused on the control channel, no stream.
    say(
        &mut control,
        json!({"type":"connect","id":"s2","target":{"host":"127.0.0.1","port":closed_port}}),
    )
    .await;
    let refused = text(&mut control).await;
    assert_eq!(refused["type"], "refused");
    assert_eq!(refused["id"], "s2");
    assert!(!refused["reason"].as_str().unwrap().is_empty());
    assert!(host.streams.try_recv().is_err());
    channel.close().await;
}

#[tokio::test]
async fn every_request_is_checked_against_the_uis_own_setting() {
    let mut host = host().await;
    let (server, _task) = echo().await;
    let other = echo().await;
    let (channel, mut control, _) = start(
        &mut host,
        ports(PortMode::Manual, vec![target("", server.port())]),
        approver(true),
    )
    .await;
    // The host asks for a port the user did not name: refused although the host would allow it.
    say(
        &mut control,
        json!({"type":"connect","id":"s1","target":{"host":"127.0.0.1","port":other.0.port()}}),
    )
    .await;
    let refused = text(&mut control).await;
    assert_eq!(
        (refused["type"].as_str(), refused["id"].as_str()),
        (Some("refused"), Some("s1"))
    );
    // Another host name for the same port is another target.
    say(
        &mut control,
        json!({"type":"connect","id":"s2","target":{"host":"localhost","port":server.port()}}),
    )
    .await;
    assert_eq!(text(&mut control).await["type"], "refused");
    // An invalid target is refused as well, never dialed.
    say(
        &mut control,
        json!({"type":"connect","id":"s3","target":{"host":"a b","port":1}}),
    )
    .await;
    assert_eq!(text(&mut control).await["type"], "refused");
    say(&mut control, json!({"type":"connect","id":"s4"})).await;
    assert_eq!(text(&mut control).await["type"], "refused");
    assert!(host.streams.try_recv().is_err());
    channel.close().await;
}

#[tokio::test]
async fn agents_mode_reaches_loopback_without_asking_and_others_only_after_allow() {
    let mut host = host().await;
    let (server, _task) = echo().await;
    let asks = approver(true);
    let (channel, mut control, _) =
        start(&mut host, ports(PortMode::Agents, vec![]), asks.clone()).await;
    say(
        &mut control,
        json!({"type":"connect","id":"s1","target":{"host":"127.0.0.1","port":server.port()}}),
    )
    .await;
    let (_, mut stream) = host.streams.recv().await.unwrap();
    stream
        .send(Message::Binary(b"hi".to_vec().into()))
        .await
        .unwrap();
    assert_eq!(binary(&mut stream).await.unwrap(), b"hi");
    assert!(asks.1.lock().unwrap().is_empty());
    // A target that is not loopback is refused until the user allowed it.
    let lan = "10.255.255.1";
    say(
        &mut control,
        json!({"type":"connect","id":"s2","target":{"host":lan,"port":9}}),
    )
    .await;
    assert_eq!(text(&mut control).await["type"], "refused");
    say(
        &mut control,
        json!({"type":"approve","id":"a1","owner":"developer-luna","target":{"host":lan,"port":9}}),
    )
    .await;
    let answer = text(&mut control).await;
    assert_eq!(answer, json!({"type":"approval","id":"a1","approved":true}));
    assert_eq!(*asks.1.lock().unwrap(), vec![format!("{lan}:9")]);
    assert_eq!(*asks.2.lock().unwrap(), vec!["developer-luna".to_string()]);
    // The approval did not name the target: the next announce lists the user's targets only.
    channel.update(ports(PortMode::Agents, vec![target("", server.port())]));
    let announce = text(&mut control).await;
    assert_eq!(
        announce["targets"],
        json!([{"host":"127.0.0.1","port":server.port()}])
    );
    channel.close().await;
}

#[tokio::test]
async fn a_denied_approval_is_refused_and_manual_mode_never_asks() {
    let mut host = host().await;
    let asks = approver(false);
    let (channel, mut control, _) =
        start(&mut host, ports(PortMode::Agents, vec![]), asks.clone()).await;
    say(
        &mut control,
        json!({"type":"approve","id":"a1","target":{"host":"nas.local","port":22}}),
    )
    .await;
    let answer = text(&mut control).await;
    assert_eq!(
        (
            answer["type"].as_str(),
            answer["id"].as_str(),
            answer["approved"].as_bool()
        ),
        (Some("approval"), Some("a1"), Some(false))
    );
    assert_eq!(asks.1.lock().unwrap().len(), 1);
    channel.update(ports(PortMode::Manual, vec![]));
    assert_eq!(text(&mut control).await["type"], "announce");
    say(
        &mut control,
        json!({"type":"approve","id":"a2","target":{"host":"nas.local","port":22}}),
    )
    .await;
    let answer = text(&mut control).await;
    assert_eq!(answer["approved"], false);
    assert_eq!(asks.1.lock().unwrap().len(), 1, "manual mode asks nobody");
    channel.close().await;
}

#[tokio::test]
async fn a_changed_setting_closes_streams_that_are_no_longer_allowed() {
    let mut host = host().await;
    let (server, _task) = echo().await;
    let (keep, _keep_task) = echo().await;
    let (channel, mut control, _) = start(
        &mut host,
        ports(
            PortMode::Manual,
            vec![target("", server.port()), target("", keep.port())],
        ),
        approver(false),
    )
    .await;
    for (id, port) in [("a", server.port()), ("b", keep.port())] {
        say(
            &mut control,
            json!({"type":"connect","id":id,"target":{"host":"127.0.0.1","port":port}}),
        )
        .await;
    }
    let mut streams = std::collections::HashMap::new();
    for _ in 0..2 {
        let (path, ws) = host.streams.recv().await.unwrap();
        streams.insert(path.rsplit('/').next().unwrap().to_string(), ws);
    }
    channel.update(ports(PortMode::Manual, vec![target("", keep.port())]));
    assert_eq!(text(&mut control).await["type"], "announce");
    // The stream of the removed target ends; the other one still carries data.
    assert!(binary(streams.get_mut("a").unwrap()).await.is_none());
    let b = streams.get_mut("b").unwrap();
    b.send(Message::Binary(b"x".to_vec().into())).await.unwrap();
    assert_eq!(binary(b).await.unwrap(), b"x");
    // Off ends the channel and everything on it.
    channel.update(ports(PortMode::Off, vec![target("", keep.port())]));
    assert!(binary(b).await.is_none());
    channel.close().await;
}

#[tokio::test]
async fn close_ends_the_control_channel_and_every_stream() {
    let mut host = host().await;
    let (server, _task) = echo().await;
    let (channel, mut control, _) = start(
        &mut host,
        ports(PortMode::Manual, vec![target("", server.port())]),
        approver(false),
    )
    .await;
    say(
        &mut control,
        json!({"type":"connect","id":"s1","target":{"host":"127.0.0.1","port":server.port()}}),
    )
    .await;
    let (_, mut stream) = host.streams.recv().await.unwrap();
    channel.close().await;
    assert!(binary(&mut stream).await.is_none());
    loop {
        match control.next().await {
            None | Some(Err(_)) | Some(Ok(Message::Close(_))) => break,
            Some(Ok(_)) => continue,
        }
    }
    assert!(
        host.controls.try_recv().is_err(),
        "a closed channel never reconnects"
    );
}

#[tokio::test]
async fn a_lost_control_connection_is_opened_again_with_a_fresh_announcement() {
    let mut host = host().await;
    let (channel, control, _) = start(
        &mut host,
        ports(PortMode::Manual, vec![target("", 3000)]),
        approver(false),
    )
    .await;
    drop(control);
    let mut again = host.controls.recv().await.unwrap();
    let announce = text(&mut again).await;
    assert_eq!(announce["type"], "announce");
    assert_eq!(
        announce["targets"],
        json!([{"host":"127.0.0.1","port":3000}])
    );
    // Streams of the new connection use the new device id.
    say(&mut again, json!({"type":"announced","device":{"id":"dev-2","name":"work laptop","port_mode":"manual","targets":[],"terminal":false,"forwards":[]}})).await;
    let (server, _task) = echo().await;
    channel.update(ports(PortMode::Manual, vec![target("", server.port())]));
    assert_eq!(text(&mut again).await["type"], "announce");
    say(
        &mut again,
        json!({"type":"connect","id":"s9","target":{"host":"127.0.0.1","port":server.port()}}),
    )
    .await;
    let (path, _stream) = host.streams.recv().await.unwrap();
    assert_eq!(path, "/api/ui/device/dev-2/streams/s9");
    channel.close().await;
}

#[tokio::test]
async fn a_refusal_of_the_host_is_reported_and_an_unknown_message_is_ignored() {
    let mut host = host().await;
    let (channel, mut control, _) =
        start(&mut host, ports(PortMode::Manual, vec![]), approver(false)).await;
    say(&mut control, json!({"type":"something-new","extra":1})).await;
    say(
        &mut control,
        json!({"type":"error","code":"validation","reason":"name is already connected"}),
    )
    .await;
    // The status reports the host's reason once the message was read.
    let mut status = channel.subscribe();
    status
        .wait_for(|s| s.error.contains("already connected"))
        .await
        .unwrap();
    channel.close().await;
}

#[tokio::test]
async fn a_reopen_of_an_approved_target_asks_again_and_named_or_loopback_targets_never_ask() {
    let mut host = host().await;
    let asks = approver(true);
    let (channel, mut control, _) = start(&mut host, ports(PortMode::Agents, vec![target("nas.local", 8080)]), asks.clone()).await;
    for id in ["a1", "a2"] {
        say(&mut control, json!({"type":"approve","id":id,"target":{"host":"nas.local","port":22}})).await;
        let answer = text(&mut control).await;
        assert_eq!((answer["id"].as_str(), answer["approved"].as_bool()), (Some(id), Some(true)));
    }
    assert_eq!(asks.1.lock().unwrap().len(), 2, "each open of a network target is the user's choice");
    for (id, host_name, port) in [("n1", "nas.local", 8080), ("l1", "127.0.0.1", 5)] {
        say(&mut control, json!({"type":"approve","id":id,"target":{"host":host_name,"port":port}})).await;
        assert_eq!(text(&mut control).await["approved"], true);
    }
    assert_eq!(asks.1.lock().unwrap().len(), 2, "named and loopback targets ask nobody");
    channel.close().await;
}
