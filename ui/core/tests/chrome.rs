use omo_ui_core::{host_window_title, trusted_setup_document};
#[test]
fn host_titles_cannot_impersonate_native_connection_or_hide_the_host_prefix() {
    assert_eq!(
        host_window_title("Connection"),
        "omo ui · Host content · Connection"
    );
    let title = host_window_title("\u{202e}omo ui · Connection\n");
    assert!(title.starts_with("omo ui · Host content · "));
    assert!(!title.contains(['\u{202e}', '\n']));
}
#[test]
fn only_bundled_top_level_documents_get_setup_authority() {
    for url in [
        "tauri://localhost/",
        "tauri://localhost",
        "http://tauri.localhost/",
        "https://tauri.localhost/",
    ] {
        assert!(trusted_setup_document(&url.parse().unwrap()), "{url}");
    }
    for url in [
        "tauri://evil/",
        "https://host.example/",
        "http://tauri.localhost:8090/",
        "http://tauri.localhost/remote",
        "http://tauri.localhost.evil/",
        "about:blank",
        "file:///setup/index.html",
    ] {
        assert!(!trusted_setup_document(&url.parse().unwrap()), "{url}");
    }
}

#[test]
fn browser_controls_show_for_apps_but_not_board_or_explicitly_hidden_pages() {
    use omo_ui_core::browser_controls_visible;
    for (address, hidden, expected) in [
        ("https://board.example/", false, false),
        ("https://board.example/terminal/x", false, false),
        ("https://board.example/proxy/app/", false, true),
        ("https://app.board.example/", false, true),
        ("https://docs.example/page", false, true),
        ("https://docs.example/page", true, false),
        ("http://debug.omo/", false, true),
        ("http://debug.omo/", true, false),
        ("about:blank", false, false),
        (
            "https://board.example/_omo/proxy/bootstrap#grant",
            false,
            false,
        ),
    ] {
        assert_eq!(
            browser_controls_visible(
                &address.parse().unwrap(),
                Some("https://board.example"),
                hidden
            ),
            expected,
            "{address}"
        );
    }
}

#[test]
fn native_open_decodes_destination_and_only_accepts_explicit_boolean_options() {
    use omo_ui_core::browser_open_request;
    let parsed = browser_open_request(&"omo-ui:open?url=https%3A%2F%2Fapp.example%2Fa%253Fb%3Fq%3D%252F%23L2&hide_browser_controls=true".parse().unwrap()).unwrap();
    assert_eq!(parsed.target.as_str(), "https://app.example/a%3Fb?q=%2F#L2");
    assert!(parsed.hidden);
    assert_eq!(parsed.focus_key, None);
    // The tunnel address is for the Android app; the desktop reads the same envelope and ignores it.
    let tunnel = "omo-ui:open?url=https%3A%2F%2Fapp.example%2F&tunnel=http%3A%2F%2Fapp-0123456789abcdef0123456789abcdef.omo%2Fstart";
    assert_eq!(
        browser_open_request(&tunnel.parse().unwrap())
            .unwrap()
            .target
            .as_str(),
        "https://app.example/"
    );
    for invalid in [
        "omo-ui:open?url=https%3A%2F%2Fhost%2F&tunnel=https%3A%2F%2Fhost%2F",
        "omo-ui:open?url=https%3A%2F%2Fhost%2F&tunnel=javascript%3Aalert(1)",
        "omo-ui:open?url=https%3A%2F%2Fhost%2F&tunnel=http%3A%2F%2Fa.omo%2F&tunnel=http%3A%2F%2Fa.omo%2F",
        "omo-ui:open?url=javascript%3Aalert(1)",
        "omo-ui:open?url=file%3A%2F%2F%2Fetc%2Fpasswd",
        "omo-ui:open?url=https%3A%2F%2Fuser%3Apass%40host%2F",
        "omo-ui:open?url=https%3A%2F%2Fhost%2F&hide_browser_controls=yes",
        "omo-ui:open?url=https%3A%2F%2Fhost%2F&url=https%3A%2F%2Fother%2F",
        "omo-ui:open?url=https%3A%2F%2Fhost%2F&unknown=true",
        "omo-ui:open?url=https%3A%2F%2Fhost%2F&focus_key=a&focus_key=b",
        "omo-ui:open?url=https%3A%2F%2Fhost%2F&focus_key=",
        "omo-ui:open#fragment",
    ] {
        assert!(
            browser_open_request(&invalid.parse().unwrap()).is_none(),
            "{invalid}"
        );
    }
}

#[test]
fn native_open_carries_the_key_of_the_window_to_focus() {
    use omo_ui_core::browser_open_request;
    let parsed = browser_open_request(
        &"omo-ui:open?url=https%3A%2F%2Fapp.example%2F&focus_key=0123456789abcdef0123456789abcdef"
            .parse()
            .unwrap(),
    )
    .unwrap();
    assert_eq!(
        parsed.focus_key.as_deref(),
        Some("0123456789abcdef0123456789abcdef")
    );
    assert!(!parsed.hidden);
    let long = format!(
        "omo-ui:open?url=https%3A%2F%2Fapp.example%2F&focus_key={}",
        "a".repeat(8193)
    );
    assert!(browser_open_request(&long.parse().unwrap()).is_none());
}

#[test]
fn saved_board_origin_with_trailing_slash_keeps_board_chrome_hidden() {
    assert!(!omo_ui_core::browser_controls_visible(
        &"https://board.example/".parse().unwrap(),
        Some("https://board.example/"),
        false
    ));
}

#[test]
fn focus_registry_finds_a_live_window_for_a_key_and_forgets_closed_ones() {
    use omo_ui_core::FocusWindows;
    let mut windows = FocusWindows::default();
    assert_eq!(windows.existing("k", |_| true), None);
    windows.register("k", "w1");
    assert_eq!(windows.existing("k", |_| true).as_deref(), Some("w1"));
    assert_eq!(windows.existing("other", |_| true), None);
    // A window that is gone is not returned and its key is free again.
    assert_eq!(windows.existing("k", |_| false), None);
    assert_eq!(windows.existing("k", |_| true), None);
    windows.register("k", "w2");
    windows.forget("w2");
    assert_eq!(windows.existing("k", |_| true), None);
}

#[test]
fn proxy_browser_normalizes_addresses_and_allows_cross_origin_navigation_only_in_its_own_windows() {
    use omo_ui_core::links::{browser_address, preview_navigation_allowed};
    for (input, expected) in [
        ("google.com", "https://google.com/"),
        (" localhost:3000 ", "http://localhost:3000/"),
        (
            "http://localhost:3000/a?q=%2F#x",
            "http://localhost:3000/a?q=%2F#x",
        ),
        ("https://other.example/", "https://other.example/"),
    ] {
        let target = browser_address(input).unwrap();
        assert_eq!(target.as_str(), expected);
        assert!(preview_navigation_allowed(&target, "http://app.omo", true));
        assert!(!preview_navigation_allowed(
            &target,
            "http://app.omo",
            false
        ));
    }
    for invalid in [
        "file:///etc/passwd",
        "javascript:alert(1)",
        "data:text/html,hello",
        "https://user:pass@example.com/",
    ] {
        assert!(browser_address(invalid).is_err(), "{invalid}");
        assert!(!preview_navigation_allowed(
            &invalid.parse().unwrap(),
            "http://app.omo",
            true
        ));
    }
    assert!(preview_navigation_allowed(
        &"http://app.omo/start".parse().unwrap(),
        "http://app.omo",
        false
    ));
}
