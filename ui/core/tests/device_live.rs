//! The device channel against the real omo core, through the real relay: what the hosted omo and
//! its agents reach on this computer follows the ui's setting, and nothing else.
#![cfg(unix)]
use omo_ui_core::{
    ApprovalRequest, Approver, Auth, Config, DeviceChannel, ForwardConnector, Mode,
    NotificationMode, PortMode, PortTarget, Ports, Result,
    relay::{BoardTransport, RelayClient, SecretStore, TransportStatus, wire::Route},
};
use serde_json::{Value, json};
use std::{
    io::{BufRead, BufReader, Read, Write},
    pin::Pin,
    process::{Child, ChildStdin, ChildStdout, Command, Stdio},
    sync::{Arc, Mutex},
};
use tokio::{
    io::{AsyncReadExt, AsyncWriteExt},
    net::{TcpListener, TcpStream},
    sync::{mpsc, oneshot},
};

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
            .expect("run node ui/scripts/relay-probe.mjs --device");
        let mut child = Command::new(binary)
            .args([
                "-test.run=^TestNativeRelayBoardFixture$",
                "-native-relay-fixture",
                "-native-relay-device-fixture",
            ])
            .arg("-native-relay-device-cli")
            .arg(std::env::var_os("OMO_UI_RELAY_CLI").expect("device probe builds its omo CLI"))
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
            let mut rest = String::new();
            self.output.read_to_string(&mut rest).unwrap();
            panic!("fixture failed: {line}{rest}")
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
    /// An answer of the core's agent API: its status and decoded body.
    fn api(&mut self, c: Value) -> (u64, Value) {
        let r = self.command(c);
        let body = r["body"].as_str().unwrap_or("");
        (
            r["status"].as_u64().unwrap(),
            serde_json::from_str(body).unwrap_or(Value::Null),
        )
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

type Asked = (ApprovalRequest, oneshot::Sender<bool>);
struct Questions(mpsc::UnboundedSender<Asked>);
impl Approver for Questions {
    fn ask(
        &self,
        request: ApprovalRequest,
    ) -> Pin<Box<dyn std::future::Future<Output = bool> + Send>> {
        let (answer, receive) = oneshot::channel();
        let _ = self.0.send((request, answer));
        Box::pin(async move { receive.await.unwrap_or(false) })
    }
    fn withdraw(&self, _: &str) {}
}
async fn echo() -> u16 {
    let listener = TcpListener::bind("0.0.0.0:0").await.unwrap();
    let port = listener.local_addr().unwrap().port();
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
    });
    port
}
/// Bytes sent to the core's address come back from the echo server on this computer.
async fn through(address: &str, text: &[u8]) {
    let mut tcp = TcpStream::connect(address).await.unwrap();
    tcp.write_all(text).await.unwrap();
    let mut got = vec![0; text.len()];
    tcp.read_exact(&mut got).await.unwrap();
    assert_eq!(got, text);
}
fn ports(mode: PortMode, targets: &[u16]) -> Ports {
    Ports {
        mode,
        targets: targets
            .iter()
            .map(|p| PortTarget::new("", *p).unwrap())
            .collect(),
    }
}
fn devices(f: &mut Fixture) -> Vec<Value> {
    let (status, body) = f.api(json!({"op":"device-list"}));
    assert_eq!(status, 200);
    body["devices"].as_array().unwrap().clone()
}

