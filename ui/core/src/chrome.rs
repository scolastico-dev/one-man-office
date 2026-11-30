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

/// What a reserved blank window was asked to show.
#[derive(Debug, PartialEq)]
pub struct BrowserOpen {
    pub target: url::Url,
    pub hidden: bool,
    /// Names the destination: a window already showing it is brought to the foreground instead.
    pub focus_key: Option<String>,
}

const MAX_FOCUS_KEY: usize = 8192;

/// Decode the shell-only envelope used to navigate a reserved blank window.
/// This does not authorize the destination: callers must apply their link policy.
pub fn browser_open_request(request: &url::Url) -> Option<BrowserOpen> {
    if request.scheme() != "omo-ui"
        || request.path() != "open"
        || request.host_str().is_some()
        || request.fragment().is_some()
    {
        return None;
    }
    let (mut target, mut hidden, mut tunnel, mut focus_key) = (None, None, false, None);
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
            "focus_key" if focus_key.is_none() => {
                if value.is_empty() || value.len() > MAX_FOCUS_KEY {
                    return None;
                }
                focus_key = Some(value.into_owned());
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
    Some(BrowserOpen {
        target: target?,
        hidden: hidden.unwrap_or(false),
        focus_key,
    })
}

/// Which window shows which destination, for plugins that ask to reuse an open window.
#[derive(Default)]
pub struct FocusWindows(std::collections::HashMap<String, String>);

impl FocusWindows {
    /// The label of the window registered for `key`, if `alive` says it still exists; a dead entry is dropped.
    pub fn existing(&mut self, key: &str, alive: impl Fn(&str) -> bool) -> Option<String> {
        let label = self.0.get(key)?.clone();
        if alive(&label) {
            Some(label)
        } else {
            self.0.remove(key);
            None
        }
    }
    pub fn register(&mut self, key: &str, label: &str) {
        self.0.insert(key.to_string(), label.to_string());
    }
    pub fn forget(&mut self, label: &str) {
        self.0.retain(|_, l| l != label);
    }
}
