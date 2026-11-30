//! Ports of this computer for an external omo: the channel of one connection and its prompts.
//! Desktop only; Android never offers, stores or opens any of it.
use omo_ui_core::{
    ApprovalRequest, Approver, BoardClient, Config, DeviceChannel, ForwardConnector, Mode,
    PortMode, PortTarget, Ports, Result,
};
use serde::Serialize;
use std::{
    collections::HashMap,
    future::Future,
    pin::Pin,
    sync::{Arc, Mutex},
};
use tauri::{AppHandle, Emitter, Manager};
use tokio::sync::oneshot;

/// A question for the user: the connected host asks for a target that nothing allows yet.
#[derive(Clone, Serialize)]
pub struct Prompt {
    pub id: String,
    /// The omo host that asks, as the connection names it.
    pub host: String,
    pub target: String,
    /// Who asks on that host: an agent's display name, or `user`.
    pub owner: String,
}
#[derive(Default)]
pub struct Prompts {
    inner: Mutex<Inner>,
}
#[derive(Default)]
struct Inner {
    next: u64,
    list: Vec<Prompt>,
    answers: HashMap<String, oneshot::Sender<bool>>,
}
impl Prompts {
    pub fn list(&self) -> Vec<Prompt> {
        self.inner
            .lock()
            .map(|i| i.list.clone())
            .unwrap_or_default()
    }
    fn add(&self, host: &str, request: &ApprovalRequest) -> (String, oneshot::Receiver<bool>) {
        let mut inner = self.inner.lock().unwrap_or_else(|e| e.into_inner());
        inner.next += 1;
        // The host's request ids are its own; the prompt id is ours, so one cannot answer another.
        let id = format!("{}:{}", inner.next, request.id);
        let (send, receive) = oneshot::channel();
        inner.answers.insert(id.clone(), send);
        inner.list.push(Prompt {
            id: id.clone(),
            host: host.to_string(),
            target: request.target.display(),
            owner: request.owner.clone(),
        });
        (id, receive)
    }
    fn take(&self, id: &str) -> Option<oneshot::Sender<bool>> {
        let mut inner = self.inner.lock().unwrap_or_else(|e| e.into_inner());
        inner.list.retain(|p| p.id != id);
        inner.answers.remove(id)
    }
    /// The prompt of a host request that ended before the user answered.
    fn withdraw_request(&self, request_id: &str) -> bool {
        let suffix = format!(":{request_id}");
        let ids: Vec<String> = self
            .list()
            .into_iter()
            .filter(|p| p.id.ends_with(&suffix))
            .map(|p| p.id)
            .collect();
        for id in &ids {
            // Dropping the sender ends the question; nobody answers it any more.
            self.take(id);
        }
        !ids.is_empty()
    }
}

struct Ask {
    app: AppHandle,
    prompts: Arc<Prompts>,
    host: String,
}
fn announce(app: &AppHandle, prompts: &Prompts) {
    let _ = app.emit_to("setup", "omo-device-approvals", prompts.list());
}
impl Approver for Ask {
    fn ask(&self, request: ApprovalRequest) -> Pin<Box<dyn Future<Output = bool> + Send>> {
        let (id, answer) = self.prompts.add(&self.host, &request);
        announce(&self.app, &self.prompts);
        // The question is shown by the bundled connection screen, which the user can trust.
        crate::windows::show_setup(&self.app);
        let (app, prompts) = (self.app.clone(), self.prompts.clone());
        Box::pin(async move {
            let allowed = answer.await.unwrap_or(false);
            prompts.take(&id);
            announce(&app, &prompts);
            allowed
        })
    }
    fn withdraw(&self, id: &str) {
        if self.prompts.withdraw_request(id) {
            announce(&self.app, &self.prompts);
        }
    }
}

