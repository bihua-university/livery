//! Isolated Win32 FFI boundary for SCM, Job Objects, security descriptors, and process memory.
//!
//! Every `unsafe` Win32 call in `livery-service` lives in this module and exposes safe Rust
//! wrappers to the rest of the crate.

// Isolated Win32 FFI boundary; all other modules inherit crate-level `unsafe_code = "deny"`.
#![allow(unsafe_code)]

use std::ffi::c_void;
use std::os::windows::ffi::OsStrExt;
use std::path::Path;
use std::ptr::{null, null_mut};
use std::sync::atomic::{AtomicUsize, Ordering};
use std::sync::{Mutex, OnceLock};
use std::thread;
use std::time::{Duration, Instant};

use tokio::net::windows::named_pipe::{NamedPipeServer, ServerOptions};
use tokio::sync::watch;
use windows_sys::Win32::Foundation::{
    CloseHandle, ERROR_INSUFFICIENT_BUFFER, ERROR_SERVICE_ALREADY_RUNNING,
    ERROR_SERVICE_DOES_NOT_EXIST, ERROR_SERVICE_NOT_ACTIVE, GetLastError, HANDLE, LocalFree,
    NO_ERROR,
};
use windows_sys::Win32::Security::Authorization::{
    ConvertStringSecurityDescriptorToSecurityDescriptorW, SDDL_REVISION_1, SE_FILE_OBJECT,
    SetNamedSecurityInfoW,
};
use windows_sys::Win32::Security::{
    DACL_SECURITY_INFORMATION, GetSecurityDescriptorDacl, PROTECTED_DACL_SECURITY_INFORMATION,
    PSECURITY_DESCRIPTOR, SECURITY_ATTRIBUTES,
};
use windows_sys::Win32::Storage::FileSystem::{MOVEFILE_DELAY_UNTIL_REBOOT, MoveFileExW};
use windows_sys::Win32::System::JobObjects::{
    AssignProcessToJobObject, CreateJobObjectW, JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE,
    JOBOBJECT_EXTENDED_LIMIT_INFORMATION, JobObjectExtendedLimitInformation,
    SetInformationJobObject, TerminateJobObject,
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
    OpenProcess, PROCESS_QUERY_LIMITED_INFORMATION, PROCESS_SET_QUOTA, PROCESS_TERMINATE,
};

use crate::protocol::{SERVICE_DESCRIPTION, SERVICE_DISPLAY_NAME, SERVICE_NAME};

pub const CREATE_NO_WINDOW: u32 = 0x0800_0000;

/// Local-only Named Pipe DACL: SYSTEM and Administrators get full access; Authenticated Users
/// get read/write access to talk to the local service. Remote callers are rejected separately
/// via `PIPE_REJECT_REMOTE_CLIENTS`.
const PIPE_SDDL: &str = "D:(A;;GA;;;SY)(A;;GA;;;BA)(A;;GRGW;;;AU)";

/// Admin-protected directory DACL: SYSTEM and Administrators get full control; Authenticated
/// Users can read and execute the binary (for version probes) but cannot modify or replace it.
const PROTECTED_DIR_SDDL: &str = "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;FRFX;;;AU)";

type ServiceEntryFn = fn(watch::Receiver<bool>);

static SERVICE_ENTRY: OnceLock<ServiceEntryFn> = OnceLock::new();
static SERVICE_STOP_TX: OnceLock<Mutex<Option<watch::Sender<bool>>>> = OnceLock::new();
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
    format!("{action}: {}", std::io::Error::last_os_error())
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

/// Creates a local-only Named Pipe server instance protected by `PIPE_SDDL`.
pub fn create_pipe_instance(pipe_name: &str, first: bool) -> Result<NamedPipeServer, String> {
    let sd = SecurityDescriptor::for_pipe()?;
    let mut sa = sd.security_attributes();
    let mut opts = ServerOptions::new();
    opts.first_pipe_instance(first).reject_remote_clients(true);
    // SAFETY: `sa` points to `sd`'s valid security descriptor for the duration of `create_with_security_attributes_raw`.
    let pipe = unsafe { opts.create_with_security_attributes_raw(pipe_name, (&raw mut sa).cast()) }
        .map_err(|e| format!("create named pipe {pipe_name}: {e}"))?;
    Ok(pipe)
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
            std::io::Error::from_raw_os_error(status as i32)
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
    handle: HANDLE,
}

// SAFETY: A Win32 Job Object handle is process-wide kernel state safe to move across threads.
unsafe impl Send for ProcessJob {}
// SAFETY: Operations on the handle (`TerminateJobObject`) are thread-safe kernel syscalls.
unsafe impl Sync for ProcessJob {}

impl ProcessJob {
    pub fn assign_pid(pid: u32) -> Result<Self, String> {
        // SAFETY: Creating an unnamed Job Object with default security attributes requires no pointers.
        let job = unsafe { CreateJobObjectW(null(), null()) };
        if job.is_null() {
            return Err(last_os_error("CreateJobObjectW"));
        }
        let guard = Self { handle: job };

        let mut info: JOBOBJECT_EXTENDED_LIMIT_INFORMATION = unsafe {
            // SAFETY: POD Win32 struct where all-zero is a valid initial state.
            std::mem::zeroed()
        };
        info.BasicLimitInformation.LimitFlags = JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE;
        // SAFETY: `guard.handle` is a valid Job Object and `info` matches `JobObjectExtendedLimitInformation`.
        let set_ok = unsafe {
            SetInformationJobObject(
                guard.handle,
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
        // SAFETY: Both `guard.handle` and `proc` are valid Win32 handles.
        let assigned = unsafe { AssignProcessToJobObject(guard.handle, proc) };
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
        if !self.handle.is_null() {
            // SAFETY: `self.handle` is a live Job Object owned by `self`.
            unsafe {
                let _ = TerminateJobObject(self.handle, 1);
            }
        }
    }
}

impl Drop for ProcessJob {
    fn drop(&mut self) {
        if !self.handle.is_null() {
            // SAFETY: `self.handle` is owned exclusively by `self` and closed once on drop.
            unsafe {
                CloseHandle(self.handle);
            }
            self.handle = null_mut();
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
                std::io::Error::from_raw_os_error(code as i32)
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
            std::io::Error::from_raw_os_error(code as i32)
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
                std::io::Error::from_raw_os_error(code as i32)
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
/// watch channel triggered on `SERVICE_CONTROL_STOP` or `SERVICE_CONTROL_SHUTDOWN`.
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
            if let Some(lock) = SERVICE_STOP_TX.get()
                && let Ok(guard) = lock.lock()
                && let Some(tx) = guard.as_ref()
            {
                let _ = tx.send(true);
            }
            NO_ERROR
        }
        SERVICE_CONTROL_INTERROGATE => NO_ERROR,
        _ => ERROR_INSUFFICIENT_BUFFER,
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

    let (stop_tx, stop_rx) = watch::channel(false);
    let slot = SERVICE_STOP_TX.get_or_init(|| Mutex::new(None));
    if let Ok(mut guard) = slot.lock() {
        *guard = Some(stop_tx);
    }

    report_service_status(handle, SERVICE_RUNNING, 0, 0);
    if let Some(entry) = SERVICE_ENTRY.get() {
        entry(stop_rx);
    }

    if let Ok(mut guard) = slot.lock() {
        *guard = None;
    }
    SERVICE_STATUS_HANDLE_RAW.store(0, Ordering::Release);
    report_service_status(handle, SERVICE_STOPPED, 0, 0);
}
