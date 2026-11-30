//! The device channel: gives an external omo TCP access to targets reachable from this computer.
//!
//! The ui is the authority. Every request of the host is checked against the ui's own `Policy`
//! (the saved setting plus what the user approved), never against what the host says; a changed
//! setting closes what is no longer allowed at once. Wire contract: `wiki/ui-api.md`.
use crate::{ForwardConnector, Policy, PortMode, PortTarget, Ports, Result, tunnel::DeviceSocket};
use futures_util::{SinkExt, StreamExt};
use serde::Serialize;
use serde_json::{Value, json};
use std::{
    collections::HashMap,
    future::Future,
    pin::Pin,
    sync::{Arc, Mutex},
    time::Duration,
};
use tokio::{
    net::TcpStream,
    sync::{mpsc, watch},
    task::{AbortHandle, JoinHandle},
};
use tokio_tungstenite::tungstenite::{
    Message,
    protocol::{CloseFrame, frame::coding::CloseCode},
};
use tokio_util::sync::CancellationToken;

/// How long the host waits for an answer to an approval request.
pub const APPROVAL_TIMEOUT: Duration = Duration::from_secs(60);
/// The longest wait for a connection to a target; the host's whole budget is 20 seconds.
const DIAL_TIMEOUT: Duration = Duration::from_secs(12);
const RETRY: Duration = Duration::from_secs(2);
const RETRY_CAP: Duration = Duration::from_secs(30);
const MAX_NAME: usize = 80;
/// How many approval questions may wait for the user at once on one control connection.
const MAX_PENDING_APPROVALS: usize = 8;
const MAX_ID: usize = 128;

/// What the user is asked: the host asks for a target that nothing allows yet.
#[derive(Clone, Debug)]
pub struct ApprovalRequest {
    pub id: String,
    pub target: PortTarget,
    /// Who asks, as the host names them: an agent's display name, or `user`. Empty if unknown.
    pub owner: String,
}
/// Shows the question to the user. `ask` answers true for Allow; `withdraw` takes a question
/// back when it was answered, cancelled by a new setting or ended with the channel.
pub trait Approver: Send + Sync + 'static {
    fn ask(&self, request: ApprovalRequest) -> Pin<Box<dyn Future<Output = bool> + Send>>;
    fn withdraw(&self, id: &str);
}

#[derive(Clone, Debug, Default, Serialize, PartialEq)]
pub struct DeviceStatus {
    /// The host accepted the announcement of this connection.
    pub connected: bool,
    /// The host's reason, or why the channel could not be opened; empty when fine.
    pub error: String,
    /// How many announcements the host has confirmed since the channel started; each confirmation
    /// comes after the host applied the snapshot, so a waiter knows a new setting is in force.
    pub confirmed: u64,
}

struct Inner {
    policy: Policy,
    terminal: bool,
    terminals: HashMap<String, crate::device_terminal::Entry>,
    streams: HashMap<String, (PortTarget, AbortHandle)>,
}
pub(crate) struct Shared {
    inner: Mutex<Inner>,
    /// Bumped on every change of the setting; the channel task announces again.
    version: watch::Sender<u64>,
    status: watch::Sender<DeviceStatus>,
}
impl Shared {
    pub(crate) fn close_terminal_input(&self, id: &str) {
        if let Some(entry) = self
            .inner
            .lock()
            .unwrap_or_else(|e| e.into_inner())
            .terminals
            .get_mut(id)
        {
            entry.input.take();
        }
    }
    pub(crate) fn remove_terminal(&self, id: &str) {
        self.inner
            .lock()
            .unwrap_or_else(|e| e.into_inner())
            .terminals
            .remove(id);
    }

    fn set_status(&self, f: impl FnOnce(&mut DeviceStatus)) {
        self.status.send_modify(f);
    }
}

