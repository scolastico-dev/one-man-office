use omo_ui_core::{Config, Result};
#[cfg(not(target_os = "android"))]
use std::sync::{
    Arc,
    atomic::{AtomicBool, AtomicU64, Ordering},
};
use tauri::{AppHandle, Manager, WebviewWindow, WebviewWindowBuilder, webview::NewWindowFeatures};
#[cfg(not(target_os = "android"))]
use tauri::{WebviewUrl, webview::NewWindowResponse};
#[cfg(not(target_os = "android"))]
static NEXT: AtomicU64 = AtomicU64::new(1);

pub fn show_setup(app: &AppHandle) {
    // Closing Connection destroys its WebView; every entry point must recreate it.
    if let Some(window) = app
        .get_webview_window("setup")
        .or_else(|| create_setup(app).ok())
    {
        #[cfg(target_os = "android")]
        {
            let _ = crate::android_worker(app).call::<serde_json::Value>("showConnection", ());
        }
        let _ = window.show();
        let _ = window.set_focus();
    }
}
pub fn close_boards(app: &AppHandle) {
    #[cfg(target_os = "android")]
    let _ = crate::android_worker(app).call::<serde_json::Value>("closeBoard", ());
    for (label, window) in crate::windows::all(app) {
        if label.starts_with("board-") {
            let _ = window.destroy();
        }
    }
}
pub fn bridge(config: &Config, secret: &str, native: bool) -> String {
    let token = if config.auth == omo_ui_core::Auth::Token {
        secret
    } else {
        ""
    };
    let data = serde_json::json!({
        "origin":config.origin.trim_end_matches('/'),
        "auth":config.auth,
        "secret":token,
        "native":native,
        "capture":cfg!(target_os="android"),
        "closeWindow":cfg!(not(target_os="android")),
        // Android has its own Connection button in the native bar above the board.
        "connectionButton":cfg!(not(target_os="android")),
    });
    format!("({})({});", include_str!("bridge.js"), data)
}
#[cfg(not(target_os = "android"))]
pub fn open_board(
    app: &AppHandle,
    config: &Config,
    secret: &str,
    native: bool,
    features: Option<NewWindowFeatures>,
) -> Result<WebviewWindow> {
    let label = format!("board-{}", NEXT.fetch_add(1, Ordering::Relaxed));
    let target = crate::platform::board_url(config, secret)?;
    let app_nav = app.clone();
    let app_child = app.clone();
    let nav_label = label.clone();
    let nav_origin = config.origin.clone();
    let child_origin = config.origin.clone();
    let child_config = config.clone();
    let child_secret = secret.to_string();
    let child = features.is_some();
    let hidden = Arc::new(AtomicBool::new(false));
    let nav_hidden = hidden.clone();
    let child_hidden = hidden.clone();
    let mut builder = WebviewWindowBuilder::new(
        app,
        label,
        WebviewUrl::External("about:blank".parse().expect("blank URL")),
    )
    .title("omo ui · Host content")
    .decorations(true)
    .inner_size(1280., 840.)
    .min_inner_size(360., 480.)
    .incognito(true)
    .devtools(false)
    .zoom_hotkeys_enabled(false)
    .disable_drag_drop_handler()
    .enable_clipboard_access()
    .initialization_script(format!(
        "{};{};{};{}",
        bridge(config, secret, native),
        include_str!("outside-links.js"),
        include_str!("browser-location.js"),
        include_str!("loading-screen.js")
    ))
    .on_navigation(move |url| {
        if url.as_str() == "omo-ui:configure" {
            show_setup(&app_nav);
            return false;
        }
        if omo_ui_core::is_close_request(url) {
            // Only a window the page opened closes this way; the main board window stays.
            if child {
                if let Some(window) = crate::windows::get(&app_nav, &nav_label) {
                    let _ = window.destroy();
                }
            }
            return false;
        }
        if url.scheme() == "omo-ui" && url.path() == "open" {
            if child {
                if let Some(open) = omo_ui_core::browser_open_request(url) {
                    if crate::links::navigation_allowed(&app_nav, &nav_origin, &open.target) {
                        if let Some(window) = crate::windows::get(&app_nav, &nav_label) {
                            if window.url().is_ok_and(|u| u.as_str() == "about:blank") {
                                if let Some(key) = &open.focus_key {
                                    if focus_open_window(&app_nav, key, &nav_label) {
                                        let _ = window.destroy();
                                        return false;
                                    }
                                }
                                nav_hidden.store(open.hidden, Ordering::Relaxed);
                                let _ = window.navigate(open.target);
                            }
                        }
                    }
                }
            }
            return false;
        }
        if url.as_str() == "omo-ui:location" {
            if let Some(window) = crate::windows::get(&app_nav, &nav_label) {
                crate::browser::refresh(&window);
            }
            return false;
        }
        crate::links::navigation_allowed(&app_nav, &nav_origin, url)
    })
    .on_page_load(|window, _| crate::browser::refresh(&window))
    .on_document_title_changed(|window, title| {
        let _ = window.set_title(&omo_ui_core::host_window_title(&title));
    })
    .on_new_window(move |url, features| {
        // A window that is still empty is a reservation; its later navigation passes the
        // navigation gate above. Any other address that is not omo's goes to the normal browser.
        if !crate::links::new_window_allowed(&app_child, &child_origin, &url) {
            return NewWindowResponse::Deny;
        }
        match open_child(
            &app_child,
            &child_config,
            &child_secret,
            native,
            features,
            child_hidden.load(Ordering::Relaxed),
        ) {
            Ok(window) => NewWindowResponse::Create { window },
            Err(_) => NewWindowResponse::Deny,
        }
    });
    if let Some(features) = features {
        builder = builder.window_features(features);
    }
    let window = builder
        .build()
        .map_err(|_| "Cannot create the board WebView.")?;
    let gate_app = app.clone();
    let gate_origin = config.origin.clone();
    if let Err(error) =
        crate::browser::attach(&window, Some(config.origin.clone()), hidden, move |url| {
            crate::links::navigation_allowed(&gate_app, &gate_origin, url)
        })
    {
        let _ = window.destroy();
        return Err(error);
    }
    if let Err(error) = crate::platform::configure(&window, config, secret) {
        let _ = window.destroy();
        return Err(error);
    }
    if child {
        let closed_label = window.label().to_string();
        window.on_window_event(move |event| {
            if matches!(event, tauri::WindowEvent::Destroyed) {
                forget_open_window(&closed_label);
            }
        });
    }
    if !child {
        let handle = app.clone();
        let main_label = window.label().to_string();
        window.on_window_event(move |event| {
            if let tauri::WindowEvent::CloseRequested { api, .. } = event {
                api.prevent_close();
                crate::desktop::request_close(
                    &handle,
                    Some(main_label.clone()),
                    omo_ui_core::lifecycle::CloseIntent::Main,
                );
            }
        });
        if window.navigate(target).is_err() {
            let _ = window.destroy();
            return Err("Cannot open the board.".into());
        }
    }
    Ok(window)
}
#[cfg(not(target_os = "android"))]
static FOCUS: std::sync::Mutex<Option<omo_ui_core::FocusWindows>> = std::sync::Mutex::new(None);

