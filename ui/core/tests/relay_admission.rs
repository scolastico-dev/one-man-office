use omo_ui_core::{
    Result,
    relay::{
        RelayClient, SecretStore, TrustState,
        auth::{AuthClient, OidcAdmission},
        wire::Route,
    },
};
use serde_json::json;
use std::sync::{Arc, Mutex};

#[derive(Default)]
struct Vault(Mutex<Option<Vec<u8>>>);
impl SecretStore for Vault {
    fn load(&self, _: &str) -> Result<Option<Vec<u8>>> {
        Ok(self.0.lock().unwrap().clone())
    }
    fn save(&self, _: &str, value: &[u8]) -> Result<()> {
        *self.0.lock().unwrap() = Some(value.to_vec());
        Ok(())
    }
}
fn admission(origin: &str, subject: &str) -> OidcAdmission {
    OidcAdmission::from_result(origin, json!({"credential":"private-bearer", "principal":{"provider":"company","issuer":"https://login.example","subject":subject}, "host_id":"account", "expires_at":"2099-01-01T00:00:00Z"})).unwrap()
}
#[test]
fn oidc_admission_is_private_and_reauthentication_keeps_the_endpoint_identity() {
    let vault = Arc::new(Vault::default());
    let route = Route::new("https://relay.example", "account", false).unwrap();
    let client = RelayClient::open_oidc(
        vault.clone(),
        "profile",
        route.clone(),
        admission(&route.origin, "alice"),
    )
    .unwrap();
    let identity = client.identity_id().unwrap();
    assert_eq!(client.status().unwrap().state, TrustState::Unpaired);
    assert!(
        !serde_json::to_string(&client.status().unwrap())
            .unwrap()
            .contains("private-bearer")
    );
    drop(client);
    let bytes = vault.0.lock().unwrap().clone().unwrap();
    let restored = RelayClient::restore_oidc(
        vault.clone(),
        "profile",
        route.clone(),
        Some(admission(&route.origin, "alice")),
    )
    .unwrap();
    assert_eq!(identity, restored.identity_id().unwrap());
    drop(restored);
    assert!(
        RelayClient::restore_oidc(
            vault.clone(),
            "profile",
            route.clone(),
            Some(admission(&route.origin, "bob"))
        )
        .is_err()
    );
    assert!(
        RelayClient::restore_with_admission(
            vault.clone(),
            "profile",
            route,
            Some("password".into())
        )
        .is_err()
    );
    assert_eq!(vault.0.lock().unwrap().as_ref().unwrap(), &bytes);
}
#[test]
fn oidc_cannot_cross_origins_routes_or_create_missing_saved_identities() {
    let vault = Arc::new(Vault::default());
    for route in [
        Route::new("https://other.example", "account", false).unwrap(),
        Route::new("https://relay.example", "other", false).unwrap(),
    ] {
        assert!(
            RelayClient::open_oidc(
                vault.clone(),
                "profile",
                route,
                admission("https://relay.example", "alice")
            )
            .is_err()
        );
    }
    assert!(
        RelayClient::restore_oidc(
            vault.clone(),
            "missing",
            Route::new("https://relay.example", "account", false).unwrap(),
            Some(admission("https://relay.example", "alice"))
        )
        .is_err()
    );
    assert!(vault.0.lock().unwrap().is_none());
}

