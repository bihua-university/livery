//! Isolated Win32 FFI boundary for SCM, Named Pipes, Job Objects, security descriptors, and process memory.
//!
//! Every `unsafe` Win32 call in `livery-service` lives in this module and exposes safe Rust
//! wrappers to the rest of the crate.

// Isolated Win32 FFI boundary; all other modules inherit crate-level `unsafe_code = "deny"`.
#![allow(unsafe_code)]

use std::ffi::c_void;
use std::io;
use std::os::windows::ffi::OsStrExt;
use std::path::Path;
use std::ptr::{null, null_mut};
use std::sync::atomic::{AtomicBool, AtomicUsize, Ordering};
use std::sync::{Arc, Mutex, OnceLock};
use std::thread;
use std::time::{Duration, Instant};

use windows_sys::Win32::Foundation::{
    CloseHandle, ERROR_BROKEN_PIPE, ERROR_CALL_NOT_IMPLEMENTED, ERROR_IO_PENDING, ERROR_NO_DATA,
    ERROR_PIPE_CONNECTED, ERROR_SERVICE_ALREADY_RUNNING, ERROR_SERVICE_DOES_NOT_EXIST,
    ERROR_SERVICE_NOT_ACTIVE, GetLastError, HANDLE, INVALID_HANDLE_VALUE, LocalFree, NO_ERROR,
    WAIT_OBJECT_0,
};
use windows_sys::Win32::Security::Authorization::{
    ConvertStringSecurityDescriptorToSecurityDescriptorW, SDDL_REVISION_1, SE_FILE_OBJECT,
    SetNamedSecurityInfoW,
};
use windows_sys::Win32::Security::{
    DACL_SECURITY_INFORMATION, GetSecurityDescriptorDacl, PROTECTED_DACL_SECURITY_INFORMATION,
    PSECURITY_DESCRIPTOR, SECURITY_ATTRIBUTES,
};
use windows_sys::Win32::Storage::FileSystem::{
    FILE_FLAG_FIRST_PIPE_INSTANCE, FILE_FLAG_OVERLAPPED, MOVEFILE_DELAY_UNTIL_REBOOT, MoveFileExW,
    PIPE_ACCESS_DUPLEX, ReadFile, WriteFile,
};
use windows_sys::Win32::System::IO::{CancelIoEx, GetOverlappedResult, OVERLAPPED};
use windows_sys::Win32::System::JobObjects::{
    AssignProcessToJobObject, CreateJobObjectW, JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE,
    JOBOBJECT_EXTENDED_LIMIT_INFORMATION, JobObjectExtendedLimitInformation,
    SetInformationJobObject, TerminateJobObject,
};
use windows_sys::Win32::System::Pipes::{
    ConnectNamedPipe, CreateNamedPipeW, PIPE_READMODE_BYTE, PIPE_REJECT_REMOTE_CLIENTS,
    PIPE_TYPE_BYTE, PIPE_UNLIMITED_INSTANCES, PIPE_WAIT,
};
use windows_sys::Win32::System::ProcessStatus::{
    K32GetProcessMemoryInfo, PROCESS_MEMORY_COUNTERS_EX2,
};
use windows_sys::Win32::System::Services::{
    ChangeServiceConfig2W, ChangeServiceConfigW, CloseServiceHandle, ControlService,
    CreateServiceW, DeleteService, QueryServiceStatus, RegisterServiceCtrlHandlerExW, SC_HANDLE,
    SC_MANAGER_ALL_ACCESS, SERVICE_ALL_ACCESS, SERVICE_AUTO_START, SERVICE_CONFIG_DESCRIPTION,
    SERVICE_CONTROL_INTERROGATE, SERVICE_CONTROL_SHUTDOWN, SERVICE_CONTROL_STOP,
    SERVICE_DESCRIPTIONW, SERVICE_ERROR_NORMAL, SERVICE_NO_CHANGE, SERVICE_RUNNING,
    SERVICE_START_PENDING, SERVICE_STATUS, SERVICE_STATUS_HANDLE, SERVICE_STOP_PENDING,
    SERVICE_STOPPED, SERVICE_TABLE_ENTRYW, SERVICE_WIN32_OWN_PROCESS, StartServiceCtrlDispatcherW,
    StartServiceW,
};
use windows_sys::Win32::System::Threading::{
    CreateEventW, INFINITE, OpenProcess, PROCESS_QUERY_LIMITED_INFORMATION, PROCESS_SET_QUOTA,
    PROCESS_TERMINATE, ResetEvent, SetEvent, WaitForMultipleObjects,
};

use crate::protocol::{SERVICE_DESCRIPTION, SERVICE_DISPLAY_NAME, SERVICE_NAME};

pub const CREATE_NO_WINDOW: u32 = 0x0800_0000;
const PIPE_BUFFER_BYTES: u32 = 64 * 1024;
const WAIT_OBJECT_1: u32 = WAIT_OBJECT_0 + 1;

/// Local-only Named Pipe DACL: SYSTEM and Administrators get full access; Authenticated Users
/// get read/write access to talk to the local service. Remote callers are rejected separately
/// via `PIPE_REJECT_REMOTE_CLIENTS`.
const PIPE_SDDL: &str = "D:(A;;GA;;;SY)(A;;GA;;;BA)(A;;GRGW;;;AU)";

