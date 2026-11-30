#[cfg(target_os = "android")]
mod android_auth;
#[cfg(target_os = "android")]
mod android_browser;
#[cfg(target_os = "android")]
mod android_notifications;
#[cfg(not(target_os = "android"))]
mod browser;
mod credentials;
mod links;
pub use credentials::RelaySecrets;
#[cfg(not(target_os = "android"))]
mod desktop;
#[cfg(not(target_os = "android"))]
mod device;
#[cfg(not(target_os = "android"))]
mod forwards;
#[cfg(target_os = "macos")]
mod macos_auth;
mod platform;
#[cfg(windows)]
mod preview_profile;
mod relay;
mod relay_auth;
#[cfg(not(target_os = "android"))]
mod toast_identity;
mod windows;
#[cfg(windows)]
mod windows_chrome;

use omo_ui_core::{
    Auth, BoardClient, Config, Mode, NotificationMode, Recovery, Result, load_config, save_config,
};
#[cfg(not(target_os = "android"))]
use omo_ui_core::{Delivery, Poll, read_json, write_json};
use serde::{Deserialize, Serialize};
#[cfg(not(target_os = "android"))]
use std::time::Duration;
use std::{path::PathBuf, sync::Mutex};
use tauri::{AppHandle, Emitter, Manager, WebviewWindow};
#[cfg(not(target_os = "android"))]
use tauri_plugin_notification::NotificationExt;

struct Connection {
    client: BoardClient,
    secret: String,
    browser_tunnel: bool,
    #[cfg(target_os = "android")]
    browser: Option<android_browser::Resources>,
    #[cfg(not(target_os = "android"))]
    delivery: Delivery,
    polling: bool,
    #[cfg(not(target_os = "android"))]
    board_label: String,
    #[cfg(not(target_os = "android"))]
    forwards: Option<forwards::Resources>,
    /// The channel that gives the host the ports of this computer; closed with the connection.
    #[cfg(not(target_os = "android"))]
    device: Option<omo_ui_core::DeviceChannel>,
    /// The host offers the device channel (`ui.device.v1`).
    #[cfg(not(target_os = "android"))]
    device_support: bool,
    /// Android relay: the private SOCKS listener behind the board WebView's `.omo` addresses.
    #[cfg(target_os = "android")]
    #[allow(dead_code)] // Held for its Drop: the listener ends with the connection.
    apps: Option<omo_ui_core::ForwardListener>,
}
#[derive(Default)]
struct Session {
    config: Option<Config>,
    active: Option<Connection>,
    error: String,
    recovery: Option<Recovery>,
    relay_view: Option<omo_ui_core::relay::RelayView>,
    relay_notifications: Option<omo_ui_core::relay::NotificationSecrets>,
    #[cfg(target_os = "android")]
    pending_activation: Option<(String, String)>,
}
struct Shell {
    #[cfg(target_os = "android")]
    operation: Mutex<()>,
    relay: Mutex<Option<std::sync::Arc<omo_ui_core::relay::RelayConnection>>>,
    relay_login: Mutex<relay_auth::Login>,
    root: PathBuf,
    /// Hosts the user added: the ui shows pages of these hosts itself.
    link_hosts: std::sync::RwLock<Vec<String>>,
    session: Mutex<Session>,
    #[cfg(not(target_os = "android"))]
    desktop: desktop::Desktop,
    /// Questions of the host that wait for the user (a target nothing allows yet).
    #[cfg(not(target_os = "android"))]
    prompts: std::sync::Arc<device::Prompts>,
}
#[derive(Clone, Serialize)]
struct Setup {
    link_hosts: Vec<String>,
    relay: Option<omo_ui_core::relay::RelayView>,
    config: Option<Config>,
    android: bool,
    connected: bool,
    polling: bool,
    forward_tunnel: bool,
    browser_tunnel: bool,
    forward_generation: String,
    /// The host offers its agents the ports of this computer, and this connection may use it.
    device_ports: bool,
    device_status: Option<omo_ui_core::DeviceStatus>,
    /// Questions of the host the user has to answer (Allow or Deny).
    device_approvals: Vec<serde_json::Value>,
    error: String,
    recovery: Option<Recovery>,
    /// What this device calls itself: the saved name, else the system's own.
    device_name: String,
}
/// The device's own name for the wizard's field (never empty).
fn default_device_name(_native: Option<&str>) -> String {
    let found = _native
        .map(str::to_string)
        .or_else(|| std::env::var("COMPUTERNAME").ok())
        .or_else(|| std::env::var("HOSTNAME").ok())
        .or_else(|| std::fs::read_to_string("/etc/hostname").ok())
        .or_else(|| {
            let out = std::process::Command::new("hostname").output().ok()?;
            String::from_utf8(out.stdout).ok()
        })
        .map(|n| omo_ui_core::clean_device_name(&n))
        .filter(|n| !n.is_empty());
    found.unwrap_or_else(|| "My device".into())
}
#[derive(Deserialize)]
struct Settings {
    mode: Mode,
    origin: String,
    auth: Auth,
    username: String,
    notifications: bool,
    #[serde(default)]
    notification_mode: NotificationMode,
    remember: bool,
    secret: String,
    #[serde(default)]
    stop_with_window: bool,
    #[serde(default = "default_true")]
    auto_connect: bool,
    #[serde(default)]
    reset_identity: bool,
}
fn default_true() -> bool {
    true
}

