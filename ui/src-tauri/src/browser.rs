//! Browser chrome lives in a bundled sibling WebView, outside untrusted page content.
use omo_ui_core::{Result, browser_controls_visible};
use std::{
    collections::HashMap,
    sync::{
        Arc, Mutex, OnceLock,
        atomic::{AtomicBool, Ordering},
    },
};
use tauri::{
    AppHandle, LogicalPosition, LogicalSize, Manager, Webview, WebviewUrl, WebviewWindow,
    webview::{NewWindowResponse, WebviewBuilder},
};

const HEIGHT: f64 = 48.;
struct Entry {
    window: WebviewWindow,
    board_origin: Option<String>,
    hidden: Arc<AtomicBool>,
}
static WINDOWS: OnceLock<Mutex<HashMap<String, Entry>>> = OnceLock::new();
fn entries() -> &'static Mutex<HashMap<String, Entry>> {
    WINDOWS.get_or_init(Default::default)
}

pub fn get(app: &AppHandle, label: &str) -> Option<WebviewWindow> {
    app.get_webview_window(label)
        .or_else(|| entries().lock().ok()?.get(label).map(|e| e.window.clone()))
}
pub fn all(app: &AppHandle) -> HashMap<String, WebviewWindow> {
    let mut windows = app.webview_windows();
    if let Ok(entries) = entries().lock() {
        windows.extend(
            entries
                .iter()
                .map(|(label, e)| (label.clone(), e.window.clone())),
        );
    }
    windows
}

pub fn set_hidden(window: &WebviewWindow, hidden: bool) {
    if let Ok(entries) = entries().lock() {
        if let Some(entry) = entries.get(window.label()) {
            entry.hidden.store(hidden, Ordering::Relaxed);
        }
    }
    refresh(window);
}

pub fn attach(
    window: &WebviewWindow,
    board_origin: Option<String>,
    hidden: Arc<AtomicBool>,
    allowed: impl Fn(&tauri::Url) -> bool + Send + 'static,
) -> Result<()> {
    let label = window.label().to_string();
    entries()
        .lock()
        .map_err(|_| "Browser state is unavailable.")?
        .insert(
            label.clone(),
            Entry {
                window: window.clone(),
                board_origin,
                hidden,
            },
        );
    let resized = window.clone();
    window.on_window_event(move |event| match event {
        tauri::WindowEvent::Resized(_) | tauri::WindowEvent::ScaleFactorChanged { .. } => {
            refresh(&resized)
        }
        tauri::WindowEvent::Destroyed => {
            if let Ok(mut entries) = entries().lock() {
                entries.remove(resized.label());
            }
        }
        _ => {}
    });
    let content = window.clone();
    let ready = window.clone();
    let chrome_label = format!("browser-{label}");
    let builder = WebviewBuilder::new(&chrome_label, WebviewUrl::App("browser.html".into()))
        .focused(false)
        .devtools(false)
        .on_navigation(move |url| {
            // This handler belongs only to bundled chrome. Remote pages cannot invoke it.
            if url.scheme() == "omo-ui" && url.path() == "browser" {
                let pairs: HashMap<_, _> = url.query_pairs().collect();
                match pairs.get("action").map(|v| v.as_ref()) {
                    Some("ready") => refresh(&ready),
                    Some("back") => {
                        let _ = content.eval("history.back()");
                    }
                    Some("forward") => {
                        let _ = content.eval("history.forward()");
                    }
                    Some("reload") => {
                        let _ = content.reload();
                    }
                    Some("navigate") => {
                        if let Some(target) = pairs
                            .get("url")
                            .and_then(|v| omo_ui_core::links::browser_address(v).ok())
                            .filter(|u| omo_ui_core::links::outside_target(u).is_some())
                        {
                            if allowed(&target) {
                                let _ = content.navigate(target);
                            }
                        }
                    }
                    _ => {}
                }
                return false;
            }
            // Bundled toolbar is the only document admitted to this WebView.
            url.path() == "/browser.html"
                && match url.scheme() {
                    "tauri" => url.host_str() == Some("localhost"),
                    "http" | "https" => {
                        url.host_str() == Some("tauri.localhost") && url.port().is_none()
                    }
                    _ => false,
                }
        })
        .on_new_window(|url, _| {
            crate::links::open_outside(&url);
            NewWindowResponse::Deny
        });
    let size = window
        .inner_size()
        .map_err(|_| "Cannot read browser window size.")?
        .to_logical::<f64>(window.scale_factor().unwrap_or(1.));
    let chrome = window
        .as_ref()
        .window()
        .add_child(
            builder,
            LogicalPosition::new(0., 0.),
            LogicalSize::new(size.width, HEIGHT),
        )
        .map_err(|_| "Cannot create browser controls.")?;
    #[cfg(target_os = "linux")]
    chrome
        .with_webview(|view| {
            use gtk::prelude::*;
            let webview = view.inner();
            // Opening or focusing a GTK window calls show_all on its children.
            // Visibility belongs to the page policy, never to that parent operation.
            webview.set_no_show_all(true);
            if let Some(parent) = webview.parent().and_then(|p| p.downcast::<gtk::Box>().ok()) {
                // Wry packs GTK siblings into a Box; bounds are only honored for Fixed parents.
                // Reserve one toolbar row before the content, after any native menu.
                let position = parent
                    .children()
                    .iter()
                    .position(|child| {
                        child != webview.upcast_ref::<gtk::Widget>()
                            && child.is::<webkit2gtk::WebView>()
                    })
                    .unwrap_or(0) as i32;
                parent.set_child_packing(&webview, false, true, 0, gtk::PackType::Start);
                parent.reorder_child(&webview, position);
                webview.set_size_request(-1, HEIGHT as i32);
            }
        })
        .map_err(|_| "Cannot lay out browser controls.")?;
    let _ = chrome.hide();
    let _ = window.as_ref().set_auto_resize(false);

    refresh(window);
    Ok(())
}