/// Admin-protected directory DACL: SYSTEM and Administrators get full control; Authenticated
/// Users can read and execute the binary (for version probes) but cannot modify or replace it.
const PROTECTED_DIR_SDDL: &str = "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;FRFX;;;AU)";

type ServiceEntryFn = fn(EventSignal, fn()) -> Result<(), String>;

static SERVICE_ENTRY: OnceLock<ServiceEntryFn> = OnceLock::new();
static SERVICE_STOP: OnceLock<Mutex<Option<EventSignal>>> = OnceLock::new();
static SERVICE_STATUS_HANDLE_RAW: AtomicUsize = AtomicUsize::new(0);

pub fn to_wide(s: &str) -> Vec<u16> {
    std::ffi::OsStr::new(s)
        .encode_wide()
        .chain(std::iter::once(0))
        .collect()
}

pub fn path_to_wide(p: &Path) -> Vec<u16> {
    p.as_os_str()
        .encode_wide()
        .chain(std::iter::once(0))
        .collect()
}

fn last_os_error(action: &str) -> String {
    format!("{action}: {}", io::Error::last_os_error())
}

struct OwnedHandle(HANDLE);

// SAFETY: Win32 kernel handles (events, pipes, jobs) are safe to transfer across threads.
unsafe impl Send for OwnedHandle {}
// SAFETY: Kernel calls performed through `OwnedHandle` are thread-safe.
unsafe impl Sync for OwnedHandle {}

impl Drop for OwnedHandle {
    fn drop(&mut self) {
        if !self.0.is_null() && self.0 != INVALID_HANDLE_VALUE {
            // SAFETY: `self.0` is owned exclusively and closed once on drop.
            unsafe {
                CloseHandle(self.0);
            }
            self.0 = null_mut();
        }
    }
}

fn create_manual_event() -> Result<OwnedHandle, String> {
    // SAFETY: Unnamed manual-reset event initialized to non-signaled state.
    let h = unsafe { CreateEventW(null(), 1, 0, null()) };
    if h.is_null() {
        return Err(last_os_error("CreateEventW"));
    }
    Ok(OwnedHandle(h))
}

/// Shareable manual-reset Win32 event paired with an atomic flag for lock-free cancellation.
#[derive(Clone)]
pub struct EventSignal {
    inner: Arc<EventSignalInner>,
}

struct EventSignalInner {
    event: OwnedHandle,
    flag: AtomicBool,
}

impl EventSignal {
    pub fn new() -> Result<Self, String> {
        Ok(Self {
            inner: Arc::new(EventSignalInner {
                event: create_manual_event()?,
                flag: AtomicBool::new(false),
            }),
        })
    }

    pub fn signal(&self) {
        self.inner.flag.store(true, Ordering::Release);
        // SAFETY: `self.inner.event.0` is a valid event handle kept alive by `Arc`.
        unsafe {
            let _ = SetEvent(self.inner.event.0);
        }
    }

    pub fn is_signaled(&self) -> bool {
        self.inner.flag.load(Ordering::Acquire)
    }

    fn raw(&self) -> HANDLE {
        self.inner.event.0
    }
}

/// Connected overlapped Named Pipe handle allowing concurrent reads and writes across threads.
#[derive(Clone)]
pub struct PipeHandle {
    handle: Arc<OwnedHandle>,
}

/// Waits for an in-flight overlapped operation on `handle` or cancels it when `cancel` fires.
/// Returns `Ok(None)` when canceled, or `Ok(Some(bytes))` on completion.
///
/// # Safety
/// `handle` must be a valid overlapped Win32 handle, `ov` and its associated buffers must remain
/// alive until this function returns, and `io_ev` must be the manual-reset event set in `ov.hEvent`.
unsafe fn wait_overlapped_cancelable(
    handle: HANDLE,
    ov: &OVERLAPPED,
    io_ev: HANDLE,
    cancel: Option<&EventSignal>,
) -> io::Result<Option<u32>> {
    let mut transferred = 0u32;
    if let Some(cancel) = cancel {
        let handles = [io_ev, cancel.raw()];
        // SAFETY: Both event handles remain valid for the duration of the wait.
        let waited = unsafe { WaitForMultipleObjects(2, handles.as_ptr(), 0, INFINITE) };
        if waited == WAIT_OBJECT_1 {
            // SAFETY: Cancel only this `ov` and wait synchronously so the kernel releases caller buffers.
            unsafe {
                let _ = CancelIoEx(handle, ov);
                let _ = GetOverlappedResult(handle, ov, &mut transferred, 1);
            }
            return Ok(None);
        }
        if waited != WAIT_OBJECT_0 {
            unsafe {
                let _ = CancelIoEx(handle, ov);
                let _ = GetOverlappedResult(handle, ov, &mut transferred, 1);
            }
            return Err(io::Error::last_os_error());
        }
        // SAFETY: `io_ev` signaled completion of `ov`.
        let done = unsafe { GetOverlappedResult(handle, ov, &mut transferred, 0) };
        if done == 0 {
            return Err(io::Error::last_os_error());
        }
        return Ok(Some(transferred));
    }
    // SAFETY: Caller requested an uncanceled synchronous wait for this overlapped operation.
    let done = unsafe { GetOverlappedResult(handle, ov, &mut transferred, 1) };
    if done == 0 {
        return Err(io::Error::last_os_error());
    }
    Ok(Some(transferred))
}