fn require_setup(window: &WebviewWindow) -> Result<()> {
    // ACL also enforces the invoking document's local origin, including subframes.
    let url = window
        .url()
        .map_err(|_| "Cannot identify the connection document.")?;
    if window.label() != "setup" || !omo_ui_core::trusted_setup_document(&url) {
        return Err("Only the bundled connection screen can configure omo ui.".into());
    }
    Ok(())
}
fn snapshot(state: &Shell, _app: &AppHandle) -> Result<Setup> {
    let s = state
        .session
        .lock()
        .map_err(|_| "Connection state is unavailable.")?;
    let relay = state
        .relay
        .lock()
        .map_err(|_| "Relay connection state is unavailable.")?
        .as_ref()
        .map(|r| r.view())
        .or_else(|| s.relay_view.clone());
    #[cfg(target_os = "android")]
    let native: serde_json::Value = android_worker(_app).call("status", ())?;
    #[cfg(target_os = "android")]
    return Ok(Setup {
        link_hosts: links::hosts(_app),
        relay,
        config: s.config.clone(),
        android: true,
        connected: s.active.is_some() || native["connected"].as_bool().unwrap_or(false),
        polling: s.active.as_ref().is_some_and(|c| c.polling)
            || native["polling"].as_bool().unwrap_or(false),
        forward_tunnel: false,
        browser_tunnel: s.active.as_ref().is_some_and(|c| c.browser_tunnel)
            && native["proxy_browser_supported"].as_bool().unwrap_or(false),
        forward_generation: String::new(),
        device_ports: false,
        device_status: None,
        device_approvals: Vec::new(),
        error: if s.error.is_empty() {
            native["error"].as_str().unwrap_or("").into()
        } else {
            s.error.clone()
        },
        recovery: serde_json::from_value(native["recovery"].clone()).ok(),
        device_name: s
            .config
            .as_ref()
            .map(|c| c.device_name.clone())
            .filter(|n| !n.is_empty())
            .unwrap_or_else(|| default_device_name(native["device_name"].as_str())),
    });
    #[cfg(not(target_os = "android"))]
    Ok(Setup {
        link_hosts: links::hosts(_app),
        relay,
        config: s.config.clone(),
        android: cfg!(target_os = "android"),
        connected: s.active.is_some(),
        polling: s.active.as_ref().is_some_and(|c| c.polling)
            || s.relay_notifications.is_some()
                && s.config.as_ref().is_some_and(|c| c.notifications),
        forward_tunnel: s.active.as_ref().is_some_and(|c| c.forwards.is_some()),
        browser_tunnel: s.active.as_ref().is_some_and(|c| c.browser_tunnel),
        forward_generation: s
            .active
            .as_ref()
            .and_then(|c| c.forwards.as_ref())
            .map(|r| r.generation.clone())
            .unwrap_or_default(),
        device_ports: s.active.as_ref().is_some_and(|c| c.device_support)
            && s.config.as_ref().is_some_and(|c| c.mode != Mode::Local),
        device_status: s
            .active
            .as_ref()
            .and_then(|c| c.device.as_ref())
            .map(|d| d.status()),
        device_approvals: _app
            .state::<Shell>()
            .prompts
            .list()
            .into_iter()
            .filter_map(|p| serde_json::to_value(p).ok())
            .collect(),
        error: s.error.clone(),
        recovery: s.recovery.clone(),
        device_name: s
            .config
            .as_ref()
            .map(|c| c.device_name.clone())
            .filter(|n| !n.is_empty())
            .unwrap_or_else(|| default_device_name(None)),
    })
}
#[tauri::command]
async fn get_setup(window: WebviewWindow, app: AppHandle) -> Result<Setup> {
    require_setup(&window)?;
    tauri::async_runtime::spawn_blocking(move || snapshot(&app.state::<Shell>(), &app))
        .await
        .map_err(|_| "Cannot read connection state.")?
}
#[tauri::command]
async fn connect(window: WebviewWindow, app: AppHandle, settings: Settings) -> Result<Setup> {
    require_setup(&window)?;
    if settings.mode == Mode::Relay {
        return Err("Use the native relay connection action.".into());
    }
    if settings.mode == Mode::Local {
        return Err(if cfg!(target_os = "android") {
            "Android requires an external omo host."
        } else {
            "Use the local connection action."
        }
        .into());
    }
    tauri::async_runtime::spawn_blocking(move || {
        let state = app.state::<Shell>();
        #[cfg(target_os = "android")]
        let _operation = state
            .operation
            .lock()
            .map_err(|_| "Connection operation state is unavailable.")?;
        #[cfg(not(target_os = "android"))]
        let _operation = state
            .desktop
            .operation
            .lock()
            .map_err(|_| "Local operation state is unavailable.")?;
        open_connection(&app, settings, None)
    })
    .await
    .map_err(|_| "The connection could not be opened.")?
}
fn open_connection(
    app: &AppHandle,
    settings: Settings,
    local_config: Option<Config>,
) -> Result<Setup> {
    let state = app.state::<Shell>();
    relay_auth::cancel(app)?;
    relay::stop(app)?;
    let mut s = state
        .session
        .lock()
        .map_err(|_| "Connection state is unavailable.")?;
    let mut config = local_config.unwrap_or_else(|| Config {
        id: Config::new_id(),
        mode: settings.mode,
        origin: settings.origin,
        host_id: String::new(),
        relay_provider: String::new(),
        relay_allow_loopback_http: false,
        auth: settings.auth,
        username: settings.username,
        notifications: settings.notifications,
        notification_mode: settings.notification_mode.clone(),
        remember: settings.remember,
        stop_with_window: settings.stop_with_window,
        auto_connect: settings.auto_connect,
        device_name: String::new(),
        ports: Default::default(),
        terminal: false,
    });
    config.auto_connect = settings.auto_connect;
    config.notifications = settings.notifications;
    config.notification_mode = settings.notification_mode;
    config.remember = settings.remember;
    config.stop_with_window = settings.stop_with_window;
    config.validate(cfg!(target_os = "android"))?;
    let prior = s.config.as_ref();
    let same = prior.is_some_and(|p| {
        p.origin == config.origin && p.auth == config.auth && p.username == config.username
    });
    if same && !settings.reset_identity {
        let prior = prior.expect("matching prior config");
        config.id = prior.id.clone();
        // The same host keeps the choice about this computer's ports; another host starts off.
        config.ports = prior.ports.clone();
        config.terminal = prior.terminal;
    }
    let secret = if settings.secret.is_empty() && config.auth != Auth::None && same {
        if let Some(active) = s.active.as_ref() {
            active.secret.clone()
        } else if prior.is_some_and(|p| p.remember) {
            credentials::read(&prior.expect("saved prior config").id)?
        } else {
            settings.secret
        }
    } else {
        settings.secret
    };
    #[cfg(target_os = "android")]
    if config.notifications {
        use tauri_plugin_notification::NotificationExt;
        if app
            .notification()
            .request_permission()
            .map_err(|_| "Cannot request Android notification permission.")?
            != tauri::plugin::PermissionState::Granted
        {
            return Err(
                "Enable notifications for omo ui in Android Settings to use native polling.".into(),
            );
        }
    }
    let client = BoardClient::new(config.clone(), secret.clone())?;
    let polling = client.connect(cfg!(target_os = "android"))?;
    let capabilities = client.capabilities(cfg!(target_os = "android"))?;
    #[cfg(not(target_os = "android"))]
    let device = capabilities.device;
    #[cfg(not(target_os = "android"))]
    let forward_resources = if capabilities.forward_tunnel || capabilities.browser_tunnel {
        Some(forwards::Resources::new(
            &client,
            &secret,
            capabilities.browser_tunnel,
        )?)
    } else {
        None
    };
    #[cfg(not(target_os = "android"))]
    let mut delivery: Delivery =
        read_json(&state.root, &format!("{}.json", config.id))?.unwrap_or_default();
    #[cfg(not(target_os = "android"))]
    if polling && delivery.cursor.is_none() {
        client.poll(
            &mut delivery,
            |_| Err("Unexpected notification during baseline.".into()),
            |d| write_json(&state.root, &format!("{}.json", config.id), d),
        )?;
    }
    #[cfg(not(target_os = "android"))]
    if config.mode == Mode::Direct && state.desktop.release(app, Some(&config.origin))? {
        // An alternate loopback hostname may identify the server we just stopped.
        // Verify that the proposed direct board is still available before saving it.
        client.connect(false)?;
    }
    if config.remember && config.auth != Auth::None {
        credentials::save(&config.id, &secret)?;
    }
    // An explicit opt-out must remove an earlier saved secret, not just hide its checkbox.
    if let Some(old) = prior.filter(|p| p.remember && p.auth != Auth::None) {
        if !config.remember || old.id != config.id {
            credentials::forget(&old.id)?;
        }
    }
    #[cfg(target_os = "android")]
    android_worker(app).call::<serde_json::Value>(
        "configure",
        serde_json::json!({
            "config":config,"secret":secret,"root":state.root,"enabled":polling,
        }),
    )?;
    save_config(&state.root, &config)?;
    #[cfg(not(target_os = "android"))]
    state
        .desktop
        .stop_with_window
        .store(config.stop_with_window, std::sync::atomic::Ordering::SeqCst);
    #[cfg(not(target_os = "android"))]
    if let Some(old) = s.active.as_mut() {
        forwards::close_connection(app, old)?;
    }
    #[cfg(target_os = "android")]
    if let Some(old) = s.active.as_mut() {
        android_browser::close(app, old)?;
    }
    windows::close_boards(&app);
    let board = windows::open_board(&app, &config, &secret, polling, None)?;
    #[cfg(not(target_os = "android"))]
    let device_channel = device::open(app, &client, &secret, &config, device)?;
    #[cfg(not(target_os = "android"))]
    let board_label = board.label().to_string();
    #[cfg(target_os = "android")]
    let _ = board;
    s.relay_view = None;
    s.config = Some(config);
    s.active = Some(Connection {
        client,
        secret,
        browser_tunnel: capabilities.browser_tunnel,
        #[cfg(target_os = "android")]
        browser: None,
        #[cfg(not(target_os = "android"))]
        delivery,
        polling,
        #[cfg(not(target_os = "android"))]
        board_label,
        #[cfg(not(target_os = "android"))]
        forwards: forward_resources,
        #[cfg(not(target_os = "android"))]
        device: device_channel,
        #[cfg(not(target_os = "android"))]
        device_support: device,
        #[cfg(target_os = "android")]
        apps: None,
    });
    s.error.clear();
    s.recovery = None;
    drop(s);
    #[cfg(not(target_os = "android"))]
    if let Some(setup) = crate::windows::get(&app, "setup") {
        let _ = setup.hide();
    }
    snapshot(&state, app)
}

