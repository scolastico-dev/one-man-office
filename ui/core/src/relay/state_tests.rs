use super::*;

#[derive(Default)]
struct Vault {
    value: Mutex<Option<Vec<u8>>>,
    fail: Mutex<bool>,
}
impl SecretStore for Vault {
    fn load(&self, _: &str) -> Result<Option<Vec<u8>>> {
        Ok(self.value.lock().unwrap().clone())
    }
    fn save(&self, _: &str, v: &[u8]) -> Result<()> {
        if *self.fail.lock().unwrap() {
            return Err("injected store error".into());
        }
        *self.value.lock().unwrap() = Some(v.to_vec());
        Ok(())
    }
}
fn client(v: &Arc<Vault>) -> RelayClient {
    RelayClient::open(
        v.clone(),
        "device",
        Route::new("https://relay.example", "office", false).unwrap(),
        None,
    )
    .unwrap()
}
fn contribution(commit: &Value) -> Value {
    json!({"v":1,"type":"pair.host","aid":commit["aid"],"window":wire::b64(&[2;16]),"pair_epoch":wire::b64(&[3;16]),"pkH":wire::b64(&Identity::generate().unwrap().public_key()),"rh":wire::b64(&[4;32])})
}
#[test]
fn consumed_commit_and_candidate_survive_reconstruction_without_reveal_reuse() {
    let v = Arc::new(Vault::default());
    let c = client(&v);
    let commit = c.inner.prepare_commit().unwrap();
    let loaded = client(&v);
    assert!(loaded.inner.prepare_commit().is_err());
    let (reveal, t) = c.inner.reveal(&contribution(&commit)).unwrap();
    assert_eq!(reveal["aid"], commit["aid"]);
    assert_eq!(t.c, wire::unb64(commit["C"].as_str().unwrap()).unwrap());
    c.inner.save_root(&[9; 32]).unwrap();
    let restored = client(&v);
    assert_eq!(restored.status().unwrap().state, TrustState::Candidate);
    assert!(restored.inner.reveal(&contribution(&commit)).is_err());
    assert!(restored.discard_unproved_attempt().is_err());
    let before = restored.inner.snapshot().unwrap();
    restored.inner.trust().unwrap();
    let trusted = client(&v).inner.snapshot().unwrap();
    let a = before.attempt.unwrap();
    let b = trusted.attempt.unwrap();
    assert_eq!(a.aid, b.aid);
    assert_eq!(a.host.as_ref().unwrap().pk, b.host.as_ref().unwrap().pk);
    assert_eq!(
        a.host.as_ref().unwrap().epoch,
        b.host.as_ref().unwrap().epoch
    );
    assert_eq!(a.host.as_ref().unwrap().root, b.host.as_ref().unwrap().root);
    assert_eq!(client(&v).status().unwrap().state, TrustState::Trusted);
}
#[test]
fn changed_or_malformed_first_contribution_burns_attempt() {
    for invalid in [
        json!({}),
        json!({"v":1,"type":"pair.commit","aid":wire::b64(&[7;16]),"C":wire::b64(&[1;48])}),
    ] {
        let v = Arc::new(Vault::default());
        let c = client(&v);
        c.inner.prepare_commit().unwrap();
        assert!(c.inner.reveal(&invalid).is_err());
        let restored = client(&v);
        assert!(restored.inner.snapshot().unwrap().attempt.unwrap().used);
        assert!(restored.inner.prepare_commit().is_err());
        assert!(restored.inner.reveal(&invalid).is_err());
        assert_eq!(restored.status().unwrap().state, TrustState::Pairing);
    }
}
#[test]
fn any_save_failure_latches_connection_closed_and_preserves_durable_state() {
    for transition in ["commit", "reveal", "root", "trust"] {
        let v = Arc::new(Vault::default());
        let c = client(&v);
        let commit = if transition != "commit" {
            Some(c.inner.prepare_commit().unwrap())
        } else {
            None
        };
        if ["root", "trust"].contains(&transition) {
            c.inner
                .reveal(&contribution(commit.as_ref().unwrap()))
                .unwrap();
        }
        if transition == "trust" {
            c.inner.save_root(&[9; 32]).unwrap();
        }
        let before = v.value.lock().unwrap().clone();
        *v.fail.lock().unwrap() = true;
        let result = match transition {
            "commit" => c.inner.prepare_commit().map(|_| ()),
            "reveal" => c
                .inner
                .reveal(&contribution(commit.as_ref().unwrap()))
                .map(|_| ()),
            "root" => c.inner.save_root(&[9; 32]),
            _ => c.inner.trust(),
        };
        assert!(result.is_err(), "{transition}");
        assert!(c.inner.snapshot().is_err());
        assert_eq!(before, *v.value.lock().unwrap());
    }
}