/// Brings the window already showing `key` to the foreground and reports whether there was one;
/// otherwise `label` becomes the window for `key`.
#[cfg(not(target_os = "android"))]
fn focus_open_window(app: &AppHandle, key: &str, label: &str) -> bool {
    let Ok(mut guard) = FOCUS.lock() else {
        return false;
    };
    let windows = guard.get_or_insert_with(Default::default);
    let existing = windows
        .existing(key, |l| l != label && crate::windows::get(app, l).is_some())
        .and_then(|l| crate::windows::get(app, &l));
    match existing {
        Some(window) => {
            let _ = window.unminimize();
            let _ = window.show();
            let _ = window.set_focus();
            true
        }
        None => {
            windows.register(key, label);
            false
        }
    }
}

#[cfg(not(target_os = "android"))]
fn forget_open_window(label: &str) {
    if let Ok(mut guard) = FOCUS.lock() {
        if let Some(windows) = guard.as_mut() {
            windows.forget(label);
        }
    }
}

#[cfg(not(target_os = "android"))]
fn open_child(
    app: &AppHandle,
    config: &Config,
    secret: &str,
    native: bool,
    features: NewWindowFeatures,
    hidden: bool,
) -> Result<WebviewWindow> {
    // Create a related blank view: window.open('') reservations retain a live WindowProxy.
    // Tauri then navigates it to the requested URL, including one-use proxy bootstrap grants.
    let window = open_board(app, config, secret, native, Some(features))?;
    crate::browser::set_hidden(&window, hidden);
    Ok(window)
}
#[cfg(target_os = "android")]
pub fn open_board(
    app: &AppHandle,
    config: &Config,
    secret: &str,
    native: bool,
    _features: Option<NewWindowFeatures>,
) -> Result<WebviewWindow> {
    let window = app
        .get_webview_window("setup")
        .ok_or("Main WebView is unavailable.")?;
    crate::platform::configure(&window, config, secret)?;
    let target = crate::platform::board_url(config, secret)?;
    crate::android_worker(app).call::<serde_json::Value>(
        "openBoard",
        serde_json::json!({
            "url":target.as_str(),
            "origin":config.origin.trim_end_matches('/'),
            "hosts":crate::links::hosts(app),
            "script":format!("{};{}",bridge(config, secret, native),include_str!("mobile-navigation.js")),
            "auth":config.auth,"username":config.username,"secret":secret,
        }),
    )?;
    Ok(window)
}

