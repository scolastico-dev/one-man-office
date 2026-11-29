//! Scoped SOCKS routing and local-port exposure. Never dials an app directly.
use crate::{ForwardConnector, Result};
use std::{
    net::{Ipv4Addr, SocketAddr},
    sync::{Arc, Mutex},
};
use tokio::{
    io::{AsyncReadExt, AsyncWriteExt},
    net::{TcpListener, TcpStream},
    sync::oneshot,
    task::{JoinHandle, JoinSet},
};

/// What a listener serves: one registered app over plain TCP, one app's virtual host over
/// SOCKS, or every registered app's virtual host over SOCKS (the id is read from the host).
#[derive(Clone)]
enum Target {
    Local(String),
    Preview(String, String),
    Apps,
}
pub struct ForwardListener {
    address: SocketAddr,
    error: Arc<Mutex<String>>,
    stop: Option<oneshot::Sender<()>>,
    worker: Option<JoinHandle<()>>,
}
impl ForwardListener {
    /// Port zero asks the OS for a private candidate; user input uses `local_port`.
    pub async fn local(connector: ForwardConnector, id: String, port: u16) -> Result<Self> {
        Self::start(connector, port, Target::Local(id)).await
    }
    pub async fn preview(connector: ForwardConnector, id: String, host: String) -> Result<Self> {
        Self::start(connector, 0, Target::Preview(id, host)).await
    }
    /// One private SOCKS listener for every registered app: the connection names the app by
    /// its virtual host (`<name>-<id>.omo` at port 80), and the server checks that host again.
    pub async fn apps(connector: ForwardConnector) -> Result<Self> {
        Self::start(connector, 0, Target::Apps).await
    }
    async fn start(connector: ForwardConnector, port: u16, target: Target) -> Result<Self> {
        let listener = TcpListener::bind((Ipv4Addr::LOCALHOST, port))
            .await
            .map_err(|_| {
                format!("Cannot listen on 127.0.0.1:{port}. Choose an available local port.")
            })?;
        let address = listener
            .local_addr()
            .map_err(|_| "Cannot read the local address.")?;
        let error = Arc::new(Mutex::new(String::new()));
        let errors = error.clone();
        let (stop, mut stopped) = oneshot::channel();
        let worker = tokio::spawn(async move {
            let mut clients = JoinSet::new();
            loop {
                tokio::select! {
                    biased;
                    _ = &mut stopped => break,
                    Some(_) = clients.join_next(), if !clients.is_empty() => {},
                    accepted = listener.accept(), if clients.len() < 128 => {
                        let (tcp, _) = match accepted {
                            Ok(value) => value,
                            Err(_) => { *errors.lock().expect("error lock") = "Local listener failed.".into(); break; }
                        };
                        let (connector, target, errors) = (connector.clone(), target.clone(), errors.clone());
                        clients.spawn(async move {
                            if let Err(e) = serve(tcp, connector, &target, &errors).await {
                                *errors.lock().expect("error lock") = e;
                            }
                        });
                    }
                }
            }
            // Completion means the listening socket AND every in-flight tunnel are gone.
            drop(listener);
            clients.shutdown().await;
        });
        Ok(Self {
            address,
            error,
            stop: Some(stop),
            worker: Some(worker),
        })
    }
    pub fn address(&self) -> SocketAddr {
        self.address
    }
    pub fn error(&self) -> String {
        self.error.lock().expect("error lock").clone()
    }
    pub async fn stop(mut self) -> Result<()> {
        self.stop.take();
        if let Some(worker) = self.worker.take() {
            worker
                .await
                .map_err(|_| "Cannot finish local listener shutdown.")?;
        }
        Ok(())
    }
}
impl Drop for ForwardListener {
    fn drop(&mut self) {
        self.stop.take();
    }
}
async fn serve(
    mut tcp: TcpStream,
    connector: ForwardConnector,
    target: &Target,
    errors: &Mutex<String>,
) -> Result<()> {
    let socks = !matches!(target, Target::Local(_));
    let id = match target {
        Target::Local(id) => id.clone(),
        Target::Preview(id, host) => tokio::time::timeout(
            std::time::Duration::from_secs(20),
            socks_request(&mut tcp, |name| {
                name.eq_ignore_ascii_case(host).then(|| id.clone())
            }),
        )
        .await
        .map_err(|_| "Preview connection setup expired.")??,
        Target::Apps => tokio::time::timeout(
            std::time::Duration::from_secs(20),
            socks_request(&mut tcp, app_id),
        )
        .await
        .map_err(|_| "Preview connection setup expired.")??,
    };
    let mut tunnel = match connector.connect(&id).await {
        Ok(tunnel) => tunnel,
        Err(error) => {
            *errors.lock().expect("error lock") = error.clone();
            if socks {
                let _ = tcp.write_all(&[5, 1, 0, 1, 0, 0, 0, 0, 0, 0]).await;
            } else {
                let body = format!("Cannot connect to the registered app. {error}\n");
                let reply = format!(
                    "HTTP/1.1 502 Bad Gateway\r\nContent-Type: text/plain; charset=utf-8\r\nCache-Control: no-store\r\nConnection: close\r\nContent-Length: {}\r\n\r\n{body}",
                    body.len()
                );
                let _ = tcp.write_all(reply.as_bytes()).await;
            }
            return Err(error);
        }
    };
    if socks {
        tcp.write_all(&[5, 0, 0, 1, 0, 0, 0, 0, 0, 0])
            .await
            .map_err(|_| "Preview client disconnected.")?;
    }
    *errors.lock().expect("error lock") = String::new();
    tokio::io::copy_bidirectional(&mut tcp, &mut tunnel)
        .await
        .map_err(
            |_| "The app connection ended unexpectedly. Check omo and the app, then reconnect.",
        )?;
    Ok(())
}
/// The id of the registered app a virtual host names: `<label>-<32 hex digits>.omo`, the
/// label being what the server derives from an app's name (lowercase letters, digits, `-`).
fn app_id(host: &str) -> Option<String> {
    let rest = host.strip_suffix(".omo")?;
    let (label, id) = rest.split_at(rest.len().checked_sub(32)?);
    let label = label.strip_suffix('-')?;
    (!label.is_empty()
        && label.len() <= 29
        && label
            .bytes()
            .all(|b| b.is_ascii_lowercase() || b.is_ascii_digit() || b == b'-')
        && id
            .bytes()
            .all(|b| b.is_ascii_digit() || (b'a'..=b'f').contains(&b)))
    .then(|| id.to_string())
}
async fn socks_request(
    tcp: &mut TcpStream,
    accept: impl Fn(&str) -> Option<String>,
) -> Result<String> {
    async fn request(
        tcp: &mut TcpStream,
        accept: &impl Fn(&str) -> Option<String>,
    ) -> std::io::Result<Option<String>> {
        let mut greeting = [0; 2];
        tcp.read_exact(&mut greeting).await?;
        if greeting[0] != 5 {
            return Ok(None);
        }
        let mut methods = vec![0; greeting[1] as usize];
        tcp.read_exact(&mut methods).await?;
        if !methods.contains(&0) {
            tcp.write_all(&[5, 255]).await?;
            return Ok(None);
        }
        tcp.write_all(&[5, 0]).await?;
        let mut header = [0; 4];
        tcp.read_exact(&mut header).await?;
        if header != [5, 1, 0, 3] {
            return Ok(None);
        }
        let len = tcp.read_u8().await? as usize;
        let mut name = vec![0; len];
        tcp.read_exact(&mut name).await?;
        let port = tcp.read_u16().await?;
        let name = String::from_utf8_lossy(&name);
        Ok(if port == 80 { accept(&name) } else { None })
    }
    if let Some(id) = request(tcp, &accept).await.unwrap_or(None) {
        return Ok(id);
    }
    let _ = tcp.write_all(&[5, 2, 0, 1, 0, 0, 0, 0, 0, 0]).await;
    Err("Preview requests must use the selected app's virtual HTTP address.".into())
}
