use crate::Result;
use base64::{Engine, engine::general_purpose::STANDARD};
use serde::{Deserialize, Serialize, de::DeserializeOwned};
use std::{
    fs,
    io::{Read, Write},
    path::Path,
};
use url::Url;
use uuid::Uuid;

#[derive(Clone, Serialize, Deserialize, Debug, PartialEq)]
#[serde(rename_all = "snake_case")]
pub enum Mode {
    Direct,
    Local,
    Relay,
}
#[derive(Clone, Serialize, Deserialize, Debug, PartialEq)]
#[serde(rename_all = "snake_case")]
pub enum Auth {
    None,
    Token,
    Basic,
}
#[derive(Clone, Serialize, Deserialize, Debug, PartialEq)]
#[serde(rename_all = "snake_case")]
pub enum NotificationMode {
    Background,
    Foreground,
}
impl Default for NotificationMode {
    /// Android checks often, with a visible notification, unless the user picks the periodic mode.
    fn default() -> Self {
        if cfg!(target_os = "android") {
            Self::Foreground
        } else {
            Self::Background
        }
    }
}
/// Public configuration only. Secrets live in the native credential store or session memory.
#[derive(Clone, Serialize, Deserialize, Debug, PartialEq)]
#[serde(deny_unknown_fields)]
pub struct Config {
    pub id: String,
    pub mode: Mode,
    pub origin: String,
    #[serde(default)]
    pub host_id: String,
    /// Public provider id only; OIDC admission and verified subject stay in OS storage.
    #[serde(default)]
    pub relay_provider: String,
    #[serde(default)]
    pub relay_allow_loopback_http: bool,
    pub auth: Auth,
    pub username: String,
    pub notifications: bool,
    #[serde(default)]
    pub notification_mode: NotificationMode,
    pub remember: bool,
    #[serde(default)]
    pub stop_with_window: bool,
    /// Connect when the app starts. A config saved before this choice existed counts as on.
    #[serde(default = "default_true")]
    pub auto_connect: bool,
    /// How this device calls itself; a relay pairing reports it to the host.
    #[serde(default)]
    pub device_name: String,
    /// Which ports of this computer the external omo may reach; off unless the user chose.
    #[serde(default)]
    pub ports: crate::Ports,
    /// Grants the external host shell access on this computer, only after explicit confirmation.
    #[serde(default)]
    #[cfg_attr(target_os = "android", serde(skip))]
    pub terminal: bool,
}
/// The longest device name omo's host accepts.
pub const MAX_DEVICE_NAME: usize = 128;
/// A device name the host accepts: at most 128 bytes, valid text without control characters.
pub fn clean_device_name(name: &str) -> String {
    let mut out = String::new();
    for c in name.trim().chars().filter(|c| !c.is_control()) {
        if out.len() + c.len_utf8() > MAX_DEVICE_NAME {
            break;
        }
        out.push(c);
    }
    out.trim().to_string()
}
fn default_true() -> bool {
    true
}
impl Config {
    pub fn validate(&mut self, android: bool) -> Result<()> {
        if android && self.mode == Mode::Local {
            return Err("Android requires an external omo host.".into());
        }
        // Only an external host on desktop can reach ports of this computer.
        if android || self.mode == Mode::Local {
            self.ports = crate::Ports::default();
            self.terminal = false;
        } else {
            self.ports.normalize()?;
        }
        if self.mode == Mode::Relay {
            if !self.relay_provider.is_empty()
                && (self.relay_provider.len() > 64
                    || !self
                        .relay_provider
                        .bytes()
                        .all(|b| b.is_ascii_alphanumeric() || b == b'_' || b == b'-'))
            {
                return Err("Invalid relay provider id.".into());
            }
            Uuid::parse_str(&self.id).map_err(|_| "Invalid connection identity.")?;
            let route = crate::relay::wire::Route::new(&self.origin, &self.host_id, self.relay_allow_loopback_http)
                .map_err(|_| "Enter a relay HTTPS origin and a host client id (letters, digits, _ or -; at most 64 characters). HTTP requires explicit loopback permission.")?;
            if self.auth != Auth::None || !self.username.is_empty() || !self.remember {
                return Err("Relay identities require native credential storage, without board login credentials.".into());
            }
            self.origin = route.origin;
            return Ok(());
        }
        if android && self.notifications && self.auth != Auth::None && !self.remember {
            return Err("Android notifications require Remember credentials so checks can survive process restarts.".into());
        }
        Uuid::parse_str(&self.id).map_err(|_| "Invalid connection identity.")?;
        if self.origin.contains('\\') || self.origin.chars().any(char::is_control) {
            return Err("Enter an HTTP(S) board origin.".into());
        }
        let u = Url::parse(self.origin.trim()).map_err(|_| "Enter an HTTP(S) board origin.")?;
        if !matches!(u.scheme(), "http" | "https")
            || u.host_str().is_none()
            || !u.username().is_empty()
            || u.password().is_some()
            || u.path() != "/"
            || u.query().is_some()
            || u.fragment().is_some()
        {
            return Err(
                "Use only the board origin, without path, credentials, query or fragment.".into(),
            );
        }
        self.origin = u.to_string();
        if self.auth == Auth::Basic
            && (self.username.is_empty()
                || self.username.contains(':')
                || self.username.chars().any(char::is_control))
        {
            return Err("Enter a Basic username without colons or control characters.".into());
        }
        Ok(())
    }
    pub fn authorization(&self, secret: &str) -> Result<Option<String>> {
        match self.auth {
            Auth::None => Ok(None),
            Auth::Token if secret.len() == 64 && secret.bytes().all(|b| b.is_ascii_hexdigit()) => {
                Ok(Some(format!("Bearer {secret}")))
            }
            Auth::Token => Err("Enter the 64 hexadecimal character login token.".into()),
            Auth::Basic => {
                if self.username.is_empty()
                    || self.username.contains(':')
                    || self.username.chars().any(char::is_control)
                    || secret.chars().any(char::is_control)
                {
                    return Err("Invalid Basic credentials.".into());
                }
                Ok(Some(format!(
                    "Basic {}",
                    STANDARD.encode(format!("{}:{secret}", self.username))
                )))
            }
        }
    }
    /// Notifications can navigate only to ticket documents, never an API, proxy or another origin.
    pub fn destination(&self, path: &str) -> Result<Url> {
        let u = Url::parse(&self.origin).map_err(|_| "Invalid board origin.")?;
        let valid = path.starts_with('/')
            && !path.starts_with("//")
            && !path.contains(['\\', '%', '#'])
            && !path.chars().any(char::is_control);
        let ticket = path.split('?').next().unwrap_or("").trim_start_matches('/');
        if !valid
            || ticket.is_empty()
            || !ticket.bytes().all(|b| b.is_ascii_digit())
            || ticket.starts_with('0')
        {
            return Err("Invalid notification destination.".into());
        }
        u.join(path)
            .map_err(|_| "Invalid notification destination.".into())
    }
    pub fn new_id() -> String {
        Uuid::new_v4().to_string()
    }
}