#[tauri::command]
async fn disconnect(window: WebviewWindow, app: AppHandle) -> Result<Setup> {
    require_setup(&window)?;
    tauri::async_runtime::spawn_blocking(move || {
        let state = app.state::<Shell>();
        #[cfg(target_os = "android")]
        let _operation = state
            .operation
            .lock()
            .map_err(|_| "Connection operation state is unavailable.")?;
        #[cfg(not(target_os = "android"))]
        let _operation = state
            .desktop
            .operation
            .lock()
            .map_err(|_| "Local operation state is unavailable.")?;
        #[cfg(not(target_os = "android"))]
        state.desktop.release(&app, None)?;
        relay_auth::cancel(&app)?;
        relay::stop(&app)?;
        let mut s = state
            .session
            .lock()
            .map_err(|_| "Connection state is unavailable.")?;
        #[cfg(target_os = "android")]
        android_worker(&app).call::<serde_json::Value>("disconnect", ())?;
        #[cfg(not(target_os = "android"))]
        if let Some(old) = s.active.as_mut() {
            forwards::close_connection(&app, old)?;
        }
        #[cfg(target_os = "android")]
        if let Some(old) = s.active.as_mut() {
            android_browser::close(&app, old)?;
        }
        s.active = None;
        s.recovery = None;
        s.error.clear();
        windows::close_boards(&app);
        drop(s);
        snapshot(&state, &app)
    })
    .await
    .map_err(|_| "Cannot disconnect.")?
}
#[tauri::command]
async fn recover(window: WebviewWindow, app: AppHandle, replay: bool) -> Result<Setup> {
    require_setup(&window)?;
    tauri::async_runtime::spawn_blocking(move || {
        let state = app.state::<Shell>();
        let mut s = state
            .session
            .lock()
            .map_err(|_| "Connection state is unavailable.")?;
        #[cfg(target_os = "android")]
        {
            android_worker(&app)
                .call::<serde_json::Value>("recover", serde_json::json!({"replay":replay}))?;
            s.recovery = None;
            s.error.clear();
            drop(s);
            return snapshot(&state, &app);
        }
        #[cfg(not(target_os = "android"))]
        let recovery = s.recovery.clone().ok_or("No cursor recovery is pending.")?;
        #[cfg(not(target_os = "android"))]
        {
            let c = s.active.as_mut().ok_or("Connect to a board first.")?;
            recovery.apply(&mut c.delivery, replay, |d| {
                write_json(&state.root, &format!("{}.json", c.client.config.id), d)
            })?;
            s.recovery = None;
            s.error.clear();
            drop(s);
            snapshot(&state, &app)
        }
    })
    .await
    .map_err(|_| "Cannot recover the notification cursor.")?
}
/// Replaces the hosts the ui shows itself (`*` matches any characters). Applies to open
/// board windows at once.
#[tauri::command]
async fn set_link_hosts(
    window: WebviewWindow,
    app: AppHandle,
    hosts: Vec<String>,
) -> Result<Setup> {
    require_setup(&window)?;
    tauri::async_runtime::spawn_blocking(move || {
        let state = app.state::<Shell>();
        let hosts = omo_ui_core::links::normalize_hosts(&hosts)?;
        omo_ui_core::links::save_link_hosts(&state.root, &hosts)?;
        *state
            .link_hosts
            .write()
            .map_err(|_| "Link settings are unavailable.")? = hosts.clone();
        #[cfg(target_os = "android")]
        android_worker(&app)
            .call::<serde_json::Value>("setLinkHosts", serde_json::json!({ "hosts": hosts }))?;
        snapshot(&state, &app)
    })
    .await
    .map_err(|_| "Cannot save the link settings.")?
}
#[derive(Deserialize)]
struct PortsSettings {
    mode: omo_ui_core::PortMode,
    /// `[HOST:]PORT`, one target each.
    targets: Vec<String>,
}
/// Set which ports of this computer the external omo may reach. Only the bundled Connection
/// screen can: agents and the board have no command that changes it.
#[tauri::command]
async fn set_ports(
    window: WebviewWindow,
    app: AppHandle,
    connection: String,
    settings: PortsSettings,
) -> Result<Setup> {
    require_setup(&window)?;
    #[cfg(target_os = "android")]
    {
        let _ = (app, connection, settings);
        Err("Ports of this computer are unavailable on Android.".into())
    }
    #[cfg(not(target_os = "android"))]
    {
        tauri::async_runtime::spawn_blocking(move || {
            let state = app.state::<Shell>();
            let _operation = state
                .desktop
                .operation
                .lock()
                .map_err(|_| "Connection operation state is unavailable.")?;
            let targets = device::parse_targets(&settings.targets)?;
            device::set_ports(&app, &connection, settings.mode, targets)?;
            snapshot(&state, &app)
        })
        .await
        .map_err(|_| "Cannot save the port settings.")?
    }
}
/// Only bundled Connection setup can grant shell access. Remote content has no permission.
#[tauri::command]
async fn set_terminal(
    window: WebviewWindow,
    app: AppHandle,
    connection: String,
    enabled: bool,
) -> Result<Setup> {
    require_setup(&window)?;
    #[cfg(target_os = "android")]
    {
        let _ = (app, connection, enabled);
        Err("Terminal access is unavailable on Android.".into())
    }
    #[cfg(not(target_os = "android"))]
    {
        tauri::async_runtime::spawn_blocking(move || {
            let state = app.state::<Shell>();
            let _operation = state
                .desktop
                .operation
                .lock()
                .map_err(|_| "Connection operation state is unavailable.")?;
            device::set_terminal(&app, &connection, enabled)?;
            snapshot(&state, &app)
        })
        .await
        .map_err(|_| "Cannot save the terminal setting.")?
    }
}
/// The user's answer to a question of the host about reaching a target.
#[tauri::command]
async fn answer_device_approval(
    window: WebviewWindow,
    app: AppHandle,
    id: String,
    allow: bool,
) -> Result<Setup> {
    require_setup(&window)?;
    #[cfg(target_os = "android")]
    {
        let _ = (app, id, allow);
        Err("Ports of this computer are unavailable on Android.".into())
    }
    #[cfg(not(target_os = "android"))]
    {
        tauri::async_runtime::spawn_blocking(move || {
            device::answer(&app, &id, allow)?;
            snapshot(&app.state::<Shell>(), &app)
        })
        .await
        .map_err(|_| "Cannot answer the question.")?
    }
}
#[tauri::command]
async fn get_forwards(window: WebviewWindow, app: AppHandle) -> Result<serde_json::Value> {
    require_setup(&window)?;
    #[cfg(target_os = "android")]
    {
        let _ = app;
        Err("Desktop app forwarding is unavailable on Android.".into())
    }
    #[cfg(not(target_os = "android"))]
    {
        forward_action(window, app, |app| {
            serde_json::to_value(forwards::view(app)?).map_err(|_| "Cannot read apps.".into())
        })
        .await
    }
}
#[tauri::command]
async fn preview_forward(
    window: WebviewWindow,
    app: AppHandle,
    id: String,
) -> Result<serde_json::Value> {
    require_setup(&window)?;
    #[cfg(target_os = "android")]
    {
        let _ = (app, id);
        Err("Desktop app forwarding is unavailable on Android.".into())
    }
    #[cfg(not(target_os = "android"))]
    {
        forward_action(window, app, move |app| {
            serde_json::to_value(forwards::open(app, &id, None)?)
                .map_err(|_| "Cannot open preview.".into())
        })
        .await
    }
}
#[tauri::command]
async fn open_proxy_browser(
    window: WebviewWindow,
    app: AppHandle,
    address: String,
) -> Result<serde_json::Value> {
    require_setup(&window)?;
    #[cfg(target_os = "android")]
    {
        tauri::async_runtime::spawn_blocking(move || {
            let state = app.state::<Shell>();
            let _operation = state
                .operation
                .lock()
                .map_err(|_| "Connection operation state is unavailable.")?;
            android_browser::open(&app, &address)
        })
        .await
        .map_err(|_| "Cannot open proxy browser.")?
    }
    #[cfg(not(target_os = "android"))]
    {
        forward_action(window, app, move |app| {
            serde_json::to_value(forwards::open_browser(app, &address)?)
                .map_err(|_| "Cannot open proxy browser.".into())
        })
        .await
    }
}
#[tauri::command]
async fn expose_forward(
    window: WebviewWindow,
    app: AppHandle,
    id: String,
    port: String,
) -> Result<serde_json::Value> {
    require_setup(&window)?;
    #[cfg(target_os = "android")]
    {
        let _ = (app, id, port);
        Err("Desktop app forwarding is unavailable on Android.".into())
    }
    #[cfg(not(target_os = "android"))]
    {
        forward_action(window, app, move |app| {
            serde_json::to_value(forwards::open(app, &id, Some(&port))?)
                .map_err(|_| "Cannot expose app.".into())
        })
        .await
    }
}
#[tauri::command]
async fn stop_forward(
    window: WebviewWindow,
    app: AppHandle,
    id: String,
) -> Result<serde_json::Value> {
    require_setup(&window)?;
    #[cfg(target_os = "android")]
    {
        let _ = (app, id);
        Err("Desktop app forwarding is unavailable on Android.".into())
    }
    #[cfg(not(target_os = "android"))]
    {
        forward_action(window, app, move |app| {
            serde_json::to_value(forwards::stop(app, &id)?)
                .map_err(|_| "Cannot end exposure.".into())
        })
        .await
    }
}
#[cfg(not(target_os = "android"))]
async fn forward_action(
    window: WebviewWindow,
    app: AppHandle,
    action: impl FnOnce(&AppHandle) -> Result<serde_json::Value> + Send + 'static,
) -> Result<serde_json::Value> {
    require_setup(&window)?;
    tauri::async_runtime::spawn_blocking(move || {
        let state = app.state::<Shell>();
        let _operation = state
            .desktop
            .operation
            .lock()
            .map_err(|_| "Native operation state is unavailable.")?;
        action(&app)
    })
    .await
    .map_err(|_| "Cannot update app forwarding.")?
}
#[derive(Deserialize)]
struct LocalSettings {
    notifications: bool,
    remember: bool,
    #[serde(default)]
    stop_with_window: bool,
    #[serde(default = "default_true")]
    auto_connect: bool,
}
#[tauri::command]
async fn local_connect(
    window: WebviewWindow,
    app: AppHandle,
    settings: LocalSettings,
) -> Result<Setup> {
    require_setup(&window)?;
    #[cfg(target_os = "android")]
    {
        let _ = (app, settings);
        Err("Android requires an external omo host.".into())
    }
    #[cfg(not(target_os = "android"))]
    {
        tauri::async_runtime::spawn_blocking(move || connect_local(&app, settings))
            .await
            .map_err(|_| "The local connection could not be opened.")?
    }
}
#[cfg(not(target_os = "android"))]
fn connect_local(app: &AppHandle, settings: LocalSettings) -> Result<Setup> {
    let state = app.state::<Shell>();
    let _operation = state
        .desktop
        .operation
        .lock()
        .map_err(|_| "Local operation state is unavailable.")?;
    connect_local_locked(app, settings)
}
/// The local connection itself; the caller holds `desktop.operation`.
#[cfg(not(target_os = "android"))]
fn connect_local_locked(app: &AppHandle, settings: LocalSettings) -> Result<Setup> {
    let state = app.state::<Shell>();
    if state
        .desktop
        .exiting
        .load(std::sync::atomic::Ordering::SeqCst)
    {
        return Err("omo is exiting.".into());
    }
    state.desktop.stop_with_window.store(
        settings.stop_with_window,
        std::sync::atomic::Ordering::SeqCst,
    );
    // Keep the launch proof before authentication/configuration can fail.
    // A failed connection still leaves native close/Exit able to clean up.
    let local = omo_ui_core::local::LocalManager::from_env()?
        .connect_with_capture(|control| state.desktop.capture(app, control))?;
    // An attached replacement retires any earlier launch proof only
    // after its connection preparation succeeds.
    state.desktop.capture(app, local.control.clone())?;
    desktop::refresh(app)?;
    let config = local.config.clone();
    open_connection(
        app,
        Settings {
            mode: Mode::Local,
            origin: config.origin.clone(),
            auth: config.auth.clone(),
            username: config.username.clone(),
            secret: local.secret.clone(),
            notifications: settings.notifications,
            notification_mode: NotificationMode::Background,
            remember: settings.remember,
            stop_with_window: settings.stop_with_window,
            auto_connect: settings.auto_connect,
            reset_identity: false,
        },
        Some(config),
    )
}

