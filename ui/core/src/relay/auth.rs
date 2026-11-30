//! Relay admission only. All handoff and bearer material stays in native memory/storage.
use super::wire::Route;
use crate::Result;
use base64::{Engine, engine::general_purpose::STANDARD};
use reqwest::{Client, Response, redirect::Policy};
use serde::{Deserialize, Serialize, de::DeserializeOwned};
use serde_json::{Value, json};
use std::time::{Duration, SystemTime};
use tokio_util::sync::CancellationToken;
use zeroize::Zeroize;

pub const SIGN_IN_REQUIRED: &str =
    "Relay sign-in required. Sign in again; saved device trust is unchanged.";
const FAILED: &str = "Relay sign-in failed or expired. Start sign-in again.";
const DISCOVERY_FAILED: &str =
    "Relay provider discovery failed. Check the relay address and availability.";
const CANCELLED: &str = "Relay sign-in cancelled.";
const MAX_JSON: usize = 64 * 1024;

#[derive(Clone, Debug, Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Provider {
    pub id: String,
    pub name: String,
}
#[derive(Clone, Debug, Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Discovery {
    pub mode: String,
    pub providers: Vec<Provider>,
}
#[derive(Clone, Serialize, Deserialize, PartialEq, Eq)]
#[serde(deny_unknown_fields)]
pub struct Principal {
    pub provider: String,
    pub issuer: String,
    pub subject: String,
}
#[derive(Clone, Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
struct Admission {
    principal: Principal,
    host_id: String,
    expires_at: String,
}
#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct Credential {
    credential: String,
    #[serde(flatten)]
    admission: Admission,
}
/// Serialize only into the platform's private credential store, never setup responses.
#[derive(Clone, Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct OidcAdmission {
    origin: String,
    credential: String,
    admission: Admission,
}
impl Drop for OidcAdmission {
    fn drop(&mut self) {
        self.credential.zeroize();
    }
}
impl OidcAdmission {
    /// Decode the relay's native result contract; the caller supplies the canonical origin.
    pub fn from_result(origin: &str, result: Value) -> Result<Self> {
        let c: Credential = serde_json::from_value(result).map_err(|_| FAILED)?;
        let v = Self {
            origin: origin.into(),
            credential: c.credential,
            admission: c.admission,
        };
        v.validate()?;
        Ok(v)
    }
    pub fn route(&self) -> Route {
        Route {
            origin: self.origin.clone(),
            host_id: self.admission.host_id.clone(),
        }
    }
    pub fn provider(&self) -> &str {
        &self.admission.principal.provider
    }
    pub fn same_identity(&self, other: &Self) -> bool {
        self.route() == other.route()
            && self.admission.principal.issuer == other.admission.principal.issuer
            && self.admission.principal.subject == other.admission.principal.subject
    }
    pub(super) fn validate(&self) -> Result<()> {
        self.route().validate()?;
        let p = &self.admission.principal;
        if self.credential.is_empty()
            || self.credential.len() > 4096
            || self
                .credential
                .chars()
                .any(|c| c.is_control() || c.is_whitespace())
            || !valid_id(&p.provider)
            || p.issuer.is_empty()
            || p.issuer.len() > 2048
            || p.subject.is_empty()
            || p.subject.len() > 255
            || p.subject.chars().any(char::is_control)
            || parse_timestamp(&self.admission.expires_at).is_err()
        {
            return Err(FAILED.into());
        }
        Ok(())
    }
    fn bearer(&self) -> Result<String> {
        self.validate()?;
        if SystemTime::now() >= parse_timestamp(&self.admission.expires_at).map_err(|_| FAILED)? {
            return Err(SIGN_IN_REQUIRED.into());
        }
        Ok(format!("Bearer {}", self.credential))
    }
}
pub(super) fn authorization(
    password: Option<&str>,
    oidc: Option<&OidcAdmission>,
) -> Result<Option<String>> {
    match (password, oidc) {
        (Some(_), Some(_)) => Err("Conflicting relay admission modes.".into()),
        (_, Some(oidc)) => oidc.bearer().map(Some),
        (Some(password), None) => Ok(Some(format!(
            "Basic {}",
            STANDARD.encode(format!("relay:{password}"))
        ))),
        _ => Ok(None),
    }
}
// Go time.Time marshals a local offset as well as UTC, with fractional seconds.
fn parse_timestamp(value: &str) -> Result<SystemTime> {
    time::OffsetDateTime::parse(value, &time::format_description::well_known::Rfc3339)
        .map(SystemTime::from)
        .map_err(|_| FAILED.into())
}
fn valid_id(id: &str) -> bool {
    !id.is_empty()
        && id.len() <= 64
        && id
            .bytes()
            .all(|b| b.is_ascii_alphanumeric() || b == b'_' || b == b'-')
}
async fn decode<T: DeserializeOwned>(mut response: Response) -> Result<T> {
    if response
        .headers()
        .get("Content-Type")
        .and_then(|v| v.to_str().ok())
        .is_none_or(|v| v.split(';').next() != Some("application/json"))
    {
        return Err(FAILED.into());
    }
    let mut bytes = Vec::new();
    while let Some(chunk) = response.chunk().await.map_err(|_| FAILED)? {
        if bytes.len() + chunk.len() > MAX_JSON {
            return Err(FAILED.into());
        }
        bytes.extend_from_slice(&chunk);
    }
    serde_json::from_slice(&bytes).map_err(|_| FAILED.into())
}
#[derive(Clone)]
pub struct AuthClient {
    origin: String,
    client: Client,
}
impl AuthClient {
    pub fn new(origin: &str, allow_loopback_http: bool) -> Result<Self> {
        let origin = Route::new(origin, "discovery", allow_loopback_http)
            .map_err(|_| DISCOVERY_FAILED)?
            .origin;
        let client = Client::builder()
            .redirect(Policy::none())
            .no_proxy()
            .timeout(Duration::from_secs(10))
            .build()
            .map_err(|_| DISCOVERY_FAILED)?;
        Ok(Self { origin, client })
    }
    pub fn origin(&self) -> &str {
        &self.origin
    }
    pub async fn discover(&self, require_oidc: bool) -> Result<Discovery> {
        let response = self
            .client
            .get(format!("{}/v1/auth/providers", self.origin))
            .send()
            .await
            .map_err(|_| DISCOVERY_FAILED)?;
        // Old password relays guarded even their missing routes with Basic admission.
        let legacy = response.status().as_u16() == 404
            || response.status().as_u16() == 401
                && response
                    .headers()
                    .get("WWW-Authenticate")
                    .and_then(|v| v.to_str().ok())
                    .is_some_and(|v| v.starts_with("Basic "));
        if legacy && !require_oidc {
            return Ok(Discovery {
                mode: "client-id".into(),
                providers: vec![],
            });
        }
        if response.status().as_u16() != 200 {
            return Err(DISCOVERY_FAILED.into());
        }
        let d: Discovery = decode(response).await.map_err(|_| DISCOVERY_FAILED)?;
        match d.mode.as_str() {
            "client-id" if !require_oidc && d.providers.is_empty() => Ok(d),
            "oidc"
                if !d.providers.is_empty()
                    && d.providers.len() <= 16
                    && d.providers.iter().enumerate().all(|(i, p)| {
                        valid_id(&p.id)
                            && !p.name.is_empty()
                            && p.name.len() <= 256
                            && !p.name.chars().any(char::is_control)
                            && !d.providers[..i].iter().any(|q| q.id == p.id)
                    }) =>
            {
                Ok(d)
            }
            _ => Err(DISCOVERY_FAILED.into()),
        }
    }
    pub async fn validate(&self, saved: &OidcAdmission) -> Result<()> {
        if saved.origin != self.origin {
            return Err(SIGN_IN_REQUIRED.into());
        }
        let response = self
            .client
            .get(format!("{}/v1/auth/credential", self.origin))
            .header("Authorization", saved.bearer()?)
            .send()
            .await
            .map_err(|_| SIGN_IN_REQUIRED)?;
        if response.status().as_u16() != 200 {
            return Err(SIGN_IN_REQUIRED.into());
        }
        let admission: Admission = decode(response).await?;
        if admission.principal != saved.admission.principal
            || admission.host_id != saved.admission.host_id
            || admission.expires_at != saved.admission.expires_at
        {
            return Err(SIGN_IN_REQUIRED.into());
        }
        Ok(())
    }
    pub async fn start(&self, provider: &str) -> Result<Handoff> {
        if !valid_id(provider) {
            return Err(FAILED.into());
        }
        let response = self
            .client
            .post(format!("{}/v1/auth/start", self.origin))
            .json(&json!({"provider":provider}))
            .send()
            .await
            .map_err(|_| FAILED)?;
        if response.status().as_u16() != 201 {
            return Err(FAILED.into());
        }
        let start: Start = decode(response).await?;
        let prefix = format!("{}/v1/auth/browser/", self.origin);
        if !start
            .sign_in_url
            .strip_prefix(&prefix)
            .is_some_and(valid_id)
            || start.handoff_id.is_empty()
            || start.handoff_id.len() > 256
            || start.handoff_secret.is_empty()
            || start.handoff_secret.len() > 256
        {
            return Err(FAILED.into());
        }
        let deadline = parse_timestamp(&start.expires_at).map_err(|_| FAILED)?;
        if deadline <= SystemTime::now() {
            return Err(FAILED.into());
        }
        Ok(Handoff {
            client: self.clone(),
            provider: provider.into(),
            start,
            deadline,
            cancel: CancellationToken::new(),
        })
    }
}
#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct Start {
    sign_in_url: String,
    handoff_id: String,
    handoff_secret: String,
    expires_at: String,
}
impl Drop for Start {
    fn drop(&mut self) {
        self.handoff_secret.zeroize();
        self.handoff_id.zeroize();
    }
}
/// Native-only pending operation. Dropping/cancelling never changes endpoint trust.
pub struct Handoff {
    client: AuthClient,
    provider: String,
    start: Start,
    deadline: SystemTime,
    cancel: CancellationToken,
}
impl Drop for Handoff {
    fn drop(&mut self) {
        self.cancel.cancel();
    }
}
impl Handoff {
    pub fn sign_in_url(&self) -> &str {
        &self.start.sign_in_url
    }
    pub fn cancel(&self) {
        self.cancel.cancel();
    }
    pub async fn wait(&self) -> Result<OidcAdmission> {
        let remaining = self
            .deadline
            .duration_since(SystemTime::now())
            .map_err(|_| FAILED)?;
        let work = async {
            loop {
                let response = self.client.client.post(format!("{}/v1/auth/result",self.client.origin))
                    .json(&json!({"handoff_id":self.start.handoff_id,"handoff_secret":self.start.handoff_secret})).send().await.map_err(|_| FAILED)?;
                match response.status().as_u16() {
                    200 => {
                        let result = OidcAdmission::from_result(
                            &self.client.origin,
                            decode(response).await?,
                        )?;
                        if result.provider() != self.provider {
                            return Err(FAILED.into());
                        }
                        result.bearer()?;
                        return Ok(result);
                    }
                    202 => {
                        #[derive(Deserialize)]
                        #[serde(deny_unknown_fields)]
                        struct Pending {
                            status: String,
                            expires_at: String,
                        }
                        let pending: Pending = decode(response).await?;
                        if pending.status != "pending"
                            || pending.expires_at != self.start.expires_at
                        {
                            return Err(FAILED.into());
                        }
                        tokio::time::sleep(Duration::from_secs(1)).await;
                    }
                    _ => return Err(FAILED.into()),
                }
            }
        };
        tokio::select! { biased; _ = self.cancel.cancelled() => Err(CANCELLED.into()), result = tokio::time::timeout(remaining,work) => result.map_err(|_| FAILED.to_string())? }
    }
}