#[test]
fn trusted_candidate_and_root_survive_maximum_escaped_admission_update() {
    let v = Arc::new(Vault::default());
    let c = client(&v);
    let commit = c.inner.prepare_commit().unwrap();
    c.inner.reveal(&contribution(&commit)).unwrap();
    c.inner.save_root(&[9; 32]).unwrap();
    c.inner.trust().unwrap();
    let before = c.inner.snapshot().unwrap();
    RelayClient::open(
        v.clone(),
        "device",
        before.route.clone(),
        Some("\u{1}".repeat(4096)),
    )
    .unwrap();
    let restored = RelayClient::restore(v.clone(), "device", before.route.clone()).unwrap();
    let after = restored.inner.snapshot().unwrap();
    assert_eq!(before.seed, after.seed);
    let a = before.attempt.as_ref().unwrap();
    let b = after.attempt.as_ref().unwrap();
    assert_eq!(a.aid, b.aid);
    let ah = a.host.as_ref().unwrap();
    let bh = b.host.as_ref().unwrap();
    assert_eq!(ah.pk, bh.pk);
    assert_eq!(ah.epoch, bh.epoch);
    assert_eq!(ah.root, bh.root);
    assert!(bh.trusted);
    let durable = v.value.lock().unwrap().clone();
    assert!(durable.as_ref().unwrap().len() <= MAX_PRIVATE_STATE_BYTES);
    assert!(
        RelayClient::open(
            v.clone(),
            "device",
            before.route,
            Some("\u{1}".repeat(4097))
        )
        .is_err()
    );
    assert_eq!(*v.value.lock().unwrap(), durable);
}

#[test]
fn notification_export_requires_accepted_trust_and_contains_no_pairing_key() {
    let v = Arc::new(Vault::default());
    let c = client(&v);
    assert!(c.notification_secrets().is_err());
    let commit = c.inner.prepare_commit().unwrap();
    c.inner.reveal(&contribution(&commit)).unwrap();
    c.inner.save_root(&[9; 32]).unwrap();
    assert!(c.notification_secrets().is_err());
    c.inner.trust().unwrap();
    let exported = serde_json::to_value(c.notification_secrets().unwrap()).unwrap();
    assert_eq!(exported["context"]["ui_id"], c.identity_id().unwrap());
    assert_eq!(exported["root"], wire::b64(&[9; 32]));
    assert!(exported.get("seed").is_none());
    assert!(exported.get("attempt").is_none());
}
#[test]
fn commit_carries_only_a_clean_device_name() {
    let v = Arc::new(Vault::default());
    let commit = client(&v)
        .inner
        .prepare_commit_named("  Joschuas\u{7} Pixel 9 Pro ")
        .unwrap();
    assert_eq!(commit["name"], "Joschuas Pixel 9 Pro");
    wire::encode_inner(&commit).unwrap();
    let anonymous = client(&Arc::new(Vault::default()))
        .inner
        .prepare_commit_named("  ")
        .unwrap();
    assert!(anonymous.get("name").is_none());
    wire::encode_inner(&anonymous).unwrap();
    let mut bad = anonymous.clone();
    bad["name"] = Value::Null;
    assert!(wire::encode_inner(&bad).is_err());
    bad["name"] = Value::String("x".repeat(129));
    assert!(wire::encode_inner(&bad).is_err());
}