/// Opens the saved direct or local connection when the app starts, if the user left
/// "connect automatically" on and the details are all there. Relay restores itself.
/// A failure leaves the setup window open with the reason, as a manual connect would.
fn auto_connect(app: &AppHandle) {
    let app = app.clone();
    tauri::async_runtime::spawn_blocking(move || {
        let state = app.state::<Shell>();
        // Like a manual connect, hold the operation lock first and read the saved choice
        // under it, so a connect or disconnect the user made meanwhile is never overwritten.
        #[cfg(target_os = "android")]
        let Ok(_operation) = state.operation.lock() else {
            return;
        };
        #[cfg(not(target_os = "android"))]
        let Ok(_operation) = state.desktop.operation.lock() else {
            return;
        };
        let config = state.session.lock().ok().and_then(|s| {
            let idle = s.active.is_none() && s.relay_view.is_none();
            s.config
                .clone()
                .filter(|c| idle && c.auto_connect && c.mode != Mode::Relay)
        });
        let Some(config) = config else { return };
        let result = (|| -> Result<()> {
            if config.mode == Mode::Local {
                #[cfg(target_os = "android")]
                return Err("Android requires an external omo host.".into());
                #[cfg(not(target_os = "android"))]
                connect_local_locked(
                    &app,
                    LocalSettings {
                        notifications: config.notifications,
                        remember: config.remember,
                        stop_with_window: config.stop_with_window,
                        auto_connect: true,
                    },
                )?;
                return Ok(());
            }
            let secret = if config.auth == Auth::None {
                String::new()
            } else if config.remember {
                credentials::read(&config.id)?
            } else {
                // No saved secret: there are no complete connection details to use.
                return Ok(());
            };
            open_connection(
                &app,
                Settings {
                    mode: config.mode.clone(),
                    origin: config.origin.clone(),
                    auth: config.auth.clone(),
                    username: config.username.clone(),
                    notifications: config.notifications,
                    notification_mode: config.notification_mode.clone(),
                    remember: config.remember,
                    secret,
                    stop_with_window: config.stop_with_window,
                    auto_connect: true,
                    reset_identity: false,
                },
                None,
            )?;
            Ok(())
        })();
        if let Err(error) = result {
            report_startup_error(&app, error);
        }
    });
}
/// A failed automatic connection shows its reason in the setup window, which is already
/// open and has loaded its state: store the error and push the new state to it.
pub(crate) fn report_startup_error(app: &AppHandle, error: String) {
    let state = app.state::<Shell>();
    if let Ok(mut s) = state.session.lock() {
        s.error = error;
    }
    if let Ok(setup) = snapshot(&state, app) {
        let _ = app.emit_to("setup", "relay-state", setup);
    }
}