#[tokio::test(flavor = "multi_thread")]
async fn the_host_reaches_exactly_what_the_setting_allows_and_asks_for_the_rest() {
    let mut f = Fixture::start();
    let client = RelayClient::open(
        Arc::new(Secrets::default()),
        "board",
        Route::new(
            f.info["origin"].as_str().unwrap(),
            f.info["host_id"].as_str().unwrap(),
            true,
        )
        .unwrap(),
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
    let mut status = board.subscribe();
    status
        .wait_for(|s| *s == TransportStatus::Ready)
        .await
        .unwrap();
    let endpoint = board.endpoint();
    let config = Config {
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
    };
    let connector = ForwardConnector::new(&config, &endpoint.password).unwrap();

    let (named, other) = (echo().await, echo().await);
    let (ask, mut questions) = mpsc::unbounded_channel();
    let channel = DeviceChannel::start(
        connector.clone(),
        "native laptop".into(),
        ports(PortMode::Manual, &[named]),
        Arc::new(Questions(ask)),
    );
    let mut state = channel.subscribe();
    state.wait_for(|s| s.connected).await.unwrap();

    // Manual: the named port is published, and only that one.
    let list = devices(&mut f);
    assert_eq!(list.len(), 1);
    assert_eq!(list[0]["name"], "native laptop");
    assert_eq!(list[0]["port_mode"], "manual");
    let forwards = list[0]["forwards"].as_array().unwrap();
    assert_eq!(forwards.len(), 1);
    assert_eq!(
        forwards[0]["target"],
        json!({"host":"127.0.0.1","port":named})
    );
    through(forwards[0]["address"].as_str().unwrap(), b"named port").await;
    f.command(json!({"op":"device-open","agent":true,"host":"127.0.0.1","port":other}));
    let result = f.command(json!({"op":"device-result"}));
    assert_eq!(
        result["status"], 403,
        "manual mode: an agent cannot add a target: {result}"
    );

    // Agents: loopback ports open without asking.
    let before = state.borrow().confirmed;
    channel.update(ports(PortMode::Agents, &[named]));
    state.wait_for(|s| s.confirmed > before).await.unwrap();
    assert_eq!(devices(&mut f)[0]["port_mode"], "agents");
    f.command(json!({"op":"device-open","agent":true,"host":"127.0.0.1","port":other}));
    let opened = f.command(json!({"op":"device-result"}));
    assert_eq!(opened["status"], 200, "{opened}");
    let opened: Value = serde_json::from_str(opened["body"].as_str().unwrap()).unwrap();
    through(opened["address"].as_str().unwrap(), b"agent port").await;
    assert!(
        questions.try_recv().is_err(),
        "a port of this computer asks nobody"
    );

    // A target that is not loopback opens only after Allow.
    f.command(json!({"op":"device-open","agent":true,"host":"0.0.0.0","port":other}));
    let (asked, answer) = questions.recv().await.unwrap();
    assert_eq!(asked.target.display(), format!("0.0.0.0:{other}"));
    assert!(
        !asked.owner.is_empty() && asked.owner != "user",
        "the prompt names the agent: {}",
        asked.owner
    );
    answer.send(false).unwrap();
    let denied = f.command(json!({"op":"device-result"}));
    assert_eq!(denied["status"], 403, "{denied}");
    f.command(json!({"op":"device-open","agent":true,"host":"0.0.0.0","port":other}));
    let (_, answer) = questions.recv().await.unwrap();
    answer.send(true).unwrap();
    let allowed = f.command(json!({"op":"device-result"}));
    assert_eq!(allowed["status"], 200, "{allowed}");
    let allowed: Value = serde_json::from_str(allowed["body"].as_str().unwrap()).unwrap();
    through(allowed["address"].as_str().unwrap(), b"approved host").await;

    // Closing the forward and opening it again asks the user again, and the reopen works.
    f.command(json!({"op":"device-close","agent":true,"host":"0.0.0.0","port":other}));
    assert_eq!(f.command(json!({"op":"device-result"}))["status"], 200);
    f.command(json!({"op":"device-open","agent":true,"host":"0.0.0.0","port":other}));
    let (_, answer) = questions.recv().await.unwrap();
    answer.send(true).unwrap();
    let again = f.command(json!({"op":"device-result"}));
    assert_eq!(again["status"], 200, "{again}");
    let again: Value = serde_json::from_str(again["body"].as_str().unwrap()).unwrap();
    through(again["address"].as_str().unwrap(), b"reopened").await;

    // Off ends the channel and every stream: the host sees no device any more.
    let mut open = TcpStream::connect(opened["address"].as_str().unwrap())
        .await
        .unwrap();
    channel.update(ports(PortMode::Off, &[named]));
    let mut buffer = [0; 1];
    assert!(matches!(open.read(&mut buffer).await, Ok(0) | Err(_)));
    // The core noticed the end of the channel: no device is left (wait for the host's own view).
    let mut closed = false;
    for _ in 0..100 {
        if devices(&mut f).is_empty() {
            closed = true;
            break;
        }
        // The host learns of the closed control connection asynchronously; there is no event for it.
        tokio::time::sleep(std::time::Duration::from_millis(100)).await;
    }
    assert!(
        closed,
        "the device is still listed after the setting went off"
    );
    channel.close().await;
    // The actual omo CLI acts as the isolated core's live CEO session.
    let (ask, _) = mpsc::unbounded_channel();
    let terminal = DeviceChannel::start(
        connector,
        "terminal laptop".into(),
        ports(PortMode::Manual, &[]),
        Arc::new(Questions(ask)),
    );
    let mut state = terminal.subscribe();
    state.wait_for(|s| s.connected).await.unwrap();
    let denied = f.command(json!({"op":"device-cli","args":["terminal","open"]}));
    assert_eq!(denied["success"], false);
    assert!(
        denied["output"].as_str().unwrap().contains("off"),
        "{denied}"
    );

    let before = state.borrow().confirmed;
    terminal.set_terminal(true).await;
    state.wait_for(|s| s.confirmed > before).await.unwrap();
    let before = state.borrow().confirmed;
    terminal.update(Ports::default()); // The terminal keeps the channel open with ports off.
    state.wait_for(|s| s.confirmed > before).await.unwrap();
    let list = devices(&mut f);
    assert_eq!(list[0]["terminal"], true);
    assert_eq!(list[0]["port_mode"], "off");
    let cwd = tempfile::tempdir().unwrap();
    let open = cli(
        &mut f,
        json!([
            "terminal",
            "open",
            "--device",
            "terminal laptop",
            "--cwd",
            cwd.path()
        ]),
    );
    let id = open["id"].as_str().unwrap();
    cli(
        &mut f,
        json!([
            "terminal",
            "send",
            id,
            "printf '\\125\\111\\137\\124\\105\\122\\115\\111\\116\\101\\114\\137\\117\\113\\n'; pwd; exit 9",
            "--key",
            "enter"
        ]),
    );
    let mut output = String::new();
    loop {
        let read = cli(&mut f, json!(["terminal", "read", id, "--wait", "10s"]));
        output.push_str(read["output"].as_str().unwrap());
        if read["ended"] == true {
            assert_eq!(read["exit_code"], 9);
            break;
        }
    }
    assert!(output.contains("UI_TERMINAL_OK"), "{output}");
    assert!(output.contains(cwd.path().to_str().unwrap()), "{output}");
    cli(&mut f, json!(["terminal", "close", id]));
    let exec = cli(
        &mut f,
        json!([
            "exec",
            "--cwd",
            cwd.path(),
            "test -t 0 && test -t 1 && printf 'UI_EXEC_OK\\n'; exit 4"
        ]),
    );
    assert_eq!(exec["exit_code"], 4, "{exec}");
    assert!(
        exec["output"].as_str().unwrap().contains("UI_EXEC_OK"),
        "{exec}"
    );

    // Keep the ports-only channel so the core can acknowledge the terminal's revocation.
    let before = state.borrow().confirmed;
    terminal.update(ports(PortMode::Manual, &[]));
    state.wait_for(|s| s.confirmed > before).await.unwrap();
    let running = cli(&mut f, json!(["terminal", "open"]));
    let id = running["id"].as_str().unwrap();
    let before = state.borrow().confirmed;
    terminal.set_terminal(false).await;
    state.wait_for(|s| s.confirmed > before).await.unwrap();
    loop {
        let read = cli(&mut f, json!(["terminal", "read", id, "--wait", "10s"]));
        if read["ended"] == true {
            assert_eq!(read["end_note"], "terminal turned off");
            break;
        }
    }
    let denied = f.command(json!({"op":"device-cli","args":["terminal","open"]}));
    assert_eq!(denied["success"], false);
    assert!(
        denied["output"].as_str().unwrap().contains("off"),
        "{denied}"
    );
    terminal.close().await;
    board.close().await;
}

fn cli(f: &mut Fixture, args: Value) -> Value {
    let result = f.command(json!({"op":"device-cli","args":args}));
    assert_eq!(result["success"], true, "{result}");
    serde_json::from_str(result["output"].as_str().unwrap()).unwrap()
}
