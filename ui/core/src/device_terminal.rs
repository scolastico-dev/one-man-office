//! Local shell sessions for the desktop device channel. Bounded queues keep PTY output and
//! input from blocking channel control; revocation joins the process, reader and writer.
use base64::{Engine, engine::general_purpose::STANDARD};
use serde_json::{Value, json};
use std::{
    fs::File,
    sync::{
        Arc,
        atomic::{AtomicBool, Ordering},
    },
    time::Duration,
};
use tokio::sync::{mpsc, watch};
use tokio_util::sync::CancellationToken;

#[cfg(all(unix, not(target_os = "android")))]
#[path = "device_terminal/unix.rs"]
mod platform;
#[cfg(windows)]
#[path = "device_terminal/windows.rs"]
mod platform;

/// How long output still in the PTY is collected after the shell ended by itself. A process that
/// left the shell's tree can hold the PTY open for ever, so the end never waits for end of file.
const DRAIN_GRACE: Duration = Duration::from_secs(2);

pub(crate) struct Request {
    pub cwd: String,
    pub command: Option<String>,
    pub cols: u16,
    pub rows: u16,
}
impl Request {
    pub fn parse(value: &Value) -> crate::Result<Self> {
        let string = |key: &str, limit: usize| -> crate::Result<String> {
            match value.get(key) {
                None => Ok(String::new()),
                Some(Value::String(s)) if s.len() <= limit && !s.contains('\0') => Ok(s.clone()),
                _ => Err(format!("invalid terminal {key}")),
            }
        };
        let size = |key: &str, default: u16| -> crate::Result<u16> {
            match value.get(key) {
                None => Ok(default),
                Some(v) => v
                    .as_u64()
                    .filter(|n| (1..=1000).contains(n))
                    .map(|n| n as u16)
                    .ok_or_else(|| format!("invalid terminal {key}")),
            }
        };
        Ok(Self {
            cwd: string("cwd", 4096)?,
            command: value
                .get("command")
                .map(|_| string("command", 65536))
                .transpose()?,
            cols: size("cols", 120)?,
            rows: size("rows", 30)?,
        })
    }
}
pub(crate) struct Entry {
    pub cancel: CancellationToken,
    pub failed: CancellationToken,
    pub input: Option<mpsc::Sender<Vec<u8>>>,
    pub done: watch::Receiver<bool>,
}
impl Entry {
    pub fn input(&self, value: &Value) {
        let Some(input) = &self.input else {
            return;
        };
        let bytes = value["data"]
            .as_str()
            .filter(|s| s.len() <= 43692)
            .and_then(|s| STANDARD.decode(s).ok())
            .filter(|b| b.len() <= 32768);
        // Never block terminal_close behind input to a shell that is not reading.
        if bytes.is_none_or(|b| input.try_send(b).is_err()) {
            self.failed.cancel();
        }
    }
}
pub(crate) struct Pty {
    reader: Arc<File>,
    writer: Arc<File>,
    process: platform::Process,
    tree: Arc<platform::Tree>,
}