#[cfg(not(target_os = "android"))]
fn poll(app: &AppHandle) -> Result<bool> {
    let state = app.state::<Shell>();
    let mut s = state
        .session
        .lock()
        .map_err(|_| "Connection state is unavailable.")?;
    if s.recovery.is_some() {
        return Ok(false);
    }
    if let Some(config) = s.config.clone().filter(|c| c.mode == Mode::Relay) {
        if !config.notifications {
            return Ok(false);
        }
        let Some(secrets) = s.relay_notifications.clone() else {
            return Ok(false);
        };
        let result = omo_ui_core::poll_relay_saved(&state.root, &config, secrets, |n| {
            show_notification(app, &config, n)
        });
        return match result {
            Ok(Poll::More) => {
                s.error.clear();
                Ok(true)
            }
            Ok(Poll::Idle) => {
                s.error.clear();
                Ok(false)
            }
            Err(error) => {
                s.error = error;
                Ok(false)
            }
            Ok(Poll::Recovery(_)) => Err("Unexpected relay cursor recovery.".into()),
        };
    }
    let Some(c) = s.active.as_mut().filter(|c| c.polling) else {
        return Ok(false);
    };
    let config = c.client.config.clone();
    let result = c.client.poll(
        &mut c.delivery,
        |n| show_notification(app, &config, n),
        |d| write_json(&state.root, &format!("{}.json", config.id), d),
    );
    match result {
        Ok(Poll::More) => {
            s.error.clear();
            Ok(true)
        }
        Ok(Poll::Idle) => {
            s.error.clear();
            Ok(false)
        }
        Ok(Poll::Recovery(recovery)) => {
            s.recovery = Some(recovery);
            s.error="Notification history changed. Open Connection to choose whether to replay retained events or start from now.".into();
            Ok(false)
        }
        Err(e) => {
            s.error = e;
            Ok(false)
        }
    }
}
#[cfg(not(target_os = "android"))]
fn show_notification(app: &AppHandle, config: &Config, n: &omo_ui_core::Notice) -> Result<()> {
    app.notification()
        .builder()
        .title(omo_ui_core::notification_text(&n.title, 80, false))
        .body(omo_ui_core::notification_text(
            &n.body,
            160,
            cfg!(target_os = "linux"),
        ))
        .extra("connection", &config.id)
        .extra("destination", &n.destination)
        .show()
        .map_err(|_| "Cannot submit the system notification.".into())
}
#[cfg_attr(mobile, tauri::mobile_entry_point)]
pub fn run() {
    tauri::Builder::default()
        .plugin(tauri_plugin_notification::init())
        .plugin(tauri_plugin_omo_notifications::init())
        .invoke_handler(tauri::generate_handler![
            get_setup,
            connect,
            disconnect,
            recover,
            local_connect,
            relay::relay_connect,
            relay_auth::relay_discover,
            relay_auth::relay_sign_in,
            relay_auth::relay_sign_in_cancel,
            get_forwards,
            preview_forward,
            open_proxy_browser,
            expose_forward,
            stop_forward,
            set_link_hosts,
            set_ports,
            set_terminal,
            answer_device_approval
        ])
        .setup(|app| {
            let root = app.path().app_config_dir()?;
            let (config, error) = match load_config(&root, cfg!(target_os = "android")) {
                Ok(c) => (c, String::new()),
                Err(e) => (None, e),
            };
            let link_hosts = omo_ui_core::links::load_link_hosts(&root).unwrap_or_default();
            #[cfg(not(target_os = "android"))]
            let desktop = desktop::Desktop::default();
            // The saved choice applies from the first window close, before any connection.
            #[cfg(not(target_os = "android"))]
            desktop.stop_with_window.store(
                config.as_ref().is_some_and(|c| c.stop_with_window),
                std::sync::atomic::Ordering::SeqCst,
            );
            app.manage(Shell {
                #[cfg(target_os = "android")]
                operation: Mutex::new(()),
                relay: Mutex::new(None),
                relay_login: Mutex::new(relay_auth::Login::default()),
                root,
                link_hosts: std::sync::RwLock::new(link_hosts),
                #[cfg(not(target_os = "android"))]
                desktop,
                #[cfg(not(target_os = "android"))]
                prompts: Default::default(),
                session: Mutex::new(Session {
                    config,
                    error,
                    ..Default::default()
                }),
            });
            #[cfg(windows)]
            toast_identity::register(&app.config().identifier, "omo ui");
            windows::create_setup(app.handle())?;
            relay::restore(app.handle());
            auto_connect(app.handle());
            #[cfg(target_os = "android")]
            {
                let handle = app.handle().clone();
                let browser_handle = handle.clone();
                android_worker(app.handle()).on_browser_closed(move |id| {
                    let app = browser_handle.clone();
                    tauri::async_runtime::spawn_blocking(move || {
                        android_browser::retired(&app, &id)
                    });
                })?;
                android_worker(app.handle()).on_activation(move |id, path| {
                    let handle = handle.clone();
                    tauri::async_runtime::spawn_blocking(move || {
                        activate_android(&handle, &id, &path)
                    });
                })?;
            }
            #[cfg(not(target_os = "android"))]
            {
                windows::menu(app.handle())?;
                // Without a tray (no status notifier on some Linux desktops) the app still starts;
                // closing a window then reports the problem instead of hiding it.
                let _ = desktop::ensure_tray(app.handle());
                let handle = app.handle().clone();
                app.notification().on_action(move |event| {
                    let Some(n) = event.notification() else {
                        return;
                    };
                    let (Some(id), Some(path)) = (
                        n.extra().get("connection").and_then(|v| v.as_str()),
                        n.extra().get("destination").and_then(|v| v.as_str()),
                    ) else {
                        return;
                    };
                    let (handle, id, path) = (handle.clone(), id.to_string(), path.to_string());
                    tauri::async_runtime::spawn_blocking(move || {
                        let state = handle.state::<Shell>();
                        let Ok(s) = state.session.lock() else { return };
                        let Some(c) = s.active.as_ref().filter(|c| c.client.config.id == id) else {
                            return;
                        };
                        let Ok(url) = c.client.config.destination(&path) else {
                            return;
                        };
                        if let Some(window) = crate::windows::get(&handle, &c.board_label) {
                            let _ = window.navigate(url);
                            let _ = window.show();
                            let _ = window.set_focus();
                        } else if let Ok(window) = windows::open_board(
                            &handle,
                            &c.client.config,
                            &c.secret,
                            c.polling,
                            None,
                        ) {
                            let _ = window.navigate(url);
                        }
                    });
                })?;
                let handle = app.handle().clone();
                tauri::async_runtime::spawn(async move {
                    loop {
                        let h = handle.clone();
                        let more = tauri::async_runtime::spawn_blocking(move || {
                            if let Err(error) = desktop::refresh(&h) {
                                if let Ok(mut s) = h.state::<Shell>().session.lock() {
                                    s.error = error;
                                }
                            }
                            poll(&h)
                        })
                        .await
                        .ok()
                        .and_then(std::result::Result::ok)
                        .unwrap_or(false);
                        if !more {
                            tokio::time::sleep(Duration::from_secs(5)).await;
                        }
                    }
                });
            }
            Ok(())
        })
        .build(tauri::generate_context!())
        .expect("omo ui could not start")
        .run(|app, event| {
            #[cfg(not(target_os = "android"))]
            if let tauri::RunEvent::ExitRequested { api, .. } = event {
                if !app
                    .state::<Shell>()
                    .desktop
                    .exiting
                    .load(std::sync::atomic::Ordering::SeqCst)
                {
                    api.prevent_exit();
                    desktop::request_close(app, None, omo_ui_core::lifecycle::CloseIntent::Quit);
                }
            }
            #[cfg(target_os = "android")]
            let _ = (app, event);
        });
}

