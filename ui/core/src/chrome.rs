//! Native presentation policy, shared by setup navigation and command authorization.
pub fn trusted_setup_document(url: &url::Url) -> bool {
    let local = match url.scheme() {
        "tauri" => url.host_str() == Some("localhost"),
        "http" | "https" => url.host_str() == Some("tauri.localhost") && url.port().is_none(),
        _ => false,
    };
    local && url.path() == "/" && url.query().is_none() && url.fragment().is_none()
}
pub fn host_window_title(title: &str) -> String {
    format!(
        "omo ui · Host content · {}",
        crate::notification_text(title, 160, false)
    )
}

/// The address a board page navigates to for `window.close()`: webview engines destroy only the page, not its window.
pub fn is_close_request(url: &url::Url) -> bool {
    url.as_str() == "omo-ui:close"
}

#[cfg(test)]
mod close_tests {
    use super::*;
    #[test]
    fn only_the_close_address_closes() {
        let parse = |s: &str| s.parse::<url::Url>().unwrap();
        assert!(is_close_request(&parse("omo-ui:close")));
        assert!(!is_close_request(&parse("omo-ui:configure")));
        assert!(!is_close_request(&parse(
            "https://board.example/omo-ui:close"
        )));
    }
}