pub struct DeviceChannel {
    shared: Arc<Shared>,
    cancel: CancellationToken,
    task: Option<JoinHandle<()>>,
}
impl DeviceChannel {
    /// Open the channel and keep it open until `close`. Needs a Tokio runtime.
    pub fn start(
        connector: ForwardConnector,
        name: String,
        ports: Ports,
        approver: Arc<dyn Approver>,
    ) -> Self {
        Self::start_with(connector, name, ports, approver, RETRY)
    }
    pub fn start_with(
        connector: ForwardConnector,
        name: String,
        ports: Ports,
        approver: Arc<dyn Approver>,
        retry: Duration,
    ) -> Self {
        let shared = Arc::new(Shared {
            inner: Mutex::new(Inner {
                policy: Policy::new(ports),
                terminal: false,
                terminals: HashMap::new(),
                streams: HashMap::new(),
            }),
            version: watch::channel(0).0,
            status: watch::channel(DeviceStatus::default()).0,
        });
        let cancel = CancellationToken::new();
        let task = tokio::spawn(run(
            shared.clone(),
            connector,
            wire_name(&name),
            approver,
            retry,
            cancel.clone(),
        ));
        Self {
            shared,
            cancel,
            task: Some(task),
        }
    }
    /// Take a changed setting: streams that are no longer allowed end now, the host is told.
    pub fn update(&self, ports: Ports) {
        {
            let mut inner = self.shared.inner.lock().unwrap_or_else(|e| e.into_inner());
            inner.policy.set(ports);
            let policy = inner.policy.clone();
            inner.streams.retain(|_, (target, handle)| {
                let keep = policy.allows(target);
                if !keep {
                    handle.abort();
                }
                keep
            });
        }
        self.shared.version.send_modify(|v| *v += 1);
    }
    /// Apply the UI's own terminal grant. Revocation waits for every affected process tree
    /// and both PTY workers, even if a host never acknowledges the new announcement.
    pub async fn set_terminal(&self, enabled: bool) {
        let enabled = enabled && !cfg!(target_os = "android");
        let mut done = {
            let mut inner = self.shared.inner.lock().unwrap_or_else(|e| e.into_inner());
            inner.terminal = enabled;
            if enabled {
                Vec::new()
            } else {
                inner
                    .terminals
                    .values()
                    .map(|entry| {
                        entry.cancel.cancel();
                        entry.done.clone()
                    })
                    .collect::<Vec<_>>()
            }
        };
        self.shared.version.send_modify(|v| *v += 1);
        for finished in &mut done {
            let _ = finished.wait_for(|done| *done).await;
        }
    }
    pub fn status(&self) -> DeviceStatus {
        self.shared.status.borrow().clone()
    }
    pub fn subscribe(&self) -> watch::Receiver<DeviceStatus> {
        self.shared.status.subscribe()
    }
    /// End the channel and every stream; returns when all of it is closed.
    pub async fn close(mut self) {
        self.cancel.cancel();
        if let Some(task) = self.task.take() {
            let _ = task.await;
        }
    }
}
impl Drop for DeviceChannel {
    fn drop(&mut self) {
        self.cancel.cancel();
    }
}

/// The name the host accepts: one line of at most 80 bytes of valid text.
fn wire_name(name: &str) -> String {
    let mut out = String::new();
    for c in name.trim().chars().filter(|c| !c.is_control()) {
        if out.len() + c.len_utf8() > MAX_NAME {
            break;
        }
        out.push(c);
    }
    let out = out.trim().to_string();
    if out.is_empty() { "omo ui".into() } else { out }
}

enum End {
    Cancelled,
    Off,
    Lost,
}

async fn run(
    shared: Arc<Shared>,
    connector: ForwardConnector,
    name: String,
    approver: Arc<dyn Approver>,
    retry: Duration,
    cancel: CancellationToken,
) {
    let mut failures = 0u32;
    let mut version = shared.version.subscribe();
    loop {
        // Nothing opens while the setting is off.
        while !enabled(&shared) {
            tokio::select! {
                _ = cancel.cancelled() => return,
                changed = version.changed() => if changed.is_err() { return },
            }
        }
        let opened = tokio::select! {
            _ = cancel.cancelled() => return,
            socket = connector.device_control() => socket,
        };
        match opened {
            Ok(socket) => {
                let (end, announced) =
                    session(&shared, &connector, &name, &approver, socket, &cancel).await;
                shared.set_status(|s| s.connected = false);
                match end {
                    End::Cancelled => return,
                    End::Off => {
                        failures = 0;
                        continue;
                    }
                    End::Lost => failures = if announced { 0 } else { failures + 1 },
                }
            }
            Err(error) => {
                failures += 1;
                shared.set_status(|s| s.error = error);
            }
        }
        let delay = retry
            .saturating_mul(1 << failures.min(10))
            .min(RETRY_CAP.max(retry));
        let delay = if failures == 0 { retry } else { delay };
        tokio::select! {
            _ = cancel.cancelled() => return,
            _ = tokio::time::sleep(delay) => {}
        }
    }
}
fn enabled(shared: &Shared) -> bool {
    let inner = shared.inner.lock().unwrap_or_else(|e| e.into_inner());
    inner.policy.ports.mode != PortMode::Off || inner.terminal
}
fn announcement(shared: &Shared, name: &str) -> Value {
    let inner = shared.inner.lock().unwrap_or_else(|e| e.into_inner());
    let ports = &inner.policy.ports;
    // Only what the user named: an approval never becomes a named target on the host.
    json!({
        "type": "announce",
        "name": name,
        "port_mode": ports.mode.wire(),
        "targets": ports.targets.iter().map(|t| json!({"host": t.host, "port": t.port})).collect::<Vec<_>>(),
        "terminal": inner.terminal,
    })
}