impl PipeHandle {
    pub fn new_event() -> io::Result<PipeEvent> {
        create_manual_event()
            .map(PipeEvent)
            .map_err(io::Error::other)
    }

    /// Reads bytes using overlapped I/O, returning `Ok(0)` on EOF/broken pipe or when `cancel` fires.
    pub fn read_cancelable(
        &self,
        buf: &mut [u8],
        io_ev: &PipeEvent,
        cancel: &EventSignal,
    ) -> io::Result<usize> {
        if cancel.is_signaled() {
            return Ok(0);
        }
        // SAFETY: `io_ev.0.0` is a valid manual-reset event owned by the caller's reader thread.
        unsafe {
            let _ = ResetEvent(io_ev.0.0);
        }
        // SAFETY: All-zero `OVERLAPPED` with `hEvent` set is valid for overlapped pipe reads.
        let mut ov: OVERLAPPED = unsafe { std::mem::zeroed() };
        ov.hEvent = io_ev.0.0;

        let want = u32::try_from(buf.len()).unwrap_or(u32::MAX);
        let mut read = 0u32;
        // SAFETY: `self.handle.0` is an overlapped pipe handle; `buf` and `ov` stay valid until
        // the operation completes or is cancelled and drained via `wait_overlapped_cancelable`.
        let ok = unsafe { ReadFile(self.handle.0, buf.as_mut_ptr(), want, &mut read, &mut ov) };
        if ok != 0 {
            return Ok(read as usize);
        }
        let err = unsafe { GetLastError() };
        match err {
            ERROR_BROKEN_PIPE | ERROR_NO_DATA => return Ok(0),
            ERROR_IO_PENDING => {}
            _ => return Err(io::Error::from_raw_os_error(err as i32)),
        }

        // SAFETY: `self.handle.0`, `buf`, and `ov` remain valid until `wait_overlapped_cancelable` returns.
        match unsafe { wait_overlapped_cancelable(self.handle.0, &ov, io_ev.0.0, Some(cancel)) } {
            Ok(Some(n)) => Ok(n as usize),
            Ok(None) => Ok(0),
            Err(err)
                if matches!(
                    err.raw_os_error().map(|c| c as u32),
                    Some(ERROR_BROKEN_PIPE | ERROR_NO_DATA)
                ) =>
            {
                Ok(0)
            }
            Err(err) => Err(err),
        }
    }

    /// Writes all bytes using overlapped I/O so concurrent reads never block writes,
    /// canceling promptly when `cancel` fires.
    pub fn write_all_cancelable(
        &self,
        mut data: &[u8],
        io_ev: &PipeEvent,
        cancel: Option<&EventSignal>,
    ) -> io::Result<()> {
        while !data.is_empty() {
            if cancel.is_some_and(EventSignal::is_signaled) {
                return Err(io::Error::new(
                    io::ErrorKind::Interrupted,
                    "pipe write canceled",
                ));
            }
            // SAFETY: `io_ev.0.0` is a valid manual-reset event owned by the caller's writer thread.
            unsafe {
                let _ = ResetEvent(io_ev.0.0);
            }
            // SAFETY: All-zero `OVERLAPPED` with `hEvent` set is valid for overlapped pipe writes.
            let mut ov: OVERLAPPED = unsafe { std::mem::zeroed() };
            ov.hEvent = io_ev.0.0;

            let chunk = u32::try_from(data.len()).unwrap_or(u32::MAX);
            let mut written = 0u32;
            // SAFETY: `data` and `ov` stay alive until the overlapped write completes or is canceled.
            let ok =
                unsafe { WriteFile(self.handle.0, data.as_ptr(), chunk, &mut written, &mut ov) };
            if ok == 0 {
                let err = unsafe { GetLastError() };
                if err != ERROR_IO_PENDING {
                    return Err(io::Error::from_raw_os_error(err as i32));
                }
                // SAFETY: `self.handle.0`, `data`, and `ov` remain valid until completion/cancellation.
                match unsafe { wait_overlapped_cancelable(self.handle.0, &ov, io_ev.0.0, cancel) }?
                {
                    Some(n) => written = n,
                    None => {
                        return Err(io::Error::new(
                            io::ErrorKind::Interrupted,
                            "pipe write canceled",
                        ));
                    }
                }
            }
            if written == 0 {
                return Err(io::Error::new(
                    io::ErrorKind::WriteZero,
                    "pipe write returned 0 bytes",
                ));
            }
            data = &data[written as usize..];
        }
        Ok(())
    }

    /// Writes all bytes using overlapped I/O without cancellation (used by tests).
    #[cfg(test)]
    pub fn write_all(&self, data: &[u8], io_ev: &PipeEvent) -> io::Result<()> {
        self.write_all_cancelable(data, io_ev, None)
    }
}

