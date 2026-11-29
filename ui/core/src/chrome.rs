//! Native presentation policy, shared by setup navigation and command authorization.
pub fn trusted_setup_document(url: &url::Url) -> bool {
    let local = match url.scheme() {
        "tauri" => url.host_str() == Some("localhost"),
        "http" | "https" => url.host_str() == Some("tauri.localhost") && url.port().is_none(),
        _ => false,
    };
    local && matches!(url.path(), "" | "/") && url.query().is_none() && url.fragment().is_none()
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

/// The board keeps its own chrome; app documents get browser controls by default.
pub fn browser_controls_visible(url: &url::Url, board_origin: Option<&str>, hidden: bool) -> bool {
    if hidden || !matches!(url.scheme(), "http" | "https") {
        return false;
    }
    if board_origin
        .and_then(|origin| url::Url::parse(origin).ok())
        .is_some_and(|board| board.origin() == url.origin())
    {
        return url.path().starts_with("/proxy/");
    }
    true
}

/// Decode the shell-only envelope used to navigate a reserved blank window.
/// This does not authorize the destination: callers must apply their link policy.
pub fn browser_open_request(request: &url::Url) -> Option<(url::Url, bool)> {
    if request.scheme() != "omo-ui"
        || request.path() != "open"
        || request.host_str().is_some()
        || request.fragment().is_some()
    {
        return None;
    }
    let (mut target, mut hidden, mut tunnel) = (None, None, false);
    for (key, value) in request.query_pairs() {
        match key.as_ref() {
            "url" if target.is_none() => {
                let url = url::Url::parse(&value).ok()?;
                target = crate::links::outside_target(&url);
                target.as_ref()?;
            }
            "hide_browser_controls" if hidden.is_none() => {
                hidden = Some(match value.as_ref() {
                    "true" => true,
                    "false" => false,
                    _ => return None,
                });
            }
            // The forward's tunnel address is for the Android app, which reaches omo's apps
            // that way; a desktop window has its own routing and only checks the shape.
            "tunnel" if !tunnel => {
                let url = url::Url::parse(&value).ok()?;
                if url.scheme() != "http" || !url.host_str()?.ends_with(".omo") {
                    return None;
                }
                tunnel = true;
            }
            _ => return None,
        }
    }
    Some((target?, hidden.unwrap_or(false)))
}