/// The window has no menu bar; every option is in the tray icon's menu. macOS
/// keeps only the standard edit menu, which clipboard and undo need.
#[cfg(not(target_os = "android"))]
pub fn menu(app: &AppHandle) -> tauri::Result<()> {
    #[cfg(target_os = "macos")]
    {
        use tauri::menu::{Menu, PredefinedMenuItem, Submenu};
        let items = vec![
            PredefinedMenuItem::undo(app, None)?,
            PredefinedMenuItem::redo(app, None)?,
            PredefinedMenuItem::cut(app, None)?,
            PredefinedMenuItem::copy(app, None)?,
            PredefinedMenuItem::paste(app, None)?,
            PredefinedMenuItem::select_all(app, None)?,
        ];
        let edit = Submenu::with_items(
            app,
            "Edit",
            true,
            &items
                .iter()
                .map(|i| i as &dyn tauri::menu::IsMenuItem<_>)
                .collect::<Vec<_>>(),
        )?;
        app.set_menu(Menu::with_items(app, &[&edit])?)?;
    }
    #[cfg(not(target_os = "macos"))]
    {
        app.remove_menu()?;
    }
    Ok(())
}

pub fn create_setup(app: &AppHandle) -> tauri::Result<WebviewWindow> {
    let app_nav = app.clone();
    let builder = WebviewWindowBuilder::from_config(app, &app.config().app.windows[0])?
        .on_navigation(move |url| {
            if url.as_str() == "omo-ui:configure" {
                show_setup(&app_nav);
                return false;
            }
            if omo_ui_core::trusted_setup_document(url) {
                return true;
            }
            false
        });
    #[cfg(not(target_os = "android"))]
    let builder = builder.on_new_window(|url, _| {
        crate::links::open_outside(&url);
        NewWindowResponse::Deny
    });
    let window = builder.build()?;
    #[cfg(not(target_os = "android"))]
    {
        let handle = app.clone();
        window.on_window_event(move |event| {
            if let tauri::WindowEvent::CloseRequested { api, .. } = event {
                api.prevent_close();
                crate::desktop::request_close(
                    &handle,
                    Some("setup".into()),
                    omo_ui_core::lifecycle::CloseIntent::LastSetup,
                );
            }
        });
    }
    Ok(window)
}