/// Thread-local manual-reset event reused across overlapped reads or writes on a `PipeHandle`.
pub struct PipeEvent(OwnedHandle);

/// Listening overlapped Named Pipe server instance protected by `PIPE_SDDL`.
pub struct PipeServer {
    handle: OwnedHandle,
}

impl PipeServer {
    pub fn create(pipe_name: &str, first: bool) -> Result<Self, String> {
        let sd = SecurityDescriptor::for_pipe()?;
        let sa = sd.security_attributes();
        let wide_name = to_wide(pipe_name);
        let mut open_mode = PIPE_ACCESS_DUPLEX | FILE_FLAG_OVERLAPPED;
        if first {
            open_mode |= FILE_FLAG_FIRST_PIPE_INSTANCE;
        }
        let pipe_mode =
            PIPE_TYPE_BYTE | PIPE_READMODE_BYTE | PIPE_WAIT | PIPE_REJECT_REMOTE_CLIENTS;
        // SAFETY: `wide_name` is NUL-terminated UTF-16 and `sa` stays valid for `CreateNamedPipeW`.
        let h = unsafe {
            CreateNamedPipeW(
                wide_name.as_ptr(),
                open_mode,
                pipe_mode,
                PIPE_UNLIMITED_INSTANCES,
                PIPE_BUFFER_BYTES,
                PIPE_BUFFER_BYTES,
                0,
                &sa,
            )
        };
        if h == INVALID_HANDLE_VALUE || h.is_null() {
            return Err(last_os_error(&format!("create named pipe {pipe_name}")));
        }
        Ok(Self {
            handle: OwnedHandle(h),
        })
    }

    /// Waits for a client connection or returns `Ok(None)` when `stop` is signaled.
    pub fn accept(self, stop: &EventSignal) -> Result<Option<PipeHandle>, String> {
        if stop.is_signaled() {
            return Ok(None);
        }
        let io_ev = create_manual_event()?;
        // SAFETY: All-zero `OVERLAPPED` with `hEvent` set is valid for `ConnectNamedPipe`.
        let mut ov: OVERLAPPED = unsafe { std::mem::zeroed() };
        ov.hEvent = io_ev.0;

        // SAFETY: `self.handle.0` is an overlapped pipe server handle; `ov` stays valid until settled.
        let ok = unsafe { ConnectNamedPipe(self.handle.0, &mut ov) };
        if ok != 0 {
            return Ok(Some(PipeHandle {
                handle: Arc::new(self.handle),
            }));
        }
        let err = unsafe { GetLastError() };
        match err {
            ERROR_PIPE_CONNECTED => {
                return Ok(Some(PipeHandle {
                    handle: Arc::new(self.handle),
                }));
            }
            ERROR_IO_PENDING => {}
            _ => {
                return Err(format!(
                    "ConnectNamedPipe: {}",
                    io::Error::from_raw_os_error(err as i32)
                ));
            }
        }

        // SAFETY: `self.handle.0` and `ov` remain valid until `wait_overlapped_cancelable` returns.
        match unsafe { wait_overlapped_cancelable(self.handle.0, &ov, io_ev.0, Some(stop)) } {
            Ok(Some(_)) => Ok(Some(PipeHandle {
                handle: Arc::new(self.handle),
            })),
            Ok(None) => Ok(None),
            Err(err) => Err(format!("ConnectNamedPipe: {err}")),
        }
    }
}

/// Opens an overlapped client handle to `pipe_name` (used by tests).
#[cfg(test)]
pub fn connect_pipe_client(pipe_name: &str) -> io::Result<PipeHandle> {
    use windows_sys::Win32::Foundation::{GENERIC_READ, GENERIC_WRITE};
    use windows_sys::Win32::Storage::FileSystem::{CreateFileW, OPEN_EXISTING};
    let wide = to_wide(pipe_name);
    // SAFETY: `wide` is NUL-terminated UTF-16 and opens an existing local pipe with overlapped I/O.
    let h = unsafe {
        CreateFileW(
            wide.as_ptr(),
            GENERIC_READ | GENERIC_WRITE,
            0,
            null(),
            OPEN_EXISTING,
            FILE_FLAG_OVERLAPPED,
            null_mut(),
        )
    };
    if h == INVALID_HANDLE_VALUE || h.is_null() {
        return Err(io::Error::last_os_error());
    }
    Ok(PipeHandle {
        handle: Arc::new(OwnedHandle(h)),
    })
}

/// Owned Windows security descriptor allocated by Win32 (`LocalFree` on drop).
pub struct SecurityDescriptor {
    raw: PSECURITY_DESCRIPTOR,
}

impl SecurityDescriptor {
    pub fn from_sddl(sddl: &str) -> Result<Self, String> {
        let wide = to_wide(sddl);
        let mut sd: PSECURITY_DESCRIPTOR = null_mut();
        // SAFETY: `wide` is NUL-terminated UTF-16 and `sd` receives a LocalAlloc pointer on success.
        let ok = unsafe {
            ConvertStringSecurityDescriptorToSecurityDescriptorW(
                wide.as_ptr(),
                SDDL_REVISION_1,
                &mut sd,
                null_mut(),
            )
        };
        if ok == 0 || sd.is_null() {
            return Err(last_os_error(
                "ConvertStringSecurityDescriptorToSecurityDescriptorW",
            ));
        }
        Ok(Self { raw: sd })
    }