pub(crate) async fn run(
    shared: Arc<super::device::Shared>,
    id: String,
    request: Request,
    input: mpsc::Receiver<Vec<u8>>,
    cancel: CancellationToken,
    out: mpsc::Sender<Value>,
    done: watch::Sender<bool>,
    failed: CancellationToken,
) {
    let result = tokio::task::spawn_blocking(move || platform::spawn(request)).await;
    match result {
        Ok(Ok(pty)) => session(&shared, &id, pty, input, &cancel, &out, failed).await,
        _ => {
            let reason = match result {
                Ok(Err(reason)) => reason,
                _ => "Cannot start the user's shell.".into(),
            };
            let message = json!({"type":"terminal_refused","id":id,"reason":reason.chars().take(200).collect::<String>()});
            tokio::select! { _ = cancel.cancelled() => {}, _ = out.send(message) => {} }
        }
    }
    shared.remove_terminal(&id);
    done.send_replace(true);
}
async fn session(
    shared: &super::device::Shared,
    id: &str,
    pty: Pty,
    mut input: mpsc::Receiver<Vec<u8>>,
    cancel: &CancellationToken,
    out: &mpsc::Sender<Value>,
    failed: CancellationToken,
) {
    let Pty {
        reader,
        writer,
        mut process,
        tree,
    } = pty;
    // The guard kills on every path, including panic or a failed channel write.
    let tree = KillGuard(tree);
    let opened = json!({"type":"terminal_opened","id":id});
    let mut revoked = tokio::select! { biased;
        _ = cancel.cancelled() => true,
        result = out.send(opened) => result.is_err(),
    };
    let (output, mut received) = mpsc::channel::<Vec<u8>>(8);
    // The reader and the writer are never awaited: a process outside the tree can keep the PTY
    // open, so they are told to stop and left to end on their own.
    let stop = Arc::new(AtomicBool::new(false));
    let read_stop = stop.clone();
    // Kept to cancel I/O that is blocked in the PTY when the session ends.
    let (read_reader, write_writer) = (reader.clone(), writer.clone());
    tokio::task::spawn_blocking(move || {
        let mut buffer = [0u8; 32768];
        loop {
            match platform::read(&read_reader, &mut buffer, &read_stop) {
                Ok(0) => break,
                Ok(n) => {
                    if output.blocking_send(buffer[..n].to_vec()).is_err() {
                        break;
                    }
                }
                Err(e) if e.kind() == std::io::ErrorKind::Interrupted => continue,
                Err(_) => break, // Unix PTYs report EIO when the final slave closes.
            }
        }
    });
    let write_cancel = cancel.clone();
    let write_stop = stop.clone();
    tokio::task::spawn_blocking(move || {
        while let Some(bytes) = input.blocking_recv() {
            if write_cancel.is_cancelled() {
                break;
            }
            if platform::write_all(&write_writer, &bytes, &write_stop).is_err() {
                failed.cancel();
                break;
            }
        }
    });
    let mut wait = tokio::task::spawn_blocking(move || process.wait());
    let mut ended = false;
    let mut drained = false;
    let mut grace: Option<std::pin::Pin<Box<tokio::time::Sleep>>> = None;
    let mut exit_code = None;
    if revoked {
        let tree = tree.0.clone();
        let _ = tokio::task::spawn_blocking(move || tree.kill()).await;
        shared.close_terminal_input(id);
    }
    while !ended || !(drained || revoked) {
        tokio::select! {
            _ = cancel.cancelled(), if !revoked => {
                revoked = true;
                let tree = tree.0.clone();
                let _ = tokio::task::spawn_blocking(move || tree.kill()).await;
                shared.close_terminal_input(id);
            }
            result = &mut wait, if !ended => {
                exit_code = result.ok().flatten();
                ended = true;
                grace = Some(Box::pin(tokio::time::sleep(DRAIN_GRACE)));
                shared.close_terminal_input(id); // Releases the input sender, waking its writer.
            }
            _ = async { grace.as_mut().unwrap().await }, if ended && !drained && grace.is_some() => {
                drained = true;
            }
            bytes = received.recv(), if !drained => match bytes {
                None => drained = true,
                Some(bytes) if !revoked => {
                    let message = json!({"type":"terminal_output","id":id,"data":STANDARD.encode(bytes)});
                    tokio::select! { biased;
                        _ = cancel.cancelled() => {},
                        result = out.send(message) => if result.is_err() { cancel.cancel(); },
                    }
                }
                _ => {}
            }
        }
    }
    stop.store(true, Ordering::Relaxed);
    platform::cancel_io(&reader, &writer);
    if !revoked {
        let mut message = json!({"type":"terminal_exit","id":id});
        if let Some(code) = exit_code {
            message["exit_code"] = code.into();
        }
        tokio::select! { _ = cancel.cancelled() => {}, _ = out.send(message) => {} }
    }
}

/// Process-tree termination is shared by natural exit and revocation, never raced with reaping.
#[cfg(not(target_os = "android"))]
pub(crate) type KillOnce = std::sync::Mutex<bool>;

struct KillGuard(Arc<platform::Tree>);
impl Drop for KillGuard {
    fn drop(&mut self) {
        self.0.kill();
    }
}

// Android has no PTY implementation and cannot accept a shell grant, even via a core caller.
#[cfg(target_os = "android")]
mod platform {
    pub struct Tree;
    impl Tree {
        pub fn kill(&self) {}
    }
    pub fn write_all(
        _writer: &std::fs::File,
        _bytes: &[u8],
        _stop: &std::sync::atomic::AtomicBool,
    ) -> std::io::Result<()> {
        Ok(())
    }
    pub fn cancel_io(_reader: &std::fs::File, _writer: &std::fs::File) {}
    pub fn read(
        _reader: &std::fs::File,
        _buffer: &mut [u8],
        _stop: &std::sync::atomic::AtomicBool,
    ) -> std::io::Result<usize> {
        Ok(0)
    }
    pub struct Process;
    impl Process {
        pub fn wait(&mut self) -> Option<i32> {
            None
        }
    }
    pub fn spawn(request: super::Request) -> crate::Result<super::Pty> {
        let _ = (request.cwd, request.command, request.cols, request.rows);
        Err("Terminal access is unavailable on Android.".into())
    }
}