pub fn refresh(window: &WebviewWindow) {
    let Ok(url) = window.url() else {
        return;
    };
    let visible = {
        let Ok(entries) = entries().lock() else {
            return;
        };
        let Some(entry) = entries.get(window.label()) else {
            return;
        };
        browser_controls_visible(
            &url,
            entry.board_origin.as_deref(),
            entry.hidden.load(Ordering::Relaxed),
        )
    };
    let Some(chrome) = window
        .app_handle()
        .get_webview(&format!("browser-{}", window.label()))
    else {
        return;
    };
    let Ok(size) = window.inner_size() else {
        return;
    };
    let size = size.to_logical::<f64>(window.scale_factor().unwrap_or(1.));
    let top = if visible { HEIGHT } else { 0. };
    let content: &Webview = window.as_ref();
    let _ = content.set_bounds(tauri::Rect {
        position: LogicalPosition::new(0., top).into(),
        size: LogicalSize::new(size.width, (size.height - top).max(1.)).into(),
    });
    let _ = chrome.set_bounds(tauri::Rect {
        position: LogicalPosition::new(0., 0.).into(),
        size: LogicalSize::new(size.width, HEIGHT).into(),
    });
    let _ = chrome.eval(format!("window.setBrowserControlsVisible?.({visible})"));
    if visible {
        let address = serde_json::to_string(url.as_str()).expect("URL string");
        let _ = chrome.eval(format!("window.updateBrowserAddress?.({address})"));
    }
    #[cfg(target_os = "linux")]
    let _ = chrome.with_webview(move |view| {
        use gtk::prelude::*;
        view.inner().set_visible(visible);
    });
    #[cfg(not(target_os = "linux"))]
    if visible {
        let _ = chrome.show();
    } else {
        let _ = chrome.hide();
    }
}