/// How the prompt names the omo host: its address, or the relay and host id.
pub fn host_label(config: &Config) -> String {
    match config.mode {
        Mode::Relay => format!("{} via relay {}", config.host_id, config.origin),
        _ => config.origin.trim_end_matches('/').to_string(),
    }
}
/// What this computer calls itself on the host: the relay device's name, else its host name.
fn channel_name(config: &Config) -> String {
    if config.mode == Mode::Relay && !config.device_name.is_empty() {
        config.device_name.clone()
    } else {
        crate::default_device_name(None)
    }
}

/// Open the channel of a connection: only for an external host that offers it and only while the
/// setting is not off. `client` carries the endpoint the connection talks to (for the relay,
/// its private board endpoint) and `config` the saved connection.
pub fn open(
    app: &AppHandle,
    client: &BoardClient,
    secret: &str,
    config: &Config,
    supported: bool,
) -> Result<Option<DeviceChannel>> {
    if !supported || config.mode == Mode::Local || config.ports.mode == PortMode::Off {
        return Ok(None);
    }
    let connector = ForwardConnector::new(&client.config, secret)?;
    let approver = Arc::new(Ask {
        app: app.clone(),
        prompts: app.state::<crate::Shell>().prompts.clone(),
        host: host_label(config),
    });
    let channel = tauri::async_runtime::block_on(async {
        DeviceChannel::start(
            connector,
            channel_name(config),
            config.ports.clone(),
            approver,
        )
    });
    watch(app, &channel);
    Ok(Some(channel))
}
/// The connection screen shows the channel's state: tell it when that changes.
fn watch(app: &AppHandle, channel: &DeviceChannel) {
    let mut status = channel.subscribe();
    let app = app.clone();
    tauri::async_runtime::spawn(async move {
        while status.changed().await.is_ok() {
            let app = app.clone();
            let _ = tauri::async_runtime::spawn_blocking(move || {
                if let Ok(setup) = crate::snapshot(&app.state::<crate::Shell>(), &app) {
                    let _ = app.emit_to("setup", "device-state", setup);
                }
            })
            .await;
        }
    });
}
pub fn close(channel: Option<DeviceChannel>) {
    if let Some(channel) = channel {
        tauri::async_runtime::block_on(channel.close());
    }
}

/// `[HOST:]PORT` lines as the user typed them.
pub fn parse_targets(lines: &[String]) -> Result<Vec<PortTarget>> {
    lines
        .iter()
        .map(|l| l.trim())
        .filter(|l| !l.is_empty())
        .map(PortTarget::parse)
        .collect()
}

/// Apply a new setting to the saved connection and to its open channel. Runs on a worker
/// thread under `Desktop::operation`.
pub fn set_ports(app: &AppHandle, mode: PortMode, targets: Vec<PortTarget>) -> Result<()> {
    let state = app.state::<crate::Shell>();
    let mut session = state
        .session
        .lock()
        .map_err(|_| "Connection state is unavailable.")?;
    let config = session
        .config
        .as_mut()
        .filter(|c| c.mode != Mode::Local)
        .ok_or(
            "Only an external omo host can reach ports of this computer. Connect to one first.",
        )?;
    let mut ports = Ports { mode, targets };
    ports.normalize()?;
    let mut updated = config.clone();
    updated.ports = ports.clone();
    omo_ui_core::save_config(&state.root, &updated)?;
    *config = updated.clone();
    if let Some(active) = session.active.as_mut() {
        match (active.device.as_ref(), ports.mode) {
            (Some(_), PortMode::Off) => close(active.device.take()),
            (Some(channel), _) => channel.update(ports),
            (None, PortMode::Off) => {}
            (None, _) => {
                active.device = open(
                    app,
                    &active.client,
                    &active.secret,
                    &updated,
                    active.device_support,
                )?;
            }
        }
    }
    Ok(())
}
pub fn answer(app: &AppHandle, id: &str, allow: bool) -> Result<()> {
    let prompts = app.state::<crate::Shell>().prompts.clone();
    let sender = prompts
        .take(id)
        .ok_or("That question was already answered or has expired.")?;
    let _ = sender.send(allow);
    announce(app, &prompts);
    Ok(())
}
