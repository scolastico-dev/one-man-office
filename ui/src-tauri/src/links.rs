//! Links that are not omo's open in the computer's normal browser, never in a ui window.
//! The policy (what is omo's, the hosts the user added) is `omo_ui_core::links`.
#[cfg(not(target_os = "android"))]
use omo_ui_core::links::{LinkPolicy, outside_target};
#[cfg(not(target_os = "android"))]
use tauri::Url;
use tauri::{AppHandle, Manager};

/// The hosts the user added in the settings, as saved.
pub fn hosts(app: &AppHandle) -> Vec<String> {
    app.state::<crate::Shell>()
        .link_hosts
        .read()
        .map(|hosts| hosts.clone())
        .unwrap_or_default()
}

/// Gate of every navigation of a board window. It only refuses: the callback cannot tell a
/// top-level load from a frame's (an embedded third-party frame must not start the browser),
/// so the browser is opened only for a window request (`new_window_allowed`) or by a
/// click in the top document (`outside-links.js`, which turns it into a window request).
#[cfg(not(target_os = "android"))]
pub fn navigation_allowed(app: &AppHandle, board_origin: &str, url: &Url) -> bool {
    LinkPolicy::new(board_origin, &hosts(app)).opens_inside(url)
}

/// Gate of every new-window request: true when the ui may show the address in a window of
/// its own, otherwise a web address goes to the normal browser and no window is made.
#[cfg(not(target_os = "android"))]
pub fn new_window_allowed(app: &AppHandle, board_origin: &str, url: &Url) -> bool {
    if navigation_allowed(app, board_origin, url) {
        return true;
    }
    open_outside(url);
    false
}

/// Hands a web address to the normal browser; anything else is dropped.
#[cfg(not(target_os = "android"))]
pub fn open_outside(url: &Url) {
    let Some(target) = outside_target(url) else {
        return;
    };
    let address = target.as_str().to_string();
    // The browser starts on its own thread: a navigation callback never waits for it.
    std::thread::spawn(move || launch(&address));
}

#[cfg(target_os = "linux")]
fn launch(address: &str) -> bool {
    run("xdg-open", address)
}
#[cfg(target_os = "macos")]
fn launch(address: &str) -> bool {
    run("open", address)
}
#[cfg(any(target_os = "linux", target_os = "macos"))]
fn run(program: &str, address: &str) -> bool {
    use std::process::{Command, Stdio};
    // The address always starts with http:// or https://, so it cannot read as an option.
    if let Ok(mut child) = Command::new(program)
        .arg(address)
        .stdin(Stdio::null())
        .stdout(Stdio::null())
        .stderr(Stdio::null())
        .spawn()
    {
        // Some launchers remain alive for the browser's lifetime. Reap separately
        // so native redemption and cancellation never wait for the browser to close.
        std::thread::spawn(move || {
            let _ = child.wait();
        });
        true
    } else {
        false
    }
}
#[cfg(windows)]
fn launch(address: &str) -> bool {
    use std::os::windows::ffi::OsStrExt;
    use windows_sys::Win32::UI::{Shell::ShellExecuteW, WindowsAndMessaging::SW_SHOWNORMAL};
    let wide = |text: &str| {
        std::ffi::OsStr::new(text)
            .encode_wide()
            .chain(Some(0))
            .collect::<Vec<u16>>()
    };
    let (verb, file) = (wide("open"), wide(address));
    // SAFETY: both strings are NUL terminated and live across the call.
    let result = unsafe {
        ShellExecuteW(
            std::ptr::null_mut(),
            verb.as_ptr(),
            file.as_ptr(),
            std::ptr::null(),
            std::ptr::null(),
            SW_SHOWNORMAL,
        )
    };
    result as isize > 32
}

/// Open only a validated relay browser leg, with launch failure reported to setup.
#[cfg(not(target_os = "android"))]
pub(crate) fn open_sign_in(address: &str) -> omo_ui_core::Result<()> {
    let url = Url::parse(address).map_err(|_| "Invalid relay browser address.")?;
    if outside_target(&url).is_none() {
        return Err("Invalid relay browser address.".into());
    }
    if launch(address) {
        Ok(())
    } else {
        Err("Cannot open the sign-in browser. Check the system browser configuration.".into())
    }
}
