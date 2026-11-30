//! Which ports of this computer an external omo may reach: the setting, the targets and the rules.
use crate::Result;
use serde::{Deserialize, Serialize};
use std::net::{IpAddr, Ipv4Addr, Ipv6Addr};

/// Most distinct named targets the host accepts in one snapshot.
pub const MAX_TARGETS: usize = 128;

#[derive(Clone, Copy, Serialize, Deserialize, Debug, Default, PartialEq, Eq)]
#[serde(rename_all = "snake_case")]
pub enum PortMode {
    /// Nothing of this computer is reachable. The default, also for older saved connections.
    #[default]
    Off,
    /// Only the targets the user named.
    Manual,
    /// Agents choose ports of this computer; another host needs the user's approval.
    Agents,
}
impl PortMode {
    pub fn wire(self) -> &'static str {
        match self {
            Self::Off => "off",
            Self::Manual => "manual",
            Self::Agents => "agents",
        }
    }
}

/// A TCP target on this computer or in its network, in the host's canonical spelling.
#[derive(Clone, Serialize, Deserialize, Debug, PartialEq, Eq, Hash)]
pub struct PortTarget {
    pub host: String,
    pub port: u16,
}
impl PortTarget {
    /// Normalize the spelling the way the host does: no host is the loopback address, names are
    /// lowercase without a final dot, IP literals are canonical and IPv4-mapped IPv6 is unmapped.
    pub fn new(host: &str, port: u16) -> Result<Self> {
        if port == 0 {
            return Err("A port is a number from 1 to 65535.".into());
        }
        let host = host.trim();
        let host = host
            .strip_prefix('[')
            .and_then(|h| h.strip_suffix(']'))
            .unwrap_or(host);
        if host.is_empty() {
            return Ok(Self {
                host: Ipv4Addr::LOCALHOST.to_string(),
                port,
            });
        }
        if host.contains('%') {
            return Err("A host cannot carry a zone.".into());
        }
        if let Ok(ip) = host.parse::<IpAddr>() {
            let ip = match ip {
                IpAddr::V6(v6) => v6
                    .to_ipv4_mapped()
                    .map(IpAddr::V4)
                    .unwrap_or(IpAddr::V6(v6)),
                v4 => v4,
            };
            return Ok(Self {
                host: ip.to_string(),
                port,
            });
        }
        let name = host.strip_suffix('.').unwrap_or(host).to_ascii_lowercase();
        let valid = !name.is_empty()
            && name.len() <= 253
            && name.split('.').all(|label| {
                !label.is_empty()
                    && label.len() <= 63
                    && !label.starts_with('-')
                    && !label.ends_with('-')
                    && label
                        .bytes()
                        .all(|b| b.is_ascii_alphanumeric() || b == b'-' || b == b'_')
            });
        if !valid {
            return Err(
                "Enter a host name or IP address without a scheme, path, port or spaces.".into(),
            );
        }
        Ok(Self { host: name, port })
    }
    /// `[HOST:]PORT`, IPv6 literals in brackets: `3000`, `nas.local:8080`, `[::1]:3000`.
    pub fn parse(text: &str) -> Result<Self> {
        let text = text.trim();
        let bad = || "Enter a port, or host and port such as nas.local:8080.".to_string();
        let (host, port) = if let Some(rest) = text.strip_prefix('[') {
            let (host, port) = rest.split_once("]:").ok_or_else(bad)?;
            (host, port)
        } else {
            match text.rsplit_once(':') {
                Some((host, port)) if !host.contains(':') => (host, port),
                Some(_) => return Err(bad()),
                None => ("", text),
            }
        };
        if port.is_empty() || !port.bytes().all(|b| b.is_ascii_digit()) {
            return Err(bad());
        }
        let port = port.parse::<u16>().map_err(|_| bad())?;
        Self::new(host, port)
    }
    /// A literal loopback address or exactly `localhost`; no name is resolved to find out.
    pub fn is_loopback(&self) -> bool {
        self.host == "localhost"
            || self
                .host
                .parse::<IpAddr>()
                .is_ok_and(|ip| ip.is_loopback() || ip == IpAddr::V6(Ipv6Addr::LOCALHOST))
    }
    /// How the target is shown to the user.
    pub fn display(&self) -> String {
        if self.host.contains(':') {
            format!("[{}]:{}", self.host, self.port)
        } else {
            format!("{}:{}", self.host, self.port)
        }
    }
}

