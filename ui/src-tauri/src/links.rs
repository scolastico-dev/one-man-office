//! Links that are not omo's open in the computer's normal browser, never in a ui window.
//! The policy (what is omo's, the hosts the user added) is `omo_ui_core::links`.
#[cfg(not(target_os = "android"))]
use omo_ui_core::links::{LinkPolicy, outside_target};
use tauri::{AppHandle, Manager, Url};

/// The hosts the user added in the settings, as saved.
pub fn hosts(app: &AppHandle) -> Vec<String> {
    app.state::<crate::Shell>()
        .link_hosts
        .read()
        .map(|hosts| hosts.clone())
        .unwrap_or_default()
}

/// The one gate of every board window navigation and new-window request: true when the
/// ui shows the address itself, otherwise the address goes to the normal browser (when
/// it is a web address) and the ui window stays where it is.
#[cfg(not(target_os = "android"))]
pub fn gate(app: &AppHandle, board_origin: &str, url: &Url) -> bool {
    if LinkPolicy::new(board_origin, &hosts(app)).opens_inside(url) {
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
fn launch(address: &str) {
    run("xdg-open", address);
}
#[cfg(target_os = "macos")]
fn launch(address: &str) {
    run("open", address);
}
#[cfg(any(target_os = "linux", target_os = "macos"))]
fn run(program: &str, address: &str) {
    use std::process::{Command, Stdio};
    // The address always starts with http:// or https://, so it cannot read as an option.
    if let Ok(mut child) = Command::new(program)
        .arg(address)
        .stdin(Stdio::null())
        .stdout(Stdio::null())
        .stderr(Stdio::null())
        .spawn()
    {
        let _ = child.wait();
    }
}
#[cfg(windows)]
fn launch(address: &str) {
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
    unsafe {
        ShellExecuteW(
            std::ptr::null_mut(),
            verb.as_ptr(),
            file.as_ptr(),
            std::ptr::null(),
            std::ptr::null(),
            SW_SHOWNORMAL,
        );
    }
}