/// Pending approvals of one control connection; a new snapshot cancels them all.
#[derive(Default)]
struct Pending(Mutex<HashMap<String, AbortHandle>>);
impl Pending {
    fn cancel_all(&self, approver: &Arc<dyn Approver>) {
        let all: Vec<_> = self
            .0
            .lock()
            .unwrap_or_else(|e| e.into_inner())
            .drain()
            .collect();
        for (id, handle) in all {
            handle.abort();
            approver.withdraw(&id);
        }
    }
}
struct Withdraw(Arc<dyn Approver>, String, Arc<Pending>);
impl Drop for Withdraw {
    fn drop(&mut self) {
        self.2
            .0
            .lock()
            .unwrap_or_else(|e| e.into_inner())
            .remove(&self.1);
        self.0.withdraw(&self.1);
    }
}

async fn session(
    shared: &Arc<Shared>,
    connector: &ForwardConnector,
    name: &str,
    approver: &Arc<dyn Approver>,
    mut socket: DeviceSocket,
    cancel: &CancellationToken,
) -> (End, bool) {
    let (out_tx, mut out_rx) = mpsc::unbounded_channel::<Value>();
    let pending = Arc::new(Pending::default());
    let (terminal_out, mut terminal_messages) = mpsc::channel::<Value>(64);
    let mut terminals = tokio::task::JoinSet::new();
    let terminal_failed = CancellationToken::new();
    let mut device_id: Option<String> = None;
    let mut version = shared.version.subscribe();
    version.mark_unchanged();
    let mut announced = false;
    let end = 'session: {
        if send(&mut socket, announcement(shared, name)).await.is_err() {
            break 'session End::Lost;
        }
        loop {
            tokio::select! {
                _ = cancel.cancelled() => break 'session End::Cancelled,
                _ = terminal_failed.cancelled() => break 'session End::Lost,
                changed = version.changed() => {
                    if changed.is_err() { break 'session End::Cancelled; }
                    if !enabled(shared) { break 'session End::Off; }
                    pending.cancel_all(approver);
                    if send(&mut socket, announcement(shared, name)).await.is_err() {
                        break 'session End::Lost;
                    }
                }
                Some(_) = terminals.join_next(), if !terminals.is_empty() => {}
                Some(value) = terminal_messages.recv() => {
                    if send(&mut socket, value).await.is_err() { break 'session End::Lost; }
                }
                Some(value) = out_rx.recv() => {
                    if send(&mut socket, value).await.is_err() { break 'session End::Lost; }
                }
                message = socket.next() => {
                    let text = match message {
                        Some(Ok(Message::Text(t))) => t,
                        Some(Ok(Message::Ping(_) | Message::Pong(_))) => continue,
                        Some(Ok(Message::Close(_))) | None | Some(Err(_)) => break 'session End::Lost,
                        Some(Ok(_)) => break 'session End::Lost,
                    };
                    let Ok(value) = serde_json::from_str::<Value>(text.as_str()) else { continue };
                    match value["type"].as_str().unwrap_or("") {
                        "announced" => {
                            device_id = value["device"]["id"].as_str().map(str::to_string);
                            announced = device_id.is_some();
                            shared.set_status(|s| { s.connected = announced; s.error.clear(); s.confirmed += 1; });
                        }
                        "error" => {
                            let reason = value["reason"].as_str().unwrap_or("The host refused the request.");
                            shared.set_status(|s| s.error = clean_reason(reason));
                        }
                        "approve" => approval(shared, approver, &pending, &out_tx, &value),
                        "connect" => stream(shared, connector, device_id.clone(), &out_tx, &value),
                        "terminal_open" => terminal_open(shared, &mut terminals, &terminal_out, &out_tx, &terminal_failed, &value),
                        "terminal_input" | "terminal_close" => {
                            if let Some(id) = request_id(&value) {
                                let inner = shared.inner.lock().unwrap_or_else(|e| e.into_inner());
                                if let Some(entry) = inner.terminals.get(&id) {
                                    if value["type"] == "terminal_close" { entry.cancel.cancel(); }
                                    else { entry.input(&value); }
                                }
                            }
                        }
                        _ => {}
                    }
                }
            }
        }
    };
    // The channel and everything on it ends together: approvals, streams, the socket.
    pending.cancel_all(approver);
    {
        let mut inner = shared.inner.lock().unwrap_or_else(|e| e.into_inner());
        for entry in inner.terminals.values() {
            entry.cancel.cancel();
        }
        for (_, (_, handle)) in inner.streams.drain() {
            handle.abort();
        }
    }
    while terminals.join_next().await.is_some() {}
    let _ = socket
        .close(Some(CloseFrame {
            code: CloseCode::Normal,
            reason: "".into(),
        }))
        .await;
    (end, announced)
}
async fn send(socket: &mut DeviceSocket, value: Value) -> Result<()> {
    tokio::time::timeout(
        Duration::from_secs(20),
        socket.send(Message::Text(value.to_string().into())),
    )
    .await
    .map_err(|_| "The device channel write stalled.".to_string())?
    .map_err(|_| "The device channel was closed.".into())
}
/// The characters omo never shows as they are (`internal/textsafe`): controls, bidirectional and
/// invisible characters. The joiners U+200C and U+200D stay: emoji and several scripts need them.
fn is_hidden(c: char) -> bool {
    matches!(c,
        '\u{ad}' | '\u{61c}' | '\u{200b}' | '\u{200e}' | '\u{200f}' | '\u{feff}'
        | '\u{2028}' | '\u{2029}'
        | '\u{202a}'..='\u{202e}'
        | '\u{2060}'..='\u{2064}'
        | '\u{2066}'..='\u{206f}'
        | '\u{fff9}'..='\u{fffb}'
        | '\u{e0000}'..='\u{e007f}')
        || c.is_control()
}
/// One line of at most 200 characters, without hidden characters.
fn clean_reason(reason: &str) -> String {
    reason
        .chars()
        .filter(|c| !is_hidden(*c))
        .take(200)
        .collect()
}
fn wire_target(value: &Value) -> Result<PortTarget> {
    let port = value["port"]
        .as_u64()
        .and_then(|p| u16::try_from(p).ok())
        .ok_or("invalid target")?;
    PortTarget::new(value["host"].as_str().unwrap_or(""), port)
}
fn request_id(value: &Value) -> Option<String> {
    value["id"]
        .as_str()
        .filter(|id| !id.is_empty() && id.len() <= MAX_ID)
        .map(str::to_string)
}

fn approval(
    shared: &Arc<Shared>,
    approver: &Arc<dyn Approver>,
    pending: &Arc<Pending>,
    out: &mpsc::UnboundedSender<Value>,
    value: &Value,
) {
    let Some(id) = request_id(value) else { return };
    let answer = |approved: bool, reason: &str| approval_message(&id, approved, reason);
    let Ok(target) = wire_target(&value["target"]) else {
        let _ = out.send(answer(false, "invalid target"));
        return;
    };
    let (agents, needs) = {
        let inner = shared.inner.lock().unwrap_or_else(|e| e.into_inner());
        (
            inner.policy.ports.mode == PortMode::Agents,
            inner.policy.needs_approval(&target),
        )
    };
    if !agents {
        let _ = out.send(answer(false, "this computer is not shared with agents"));
        return;
    }
    if !needs {
        // Loopback and named targets are always allowed in agents mode: nothing to ask.
        let _ = out.send(approval_message(&id, true, ""));
        return;
    }
    let owner = clean_reason(value["owner"].as_str().unwrap_or(""));
    let (shared, approver, out_tx, tracked) = (
        shared.clone(),
        approver.clone(),
        out.clone(),
        pending.clone(),
    );
    let task_id = id.clone();
    // The count and the insert are one step, so a burst cannot get past the bound.
    let mut waiting = pending.0.lock().unwrap_or_else(|e| e.into_inner());
    if waiting.contains_key(&id) {
        drop(waiting);
        let _ = out.send(answer(false, "a question with that id is already waiting"));
        return;
    }
    if waiting.len() >= MAX_PENDING_APPROVALS {
        drop(waiting);
        let _ = out.send(answer(false, "too many questions are waiting for the user"));
        return;
    }
    let task = tokio::spawn(async move {
        let _withdraw = Withdraw(approver.clone(), task_id.clone(), tracked);
        let asked = approver.ask(ApprovalRequest {
            id: task_id.clone(),
            target: target.clone(),
            owner,
        });
        let (approved, reason) = match tokio::time::timeout(APPROVAL_TIMEOUT, asked).await {
            Ok(true) => (true, ""),
            Ok(false) => (false, "denied by the user"),
            Err(_) => (false, "the user did not answer in time"),
        };
        if approved {
            shared
                .inner
                .lock()
                .unwrap_or_else(|e| e.into_inner())
                .policy
                .approve(target);
        }
        let _ = out_tx.send(approval_message(&task_id, approved, reason));
    });
    waiting.insert(id, task.abort_handle());
}

fn approval_message(id: &str, approved: bool, reason: &str) -> Value {
    let mut message = json!({"type": "approval", "id": id, "approved": approved});
    if !reason.is_empty() {
        message["reason"] = reason.into();
    }
    message
}

fn stream(
    shared: &Arc<Shared>,
    connector: &ForwardConnector,
    device: Option<String>,
    out: &mpsc::UnboundedSender<Value>,
    value: &Value,
) {
    let Some(id) = request_id(value) else { return };
    let refuse = |reason: &str| {
        let _ = out.send(json!({"type": "refused", "id": id, "reason": reason}));
    };
    let Some(device) = device else {
        return refuse("the device channel is not announced yet");
    };
    let Ok(target) = wire_target(&value["target"]) else {
        return refuse("invalid target");
    };
    let mut inner = shared.inner.lock().unwrap_or_else(|e| e.into_inner());
    if !inner.policy.allows(&target) {
        drop(inner);
        return refuse("this computer does not share that target");
    }
    let (shared_task, connector, out_task, id_task, target_task) = (
        shared.clone(),
        connector.clone(),
        out.clone(),
        id.clone(),
        target.clone(),
    );
    // Registered while the policy lock is held, so a setting change cannot miss it.
    let task = tokio::spawn(async move {
        let result = pump(&connector, &device, &id_task, &target_task).await;
        if let Err(reason) = result {
            let _ = out_task.send(json!({"type": "refused", "id": id_task, "reason": reason}));
        }
        shared_task
            .inner
            .lock()
            .unwrap_or_else(|e| e.into_inner())
            .streams
            .remove(&id_task);
    });
    inner.streams.insert(id, (target, task.abort_handle()));
}
/// Dial the target, then open the stream of the host and carry bytes until either side ends.
/// An error is the reason for a refusal; it is returned only while no stream exists yet.
async fn pump(
    connector: &ForwardConnector,
    device: &str,
    id: &str,
    target: &PortTarget,
) -> std::result::Result<(), String> {
    let dialed = tokio::time::timeout(
        DIAL_TIMEOUT,
        TcpStream::connect((target.host.as_str(), target.port)),
    )
    .await
    .map_err(|_| format!("{} did not answer in time", target.display()))?
    .map_err(|e| format!("cannot reach {}: {}", target.display(), e.kind()))?;
    let _ = dialed.set_nodelay(true);
    let mut tcp = dialed;
    let mut tunnel = connector
        .device_stream(device, id)
        .await
        .map_err(|_| "the host did not accept the stream".to_string())?;
    let _ = tokio::io::copy_bidirectional(&mut tcp, &mut tunnel).await;
    Ok(())
}

fn terminal_open(
    shared: &Arc<Shared>,
    tasks: &mut tokio::task::JoinSet<()>,
    out: &mpsc::Sender<Value>,
    refusals: &mpsc::UnboundedSender<Value>,
    failed: &CancellationToken,
    value: &Value,
) {
    let Some(id) = request_id(value) else {
        return;
    };
    let refuse = |reason: &str| {
        let _ = refusals.send(json!({"type":"terminal_refused","id":id,"reason":reason}));
    };
    let mut inner = shared.inner.lock().unwrap_or_else(|e| e.into_inner());
    if !inner.terminal {
        return refuse("Terminal access is off on this computer.");
    }
    if inner.terminals.contains_key(&id) {
        return refuse("Terminal session already exists.");
    }
    if inner.terminals.len() >= 128 {
        return refuse("Too many terminal sessions on this computer.");
    }
    let request = match crate::device_terminal::Request::parse(value) {
        Ok(request) => request,
        Err(reason) => return refuse(&reason),
    };
    let cancel = CancellationToken::new();
    let (input, receive) = mpsc::channel(8);
    let (done, finished) = watch::channel(false);
    inner.terminals.insert(
        id.clone(),
        crate::device_terminal::Entry {
            cancel: cancel.clone(),
            failed: failed.clone(),
            input: Some(input),
            done: finished,
        },
    );
    tasks.spawn(crate::device_terminal::run(
        shared.clone(),
        id,
        request,
        receive,
        cancel,
        out.clone(),
        done,
        failed.clone(),
    ));
}
