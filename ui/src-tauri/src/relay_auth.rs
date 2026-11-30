//! Setup-only admission orchestration. No bearer or redemption material crosses IPC.
use crate::{Shell, credentials};
use omo_ui_core::{
    Mode, Result,
    relay::{
        RelayClient,
        auth::{AuthClient, Discovery, Handoff, OidcAdmission},
        wire::Route,
    },
};
use serde::Serialize;
use std::{collections::HashSet, sync::Arc};
use tauri::{AppHandle, Manager, WebviewWindow};

#[derive(Default)]
pub(crate) struct Login {
    generation: u64,
    oidc_origins: HashSet<String>,
    pub client: Option<AuthClient>,
    pub discovery: Option<Discovery>,
    pub credential: Option<OidcAdmission>,
    pending: Option<Arc<Handoff>>,
}
impl Login {
    fn cancel(&mut self) {
        self.generation = self.generation.wrapping_add(1);
        if let Some(pending) = self.pending.take() {
            pending.cancel();
        }
    }
    fn view(&self) -> Result<LoginView> {
        let discovery = self
            .discovery
            .clone()
            .ok_or("Discover the relay before sign-in.")?;
        Ok(LoginView {
            origin: self
                .client
                .as_ref()
                .ok_or("Discover the relay before sign-in.")?
                .origin()
                .to_string(),
            mode: discovery.mode,
            providers: discovery.providers,
            host_id: self.credential.as_ref().map(|c| c.route().host_id),
        })
    }
}
#[derive(Serialize)]
pub(crate) struct LoginView {
    origin: String,
    mode: String,
    providers: Vec<omo_ui_core::relay::auth::Provider>,
    host_id: Option<String>,
}
#[tauri::command]
pub(crate) async fn relay_discover(
    window: WebviewWindow,
    app: AppHandle,
    origin: String,
    allow_loopback_http: bool,
) -> Result<LoginView> {
    crate::require_setup(&window)?;
    let client = AuthClient::new(&origin, allow_loopback_http)?;
    let state = app.state::<Shell>();
    let (generation, known_oidc) = {
        let mut login = state
            .relay_login
            .lock()
            .map_err(|_| "Relay sign-in state is unavailable.")?;
        let known = login.oidc_origins.contains(client.origin());
        login.cancel();
        login.credential = None;
        (login.generation, known)
    };
    let prior = state
        .session
        .lock()
        .map_err(|_| "Connection state is unavailable.")?
        .config
        .clone();
    let same = prior.filter(|c| c.mode == Mode::Relay && c.origin == client.origin());
    let saved_oidc_profile = same.as_ref().is_some_and(|c| !c.relay_provider.is_empty());
    let saved = tauri::async_runtime::spawn_blocking(move || {
        if let Some(config) = same {
            let route = Route::new(
                &config.origin,
                &config.host_id,
                config.relay_allow_loopback_http,
            )?;
            RelayClient::saved_oidc(&credentials::RelaySecrets, &config.id, &route)
        } else {
            Ok(None)
        }
    })
    .await
    .map_err(|_| "Cannot load private relay admission.")??;
    let discovery = client
        .discover(known_oidc || saved_oidc_profile || saved.is_some())
        .await?;
    let credential = if let Some(saved) = saved {
        if client.validate(&saved).await.is_ok() {
            Some(saved)
        } else {
            None
        }
    } else {
        None
    };
    let mut login = state
        .relay_login
        .lock()
        .map_err(|_| "Relay sign-in state is unavailable.")?;
    if generation != login.generation {
        return Err("Relay discovery cancelled.".into());
    }
    if discovery.mode == "oidc" {
        login.oidc_origins.insert(client.origin().to_string());
    }
    login.client = Some(client);
    login.discovery = Some(discovery);
    login.credential = credential;
    login.view()
}
#[tauri::command]
pub(crate) async fn relay_sign_in(
    window: WebviewWindow,
    app: AppHandle,
    provider: String,
) -> Result<LoginView> {
    crate::require_setup(&window)?;
    let (generation, client) = {
        let state = app.state::<Shell>();
        let mut login = state
            .relay_login
            .lock()
            .map_err(|_| "Relay sign-in state is unavailable.")?;
        if !login
            .discovery
            .as_ref()
            .is_some_and(|d| d.mode == "oidc" && d.providers.iter().any(|p| p.id == provider))
        {
            return Err("Choose a configured relay provider.".into());
        }
        login.cancel();
        login.credential = None;
        (
            login.generation,
            login
                .client
                .clone()
                .ok_or("Discover the relay before sign-in.")?,
        )
    };
    let stopping_app = app.clone();
    tauri::async_runtime::spawn_blocking(move || {
        let state = stopping_app.state::<Shell>();
        #[cfg(target_os = "android")]
        let _operation = state
            .operation
            .lock()
            .map_err(|_| "Connection operation state is unavailable.")?;
        #[cfg(not(target_os = "android"))]
        let _operation = state
            .desktop
            .operation
            .lock()
            .map_err(|_| "Connection operation state is unavailable.")?;
        if state
            .relay_login
            .lock()
            .map_err(|_| "Relay sign-in state is unavailable.")?
            .generation
            != generation
        {
            return Err("Relay sign-in cancelled.".into());
        }
        crate::relay::stop(&stopping_app)?;
        #[cfg(target_os = "android")]
        crate::android_worker(&stopping_app).call::<serde_json::Value>("disconnect", ())?;
        Ok::<_, String>(())
    })
    .await
    .map_err(|_| "Cannot stop the previous relay connection.")??;
    let pending = Arc::new(client.start(&provider).await?);
    {
        let state = app.state::<Shell>();
        let mut login = state
            .relay_login
            .lock()
            .map_err(|_| "Relay sign-in state is unavailable.")?;
        if login.generation != generation {
            return Err("Relay sign-in cancelled.".into());
        }
        login.pending = Some(pending.clone());
    }
    let url = pending.sign_in_url().to_string();
    let browser_app = app.clone();
    let opened = tauri::async_runtime::spawn_blocking(move || open_browser(&browser_app, &url))
        .await
        .map_err(|_| "Cannot open the sign-in browser.")?;
    let result = match opened {
        Ok(()) => pending.wait().await,
        Err(error) => {
            pending.cancel();
            Err(error)
        }
    };
    let state = app.state::<Shell>();
    let mut login = state
        .relay_login
        .lock()
        .map_err(|_| "Relay sign-in state is unavailable.")?;
    if generation != login.generation {
        return Err("Relay sign-in cancelled.".into());
    }
    login.pending = None;
    login.credential = Some(result?);
    login.view()
}
#[tauri::command]
pub(crate) fn relay_sign_in_cancel(window: WebviewWindow, app: AppHandle) -> Result<()> {
    crate::require_setup(&window)?;
    cancel(&app)
}
pub(crate) fn cancel(app: &AppHandle) -> Result<()> {
    app.state::<Shell>()
        .relay_login
        .lock()
        .map_err(|_| "Relay sign-in state is unavailable.")?
        .cancel();
    Ok(())
}
fn open_browser(app: &AppHandle, url: &str) -> Result<()> {
    #[cfg(target_os = "android")]
    {
        crate::android_worker(app)
            .call::<serde_json::Value>("openSignIn", serde_json::json!({"url":url}))?;
        Ok(())
    }
    #[cfg(not(target_os = "android"))]
    {
        let _ = app;
        crate::links::open_sign_in(url)
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn setup_admission_view_exposes_only_provider_presentation_and_route() {
        let mut login = Login::default();
        login.client = Some(AuthClient::new("https://relay.example", false).unwrap());
        login.discovery = Some(Discovery {
            mode: "oidc".into(),
            providers: vec![omo_ui_core::relay::auth::Provider {
                id: "company".into(),
                name: "Company sign-in".into(),
            }],
        });
        login.credential=Some(OidcAdmission::from_result("https://relay.example",serde_json::json!({"credential":"private-bearer","principal":{"provider":"company","issuer":"https://login.example","subject":"private-subject"},"host_id":"account","expires_at":"2099-01-01T00:00:00Z"})).unwrap());
        assert_eq!(
            serde_json::to_value(login.view().unwrap()).unwrap(),
            serde_json::json!({"origin":"https://relay.example","mode":"oidc","providers":[{"id":"company","name":"Company sign-in"}],"host_id":"account"})
        );
        login.oidc_origins.insert("https://relay.example".into());
        let previous = login.generation;
        login.cancel();
        assert_ne!(login.generation, previous);
        assert!(login.oidc_origins.contains("https://relay.example"));
    }
}
