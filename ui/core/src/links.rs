//! Which links the ui shows itself. omo's own pages open inside the ui; every other
//! web address opens in the computer's normal browser, unless its host matches an
//! entry the user added in the settings.
use crate::{Result, read_json, write_json};
use std::path::Path;
use url::Url;

const FILE: &str = "link-hosts.json";
const MAX_HOSTS: usize = 64;
const MAX_HOST: usize = 253;
/// The bundled connection screen is served from this host on Windows and Android.
const SETUP_HOST: &str = "tauri.localhost";

#[derive(serde::Serialize, serde::Deserialize, Default)]
#[serde(deny_unknown_fields)]
struct Saved {
    #[serde(default)]
    hosts: Vec<String>,
}

fn clean(entry: &str) -> Result<String> {
    let host = entry.trim().to_ascii_lowercase();
    let message = "Enter a host name such as docs.example.com or *.example.com: letters, digits, '-', '_', '.' and '*' only, no scheme, port or path.";
    if host.is_empty()
        || host.len() > MAX_HOST
        || !host
            .bytes()
            .all(|b| b.is_ascii_alphanumeric() || matches!(b, b'-' | b'_' | b'.' | b'*'))
        || host.starts_with('.')
        || host.ends_with('.')
        || host.contains("..")
        || !host.bytes().any(|b| b.is_ascii_alphanumeric())
    {
        return Err(message.into());
    }
    Ok(host)
}

/// Checks, lowercases and de-duplicates a list of host entries (`*` matches any characters).
pub fn normalize_hosts(entries: &[String]) -> Result<Vec<String>> {
    let mut hosts: Vec<String> = Vec::new();
    for entry in entries {
        let host = clean(entry)?;
        if !hosts.contains(&host) {
            hosts.push(host);
        }
    }
    if hosts.len() > MAX_HOSTS {
        return Err(format!("Add at most {MAX_HOSTS} hosts."));
    }
    Ok(hosts)
}

pub fn load_link_hosts(root: &Path) -> Result<Vec<String>> {
    let saved: Saved = read_json(root, FILE)?.unwrap_or_default();
    normalize_hosts(&saved.hosts)
}
pub fn save_link_hosts(root: &Path, hosts: &[String]) -> Result<()> {
    write_json(
        root,
        FILE,
        &Saved {
            hosts: normalize_hosts(hosts)?,
        },
    )
}

fn glob(pattern: &str, text: &str) -> bool {
    let (p, t) = (pattern.as_bytes(), text.as_bytes());
    let (mut pi, mut ti, mut star, mut mark) = (0, 0, None, 0);
    while ti < t.len() {
        if pi < p.len() && p[pi] == b'*' {
            star = Some(pi);
            mark = ti;
            pi += 1;
        } else if pi < p.len() && p[pi] == t[ti] {
            pi += 1;
            ti += 1;
        } else if let Some(s) = star {
            pi = s + 1;
            mark += 1;
            ti = mark;
        } else {
            return false;
        }
    }
    p[pi..].iter().all(|&b| b == b'*')
}

#[derive(Clone, Debug)]
pub struct LinkPolicy {
    board_host: String,
    board_port: Option<u16>,
    hosts: Vec<String>,
}
impl LinkPolicy {
    /// `board_origin` is the address of the board the ui is connected to; entries that
    /// do not pass `normalize_hosts` are ignored.
    pub fn new(board_origin: &str, hosts: &[String]) -> Self {
        let board = Url::parse(board_origin).ok();
        LinkPolicy {
            board_host: board
                .as_ref()
                .and_then(|u| u.host_str().map(str::to_ascii_lowercase))
                .unwrap_or_default(),
            board_port: board.as_ref().and_then(Url::port_or_known_default),
            hosts: normalize_hosts(hosts).unwrap_or_default(),
        }
    }
    /// True when the ui shows this address itself: `about:blank` (a window that is still
    /// empty), the board's host and the hosts below it (the app forwards) on the board's
    /// own port, and the hosts the user added. Nothing but http and https is ever shown.
    pub fn opens_inside(&self, url: &Url) -> bool {
        if url.as_str() == "about:blank" {
            return true;
        }
        if !matches!(url.scheme(), "http" | "https") {
            return false;
        }
        let Some(host) = url.host_str() else {
            return false;
        };
        let host = host.trim_end_matches('.').to_ascii_lowercase();
        if host.is_empty() || host == SETUP_HOST {
            return false;
        }
        // Another port of the board's host is another service (an agent's dev server, say).
        if !self.board_host.is_empty()
            && url.port_or_known_default() == self.board_port
            && (host == self.board_host
                || (matches!(url.host(), Some(url::Host::Domain(_)))
                    && host.ends_with(&format!(".{}", self.board_host))))
        {
            return true;
        }
        matches!(url.host(), Some(url::Host::Domain(_)))
            && self.hosts.iter().any(|pattern| glob(pattern, &host))
    }
}

/// The address to hand to the normal browser, or `None` when it must not be opened at
/// all: only http and https addresses without credentials are passed on.
pub fn outside_target(url: &Url) -> Option<Url> {
    (matches!(url.scheme(), "http" | "https")
        && url.host_str().is_some()
        && url.username().is_empty()
        && url.password().is_none())
    .then(|| url.clone())
}

/// Address-bar input defaults public names to HTTPS and local development to HTTP.
pub fn browser_address(input: &str) -> crate::Result<url::Url> {
    let input = input.trim();
    let local = input.split(['/', '?', '#']).next().unwrap_or("");
    let local = local.split(':').next().unwrap_or("");
    let address = if input.contains("://") {
        input.to_string()
    } else if input.starts_with("localhost:")
        || local == "localhost"
        || local.parse::<std::net::Ipv4Addr>().is_ok()
        || input.starts_with('[')
    {
        format!("http://{input}")
    } else {
        format!("https://{input}")
    };
    let url = url::Url::parse(&address).map_err(|_| "Enter a valid HTTP or HTTPS address.")?;
    outside_target(&url)
        .ok_or_else(|| "Enter a valid HTTP or HTTPS address without credentials.".into())
}

/// Arbitrary origins are admitted only in the dedicated native proxy browser.
pub fn preview_navigation_allowed(url: &url::Url, origin: &str, proxy_browser: bool) -> bool {
    outside_target(url).is_some() && (proxy_browser || url.origin().ascii_serialization() == origin)
}
