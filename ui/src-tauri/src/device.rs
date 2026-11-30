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
    /// The host's own id of the request, which a withdrawal names.
    #[serde(skip)]
    request: String,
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
            request: request.id.clone(),
        });
        (id, receive)
    }
    fn take(&self, id: &str) -> Option<oneshot::Sender<bool>> {
        let mut inner = self.inner.lock().unwrap_or_else(|e| e.into_inner());
        inner.list.retain(|p| p.id != id);
        inner.answers.remove(id)
    }
    /// The prompt of a host request that ended before the user answered: the exact request of
    /// that host, never another host's or another request's whose id ends the same way.
    fn withdraw_request(&self, host: &str, request_id: &str) -> bool {
        let ids: Vec<String> = self
            .list()
            .into_iter()
            .filter(|p| p.host == host && p.request == request_id)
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
        if self.prompts.withdraw_request(&self.host, id) {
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
    if !supported
        || config.mode == Mode::Local
        || (config.ports.mode == PortMode::Off && !config.terminal)
    {
        return Ok(None);
    }
    let connector = ForwardConnector::new(&client.config, secret)?;
    let approver = Arc::new(Ask {
        app: app.clone(),
        prompts: app.state::<crate::Shell>().prompts.clone(),
        host: host_label(config),
    });
    let channel = tauri::async_runtime::block_on(async {
        let channel = DeviceChannel::start(
            connector,
            channel_name(config),
            config.ports.clone(),
            approver,
        );
        channel.set_terminal(config.terminal).await;
        channel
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
pub fn set_ports(
    app: &AppHandle,
    connection: &str,
    mode: PortMode,
    targets: Vec<PortTarget>,
) -> Result<()> {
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
    require_connection(config, connection)?;
    let mut ports = Ports { mode, targets };
    ports.normalize()?;
    let mut updated = config.clone();
    updated.ports = ports.clone();
    omo_ui_core::save_config(&state.root, &updated)?;
    *config = updated.clone();
    if let Some(active) = session.active.as_mut() {
        reconcile(app, active, &updated)?;
    }
    Ok(())
}
/// Apply only the explicit grant from bundled setup; connection forms never accept this field.
pub fn set_terminal(app: &AppHandle, connection: &str, enabled: bool) -> Result<()> {
    let state = app.state::<crate::Shell>();
    let mut session = state
        .session
        .lock()
        .map_err(|_| "Connection state is unavailable.")?;
    if !session
        .active
        .as_ref()
        .is_some_and(|active| active.device_support)
    {
        return Err("Connect to an external omo host with device support first.".into());
    }
    let config = session
        .config
        .as_mut()
        .filter(|c| c.mode != Mode::Local)
        .ok_or("Only an external omo host can use a terminal on this computer.")?;
    require_connection(config, connection)?;
    let mut updated = config.clone();
    updated.terminal = enabled;
    omo_ui_core::save_config(&state.root, &updated)?;
    *config = updated.clone();
    if let Some(active) = session.active.as_mut() {
        reconcile(app, active, &updated)?;
    }
    Ok(())
}
/// Check under the native operation/session locks: a queued grant belongs to the connection
/// the trusted setup displayed, even if another connect operation finished before this one.
fn require_connection(config: &Config, connection: &str) -> Result<()> {
    if config.mode == Mode::Local || connection.is_empty() || config.id != connection {
        return Err("The connection changed. Review sharing settings for the current host.".into());
    }
    Ok(())
}
fn reconcile(app: &AppHandle, active: &mut crate::Connection, config: &Config) -> Result<()> {
    if config.ports.mode == PortMode::Off && !config.terminal {
        close(active.device.take());
    } else if let Some(channel) = active.device.as_ref() {
        channel.update(config.ports.clone());
        tauri::async_runtime::block_on(channel.set_terminal(config.terminal));
    } else {
        active.device = open(
            app,
            &active.client,
            &active.secret,
            config,
            active.device_support,
        )?;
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

#[cfg(test)]
mod connection_grants {
    use super::*;
    #[test]
    fn queued_sharing_grant_refuses_the_replacement_connection() {
        let config: Config = serde_json::from_value(serde_json::json!({
            "id":"connection-a", "mode":"direct", "origin":"https://a.example/",
            "auth":"none", "username":"", "notifications":false, "remember":false
        }))
        .unwrap();
        let operation = Arc::new(Mutex::new(()));
        let current = Arc::new(Mutex::new(config));
        let held = operation.lock().unwrap();
        let (queued, wait) = std::sync::mpsc::channel();
        let worker_operation = operation.clone();
        let worker_current = current.clone();
        let grant = std::thread::spawn(move || {
            queued.send(()).unwrap();
            let _operation = worker_operation.lock().unwrap();
            let config = worker_current.lock().unwrap();
            require_connection(&config, "connection-a")
        });
        wait.recv().unwrap();
        {
            let mut config = current.lock().unwrap();
            config.id = "connection-b".into();
            config.origin = "https://b.example/".into();
        }
        drop(held);
        assert!(grant.join().unwrap().is_err());
        let config = current.lock().unwrap();
        assert!(!config.terminal);
        assert_eq!(config.ports.mode, PortMode::Off);
        require_connection(&config, "connection-b").unwrap();
        let mut local = config.clone();
        local.mode = Mode::Local;
        assert!(require_connection(&local, "connection-b").is_err());
    }
}

#[cfg(test)]
mod withdrawal {
    use super::*;
    fn request(id: &str) -> ApprovalRequest {
        ApprovalRequest {
            id: id.into(),
            target: PortTarget::new("10.0.0.1", 80).unwrap(),
            owner: "agent".into(),
        }
    }
    #[test]
    fn a_withdrawal_takes_back_only_the_exact_request_of_that_host() {
        let prompts = Prompts::default();
        let (_a, _wa) = prompts.add("host-a", &request("1"));
        let (_b, _wb) = prompts.add("host-a", &request("x:1"));
        let (_c, _wc) = prompts.add("host-b", &request("1"));
        assert!(prompts.withdraw_request("host-a", "1"));
        let left: Vec<_> = prompts.list().into_iter().map(|p| (p.host, p.id)).collect();
        assert_eq!(
            left,
            vec![
                ("host-a".to_string(), "2:x:1".to_string()),
                ("host-b".to_string(), "3:1".to_string())
            ]
        );
        assert!(!prompts.withdraw_request("host-a", "1"));
    }
}