    pub fn for_pipe() -> Result<Self, String> {
        Self::from_sddl(PIPE_SDDL)
    }

    pub fn security_attributes(&self) -> SECURITY_ATTRIBUTES {
        SECURITY_ATTRIBUTES {
            nLength: std::mem::size_of::<SECURITY_ATTRIBUTES>() as u32,
            lpSecurityDescriptor: self.raw,
            bInheritHandle: 0,
        }
    }
}

impl Drop for SecurityDescriptor {
    fn drop(&mut self) {
        if !self.raw.is_null() {
            // SAFETY: `self.raw` was allocated by `ConvertStringSecurityDescriptorToSecurityDescriptorW`.
            unsafe {
                LocalFree(self.raw);
            }
            self.raw = null_mut();
        }
    }
}

/// Applies the protected DACL (`SYSTEM`/`Admins` full control, `Authenticated Users` read/exec)
/// to the installed service directory so unprivileged users cannot tamper with the service binary.
pub fn set_protected_dir_acl(path: &Path) -> Result<(), String> {
    let sd = SecurityDescriptor::from_sddl(PROTECTED_DIR_SDDL)?;
    let mut dacl_present = 0;
    let mut dacl_defaulted = 0;
    let mut dacl = null_mut();
    // SAFETY: `sd.raw` is a valid security descriptor owned by `sd` for the duration of this call.
    let ok = unsafe {
        GetSecurityDescriptorDacl(sd.raw, &mut dacl_present, &mut dacl, &mut dacl_defaulted)
    };
    if ok == 0 || dacl_present == 0 || dacl.is_null() {
        return Err(last_os_error("GetSecurityDescriptorDacl"));
    }
    let mut wide = path_to_wide(path);
    // SAFETY: `wide` is a mutable NUL-terminated UTF-16 buffer and `dacl` remains valid while `sd` is alive.
    let status = unsafe {
        SetNamedSecurityInfoW(
            wide.as_mut_ptr(),
            SE_FILE_OBJECT,
            DACL_SECURITY_INFORMATION | PROTECTED_DACL_SECURITY_INFORMATION,
            null_mut(),
            null_mut(),
            dacl,
            null_mut(),
        )
    };
    if status != NO_ERROR {
        return Err(format!(
            "SetNamedSecurityInfoW failed: {}",
            io::Error::from_raw_os_error(status as i32)
        ));
    }
    Ok(())
}

/// Schedules a file for deletion on the next Windows reboot when immediate deletion is blocked
/// (for example when `uninstall` is invoked from the installed service executable itself).
pub fn schedule_delete_on_reboot(path: &Path) {
    let wide = path_to_wide(path);
    // SAFETY: `wide` is NUL-terminated UTF-16 and `null()` destination requests deletion on reboot.
    unsafe {
        let _ = MoveFileExW(wide.as_ptr(), null(), MOVEFILE_DELAY_UNTIL_REBOOT);
    }
}

/// Windows Job Object configured with `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE` so the managed proxy
/// core (and any children it spawns) terminates atomically whenever dropped or terminated.
pub struct ProcessJob {
    handle: OwnedHandle,
}

impl ProcessJob {
    pub fn assign_pid(pid: u32) -> Result<Self, String> {
        // SAFETY: Creating an unnamed Job Object with default security attributes requires no pointers.
        let job = unsafe { CreateJobObjectW(null(), null()) };
        if job.is_null() {
            return Err(last_os_error("CreateJobObjectW"));
        }
        let guard = Self {
            handle: OwnedHandle(job),
        };

        // SAFETY: POD Win32 struct where all-zero is a valid initial state.
        let mut info: JOBOBJECT_EXTENDED_LIMIT_INFORMATION = unsafe { std::mem::zeroed() };
        info.BasicLimitInformation.LimitFlags = JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE;
        // SAFETY: `guard.handle.0` is a valid Job Object and `info` matches `JobObjectExtendedLimitInformation`.
        let set_ok = unsafe {
            SetInformationJobObject(
                guard.handle.0,
                JobObjectExtendedLimitInformation,
                (&raw const info).cast::<c_void>(),
                std::mem::size_of::<JOBOBJECT_EXTENDED_LIMIT_INFORMATION>() as u32,
            )
        };
        if set_ok == 0 {
            return Err(last_os_error("SetInformationJobObject"));
        }

        // SAFETY: Opening `pid` with quota + terminate rights; closed immediately after assignment.
        let proc = unsafe { OpenProcess(PROCESS_SET_QUOTA | PROCESS_TERMINATE, 0, pid) };
        if proc.is_null() {
            return Err(last_os_error("OpenProcess"));
        }
        // SAFETY: Both `guard.handle.0` and `proc` are valid Win32 handles.
        let assigned = unsafe { AssignProcessToJobObject(guard.handle.0, proc) };
        // SAFETY: `proc` is owned locally and no longer needed after assignment.
        unsafe {
            CloseHandle(proc);
        }
        if assigned == 0 {
            return Err(last_os_error("AssignProcessToJobObject"));
        }
        Ok(guard)
    }

