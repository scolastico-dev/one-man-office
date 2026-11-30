use super::{KillOnce, Pty, Request};
use crate::Result;
use std::{
    ffi::CStr,
    fs::File,
    io,
    os::{
        fd::{AsRawFd, FromRawFd},
        unix::process::CommandExt,
    },
    process::{Child, Command, Stdio},
    ptr,
    sync::{
        Arc,
        atomic::{AtomicBool, Ordering},
    },
};

pub struct Tree {
    pid: i32,
    killed: KillOnce,
}
impl Tree {
    pub fn kill(&self) {
        let mut killed = self.killed.lock().unwrap_or_else(|e| e.into_inner());
        if *killed {
            return;
        }
        *killed = true;
        unsafe {
            libc::kill(self.pid, libc::SIGSTOP);
            libc::kill(-self.pid, libc::SIGSTOP);
        }
        // Like the core web terminal: snapshot descendants, freeze then kill deepest first.
        // Deliberately detached/reparented processes are outside this force-stop boundary.
        let mut children = std::collections::HashMap::<i32, Vec<i32>>::new();
        if let Ok(output) = Command::new("/bin/ps")
            .args(["-A", "-o", "pid=", "-o", "ppid="])
            .output()
        {
            for line in String::from_utf8_lossy(&output.stdout).lines() {
                let mut fields = line.split_whitespace();
                if let (Some(pid), Some(parent)) = (fields.next(), fields.next()) {
                    if let (Ok(pid), Ok(parent)) = (pid.parse(), parent.parse()) {
                        children.entry(parent).or_default().push(pid);
                    }
                }
            }
        }
        fn visit(pid: i32, children: &std::collections::HashMap<i32, Vec<i32>>, signal: i32) {
            if signal == libc::SIGSTOP {
                unsafe {
                    libc::kill(pid, signal);
                    libc::kill(-pid, signal);
                }
            }
            if let Some(list) = children.get(&pid) {
                for child in list {
                    visit(*child, children, signal);
                }
            }
            if signal == libc::SIGKILL {
                unsafe {
                    libc::kill(-pid, signal);
                    libc::kill(pid, signal);
                }
            }
        }
        visit(self.pid, &children, libc::SIGSTOP);
        visit(self.pid, &children, libc::SIGKILL);
    }
}
impl Drop for Tree {
    fn drop(&mut self) {
        self.kill();
    }
}
pub struct Process {
    child: Child,
    tree: Arc<Tree>,
}
impl Process {
    pub fn wait(&mut self) -> Option<i32> {
        // Keep the PID reserved until tree termination completes. A reaped PID could be reused.
        let mut info = unsafe { std::mem::zeroed::<libc::siginfo_t>() };
        loop {
            let result = unsafe {
                libc::waitid(
                    libc::P_PID,
                    self.child.id(),
                    &mut info,
                    libc::WEXITED | libc::WNOWAIT,
                )
            };
            if result == 0 || io::Error::last_os_error().kind() != io::ErrorKind::Interrupted {
                break;
            }
        }
        self.tree.kill();
        self.child.wait().ok().and_then(|status| status.code())
    }
}
fn wait_for(file: &File, events: i16, stop: &AtomicBool) -> io::Result<bool> {
    loop {
        if stop.load(Ordering::Relaxed) {
            return Ok(false);
        }
        let mut poll = libc::pollfd {
            fd: file.as_raw_fd(),
            events,
            revents: 0,
        };
        match unsafe { libc::poll(&mut poll, 1, 100) } {
            0 => continue,
            -1 if io::Error::last_os_error().kind() == io::ErrorKind::Interrupted => continue,
            -1 => return Err(io::Error::last_os_error()),
            _ => return Ok(true),
        }
    }
}
/// A read that gives up once `stop` is set: the PTY can stay open for a process outside the tree.
/// The master is non-blocking, so a read that was announced and lost to another reader waits again.
pub fn read(reader: &File, buffer: &mut [u8], stop: &AtomicBool) -> io::Result<usize> {
    use std::io::Read;
    loop {
        if !wait_for(reader, libc::POLLIN, stop)? {
            return Ok(0);
        }
        match (&*reader).read(buffer) {
            Err(e) if e.kind() == io::ErrorKind::WouldBlock => continue,
            result => return result,
        }
    }
}
/// A write that gives up once `stop` is set: a process that never reads the PTY leaves it full.
pub fn write_all(writer: &File, mut bytes: &[u8], stop: &AtomicBool) -> io::Result<()> {
    use std::io::Write;
    while !bytes.is_empty() {
        match (&*writer).write(bytes) {
            Ok(0) => return Err(io::ErrorKind::WriteZero.into()),
            Ok(n) => bytes = &bytes[n..],
            Err(e) if e.kind() == io::ErrorKind::Interrupted => {}
            Err(e) if e.kind() == io::ErrorKind::WouldBlock => {
                if !wait_for(writer, libc::POLLOUT, stop)? {
                    return Err(io::ErrorKind::Interrupted.into());
                }
            }
            Err(e) => return Err(e),
        }
    }
    Ok(())
}
/// Nothing to cancel: every wait above looks at the stop flag.
pub fn cancel_io(_reader: &File, _writer: &File) {}
// The account's login shell wins over a GUI application's inherited SHELL.
fn shell() -> (std::ffi::OsString, std::path::PathBuf) {
    let mut record = unsafe { std::mem::zeroed::<libc::passwd>() };
    let mut found = ptr::null_mut();
    let mut buffer = vec![0u8; 65536];
    let result = unsafe {
        libc::getpwuid_r(
            libc::getuid(),
            &mut record,
            buffer.as_mut_ptr().cast(),
            buffer.len(),
            &mut found,
        )
    };
    if result == 0 && !found.is_null() {
        use std::os::unix::ffi::OsStrExt;
        let path = unsafe { CStr::from_ptr(record.pw_shell) }.to_bytes();
        let home = unsafe { CStr::from_ptr(record.pw_dir) }.to_bytes();
        if !path.is_empty() {
            return (
                std::ffi::OsStr::from_bytes(path).to_owned(),
                std::path::PathBuf::from(std::ffi::OsStr::from_bytes(home)),
            );
        }
    }
    (
        std::env::var_os("SHELL")
            .filter(|s| !s.is_empty())
            .unwrap_or_else(|| "/bin/sh".into()),
        std::env::var_os("HOME")
            .map(std::path::PathBuf::from)
            .unwrap_or_else(|| "/".into()),
    )
}
pub fn spawn(request: Request) -> Result<Pty> {
    let (shell, home) = shell();
    let mut command = Command::new(shell);
    if let Some(line) = request.command {
        command.args(["-c", &line]);
    } else {
        command.arg("-i");
    }
    command.current_dir(if request.cwd.is_empty() {
        home
    } else {
        request.cwd.into()
    });
    command.env("TERM", "xterm-256color");
    // The host's agent identity and the UI's inherited credentials must not become shell identity.
    for (key, _) in std::env::vars_os() {
        if key
            .to_string_lossy()
            .to_ascii_uppercase()
            .starts_with("OMO_")
        {
            command.env_remove(key);
        }
    }
    let mut master = -1;
    let mut slave = -1;
    let size = libc::winsize {
        ws_row: request.rows,
        ws_col: request.cols,
        ws_xpixel: 0,
        ws_ypixel: 0,
    };
    if unsafe { libc::openpty(&mut master, &mut slave, ptr::null_mut(), ptr::null(), &size) } != 0 {
        return Err("Cannot open a PTY on this computer.".into());
    }
    let master = unsafe { File::from_raw_fd(master) };
    let slave = unsafe { File::from_raw_fd(slave) };
    for fd in [master.as_raw_fd(), slave.as_raw_fd()] {
        if unsafe { libc::fcntl(fd, libc::F_SETFD, libc::FD_CLOEXEC) } == -1 {
            return Err("Cannot protect terminal descriptors.".into());
        }
    }
    let clone = |f: &File| {
        f.try_clone()
            .map_err(|_| "Cannot duplicate terminal descriptor.".to_string())
    };
    // One description for the master and its copies: reads and writes never block, they poll.
    let flags = unsafe { libc::fcntl(master.as_raw_fd(), libc::F_GETFL) };
    if flags == -1
        || unsafe { libc::fcntl(master.as_raw_fd(), libc::F_SETFL, flags | libc::O_NONBLOCK) } == -1
    {
        return Err("Cannot configure the terminal descriptor.".into());
    }
    let reader = Arc::new(clone(&master)?);
    command
        .stdin(Stdio::from(clone(&slave)?))
        .stdout(Stdio::from(clone(&slave)?))
        .stderr(Stdio::from(clone(&slave)?));
    unsafe {
        command.pre_exec(|| {
            if libc::setsid() == -1 || libc::ioctl(0, libc::TIOCSCTTY as _, 0) == -1 {
                return Err(io::Error::last_os_error());
            }
            let mut empty = std::mem::zeroed();
            libc::sigemptyset(&mut empty);
            libc::sigprocmask(libc::SIG_SETMASK, &empty, ptr::null_mut());
            for signal in [
                libc::SIGHUP,
                libc::SIGINT,
                libc::SIGQUIT,
                libc::SIGTERM,
                libc::SIGCHLD,
            ] {
                libc::signal(signal, libc::SIG_DFL);
            }
            Ok(())
        });
    }
    let child = command
        .spawn()
        .map_err(|e| format!("Cannot start the user's shell: {}.", e.kind()))?;
    let tree = Arc::new(Tree {
        pid: child.id() as i32,
        killed: KillOnce::new(false),
    });
    Ok(Pty {
        reader,
        writer: Arc::new(master),
        process: Process {
            child,
            tree: tree.clone(),
        },
        tree: tree.clone(),
    })
}
