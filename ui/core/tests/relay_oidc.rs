//! Local ES256 OIDC provider, production Go relay/host, and actual native library.
//! Run `node ui/scripts/relay-probe.mjs --oidc` (add --notifications for JNI).
use omo_ui_core::{
    relay::{
        auth::{AuthClient, OidcAdmission, SIGN_IN_REQUIRED},
        *,
    },
    *,
};
use serde_json::{Value, json};
use std::{
    io::{BufRead, BufReader, Write},
    path::PathBuf,
    process::{Child, ChildStdin, ChildStdout, Command, Stdio},
    sync::Arc,
};
struct Vault(PathBuf);
impl SecretStore for Vault {
    fn load(&self, _: &str) -> Result<Option<Vec<u8>>> {
        match std::fs::read(&self.0) {
            Ok(v) => Ok(Some(v)),
            Err(e) if e.kind() == std::io::ErrorKind::NotFound => Ok(None),
            Err(_) => Err("store".into()),
        }
    }
    fn save(&self, _: &str, v: &[u8]) -> Result<()> {
        let mut staged =
            tempfile::NamedTempFile::new_in(self.0.parent().unwrap()).map_err(|_| "store")?;
        staged
            .write_all(v)
            .and_then(|_| staged.as_file().sync_all())
            .map_err(|_| "store")?;
        staged.persist(&self.0).map_err(|_| "store")?;
        Ok(())
    }
}
struct Fixture {
    child: Child,
    input: Option<ChildStdin>,
    output: BufReader<ChildStdout>,
    info: Value,
}
impl Fixture {
    fn start() -> Self {
        let mut child = Command::new(
            std::env::var_os("OMO_UI_RELAY_FIXTURE").expect("run relay-probe.mjs --oidc"),
        )
        .args([
            "-test.run=^TestNativeRelayBoardFixture$",
            "-native-relay-fixture",
            "-native-relay-oidc-fixture",
        ])
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .stderr(Stdio::inherit())
        .spawn()
        .unwrap();
        let input = child.stdin.take();
        let output = BufReader::new(child.stdout.take().unwrap());
        let mut f = Self {
            child,
            input,
            output,
            info: Value::Null,
        };
        f.info = f.response();
        f
    }
    fn response(&mut self) -> Value {
        let mut line = String::new();
        assert_ne!(
            self.output.read_line(&mut line).unwrap(),
            0,
            "fixture exited"
        );
        let reply: Value = serde_json::from_str(&line).unwrap_or_else(|_| {
            drop(self.input.take());
            let mut rest = String::new();
            std::io::Read::read_to_string(&mut self.output, &mut rest).unwrap();
            panic!("fixture: {line}{rest}")
        });
        assert_eq!(reply["ok"], true, "fixture: {reply}");
        reply["data"].clone()
    }
    fn command(&mut self, v: Value) -> Value {
        let input = self.input.as_mut().unwrap();
        serde_json::to_writer(&mut *input, &v).unwrap();
        input.write_all(b"\n").unwrap();
        input.flush().unwrap();
        self.response()
    }
    async fn sign_in(&mut self, auth: &AuthClient, subject: &str) -> OidcAdmission {
        let pending = auth.start("company").await.unwrap();
        self.command(json!({"op":"browser","url":pending.sign_in_url(),"subject":subject}));
        pending.wait().await.unwrap()
    }
}
impl Drop for Fixture {
    fn drop(&mut self) {
        drop(self.input.take());
        let status = self.child.wait().unwrap();
        if !std::thread::panicking() {
            assert!(status.success());
        }
    }
}
async fn ready(owner: &RelayConnection) {
    let mut state = owner.subscribe();
    loop {
        let phase = state.borrow_and_update().phase;
        if phase == RelayPhase::Ready {
            return;
        }
        assert!(
            !matches!(
                phase,
                RelayPhase::Failed | RelayPhase::SignInRequired | RelayPhase::Cancelled
            ),
            "failed: {phase:?}"
        );
        state.changed().await.unwrap();
    }
}
#[test]
fn provider_sign_in_selects_host_but_pin_and_keys_gate_board_notifications_and_reconnect() {
    let mut f = Fixture::start();
    let directory = tempfile::tempdir().unwrap();
    let store = Arc::new(Vault(directory.path().join("private")));
    let rt = tokio::runtime::Runtime::new().unwrap();
    let (client, auth, config) = rt.block_on(async {
        let auth = AuthClient::new(f.info["origin"].as_str().unwrap(), true).unwrap();
        let discovery = auth.discover(false).await.unwrap();
        assert_eq!(discovery.mode, "oidc");
        assert_eq!(discovery.providers[0].name, "Company sign-in");
        let cancelled = auth.start("company").await.unwrap();
        cancelled.cancel();
        assert!(cancelled.wait().await.err().unwrap().contains("cancelled"));
        let denied = auth.start("company").await.unwrap();
        f.command(
            json!({"op":"browser", "url":denied.sign_in_url(), "subject":"alice", "mode":"denied"}),
        );
        assert!(denied.wait().await.is_err());
        let admitted = f.sign_in(&auth, "alice").await;
        auth.validate(&admitted).await.unwrap();
        let route = admitted.route();
        assert_eq!(route.host_id, f.info["host_id"]);
        let client =
            RelayClient::open_oidc(store.clone(), "profile", route.clone(), admitted).unwrap();
        assert_eq!(client.status().unwrap().state, TrustState::Unpaired);
        assert!(client.notification_secrets().is_err());
        assert_eq!(
            f.command(json!({"op":"devices"})).as_array().unwrap().len(),
            0
        );
        f.command(json!({"op":"begin"}));
        let owner = RelayConnection::start_named(client.clone(), true, "OIDC native device".into());
        let mut state = owner.subscribe();
        let pairing = loop {
            let view = state.borrow_and_update().clone();
            if view.phase == RelayPhase::AwaitingAccept {
                break view.pairing.unwrap();
            }
            assert_ne!(view.phase, RelayPhase::Failed);
            state.changed().await.unwrap();
        };
        let pending = f.command(json!({"op":"pending"}));
        assert_eq!(pending["aid"], pairing.aid);
        assert_eq!(pending["ui_id"], client.identity_id().unwrap());
        assert_eq!(pending["phase"], "proved");
        assert_eq!(pairing.pin.len(), 6);
        assert!(pairing.pin.bytes().all(|b| b.is_ascii_digit()));
        assert!(owner.endpoint().is_none());
        assert!(client.notification_secrets().is_err());
        assert_eq!(client.status().unwrap().state, TrustState::Candidate);
        assert_eq!(
            f.command(json!({"op":"devices"})).as_array().unwrap().len(),
            0
        );
        // PairAccept independently recomputes the host transcript PIN and refuses a mismatch.
        f.command(json!({"op":"accept", "aid":pairing.aid, "pin":pairing.pin}));
        ready(&owner).await;
        let endpoint = owner.endpoint().unwrap();
        let http = reqwest::Client::builder().no_proxy().build().unwrap();
        let response = http
            .post(format!("{}/api/ui/capabilities", endpoint.origin))
            .basic_auth(endpoint.username, Some(endpoint.password))
            .json(&json!({"features":["ui.capabilities.v1","ui.notifications.poll.v1"]}))
            .send()
            .await
            .unwrap();
        assert_eq!(response.status().as_u16(), 200);
        assert!(response.json::<Value>().await.unwrap().is_object());
        owner.close().await;
        let config: Config = serde_json::from_value(json!({
            "id":Config::new_id(), "mode":"relay", "origin":route.origin,
            "host_id":route.host_id, "relay_provider":"company", "relay_allow_loopback_http":true,
            "auth":"none", "username":"", "remember":true, "notifications":true
        }))
        .unwrap();
        (client, auth, config)
    });
    let id = client.identity_id().unwrap();
    let trusted = client.status().unwrap().host_fp;
    let secrets = client.notification_secrets().unwrap();
    let private = serde_json::to_string(&secrets).unwrap();
    drop(client);
    let client = RelayClient::restore(
        store.clone(),
        "profile",
        wire::Route::new(&config.origin, &config.host_id, true).unwrap(),
    )
    .unwrap();
    assert_eq!(client.identity_id().unwrap(), id);
    assert_eq!(client.status().unwrap().host_fp, trusted);
    rt.block_on(async {
        let owner = RelayConnection::start(client.clone(), false);
        ready(&owner).await;
        owner.close().await;
    });
    // Same protected serialization consumed by the desktop and headless Android paths.
    let mut delivery = RelayDelivery::default();
    let notifier =
        RelayNotifier::new(config.clone(), serde_json::from_str(&private).unwrap()).unwrap();
    f.command(json!({"op":"mention","count":1}));
    assert!(matches!(
        notifier
            .poll(&mut delivery, |_| Ok(()), |_| Ok(()))
            .unwrap(),
        Poll::More
    ));
    let receipt = delivery.receipt.clone().unwrap();
    f.command(json!({"op":"stop-relay"}));
    f.command(json!({"op":"start-relay"}));
    assert_eq!(
        notifier
            .poll(&mut delivery, |_| Ok(()), |_| Ok(()))
            .err()
            .unwrap(),
        SIGN_IN_REQUIRED
    );
    assert_eq!(delivery.receipt, Some(receipt.clone()));
    let client = rt.block_on(async {
        let expired_connection = RelayConnection::start(client.clone(), false);
        let mut state = expired_connection.subscribe();
        loop {
            let phase = state.borrow_and_update().phase;
            if phase == RelayPhase::SignInRequired {
                break;
            }
            assert!(!matches!(phase, RelayPhase::Failed | RelayPhase::Cancelled));
            state.changed().await.unwrap();
        }
        assert!(expired_connection.endpoint().is_none());
        expired_connection.close().await;
        assert!(
            auth.validate(
                &RelayClient::saved_oidc(
                    store.as_ref(),
                    "profile",
                    &wire::Route::new(&config.origin, &config.host_id, true).unwrap()
                )
                .unwrap()
                .unwrap()
            )
            .await
            .is_err()
        );
        let bob = f.sign_in(&auth, "bob").await;
        assert_ne!(bob.route().host_id, config.host_id);
        let stranger = RelayClient::open_oidc(
            Arc::new(Vault(directory.path().join("other-identity"))),
            "other",
            bob.route(),
            bob.clone(),
        )
        .unwrap();
        assert!(stranger.begin_pair().await.is_err());
        assert_eq!(stranger.status().unwrap().state, TrustState::Unpaired);
        assert!(stranger.notification_secrets().is_err());
        assert!(
            RelayClient::restore_oidc(store.clone(), "profile", bob.route(), Some(bob)).is_err()
        );
        assert_eq!(client.identity_id().unwrap(), id);
        let alice = f.sign_in(&auth, "alice").await;
        drop(client);
        let client =
            RelayClient::restore_oidc(store.clone(), "profile", alice.route(), Some(alice))
                .unwrap();
        assert_eq!(client.identity_id().unwrap(), id);
        assert_eq!(client.status().unwrap().host_fp, trusted);
        let owner = RelayConnection::start(client.clone(), false);
        ready(&owner).await;
        owner.close().await;
        client
    });
    let restored =
        RelayNotifier::new(config.clone(), client.notification_secrets().unwrap()).unwrap();
    restored
        .poll(&mut delivery, |_| Ok(()), |_| Ok(()))
        .unwrap();
    assert!(delivery.receipt.is_none());
    // The JNI worker feeds this exact private capability to poll_saved, without a WebView.
    let private = serde_json::to_string(&client.notification_secrets().unwrap()).unwrap();
    poll_saved(directory.path(), &config, &private, |_| Ok(())).unwrap();
    if let Some(java) = std::env::var_os("OMO_UI_JNI_JAVA") {
        let comment = f.command(json!({"op":"mention","count":1}));
        let mut worker = Command::new(java)
            .arg("-cp")
            .arg(std::env::var_os("OMO_UI_JNI_CLASSES").unwrap())
            .arg("dev.scolastico.omo.notifications.NativeFeed")
            .arg(std::env::var_os("OMO_UI_JNI_LIBRARY").unwrap())
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .stderr(Stdio::inherit())
            .spawn()
            .unwrap();
        {
            let mut input = worker.stdin.take().unwrap();
            writeln!(input, "{}", serde_json::to_string(&config).unwrap()).unwrap();
            writeln!(input, "{}", directory.path().display()).unwrap();
            writeln!(input, "{private}").unwrap();
            writeln!(
                input,
                "/{}?tab=comments&comment={}",
                f.info["ticket"],
                comment[0].as_str().unwrap()
            )
            .unwrap();
        }
        let output = worker.wait_with_output().unwrap();
        assert!(output.status.success());
        assert!(
            String::from_utf8(output.stdout)
                .unwrap()
                .contains("checks passed")
        );
    }
    f.command(json!({"op":"revoke","ui_id":id}));
    assert!(rt.block_on(client.reconnect()).is_err());
    assert_eq!(client.status().unwrap().state, TrustState::Trusted);
}
