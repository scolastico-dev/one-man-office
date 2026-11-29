//! The identity under which omo ui's Windows toasts are shown.

/// The registry key (below HKEY_CURRENT_USER) that makes Windows show toasts of `identifier`.
pub fn registry_key(identifier: &str) -> String {
    format!(r"Software\Classes\AppUserModelId\{identifier}")
}

/// Windows drops a toast whose AppUserModelID nothing registered (a portable or freshly
/// copied executable has no Start menu shortcut that carries it). Registering the name for
/// the current user and giving the process the same identity makes the toasts appear.
#[cfg(windows)]
pub fn register(identifier: &str, display_name: &str) {
    use windows_sys::Win32::System::Registry::{
        HKEY_CURRENT_USER, REG_SZ, RegSetKeyValueW,
    };
    use windows_sys::Win32::UI::Shell::SetCurrentProcessExplicitAppUserModelID;
    fn wide(text: &str) -> Vec<u16> {
        text.encode_utf16().chain(std::iter::once(0)).collect()
    }
    let key = wide(&registry_key(identifier));
    let value = wide("DisplayName");
    let name = wide(display_name);
    // SAFETY: every pointer names a NUL-terminated buffer that outlives the call, and the
    // byte count covers the buffer including its terminator.
    unsafe {
        RegSetKeyValueW(
            HKEY_CURRENT_USER,
            key.as_ptr(),
            value.as_ptr(),
            REG_SZ,
            name.as_ptr().cast(),
            (name.len() * 2) as u32,
        );
        SetCurrentProcessExplicitAppUserModelID(wide(identifier).as_ptr());
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_toast_identity_is_registered_below_the_user_classes() {
        assert_eq!(
            registry_key("dev.scolastico.omo.ui"),
            r"Software\Classes\AppUserModelId\dev.scolastico.omo.ui"
        );
    }
}