    pub fn terminate(&self) {
        if !self.handle.0.is_null() {
            // SAFETY: `self.handle.0` is a live Job Object owned by `self`.
            unsafe {
                let _ = TerminateJobObject(self.handle.0, 1);
            }
        }
    }
}

/// Queries `PrivateWorkingSetSize` for `pid`, returning `0` if unavailable.
pub fn query_process_private_memory(pid: u32) -> u64 {
    if pid == 0 {
        return 0;
    }
    // SAFETY: `OpenProcess` with `PROCESS_QUERY_LIMITED_INFORMATION` is read-only; handle is closed below.
    let proc = unsafe { OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION, 0, pid) };
    if proc.is_null() {
        return 0;
    }
    // SAFETY: `PROCESS_MEMORY_COUNTERS_EX2` is a POD struct with `cb` initialized to its exact byte size.
    let mut counters: PROCESS_MEMORY_COUNTERS_EX2 = unsafe { std::mem::zeroed() };
    counters.cb = std::mem::size_of::<PROCESS_MEMORY_COUNTERS_EX2>() as u32;
    // SAFETY: `proc` is valid and `counters` is sized with `cb = sizeof(PROCESS_MEMORY_COUNTERS_EX2)`.
    let ok = unsafe { K32GetProcessMemoryInfo(proc, (&raw mut counters).cast(), counters.cb) };
    // SAFETY: Closing locally opened handle.
    unsafe {
        CloseHandle(proc);
    }
    if ok == 0 {
        return 0;
    }
    counters.PrivateWorkingSetSize as u64
}

struct ScHandle(SC_HANDLE);

impl ScHandle {
    fn open_scm(access: u32) -> Result<Self, String> {
        // SAFETY: Passing null pointers opens the local active SCM database.
        let h =
            unsafe { windows_sys::Win32::System::Services::OpenSCManagerW(null(), null(), access) };
        if h.is_null() {
            return Err(last_os_error("OpenSCManagerW"));
        }
        Ok(Self(h))
    }

    fn open_service(&self, name: &str, access: u32) -> Result<Option<Self>, String> {
        let wide = to_wide(name);
        // SAFETY: `self.0` is an open SCM handle and `wide` is NUL-terminated UTF-16.
        let h = unsafe {
            windows_sys::Win32::System::Services::OpenServiceW(self.0, wide.as_ptr(), access)
        };
        if h.is_null() {
            // SAFETY: Calling `GetLastError` immediately after a failed Win32 API call.
            let code = unsafe { GetLastError() };
            if code == ERROR_SERVICE_DOES_NOT_EXIST {
                return Ok(None);
            }
            return Err(format!(
                "OpenServiceW: {}",
                io::Error::from_raw_os_error(code as i32)
            ));
        }
        Ok(Some(Self(h)))
    }
}

impl Drop for ScHandle {
    fn drop(&mut self) {
        if !self.0.is_null() {
            // SAFETY: `self.0` is a valid SCM or service handle owned exclusively by `self`.
            unsafe {
                CloseServiceHandle(self.0);
            }
            self.0 = null_mut();
        }
    }
}

fn query_status(svc: &ScHandle) -> Result<SERVICE_STATUS, String> {
    // SAFETY: POD Win32 status struct.
    let mut status: SERVICE_STATUS = unsafe { std::mem::zeroed() };
    // SAFETY: `svc.0` is a valid open service handle.
    let ok = unsafe { QueryServiceStatus(svc.0, &mut status) };
    if ok == 0 {
        return Err(last_os_error("QueryServiceStatus"));
    }
    Ok(status)
}

fn wait_for_service_state(svc: &ScHandle, want: u32, timeout: Duration) -> Result<(), String> {
    let deadline = Instant::now() + timeout;
    loop {
        let status = query_status(svc)?;
        if status.dwCurrentState == want {
            return Ok(());
        }
        if Instant::now() >= deadline {
            return Err(format!(
                "timed out waiting for service state {want} (current: {})",
                status.dwCurrentState
            ));
        }
        thread::sleep(Duration::from_millis(100));
    }
}

fn stop_service_handle(svc: &ScHandle) -> Result<(), String> {
    let status = query_status(svc)?;
    if status.dwCurrentState == SERVICE_STOPPED {
        return Ok(());
    }
    // SAFETY: POD Win32 status struct.
    let mut out_status: SERVICE_STATUS = unsafe { std::mem::zeroed() };
    // SAFETY: `svc.0` is a valid open service handle with stop permissions.
    let ok = unsafe { ControlService(svc.0, SERVICE_CONTROL_STOP, &mut out_status) };
    if ok == 0 {
        // SAFETY: Read error code immediately after `ControlService` failure.
        let code = unsafe { GetLastError() };
        if code == ERROR_SERVICE_NOT_ACTIVE {
            return Ok(());
        }
        return Err(format!(
            "ControlService(STOP): {}",
            io::Error::from_raw_os_error(code as i32)
        ));
    }
    wait_for_service_state(svc, SERVICE_STOPPED, Duration::from_secs(15))
}

