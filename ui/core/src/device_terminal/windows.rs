//! ConPTY with a suspended root, assigned to a kill-on-close Job before its first instruction.
use super::{KillOnce, Pty, Request};
use crate::Result;
use std::{
    ffi::OsStr,
    fs::File,
    mem::{size_of, zeroed},
    os::windows::{
        ffi::OsStrExt,
        io::{AsRawHandle, FromRawHandle, OwnedHandle},
    },
    ptr::{null, null_mut},
    sync::Arc,
};
use windows_sys::Win32::{
    Foundation::{HANDLE, WAIT_OBJECT_0},
    System::IO::CancelIoEx,
    System::{
        Console::{COORD, ClosePseudoConsole, CreatePseudoConsole, HPCON},
        JobObjects::{
            AssignProcessToJobObject, CreateJobObjectW, JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE,
            JOBOBJECT_EXTENDED_LIMIT_INFORMATION, JobObjectExtendedLimitInformation,
            SetInformationJobObject, TerminateJobObject,
        },
        Pipes::CreatePipe,
        Threading::{
            CREATE_SUSPENDED, CREATE_UNICODE_ENVIRONMENT, CreateProcessW,
            DeleteProcThreadAttributeList, EXTENDED_STARTUPINFO_PRESENT, GetExitCodeProcess,
            INFINITE, InitializeProcThreadAttributeList, PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE,
            PROCESS_INFORMATION, ResumeThread, STARTUPINFOEXW, TerminateProcess,
            UpdateProcThreadAttribute, WaitForSingleObject,
        },
    },
};
fn wide(text: impl AsRef<OsStr>) -> Vec<u16> {
    text.as_ref().encode_wide().chain(Some(0)).collect()
}
fn handle(raw: HANDLE) -> Result<OwnedHandle> {
    if raw.is_null() {
        Err("Cannot create terminal process resources.".into())
    } else {
        Ok(unsafe { OwnedHandle::from_raw_handle(raw) })
    }
}
fn pipe() -> Result<(File, File)> {
    let (mut read, mut write) = (null_mut(), null_mut());
    if unsafe { CreatePipe(&mut read, &mut write, null(), 0) } == 0 {
        return Err("Cannot create terminal pipe.".into());
    }
    Ok((unsafe { File::from_raw_handle(read) }, unsafe {
        File::from_raw_handle(write)
    }))
}
struct Console(HPCON);
unsafe impl Send for Console {}
impl Drop for Console {
    fn drop(&mut self) {
        unsafe {
            ClosePseudoConsole(self.0);
        }
    }
}
/// Reads and writes are synchronous and are ended from outside by `cancel_io`.
pub fn read(
    reader: &File,
    buffer: &mut [u8],
    stop: &std::sync::atomic::AtomicBool,
) -> std::io::Result<usize> {
    use std::io::Read;
    if stop.load(std::sync::atomic::Ordering::Relaxed) {
        return Ok(0);
    }
    (&*reader).read(buffer)
}
pub fn write_all(
    writer: &File,
    bytes: &[u8],
    stop: &std::sync::atomic::AtomicBool,
) -> std::io::Result<()> {
    use std::io::Write;
    if stop.load(std::sync::atomic::Ordering::Relaxed) {
        return Err(std::io::ErrorKind::Interrupted.into());
    }
    (&*writer).write_all(bytes)
}
/// Ends a read or a write another thread is blocked in on these pipes. The session keeps the
/// handles open until it has called this, so a handle number is never reused meanwhile.
pub fn cancel_io(reader: &File, writer: &File) {
    for file in [reader, writer] {
        unsafe {
            CancelIoEx(file.as_raw_handle(), null());
        }
    }
}
pub struct Tree {
    job: OwnedHandle,
    killed: KillOnce,
}
impl Tree {
    pub fn kill(&self) {
        let mut killed = self.killed.lock().unwrap_or_else(|e| e.into_inner());
        if !*killed {
            unsafe {
                TerminateJobObject(self.job.as_raw_handle(), 1);
            }
            *killed = true;
        }
    }
}
impl Drop for Tree {
    fn drop(&mut self) {
        self.kill();
    }
}
pub struct Process {
    process: OwnedHandle,
    console: Option<Console>,
    tree: Arc<Tree>,
}
impl Process {
    pub fn wait(&mut self) -> Option<i32> {
        let mut code = 0;
        let finished = unsafe {
            WaitForSingleObject(self.process.as_raw_handle(), INFINITE) == WAIT_OBJECT_0
                && GetExitCodeProcess(self.process.as_raw_handle(), &mut code) != 0
        };
        self.tree.kill();
        // The output reader is already draining on its own thread when ConPTY closes.
        self.console.take();
        if finished { Some(code as i32) } else { None }
    }
}
struct Attributes {
    storage: Vec<usize>,
    initialized: bool,
}
impl Attributes {
    fn new(console: HPCON) -> Result<Self> {
        let mut bytes = 0;
        unsafe {
            InitializeProcThreadAttributeList(null_mut(), 1, 0, &mut bytes);
        }
        let mut attributes = Self {
            storage: vec![0; bytes.div_ceil(size_of::<usize>())],
            initialized: false,
        };
        if unsafe {
            InitializeProcThreadAttributeList(
                attributes.storage.as_mut_ptr().cast(),
                1,
                0,
                &mut bytes,
            )
        } == 0
        {
            return Err("Cannot initialize terminal startup information.".into());
        }
        attributes.initialized = true;
        if unsafe {
            UpdateProcThreadAttribute(
                attributes.storage.as_mut_ptr().cast(),
                0,
                PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE as usize,
                console as *const _,
                size_of::<HPCON>(),
                null_mut(),
                null(),
            )
        } == 0
        {
            return Err("Cannot attach the terminal console.".into());
        }
        Ok(attributes)
    }
}
impl Drop for Attributes {
    fn drop(&mut self) {
        if self.initialized {
            unsafe {
                DeleteProcThreadAttributeList(self.storage.as_mut_ptr().cast());
            }
        }
    }
}
pub fn spawn(request: Request) -> Result<Pty> {
    let (input_read, writer) = pipe()?;
    let (reader, output_write) = pipe()?;
    let mut console = 0;
    if unsafe {
        CreatePseudoConsole(
            COORD {
                X: request.cols as i16,
                Y: request.rows as i16,
            },
            input_read.as_raw_handle(),
            output_write.as_raw_handle(),
            0,
            &mut console,
        )
    } < 0
    {
        return Err("Cannot create a Windows pseudoconsole.".into());
    }
    let console = Console(console);
    let mut attributes = Attributes::new(console.0)?;
    let job = handle(unsafe { CreateJobObjectW(null(), null()) })?;
    let mut limits: JOBOBJECT_EXTENDED_LIMIT_INFORMATION = unsafe { zeroed() };
    limits.BasicLimitInformation.LimitFlags = JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE;
    if unsafe {
        SetInformationJobObject(
            job.as_raw_handle(),
            JobObjectExtendedLimitInformation,
            (&limits as *const JOBOBJECT_EXTENDED_LIMIT_INFORMATION).cast(),
            size_of::<JOBOBJECT_EXTENDED_LIMIT_INFORMATION>() as u32,
        )
    } == 0
    {
        return Err("Cannot contain the terminal process tree.".into());
    }
    let shell =
        std::env::var_os("COMSPEC").unwrap_or_else(|| "C:\\Windows\\System32\\cmd.exe".into());
    // cmd's /s /c quoting keeps the requested line intact, including quotes and shell operators.
    let mut line = wide(&shell);
    line.pop();
    line.insert(0, b'"' as u16);
    line.push(b'"' as u16);
    let suffix = request
        .command
        .map(|c| format!(" /d /s /c \"{c}\""))
        .unwrap_or_else(|| " /d".into());
    line.extend(suffix.encode_utf16());
    line.push(0);
    let shell = wide(shell);
    let cwd = if request.cwd.is_empty() {
        std::env::var_os("USERPROFILE").map(wide)
    } else {
        Some(wide(&request.cwd))
    };
    let mut environment = Vec::<u16>::new();
    for (key, value) in std::env::vars_os().filter(|(key, _)| {
        !key.to_string_lossy()
            .to_ascii_uppercase()
            .starts_with("OMO_")
    }) {
        environment.extend(key.encode_wide());
        environment.push(b'=' as u16);
        environment.extend(value.encode_wide());
        environment.push(0);
    }
    environment.push(0);
    let mut startup: STARTUPINFOEXW = unsafe { zeroed() };
    startup.StartupInfo.cb = size_of::<STARTUPINFOEXW>() as u32;
    startup.lpAttributeList = attributes.storage.as_mut_ptr().cast();
    let mut info: PROCESS_INFORMATION = unsafe { zeroed() };
    if unsafe {
        CreateProcessW(
            shell.as_ptr(),
            line.as_mut_ptr(),
            null(),
            null(),
            0,
            EXTENDED_STARTUPINFO_PRESENT | CREATE_SUSPENDED | CREATE_UNICODE_ENVIRONMENT,
            environment.as_ptr().cast(),
            cwd.as_ref().map_or(null(), |c| c.as_ptr()),
            &startup.StartupInfo,
            &mut info,
        )
    } == 0
    {
        return Err("Cannot start the user's shell in the requested folder.".into());
    }
    let process = handle(info.hProcess)?;
    let thread = handle(info.hThread)?;
    if unsafe { AssignProcessToJobObject(job.as_raw_handle(), process.as_raw_handle()) } == 0 {
        unsafe {
            TerminateProcess(process.as_raw_handle(), 1);
            WaitForSingleObject(process.as_raw_handle(), INFINITE);
        }
        return Err("Cannot contain the terminal process tree.".into());
    }
    let tree = Arc::new(Tree {
        job,
        killed: KillOnce::new(false),
    });
    if unsafe { ResumeThread(thread.as_raw_handle()) } == u32::MAX {
        tree.kill();
        unsafe {
            WaitForSingleObject(process.as_raw_handle(), INFINITE);
        }
        return Err("Cannot resume the terminal shell.".into());
    }
    drop(input_read);
    drop(output_write);
    Ok(Pty {
        reader: Arc::new(reader),
        writer: Arc::new(writer),
        process: Process {
            process,
            console: Some(console),
            tree: tree.clone(),
        },
        tree,
    })
}