#[cfg(target_os = "android")]
fn android_worker(
    app: &AppHandle,
) -> tauri::State<'_, tauri_plugin_omo_notifications::AndroidNotifications<tauri::Wry>> {
    app.state::<tauri_plugin_omo_notifications::AndroidNotifications<tauri::Wry>>()
}

#[cfg(target_os = "android")]
fn activate_android(app: &AppHandle, id: &str, path: &str) {
    let state = app.state::<Shell>();
    let Ok(_operation) = state.operation.lock() else {
        return;
    };
    let Ok(mut s) = state.session.lock() else {
        return;
    };
    let Some(saved) = s.config.clone().filter(|c| c.id == id) else {
        return;
    };
    let config = if saved.mode == Mode::Relay {
        let Some(active) = s.active.as_ref() else {
            if saved.destination(path).is_ok() {
                // A cold notification launch can beat relay restoration/Ready.
                s.pending_activation = Some((id.into(), path.into()));
            }
            return;
        };
        active.client.config.clone()
    } else {
        saved
    };
    let Ok(url) = config.destination(path) else {
        return;
    };
    let secret = if let Some(active) = s.active.as_ref().filter(|c| c.client.config.id == id) {
        active.secret.clone()
    } else if config.auth == Auth::None {
        String::new()
    } else {
        let Ok(secret) = credentials::read(id) else {
            return;
        };
        secret
    };
    let Ok(client) = BoardClient::new(config.clone(), secret.clone()) else {
        return;
    };
    let polling = if config.mode == Mode::Direct
        && s.config.as_ref().is_some_and(|c| c.mode == Mode::Relay)
    {
        s.relay_notifications.is_some() && config.notifications
    } else {
        config.notifications
    };
    if let Some(active) = s.active.as_mut() {
        if let Err(error) = android_browser::close(app, active) {
            s.error = error;
            return;
        }
    }
    if windows::open_board(app, &config, &secret, polling, None).is_ok() {
        let _ = android_worker(app)
            .call::<serde_json::Value>("navigateBoard", serde_json::json!({"url":url.as_str()}));
        s.active = Some(Connection {
            browser_tunnel: client.capabilities(true).is_ok_and(|c| c.browser_tunnel),
            browser: None,
            client,
            secret,
            polling,
            apps: None,
        });
    }
}