// A real HTTP listener pins status handling, bounded JSON and native-only headers.
async fn http_once(status: u16, body: &'static str) -> (String, tokio::task::JoinHandle<String>) {
    use tokio::io::{AsyncReadExt, AsyncWriteExt};
    let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
    let origin = format!("http://{}", listener.local_addr().unwrap());
    let body = body.replace("$ORIGIN", &origin);
    let server = tokio::spawn(async move {
        let (mut socket, _) = listener.accept().await.unwrap();
        let mut request = Vec::new();
        loop {
            let mut b = [0];
            socket.read_exact(&mut b).await.unwrap();
            request.push(b[0]);
            if request.ends_with(b"\r\n\r\n") {
                break;
            }
        }
        socket.write_all(format!("HTTP/1.1 {status} Reply\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{body}", body.len()).as_bytes()).await.unwrap();
        String::from_utf8(request).unwrap()
    });
    (origin, server)
}
#[tokio::test]
async fn discovery_offers_named_providers_and_never_downgrades_saved_oidc() {
    let (origin, server) = http_once(
        200,
        r#"{"mode":"oidc","providers":[{"id":"company","name":"Company sign-in"}]}"#,
    )
    .await;
    let discovery = AuthClient::new(&origin, true)
        .unwrap()
        .discover(false)
        .await
        .unwrap();
    assert_eq!(discovery.mode, "oidc");
    assert_eq!(discovery.providers[0].name, "Company sign-in");
    let request = server.await.unwrap().to_lowercase();
    assert!(!request.contains("origin:"));
    assert!(!request.contains("authorization:"));
    for (status, body) in [
        (404, "{}"),
        (500, "private diagnostic"),
        (200, r#"{"mode":"client-id","providers":[]}"#),
    ] {
        let (origin, server) = http_once(status, body).await;
        assert!(
            AuthClient::new(&origin, true)
                .unwrap()
                .discover(true)
                .await
                .is_err()
        );
        server.await.unwrap();
    }
    let (origin, server) = http_once(404, "{}").await;
    assert_eq!(
        AuthClient::new(&origin, true)
            .unwrap()
            .discover(false)
            .await
            .unwrap()
            .mode,
        "client-id"
    );
    server.await.unwrap();
}

#[tokio::test]
async fn oidc_websocket_uses_bearer_and_unauthorized_requires_sign_in_without_pairing() {
    let (origin, server) = http_once(401, "{}").await;
    let vault = Arc::new(Vault::default());
    let route = Route::new(&origin, "account", true).unwrap();
    let client =
        RelayClient::open_oidc(vault.clone(), "profile", route, admission(&origin, "alice"))
            .unwrap();
    assert_eq!(
        client.begin_pair().await.err().unwrap(),
        omo_ui_core::relay::auth::SIGN_IN_REQUIRED
    );
    let request = server.await.unwrap().to_lowercase();
    assert!(
        request.contains("authorization: bearer private-bearer\r\n"),
        "{request}"
    );
    assert_eq!(client.status().unwrap().state, TrustState::Unpaired);
}

#[tokio::test]
async fn expired_admission_reports_sign_in_required_without_creating_a_pair_attempt() {
    use omo_ui_core::relay::{RelayConnection, RelayPhase};
    let vault = Arc::new(Vault::default());
    let route = Route::new("https://relay.example", "account", false).unwrap();
    let expired=OidcAdmission::from_result(&route.origin,json!({"credential":"expired-private-bearer","principal":{"provider":"company","issuer":"https://login.example","subject":"alice"},"host_id":"account","expires_at":"2000-01-01T00:00:00Z"})).unwrap();
    let client = RelayClient::open_oidc(vault, "profile", route, expired).unwrap();
    let owner = RelayConnection::start(client.clone(), true);
    let mut view = owner.subscribe();
    loop {
        let phase = view.borrow_and_update().phase;
        if matches!(phase, RelayPhase::Failed | RelayPhase::SignInRequired) {
            assert_eq!(phase, RelayPhase::SignInRequired);
            break;
        }
        view.changed().await.unwrap();
    }
    assert!(owner.endpoint().is_none());
    assert_eq!(client.status().unwrap().state, TrustState::Unpaired);
    owner.close().await;
}

#[tokio::test]
async fn private_handoff_pending_is_cancellable_and_never_sends_origin() {
    use tokio::io::{AsyncReadExt, AsyncWriteExt};
    let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
    let origin = format!("http://{}", listener.local_addr().unwrap());
    let base = origin.clone();
    let (seen, pending) = tokio::sync::oneshot::channel();
    let server = tokio::spawn(async move {
        let mut seen = Some(seen);
        for index in 0..2 {
            let (mut socket, _) = listener.accept().await.unwrap();
            let mut raw = Vec::new();
            loop {
                let mut byte = [0];
                socket.read_exact(&mut byte).await.unwrap();
                raw.push(byte[0]);
                if raw.ends_with(b"\r\n\r\n") {
                    break;
                }
            }
            let header = String::from_utf8(raw).unwrap().to_lowercase();
            assert!(!header.contains("origin:"));
            assert!(!header.contains("authorization:"));
            let length: usize = header
                .lines()
                .find_map(|l| l.strip_prefix("content-length: "))
                .unwrap()
                .parse()
                .unwrap();
            let mut body = vec![0; length];
            socket.read_exact(&mut body).await.unwrap();
            let body: serde_json::Value = serde_json::from_slice(&body).unwrap();
            let (status, reply) = if index == 0 {
                assert_eq!(body, json!({"provider":"company"}));
                (
                    201,
                    json!({"sign_in_url":format!("{base}/v1/auth/browser/state"),"handoff_id":"private-id","handoff_secret":"private-secret","expires_at":"2099-01-01T00:00:00Z"}),
                )
            } else {
                assert_eq!(
                    body,
                    json!({"handoff_id":"private-id","handoff_secret":"private-secret"})
                );
                (
                    202,
                    json!({"status":"pending","expires_at":"2099-01-01T00:00:00Z"}),
                )
            };
            let reply = reply.to_string();
            socket.write_all(format!("HTTP/1.1 {status} Reply\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{reply}",reply.len()).as_bytes()).await.unwrap();
            if index == 1 {
                seen.take().unwrap().send(()).unwrap();
            }
        }
    });
    let auth = AuthClient::new(&origin, true).unwrap();
    let handoff = Arc::new(auth.start("company").await.unwrap());
    assert_eq!(
        handoff.sign_in_url(),
        format!("{origin}/v1/auth/browser/state")
    );
    let waiting = handoff.clone();
    let task = tokio::spawn(async move { waiting.wait().await });
    pending.await.unwrap();
    handoff.cancel();
    assert!(task.await.unwrap().err().unwrap().contains("cancelled"));
    server.await.unwrap();
}

#[tokio::test]
async fn go_rfc3339_offsets_work_for_handoffs_and_private_credentials() {
    let (origin,server)=http_once(201,r#"{"sign_in_url":"$ORIGIN/v1/auth/browser/state","handoff_id":"private-id","handoff_secret":"private-secret","expires_at":"2099-01-01T01:00:00.123456789+01:00"}"#).await;
    let handoff = AuthClient::new(&origin, true)
        .unwrap()
        .start("company")
        .await
        .unwrap();
    handoff.cancel();
    assert!(handoff.wait().await.is_err());
    server.await.unwrap();
    for expires in ["2099-01-01T01:00:00+01:00", "2098-12-31T19:00:00-05:00"] {
        OidcAdmission::from_result("https://relay.example",json!({"credential":"private-bearer","principal":{"provider":"company","issuer":"https://login.example","subject":"alice"},"host_id":"account","expires_at":expires})).unwrap();
    }
}