/// A separate ephemeral WebView uses a scoped native SOCKS proxy: its URL is
/// genuinely HTTP at the virtual host. No board script or credentials are installed.
#[cfg(not(target_os = "android"))]
pub fn open_preview(
    app: &AppHandle,
    group: &str,
    address: &str,
    proxy: std::net::SocketAddr,
    profile: Option<std::path::PathBuf>,
    mut prepare_profile: Option<&mut dyn FnMut(&WebviewWindow) -> Result<()>>,
    features: Option<NewWindowFeatures>,
    hide_browser_controls: bool,
    proxy_browser: bool,
) -> Result<WebviewWindow> {
    let target: tauri::Url = address.parse().map_err(|_| "Invalid preview address.")?;
    let origin = target.origin().ascii_serialization();
    let label = format!("preview-{group}-{}", NEXT.fetch_add(1, Ordering::Relaxed));
    let (child_app, child_group, child_address) =
        (app.clone(), group.to_string(), address.to_string());
    let navigation_origin = origin.clone();
    let child_origin = origin.clone();
    let child_profile = profile.clone();
    let child = features.is_some();
    let nav_app = app.clone();
    let preview_label = label.clone();
    let mut builder = WebviewWindowBuilder::new(
        app,
        label,
        WebviewUrl::External("about:blank".parse().expect("blank")),
    )
    .title(preview_window_title(&origin, None, proxy_browser))
    .inner_size(1280., 840.)
    .min_inner_size(360., 480.)
    .incognito(true)
    .devtools(false)
    .zoom_hotkeys_enabled(false)
    .disable_drag_drop_handler()
    .enable_clipboard_access()
    .proxy_url(format!("socks5://{proxy}").parse().expect("loopback proxy"))
    .initialization_script(concat!(
        include_str!("preview.js"),
        "\n",
        include_str!("browser-location.js"),
        "\n",
        include_str!("loading-screen.js")
    ))
    .on_navigation(move |url| {
        if url.as_str() == "omo-ui:location" {
            if let Some(window) = crate::windows::get(&nav_app, &preview_label) {
                crate::browser::refresh(&window);
            }
            return false;
        }
        url.as_str() == "about:blank"
            || omo_ui_core::links::preview_navigation_allowed(
                url,
                &navigation_origin,
                proxy_browser,
            )
    })
    .on_new_window(move |url, features| {
        if url.as_str() != "about:blank"
            && !omo_ui_core::links::preview_navigation_allowed(&url, &child_origin, proxy_browser)
        {
            crate::links::open_outside(&url);
            return NewWindowResponse::Deny;
        }
        match open_preview(
            &child_app,
            &child_group,
            if url.as_str() == "about:blank" {
                &child_address
            } else {
                url.as_str()
            },
            proxy,
            child_profile.clone(),
            None,
            Some(features),
            hide_browser_controls,
            proxy_browser,
        ) {
            Ok(window) => NewWindowResponse::Create { window },
            Err(_) => NewWindowResponse::Deny,
        }
    })
    .on_page_load(|window, _| crate::browser::refresh(&window))
    .on_document_title_changed(move |window, title| {
        let _ = window.set_title(&preview_window_title(&origin, Some(&title), proxy_browser));
    });
    if !proxy_browser {
        builder = builder.initialization_script(include_str!("outside-links.js"));
    }
    // WebView2 environments sharing a data folder must share proxy arguments.
    // Keep each preview family separate from the board and other previews.
    #[cfg(windows)]
    {
        if proxy_browser {
            // WebView2 otherwise bypasses SOCKS for localhost and loopback IPs.
            // Explicit arguments replace Wry's defaults, including its proxy flag.
            builder = builder.additional_browser_args(&format!(
                "--disable-features=msWebOOUI,msPdfOOUI,msSmartScreenProtection --proxy-server=socks5://{proxy} --proxy-bypass-list=<-loopback> --disable-quic"
            ));
        }
        if let Some(profile) = profile {
            builder = builder.data_directory(profile);
        }
    }
    if let Some(features) = features {
        builder = builder.window_features(features);
    }
    let window = builder
        .build()
        .map_err(|_| "Cannot create the app preview WebView.")?;
    let config = omo_ui_core::Config {
        id: group.into(),
        mode: omo_ui_core::Mode::Direct,
        origin: target.origin().ascii_serialization(),
        host_id: String::new(),
        relay_provider: String::new(),
        relay_allow_loopback_http: false,
        auth: omo_ui_core::Auth::None,
        username: String::new(),
        notifications: false,
        notification_mode: omo_ui_core::NotificationMode::Background,
        remember: false,
        stop_with_window: false,
        auto_connect: true,
        device_name: String::new(),
        ports: Default::default(),
        terminal: false,
    };
    let app_closed = app.clone();
    let closed_group = group.to_string();
    let closed_label = window.label().to_string();
    window.on_window_event(move |event| {
        if matches!(event, tauri::WindowEvent::Destroyed) {
            crate::forwards::retired_window(
                &app_closed,
                closed_group.clone(),
                closed_label.clone(),
            );
        }
    });
    let ready = (|| -> Result<()> {
        if let Some(prepare) = prepare_profile.as_mut() {
            prepare(&window)?;
        }
        let gate_origin = target.origin().ascii_serialization();
        crate::browser::attach(
            &window,
            None,
            Arc::new(AtomicBool::new(hide_browser_controls)),
            move |url| {
                omo_ui_core::links::preview_navigation_allowed(url, &gate_origin, proxy_browser)
            },
        )?;
        crate::platform::configure(&window, &config, "")?;
        if !child {
            window
                .navigate(target)
                .map_err(|_| "Cannot open the app preview.")?;
        }
        Ok(())
    })();
    if let Err(error) = ready {
        let _ = window.destroy();
        return Err(error);
    }
    Ok(window)
}
#[cfg(not(target_os = "android"))]
pub fn close_preview(app: &AppHandle, group: &str) {
    for (label, window) in crate::windows::all(app) {
        if label.starts_with(&format!("preview-{group}-")) {
            let _ = window.destroy();
        }
    }
}