pub fn save_config(root: &Path, config: &Config) -> Result<()> {
    write_json(root, "config.json", config)
}
pub fn load_config(root: &Path, android: bool) -> Result<Option<Config>> {
    let Some(mut c) = read_json::<Config>(root, "config.json")? else {
        return Ok(None);
    };
    c.validate(android)?;
    Ok(Some(c))
}
const MAX_JSON_BYTES: usize = 1024 * 1024;

/// Atomic replacement in the same directory; failure leaves the last complete file intact.
pub fn write_json(root: &Path, name: &str, value: &impl Serialize) -> Result<()> {
    fs::create_dir_all(root).map_err(|_| "Cannot create app configuration directory.")?;
    let data = serde_json::to_vec_pretty(value).map_err(|_| "Cannot encode app configuration.")?;
    if data.len() > MAX_JSON_BYTES {
        return Err("App configuration is too large.".into());
    }
    atomic_write(root, name, |file| {
        file.write_all(&data)
            .map_err(|_| "Cannot write configuration file.".into())
    })
}

pub(crate) fn atomic_write(
    root: &Path,
    name: &str,
    write: impl FnOnce(&mut fs::File) -> Result<()>,
) -> Result<()> {
    fs::create_dir_all(root).map_err(|_| "Cannot create app configuration directory.")?;
    let temp = root.join(format!(".{}.tmp", Uuid::new_v4()));
    let result = (|| {
        let mut options = fs::OpenOptions::new();
        options.write(true).create_new(true);
        #[cfg(unix)]
        {
            use std::os::unix::fs::OpenOptionsExt;
            options.mode(0o600);
        }
        let mut file = options
            .open(&temp)
            .map_err(|_| "Cannot create configuration file.")?;
        write(&mut file)?;
        file.sync_all()
            .map_err(|_| "Cannot write configuration file.")?;
        drop(file);
        fs::rename(&temp, root.join(name)).map_err(|_| "Cannot replace configuration file.")?;
        #[cfg(unix)]
        fs::File::open(root)
            .and_then(|directory| directory.sync_all())
            .map_err(|_| "Cannot durably save app configuration.")?;
        Ok(())
    })();
    if result.is_err() {
        let _ = fs::remove_file(temp);
    }
    result
}
pub fn read_json<T: DeserializeOwned>(root: &Path, name: &str) -> Result<Option<T>> {
    let mut file = match fs::File::open(root.join(name)) {
        Ok(f) => f,
        Err(e) if e.kind() == std::io::ErrorKind::NotFound => return Ok(None),
        Err(_) => return Err("Cannot read app configuration.".into()),
    };
    let mut data = Vec::new();
    Read::by_ref(&mut file)
        .take(MAX_JSON_BYTES as u64 + 1)
        .read_to_end(&mut data)
        .map_err(|_| "Cannot read app configuration.")?;
    if data.len() > MAX_JSON_BYTES {
        return Err("App configuration is too large.".into());
    }
    serde_json::from_slice(&data)
        .map(Some)
        .map_err(|_| "App configuration is invalid.".into())
}
impl Config {
    pub fn challenge_allowed(&self, resource: &str, host: &str, realm: &str) -> bool {
        if self.auth != Auth::Basic || realm != "omo" {
            return false;
        }
        let (Ok(base), Ok(request)) = (Url::parse(&self.origin), Url::parse(resource)) else {
            return false;
        };
        base.origin() == request.origin()
            && base.host_str().is_some_and(|h| {
                let configured = h.trim_matches(['[', ']']);
                let challenged = host.trim_matches(['[', ']']);
                match (
                    configured.parse::<std::net::IpAddr>(),
                    challenged.parse::<std::net::IpAddr>(),
                ) {
                    (Ok(a), Ok(b)) => a == b,
                    _ => configured.eq_ignore_ascii_case(challenged),
                }
            })
    }
}