/// Stops `LiveryService` if it currently exists and is running.
pub fn stop_existing_service() -> Result<(), String> {
    let scm = ScHandle::open_scm(SC_MANAGER_ALL_ACCESS)?;
    if let Some(svc) = scm.open_service(SERVICE_NAME, SERVICE_ALL_ACCESS)? {
        stop_service_handle(&svc)?;
    }
    Ok(())
}

/// Registers (or updates) `LiveryService` pointing at `installed_exe` with `run` argument,
/// configures auto-start and description, starts the service, and waits until it is running.
pub fn register_and_start_service(installed_exe: &Path) -> Result<(), String> {
    let scm = ScHandle::open_scm(SC_MANAGER_ALL_ACCESS)?;
    let bin_cmd = format!("\"{}\" run", installed_exe.display());
    let wide_name = to_wide(SERVICE_NAME);
    let wide_display = to_wide(SERVICE_DISPLAY_NAME);
    let wide_bin = to_wide(&bin_cmd);

    let svc = match scm.open_service(SERVICE_NAME, SERVICE_ALL_ACCESS)? {
        Some(existing) => {
            // SAFETY: `existing.0` is an open service handle and all UTF-16 pointers remain live.
            let ok = unsafe {
                ChangeServiceConfigW(
                    existing.0,
                    SERVICE_WIN32_OWN_PROCESS,
                    SERVICE_AUTO_START,
                    SERVICE_ERROR_NORMAL,
                    wide_bin.as_ptr(),
                    null(),
                    null_mut(),
                    null(),
                    null(),
                    null(),
                    wide_display.as_ptr(),
                )
            };
            if ok == 0 {
                return Err(last_os_error("ChangeServiceConfigW"));
            }
            existing
        }
        None => {
            // SAFETY: `scm.0` is an open SCM handle and all UTF-16 pointers remain live for the call.
            let h = unsafe {
                CreateServiceW(
                    scm.0,
                    wide_name.as_ptr(),
                    wide_display.as_ptr(),
                    SERVICE_ALL_ACCESS,
                    SERVICE_WIN32_OWN_PROCESS,
                    SERVICE_AUTO_START,
                    SERVICE_ERROR_NORMAL,
                    wide_bin.as_ptr(),
                    null(),
                    null_mut(),
                    null(),
                    null(),
                    null(),
                )
            };
            if h.is_null() {
                return Err(last_os_error("CreateServiceW"));
            }
            ScHandle(h)
        }
    };

    let mut wide_desc = to_wide(SERVICE_DESCRIPTION);
    let desc = SERVICE_DESCRIPTIONW {
        lpDescription: wide_desc.as_mut_ptr(),
    };
    // SAFETY: `svc.0` is valid and `desc` + `wide_desc` stay live through the call.
    unsafe {
        let _ = ChangeServiceConfig2W(
            svc.0,
            SERVICE_CONFIG_DESCRIPTION,
            (&raw const desc).cast::<c_void>(),
        );
    }

    start_service_handle(&svc)
}

fn start_service_handle(svc: &ScHandle) -> Result<(), String> {
    // SAFETY: Starting service with no extra arguments.
    let ok = unsafe { StartServiceW(svc.0, 0, null()) };
    if ok == 0 {
        // SAFETY: Read error immediately after failed `StartServiceW`.
        let code = unsafe { GetLastError() };
        if code != ERROR_SERVICE_ALREADY_RUNNING {
            return Err(format!(
                "StartServiceW: {}",
                io::Error::from_raw_os_error(code as i32)
            ));
        }
    }
    wait_for_service_state(svc, SERVICE_RUNNING, Duration::from_secs(15))
}

/// Starts an already-installed `LiveryService` and waits until running.
pub fn start_existing_service() -> Result<(), String> {
    let scm = ScHandle::open_scm(SC_MANAGER_ALL_ACCESS)?;
    let svc = scm
        .open_service(SERVICE_NAME, SERVICE_ALL_ACCESS)?
        .ok_or_else(|| "LiveryService is not installed".to_string())?;
    // Ensure startup type is restored to auto-start in case the user disabled it in services.msc.
    // SAFETY: Updating start type only with `SERVICE_NO_CHANGE` for all other fields.
    unsafe {
        let _ = ChangeServiceConfigW(
            svc.0,
            SERVICE_NO_CHANGE,
            SERVICE_AUTO_START,
            SERVICE_NO_CHANGE,
            null(),
            null_mut(),
            null_mut(),
            null(),
            null(),
            null(),
            null(),
        );
    }
    start_service_handle(&svc)
}

/// Stops and removes `LiveryService` from SCM (no-op if already absent).
pub fn delete_existing_service() -> Result<(), String> {
    let scm = ScHandle::open_scm(SC_MANAGER_ALL_ACCESS)?;
    let Some(svc) = scm.open_service(SERVICE_NAME, SERVICE_ALL_ACCESS)? else {
        return Ok(());
    };
    let _ = stop_service_handle(&svc);
    // SAFETY: `svc.0` is a valid open service handle with `DELETE` access (`SERVICE_ALL_ACCESS`).
    let ok = unsafe { DeleteService(svc.0) };
    if ok == 0 {
        return Err(last_os_error("DeleteService"));
    }
    Ok(())
}