#[cfg(not(target_os = "android"))]
fn preview_window_title(origin: &str, title: Option<&str>, proxy_browser: bool) -> String {
    let title = if proxy_browser {
        // This window can change origins; never present its initial origin as current.
        title.map_or_else(
            || "Proxy browser".into(),
            |title| format!("Proxy browser · {title}"),
        )
    } else {
        format!("{origin} · {}", title.unwrap_or("omo preview"))
    };
    omo_ui_core::host_window_title(&title)
}

#[cfg(all(test, not(target_os = "android")))]
mod tests {
    use super::preview_window_title;

    #[test]
    fn proxy_browser_titles_stay_neutral_after_navigation_and_in_popups() {
        for origin in ["http://localhost:3000", "https://other.example"] {
            assert_eq!(
                preview_window_title(origin, None, true),
                "omo ui · Host content · Proxy browser"
            );
            for title in ["First page", "Another origin", "Popup"] {
                assert_eq!(
                    preview_window_title(origin, Some(title), true),
                    format!("omo ui · Host content · Proxy browser · {title}")
                );
            }
        }
    }

    #[test]
    fn normal_preview_titles_keep_their_scoped_origin() {
        assert_eq!(
            preview_window_title("http://app.omo", None, false),
            "omo ui · Host content · http://app.omo · omo preview"
        );
        assert_eq!(
            preview_window_title("http://app.omo", Some("App"), false),
            "omo ui · Host content · http://app.omo · App"
        );
    }
}

/// Includes windows with a sibling browser toolbar, which Tauri no longer classifies as single-WebView windows.
pub fn get(app: &AppHandle, label: &str) -> Option<WebviewWindow> {
    #[cfg(not(target_os = "android"))]
    {
        crate::browser::get(app, label)
    }
    #[cfg(target_os = "android")]
    {
        app.get_webview_window(label)
    }
}
pub fn all(app: &AppHandle) -> std::collections::HashMap<String, WebviewWindow> {
    #[cfg(not(target_os = "android"))]
    {
        crate::browser::all(app)
    }
    #[cfg(target_os = "android")]
    {
        app.webview_windows()
    }
}
