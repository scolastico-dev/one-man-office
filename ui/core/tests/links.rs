use omo_ui_core::links::{
    LinkPolicy, load_link_hosts, normalize_hosts, outside_target, save_link_hosts,
};
use url::Url;

fn url(s: &str) -> Url {
    Url::parse(s).unwrap()
}
fn policy(hosts: &[&str]) -> LinkPolicy {
    let hosts: Vec<String> = hosts.iter().map(|h| h.to_string()).collect();
    LinkPolicy::new("http://127.0.0.1:8090/", &hosts)
}

#[test]
fn omo_own_documents_open_inside() {
    let p = policy(&[]);
    for u in [
        "http://127.0.0.1:8090/",
        "http://127.0.0.1:8090/157?tab=diff",
        "http://127.0.0.1:8090/proxy/abc/",
        "http://127.0.0.1:8090/_omo/proxy/bootstrap#grant",
        "about:blank",
    ] {
        assert!(p.opens_inside(&url(u)), "{u}");
    }
}

#[test]
fn foreign_hosts_do_not_open_inside() {
    let p = policy(&[]);
    for u in [
        "https://example.com/",
        "http://127.0.0.2:8090/",
        "http://127.0.0.1:9999/",
        "http://127.0.0.1:5173/",
        "http://127.0.0.1/",
        "http://127.0.0.1.evil.example/",
        "https://github.com/scolastico-dev/one-man-office",
        "http://[::1]:8090/",
    ] {
        assert!(!p.opens_inside(&url(u)), "{u}");
    }
}

#[test]
fn other_schemes_never_open_inside() {
    let p = policy(&["*"]);
    for u in [
        "file:///etc/passwd",
        "ftp://127.0.0.1/",
        "data:text/html,hi",
        "javascript:alert(1)",
        "omo-ui:configure",
        "tauri://localhost/",
    ] {
        assert!(!p.opens_inside(&url(u)), "{u}");
    }
}

#[test]
fn the_bundled_setup_host_is_never_inside_even_below_the_board_host() {
    let p = LinkPolicy::new("http://localhost:8090/", &["*.localhost".to_string()]);
    assert!(!p.opens_inside(&url("http://tauri.localhost/")));
    assert!(!p.opens_inside(&url("https://tauri.localhost/")));
    assert!(p.opens_inside(&url("http://abc.apps.localhost:8090/")));
}

#[test]
fn the_board_host_matches_only_on_the_boards_port_also_for_subdomains() {
    let local = LinkPolicy::new("http://localhost:8090/", &[]);
    assert!(local.opens_inside(&url("http://localhost:8090/proxy/a/")));
    assert!(!local.opens_inside(&url("http://localhost:5173/")));
    assert!(!local.opens_inside(&url("http://localhost/")));
    assert!(local.opens_inside(&url("http://a.localhost:8090/")));
    assert!(!local.opens_inside(&url("http://a.localhost:5173/")));
    let public = LinkPolicy::new("https://omo.example.com/", &[]);
    assert!(public.opens_inside(&url("https://omo.example.com:443/x")));
    assert!(public.opens_inside(&url("https://abc.omo.example.com/")));
    assert!(!public.opens_inside(&url("https://omo.example.com:8443/")));
    assert!(!public.opens_inside(&url("http://omo.example.com/")));
    // An added host is a host entry: it matches on any port.
    let added = LinkPolicy::new("http://127.0.0.1:8090/", &["localhost".to_string()]);
    assert!(added.opens_inside(&url("http://localhost:5173/")));
}

#[test]
fn subdomains_of_a_named_board_host_are_omo_forwards() {
    let p = LinkPolicy::new("https://omo.example.com/", &[]);
    assert!(p.opens_inside(&url("https://omo.example.com/x")));
    assert!(p.opens_inside(&url("https://abc.omo.example.com/")));
    assert!(!p.opens_inside(&url("https://example.com/")));
    assert!(!p.opens_inside(&url("https://xomo.example.com/")));
}

#[test]
fn added_hosts_open_inside_with_wildcards() {
    let p = policy(&["docs.example.com", "*.corp.example", "wiki.*"]);
    assert!(p.opens_inside(&url("https://docs.example.com/a")));
    assert!(p.opens_inside(&url("http://DOCS.example.com:8080/a")));
    assert!(p.opens_inside(&url("https://a.corp.example/")));
    assert!(p.opens_inside(&url("https://a.b.corp.example/")));
    assert!(p.opens_inside(&url("https://wiki.local/")));
    assert!(!p.opens_inside(&url("https://corp.example/")));
    assert!(!p.opens_inside(&url("https://docs.example.com.evil.net/")));
    assert!(!p.opens_inside(&url("https://evildocs.example.com/")));
    assert!(!p.opens_inside(&url("https://example.com/")));
}

#[test]
fn host_entries_are_checked_and_cleaned() {
    let list = |v: &[&str]| v.iter().map(|s| s.to_string()).collect::<Vec<_>>();
    assert_eq!(
        normalize_hosts(&list(&[
            "  Docs.Example.COM ",
            "docs.example.com",
            "*.x.org"
        ]))
        .unwrap(),
        list(&["docs.example.com", "*.x.org"])
    );
    for bad in [
        "",
        "*",
        "*.*",
        "https://a.com",
        "a.com/x",
        "a.com:80",
        "a b.com",
        ".a.com",
        "a..com",
        "a.com.",
        "a@b.com",
        "ü.com",
        "[::1]",
    ] {
        assert!(normalize_hosts(&list(&[bad])).is_err(), "{bad:?}");
    }
    let many: Vec<String> = (0..65).map(|i| format!("h{i}.example")).collect();
    assert!(normalize_hosts(&many).is_err());
}

#[test]
fn outside_links_go_to_the_browser_only_when_they_are_web_addresses() {
    assert_eq!(
        outside_target(&url("https://example.com/a?b#c"))
            .unwrap()
            .as_str(),
        "https://example.com/a?b#c"
    );
    assert!(outside_target(&url("http://example.com/")).is_some());
    for u in [
        "file:///etc/passwd",
        "javascript:alert(1)",
        "omo-ui:configure",
        "about:blank",
        "mailto:a@b.c",
        "data:text/plain,x",
    ] {
        assert!(outside_target(&url(u)).is_none(), "{u}");
    }
    assert!(outside_target(&url("https://user:pw@example.com/")).is_none());
}

#[test]
fn saved_hosts_round_trip_and_default_to_none() {
    let dir = tempfile::tempdir().unwrap();
    assert!(load_link_hosts(dir.path()).unwrap().is_empty());
    save_link_hosts(dir.path(), &["*.x.org".to_string(), "Y.org".to_string()]).unwrap();
    assert_eq!(
        load_link_hosts(dir.path()).unwrap(),
        vec!["*.x.org".to_string(), "y.org".to_string()]
    );
    save_link_hosts(dir.path(), &[]).unwrap();
    assert!(load_link_hosts(dir.path()).unwrap().is_empty());
    assert!(save_link_hosts(dir.path(), &["a.com/x".to_string()]).is_err());
}