/// The saved setting of one connection: the mode and the targets the user named.
#[derive(Clone, Serialize, Deserialize, Debug, Default, PartialEq)]
#[serde(deny_unknown_fields)]
pub struct Ports {
    #[serde(default)]
    pub mode: PortMode,
    #[serde(default)]
    pub targets: Vec<PortTarget>,
}
impl Ports {
    /// Checks and normalizes the named targets: valid, distinct, at most `MAX_TARGETS`.
    pub fn normalize(&mut self) -> Result<()> {
        let mut seen: Vec<PortTarget> = Vec::new();
        for t in &self.targets {
            let t = PortTarget::new(&t.host, t.port)?;
            if !seen.contains(&t) {
                seen.push(t);
            }
        }
        if seen.len() > MAX_TARGETS {
            return Err(format!("Name at most {MAX_TARGETS} targets."));
        }
        self.targets = seen;
        Ok(())
    }
}

/// What the ui allows right now: the setting plus the targets the user approved for this
/// connection. Every request from the host is checked against this, never against the host.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct Policy {
    pub ports: Ports,
    pub approved: Vec<PortTarget>,
}
impl Policy {
    pub fn new(ports: Ports) -> Self {
        Self {
            ports,
            approved: Vec::new(),
        }
    }
    pub fn allows(&self, target: &PortTarget) -> bool {
        match self.ports.mode {
            PortMode::Off => false,
            PortMode::Manual => self.ports.targets.contains(target),
            PortMode::Agents => {
                target.is_loopback()
                    || self.ports.targets.contains(target)
                    || self.approved.contains(target)
            }
        }
    }
    /// The host asks for this target in agents mode. A target nobody named and that is not
    /// loopback needs the user's consent every time the host asks, also after an earlier Allow:
    /// the host asks again only when its forward is gone or its first open failed.
    pub fn needs_approval(&self, target: &PortTarget) -> bool {
        self.ports.mode == PortMode::Agents
            && !target.is_loopback()
            && !self.ports.targets.contains(target)
    }
    pub fn approve(&mut self, target: PortTarget) {
        if self.ports.mode == PortMode::Agents && !self.approved.contains(&target) {
            self.approved.push(target);
        }
    }
    /// Take a new setting; approvals count in agents mode only and end with any other mode.
    pub fn set(&mut self, ports: Ports) {
        if ports.mode != PortMode::Agents {
            self.approved.clear();
        }
        self.ports = ports;
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn t(host: &str, port: u16) -> PortTarget {
        PortTarget::new(host, port).unwrap()
    }

    #[test]
    fn spellings_are_canonical_like_the_hosts() {
        assert_eq!(t("", 3000), t("127.0.0.1", 3000));
        assert_eq!(t("NAS.Local.", 80).host, "nas.local");
        assert_eq!(t("::ffff:10.0.0.1", 80).host, "10.0.0.1");
        assert_eq!(t("[::1]", 80).host, "::1");
        assert_eq!(t("0:0:0:0:0:0:0:1", 80).host, "::1");
        for bad in ["fe80::1%eth0", "http://x", "a b", "x/y", "-a", "a..b"] {
            assert!(PortTarget::new(bad, 80).is_err(), "{bad}");
        }
        assert!(PortTarget::new("x", 0).is_err());
    }
    #[test]
    fn text_forms_parse() {
        assert_eq!(PortTarget::parse("3000").unwrap(), t("", 3000));
        assert_eq!(
            PortTarget::parse("nas.local:8080").unwrap(),
            t("nas.local", 8080)
        );
        assert_eq!(PortTarget::parse("[::1]:3000").unwrap(), t("::1", 3000));
        for bad in ["", "::1:3000", "a:b", "x:70000", "x:", ":", "[::1]3000"] {
            assert!(PortTarget::parse(bad).is_err(), "{bad}");
        }
    }
    #[test]
    fn loopback_is_literal_never_resolved() {
        for yes in [
            "127.0.0.1",
            "127.9.9.9",
            "::1",
            "localhost",
            "::ffff:127.0.0.1",
        ] {
            assert!(t(yes, 1).is_loopback(), "{yes}");
        }
        for no in ["nas.local", "10.0.0.1", "localhost.example", "0.0.0.0"] {
            assert!(!t(no, 1).is_loopback(), "{no}");
        }
    }
    #[test]
    fn manual_reaches_exactly_the_named_targets() {
        let p = Policy::new(Ports {
            mode: PortMode::Manual,
            targets: vec![t("", 3000), t("nas.local", 8080)],
        });
        assert!(p.allows(&t("", 3000)));
        assert!(p.allows(&t("nas.local", 8080)));
        assert!(!p.allows(&t("", 3001)));
        assert!(!p.allows(&t("nas.local", 3000)));
        assert!(!p.needs_approval(&t("nas.local", 22)));
    }
    #[test]
    fn agents_reach_loopback_freely_and_others_after_approval() {
        let mut p = Policy::new(Ports {
            mode: PortMode::Agents,
            targets: vec![t("nas.local", 8080)],
        });
        assert!(p.allows(&t("", 1)));
        assert!(p.allows(&t("::1", 2)));
        assert!(p.allows(&t("nas.local", 8080)));
        assert!(!p.allows(&t("nas.local", 22)));
        assert!(p.needs_approval(&t("nas.local", 22)));
        p.approve(t("nas.local", 22));
        assert!(p.allows(&t("nas.local", 22)));
        assert!(p.needs_approval(&t("nas.local", 22)), "a later open asks again");
        assert!(!p.needs_approval(&t("nas.local", 8080)));
        assert!(!p.needs_approval(&t("", 1)));
    }
    #[test]
    fn off_allows_nothing_and_other_modes_end_approvals() {
        let mut p = Policy::new(Ports {
            mode: PortMode::Agents,
            targets: vec![],
        });
        p.approve(t("nas.local", 22));
        p.set(Ports {
            mode: PortMode::Manual,
            targets: vec![t("", 3000)],
        });
        assert!(p.approved.is_empty());
        assert!(!p.allows(&t("nas.local", 22)));
        p.approve(t("nas.local", 22));
        assert!(p.approved.is_empty(), "manual mode never takes approvals");
        p.set(Ports {
            mode: PortMode::Off,
            targets: vec![t("", 3000)],
        });
        assert!(!p.allows(&t("", 3000)));
        assert!(!p.allows(&t("", 1)));
    }
    #[test]
    fn a_new_snapshot_in_agents_mode_keeps_approvals() {
        let mut p = Policy::new(Ports {
            mode: PortMode::Agents,
            targets: vec![],
        });
        p.approve(t("nas.local", 22));
        p.set(Ports {
            mode: PortMode::Agents,
            targets: vec![t("", 3000)],
        });
        assert!(p.allows(&t("nas.local", 22)));
    }
    #[test]
    fn normalize_dedupes_and_bounds() {
        let mut p = Ports {
            mode: PortMode::Manual,
            targets: vec![
                PortTarget {
                    host: String::new(),
                    port: 3000,
                },
                PortTarget {
                    host: "127.0.0.1".into(),
                    port: 3000,
                },
                PortTarget {
                    host: "NAS".into(),
                    port: 1,
                },
            ],
        };
        p.normalize().unwrap();
        assert_eq!(p.targets, vec![t("127.0.0.1", 3000), t("nas", 1)]);
        p.targets = (1..=129).map(|n| t("", n)).collect();
        assert!(p.normalize().is_err());
        p.targets = vec![PortTarget {
            host: "a b".into(),
            port: 1,
        }];
        assert!(p.normalize().is_err());
    }
    #[test]
    fn a_saved_setting_without_the_field_is_off() {
        let p: Ports = serde_json::from_str("{}").unwrap();
        assert_eq!(p, Ports::default());
        assert_eq!(p.mode, PortMode::Off);
    }
}