/// Connects this process to the Windows Service Control Manager and runs `entry` with a shutdown
/// signal triggered on `SERVICE_CONTROL_STOP` or `SERVICE_CONTROL_SHUTDOWN`.
pub fn run_service_dispatcher(entry: ServiceEntryFn) -> Result<(), String> {
    let _ = SERVICE_ENTRY.set(entry);
    let mut name = to_wide(SERVICE_NAME);
    let table = [
        SERVICE_TABLE_ENTRYW {
            lpServiceName: name.as_mut_ptr(),
            lpServiceProc: Some(service_main),
        },
        SERVICE_TABLE_ENTRYW {
            lpServiceName: null_mut(),
            lpServiceProc: None,
        },
    ];
    // SAFETY: `table` is NULL-terminated and `name` stays alive until `StartServiceCtrlDispatcherW` returns.
    let ok = unsafe { StartServiceCtrlDispatcherW(table.as_ptr()) };
    if ok == 0 {
        return Err(last_os_error("StartServiceCtrlDispatcherW"));
    }
    Ok(())
}

fn report_service_status(
    handle: SERVICE_STATUS_HANDLE,
    state: u32,
    exit_code: u32,
    wait_hint: u32,
) {
    if handle.is_null() {
        return;
    }
    let controls_accepted = if state == SERVICE_RUNNING {
        windows_sys::Win32::System::Services::SERVICE_ACCEPT_STOP
            | windows_sys::Win32::System::Services::SERVICE_ACCEPT_SHUTDOWN
    } else {
        0
    };
    let status = SERVICE_STATUS {
        dwServiceType: SERVICE_WIN32_OWN_PROCESS,
        dwCurrentState: state,
        dwControlsAccepted: controls_accepted,
        dwWin32ExitCode: exit_code,
        dwServiceSpecificExitCode: 0,
        dwCheckPoint: 0,
        dwWaitHint: wait_hint,
    };
    // SAFETY: `handle` is the status handle returned by `RegisterServiceCtrlHandlerExW`.
    unsafe {
        let _ = windows_sys::Win32::System::Services::SetServiceStatus(handle, &status);
    }
}

unsafe extern "system" fn service_ctrl_handler(
    control: u32,
    _event_type: u32,
    _event_data: *mut c_void,
    _context: *mut c_void,
) -> u32 {
    match control {
        SERVICE_CONTROL_STOP | SERVICE_CONTROL_SHUTDOWN => {
            let raw = SERVICE_STATUS_HANDLE_RAW.load(Ordering::Acquire);
            if raw != 0 {
                report_service_status(raw as SERVICE_STATUS_HANDLE, SERVICE_STOP_PENDING, 0, 5000);
            }
            if let Some(lock) = SERVICE_STOP.get()
                && let Ok(guard) = lock.lock()
                && let Some(stop) = guard.as_ref()
            {
                stop.signal();
            }
            NO_ERROR
        }
        SERVICE_CONTROL_INTERROGATE => NO_ERROR,
        _ => ERROR_CALL_NOT_IMPLEMENTED,
    }
}

fn mark_service_running() {
    let raw = SERVICE_STATUS_HANDLE_RAW.load(Ordering::Acquire);
    if raw != 0 {
        report_service_status(raw as SERVICE_STATUS_HANDLE, SERVICE_RUNNING, 0, 0);
    }
}

unsafe extern "system" fn service_main(_argc: u32, _argv: *mut *mut u16) {
    let name = to_wide(SERVICE_NAME);
    // SAFETY: `name` is NUL-terminated UTF-16 and `service_ctrl_handler` matches `LPHANDLER_FUNCTION_EX`.
    let handle = unsafe {
        RegisterServiceCtrlHandlerExW(name.as_ptr(), Some(service_ctrl_handler), null_mut())
    };
    if handle.is_null() {
        return;
    }
    SERVICE_STATUS_HANDLE_RAW.store(handle as usize, Ordering::Release);
    report_service_status(handle, SERVICE_START_PENDING, 0, 3000);

    let Ok(stop) = EventSignal::new() else {
        SERVICE_STATUS_HANDLE_RAW.store(0, Ordering::Release);
        report_service_status(handle, SERVICE_STOPPED, 1, 0);
        return;
    };
    let slot = SERVICE_STOP.get_or_init(|| Mutex::new(None));
    if let Ok(mut guard) = slot.lock() {
        *guard = Some(stop.clone());
    }

    let exit_code = match SERVICE_ENTRY.get() {
        Some(entry) => match entry(stop, mark_service_running) {
            Ok(()) => 0,
            Err(_) => 1,
        },
        None => 1,
    };

    if let Ok(mut guard) = slot.lock() {
        *guard = None;
    }
    SERVICE_STATUS_HANDLE_RAW.store(0, Ordering::Release);
    report_service_status(handle, SERVICE_STOPPED, exit_code, 0);
}