#[test]
fn oidc_reauthentication_preserves_proved_keys_root_epoch_and_notification_receipt() {
    use super::super::auth::OidcAdmission;
    let v = Arc::new(Vault::default());
    let route = Route::new("https://relay.example", "account", false).unwrap();
    let admission = |secret: &str| {
        OidcAdmission::from_result(&route.origin, json!({"credential":secret,"principal":{"provider":"company","issuer":"https://login.example","subject":"alice"},"host_id":"account","expires_at":"2099-01-01T00:00:00Z"})).unwrap()
    };
    let c = RelayClient::open_oidc(v.clone(), "device", route.clone(), admission("old-bearer"))
        .unwrap();
    let commit = c.inner.prepare_commit().unwrap();
    c.inner.reveal(&contribution(&commit)).unwrap();
    c.inner.save_root(&[9; 32]).unwrap();
    c.inner.trust().unwrap();
    let identity = c.identity_id().unwrap();
    let before = serde_json::to_value(c.inner.snapshot().unwrap()).unwrap();
    drop(c);
    let restored =
        RelayClient::restore_oidc(v, "device", route.clone(), Some(admission("new-bearer")))
            .unwrap();
    let after = serde_json::to_value(restored.inner.snapshot().unwrap()).unwrap();
    assert_eq!(identity, restored.identity_id().unwrap());
    assert_eq!(before["attempt"], after["attempt"]);
    assert_eq!(restored.status().unwrap().state, TrustState::Trusted);
    let worker = serde_json::to_value(restored.notification_secrets().unwrap()).unwrap();
    assert_eq!(worker["oidc"]["credential"], "new-bearer");
    assert!(worker.get("seed").is_none());
}

#[tokio::test]
async fn oidc_notification_unauthorized_keeps_receipt_and_uses_bearer_in_headless_capability() {
    use super::super::{
        NotificationSecrets, RelayDelivery, RelayNotifier,
        auth::{OidcAdmission, SIGN_IN_REQUIRED},
    };
    use tokio::io::{AsyncReadExt, AsyncWriteExt};
    let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
    let origin = format!("http://{}", listener.local_addr().unwrap());
    let route = Route::new(&origin, "account", true).unwrap();
    let admission=OidcAdmission::from_result(&origin,json!({"credential":"private-bearer","principal":{"provider":"company","issuer":"https://login.example","subject":"alice"},"host_id":"account","expires_at":"2099-01-01T00:00:00Z"})).unwrap();
    let c = RelayClient::open_oidc(Arc::new(Vault::default()), "device", route, admission).unwrap();
    let commit = c.inner.prepare_commit().unwrap();
    c.inner.reveal(&contribution(&commit)).unwrap();
    c.inner.save_root(&[9; 32]).unwrap();
    c.inner.trust().unwrap();
    // This serialization is exactly the protected Android worker/JNI boundary.
    let bytes = serde_json::to_vec(&c.notification_secrets().unwrap()).unwrap();
    let capability: NotificationSecrets = serde_json::from_slice(&bytes).unwrap();
    let config:crate::Config=serde_json::from_value(json!({"id":crate::Config::new_id(),"mode":"relay","origin":origin,"host_id":"account","relay_provider":"company","relay_allow_loopback_http":true,"auth":"none","username":"","notifications":true,"remember":true})).unwrap();
    let mut task = tokio::task::spawn_blocking(move || {
        let mut missing = serde_json::to_value(&capability).unwrap();
        missing.as_object_mut().unwrap().remove("oidc");
        let missing: NotificationSecrets = serde_json::from_value(missing).unwrap();
        assert_eq!(
            RelayNotifier::new(config.clone(), missing).err().unwrap(),
            SIGN_IN_REQUIRED
        );
        let notifier = RelayNotifier::new(config, capability).unwrap();
        let receipt = json!({"batch":wire::b64(&[1;16]),"through":"18","token":wire::b64(&[2;32])});
        let mut delivery = RelayDelivery::default();
        delivery.receipt = Some(receipt.clone());
        let error = notifier
            .poll(
                &mut delivery,
                |_| panic!("unauthorized reply must not deliver"),
                |_| Ok(()),
            )
            .err()
            .unwrap();
        assert_eq!(error, SIGN_IN_REQUIRED);
        assert_eq!(delivery.receipt, Some(receipt));
        assert!(delivery.received.is_empty());
    });
    let (mut socket, _) = tokio::select! { accepted=listener.accept()=>accepted.unwrap(), done=&mut task=>{done.unwrap();panic!("worker ended before request")} };
    let mut request = Vec::new();
    loop {
        let mut b = [0];
        socket.read_exact(&mut b).await.unwrap();
        request.push(b[0]);
        if request.ends_with(b"\r\n\r\n") {
            break;
        }
    }
    assert!(
        String::from_utf8(request)
            .unwrap()
            .to_lowercase()
            .contains("authorization: bearer private-bearer\r\n")
    );
    socket
        .write_all(b"HTTP/1.1 401 Unauthorized\r\nContent-Length: 2\r\nConnection: close\r\n\r\n{}")
        .await
        .unwrap();
    task.await.unwrap();
    assert_eq!(c.status().unwrap().state, TrustState::Trusted);
}
