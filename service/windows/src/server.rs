//! Named Pipe server and session-bound proxy core supervisor (blocking threads, no async runtime).

use std::collections::VecDeque;
use std::io::{self, BufRead, BufReader, Read};
use std::os::windows::process::CommandExt;
use std::process::{Command, Stdio};
use std::sync::atomic::{AtomicU64, Ordering};
use std::sync::{Arc, Condvar, Mutex};
use std::thread;
use std::time::{Duration, Instant};

use crate::protocol::{
    LogStream, PROTOCOL_VERSION, Request, Response, SERVICE_VERSION, ValidatedStart, validate_start,
};
use crate::win32::{
    CREATE_NO_WINDOW, EventSignal, PipeEvent, PipeHandle, PipeServer, ProcessJob,
    query_process_private_memory,
};

const MAX_REQUEST_BYTES: usize = 64 * 1024;
const LOG_CHANNEL_CAPACITY: usize = 256;
const STOP_WAIT_TIMEOUT: Duration = Duration::from_secs(3);

struct ActiveCore {
    session_id: u64,
    pid: u32,
    job: Arc<ProcessJob>,
    signal: Arc<SessionSignal>,
}

struct SupervisorState {
    active: Option<ActiveCore>,
    last_error: String,
}

#[derive(Clone)]
pub struct CoreSupervisor {
    lifecycle: Arc<Mutex<()>>,
    state: Arc<Mutex<SupervisorState>>,
    next_session: Arc<AtomicU64>,
}

impl CoreSupervisor {
    pub fn new() -> Self {
        Self {
            lifecycle: Arc::new(Mutex::new(())),
            state: Arc::new(Mutex::new(SupervisorState {
                active: None,
                last_error: String::new(),
            })),
            next_session: Arc::new(AtomicU64::new(1)),
        }
    }

    pub fn status_response(&self) -> Response {
        let Ok(guard) = self.state.lock() else {
            return Response::Error {
                message: "supervisor state unavailable".to_string(),
            };
        };
        match &guard.active {
            Some(active) => Response::Ok {
                protocol_version: PROTOCOL_VERSION,
                service_version: SERVICE_VERSION.to_string(),
                running: true,
                pid: active.pid,
                memory_bytes: query_process_private_memory(active.pid),
                last_error: String::new(),
            },
            None => Response::Ok {
                protocol_version: PROTOCOL_VERSION,
                service_version: SERVICE_VERSION.to_string(),
                running: false,
                pid: 0,
                memory_bytes: 0,
                last_error: guard.last_error.clone(),
            },
        }
    }

    pub fn stop_active(&self) {
        let _lifecycle = self.lifecycle.lock();
        self.stop_active_locked();
    }

    fn stop_active_locked(&self) {
        let prev = self
            .state
            .lock()
            .ok()
            .and_then(|mut guard| guard.active.take());
        if let Some(active) = prev {
            active.signal.request_stop();
            active.job.terminate();
            active.signal.wait_exited(STOP_WAIT_TIMEOUT);
        }
    }

    fn clear_if_session(&self, session_id: u64, last_error: Option<String>) {
        if let Ok(mut guard) = self.state.lock() {
            if guard
                .active
                .as_ref()
                .is_some_and(|a| a.session_id == session_id)
            {
                guard.active = None;
            }
            if let Some(err) = last_error {
                guard.last_error = err;
            }
        }
    }
}

struct SessionQueue {
    logs: VecDeque<(LogStream, String)>,
    stop_requested: bool,
    child_exited: bool,
    exit_code: Option<i32>,
}

struct SessionSignal {
    queue: Mutex<SessionQueue>,
    changed: Condvar,
    not_full: Condvar,
    cancel_io: EventSignal,
}

impl SessionSignal {
    fn new(cancel_io: EventSignal) -> Self {
        Self {
            queue: Mutex::new(SessionQueue {
                logs: VecDeque::new(),
                stop_requested: false,
                child_exited: false,
                exit_code: None,
            }),
            changed: Condvar::new(),
            not_full: Condvar::new(),
            cancel_io,
        }
    }

    fn request_stop(&self) {
        if let Ok(mut q) = self.queue.lock() {
            q.stop_requested = true;
            self.changed.notify_all();
            self.not_full.notify_all();
        }
        self.cancel_io.signal();
    }

    fn push_log(&self, stream: LogStream, line: String) -> bool {
        let Ok(mut q) = self.queue.lock() else {
            return false;
        };
        while q.logs.len() >= LOG_CHANNEL_CAPACITY && !q.stop_requested {
            let Ok(next) = self.not_full.wait(q) else {
                return false;
            };
            q = next;
        }
        if q.stop_requested {
            return false;
        }
        q.logs.push_back((stream, line));
        self.changed.notify_one();
        true
    }

    fn mark_exited(&self, code: Option<i32>) {
        if let Ok(mut q) = self.queue.lock() {
            q.child_exited = true;
            q.exit_code = code;
            self.changed.notify_all();
        }
    }

    fn wait_exited(&self, timeout: Duration) {
        let deadline = Instant::now() + timeout;
        let Ok(mut q) = self.queue.lock() else {
            return;
        };
        while !q.child_exited {
            let remaining = deadline.saturating_duration_since(Instant::now());
            if remaining.is_zero() {
                break;
            }
            let Ok((next, _)) = self.changed.wait_timeout(q, remaining) else {
                break;
            };
            q = next;
        }
    }
}

/// Runs the local Named Pipe accept loop until `stop` is signaled.
/// `on_ready` is invoked immediately after the initial listening pipe is created.
pub fn run_pipe_server(
    pipe_name: &str,
    stop: EventSignal,
    on_ready: impl FnOnce(),
) -> Result<(), String> {
    run_pipe_server_with(pipe_name, stop, on_ready, validate_start)
}

fn run_pipe_server_with(
    pipe_name: &str,
    stop: EventSignal,
    on_ready: impl FnOnce(),
    validator: StartValidator,
) -> Result<(), String> {
    let supervisor = CoreSupervisor::new();
    let mut active_sessions = Vec::<Arc<SessionSignal>>::new();
    let mut server = PipeServer::create(pipe_name, true)?;
    on_ready();

    loop {
        let connected = match server.accept(&stop) {
            Ok(Some(c)) => c,
            Ok(None) => break,
            Err(_) => {
                // Recreate the listening instance so transient client disconnects never stall accept.
                server = PipeServer::create(pipe_name, false)?;
                continue;
            }
        };
        server = PipeServer::create(pipe_name, false)?;
        active_sessions.retain(|s| !s.cancel_io.is_signaled());
        let sup = supervisor.clone();
        let stop_clone = stop.clone();
        let cancel_io = match EventSignal::new() {
            Ok(ev) => ev,
            Err(_) => continue,
        };
        let signal = Arc::new(SessionSignal::new(cancel_io));
        active_sessions.push(Arc::clone(&signal));
        let _ = thread::Builder::new().spawn(move || {
            handle_client(connected, sup, stop_clone, signal, validator);
        });
    }

    for s in active_sessions {
        s.request_stop();
    }
    supervisor.stop_active();
    Ok(())
}

type StartValidator = fn(&str, &str, &str) -> Result<ValidatedStart, String>;

fn handle_client(
    pipe: PipeHandle,
    supervisor: CoreSupervisor,
    service_stop: EventSignal,
    signal: Arc<SessionSignal>,
    validator: StartValidator,
) {
    let Ok(read_ev) = PipeHandle::new_event() else {
        signal.cancel_io.signal();
        return;
    };
    let Ok(write_ev) = PipeHandle::new_event() else {
        signal.cancel_io.signal();
        return;
    };
    let mut reader = PipeLineReader::new(pipe.clone(), read_ev, service_stop.clone());

    let Some(first_line) = reader.read_bounded_line(MAX_REQUEST_BYTES) else {
        signal.cancel_io.signal();
        return;
    };
    let req: Request = match serde_json::from_str(first_line.trim()) {
        Ok(r) => r,
        Err(err) => {
            let _ = write_response(
                &pipe,
                &write_ev,
                Some(&service_stop),
                &Response::Error {
                    message: format!("invalid request JSON: {err}"),
                },
            );
            signal.cancel_io.signal();
            return;
        }
    };

    match req {
        Request::Version | Request::Status => {
            let resp = supervisor.status_response();
            let _ = write_response(&pipe, &write_ev, Some(&service_stop), &resp);
            signal.cancel_io.signal();
        }
        Request::Stop => {
            supervisor.stop_active();
            let resp = supervisor.status_response();
            let _ = write_response(&pipe, &write_ev, Some(&service_stop), &resp);
            signal.cancel_io.signal();
        }
        Request::Start {
            binary_path,
            config_path,
            work_dir,
        } => {
            let validated = match validator(&binary_path, &config_path, &work_dir) {
                Ok(v) => v,
                Err(message) => {
                    let _ = write_response(
                        &pipe,
                        &write_ev,
                        Some(&service_stop),
                        &Response::Error { message },
                    );
                    signal.cancel_io.signal();
                    return;
                }
            };
            run_core_session(
                validated,
                reader,
                pipe,
                write_ev,
                supervisor,
                service_stop,
                signal,
            );
        }
    }
}

fn run_core_session(
    validated: ValidatedStart,
    mut reader: PipeLineReader,
    pipe: PipeHandle,
    write_ev: PipeEvent,
    supervisor: CoreSupervisor,
    service_stop: EventSignal,
    signal: Arc<SessionSignal>,
) {
    let (session_id, job) = {
        let Ok(_lifecycle) = supervisor.lifecycle.lock() else {
            signal.cancel_io.signal();
            return;
        };
        if service_stop.is_signaled() || signal.cancel_io.is_signaled() {
            signal.cancel_io.signal();
            return;
        }
        supervisor.stop_active_locked();

        let mut cmd = Command::new(&validated.binary_path);
        cmd.args(&validated.args)
            .creation_flags(CREATE_NO_WINDOW)
            .stdin(Stdio::null())
            .stdout(Stdio::piped())
            .stderr(Stdio::piped());

        let mut child = match cmd.spawn() {
            Ok(c) => c,
            Err(err) => {
                let msg = format!("failed to spawn core: {err}");
                let _ = write_response(
                    &pipe,
                    &write_ev,
                    Some(&service_stop),
                    &Response::Error { message: msg },
                );
                signal.cancel_io.signal();
                return;
            }
        };

        let pid = child.id();
        let job = match ProcessJob::assign_pid(pid) {
            Ok(j) => Arc::new(j),
            Err(err) => {
                let _ = child.kill();
                let _ = child.wait();
                let _ = write_response(
                    &pipe,
                    &write_ev,
                    Some(&service_stop),
                    &Response::Error {
                        message: format!("failed to attach process guard: {err}"),
                    },
                );
                signal.cancel_io.signal();
                return;
            }
        };

        let session_id = supervisor.next_session.fetch_add(1, Ordering::Relaxed);
        if let Ok(mut guard) = supervisor.state.lock() {
            guard.last_error.clear();
            guard.active = Some(ActiveCore {
                session_id,
                pid,
                job: Arc::clone(&job),
                signal: Arc::clone(&signal),
            });
        }

        if let Some(stdout) = child.stdout.take() {
            spawn_log_pump(stdout, LogStream::Stdout, Arc::clone(&signal));
        }
        if let Some(stderr) = child.stderr.take() {
            spawn_log_pump(stderr, LogStream::Stderr, Arc::clone(&signal));
        }

        // Start child exit monitoring before releasing the lifecycle lock so any subsequent
        // stop_active() can wait deterministically for teardown to finish.
        let waiter_signal = Arc::clone(&signal);
        let _ = thread::Builder::new().spawn(move || {
            let code = child.wait().ok().and_then(|s| s.code());
            waiter_signal.mark_exited(code);
        });

        if write_response(
            &pipe,
            &write_ev,
            Some(&service_stop),
            &Response::Started { pid },
        )
        .is_err()
        {
            signal.request_stop();
            job.terminate();
            signal.wait_exited(STOP_WAIT_TIMEOUT);
            supervisor.clear_if_session(session_id, None);
            return;
        }

        (session_id, job)
    };

    // Monitor the client pipe for EOF, broken pipe, or an explicit Stop request.
    reader.cancel = signal.cancel_io.clone();
    let client_signal = Arc::clone(&signal);
    let _ = thread::Builder::new().spawn(move || {
        loop {
            match reader.read_bounded_line(MAX_REQUEST_BYTES) {
                None => {
                    client_signal.request_stop();
                    break;
                }
                Some(line) => {
                    if matches!(
                        serde_json::from_str::<Request>(line.trim()),
                        Ok(Request::Stop)
                    ) {
                        client_signal.request_stop();
                        break;
                    }
                }
            }
        }
    });

    let mut last_err_line = String::new();
    let mut stopped_by_control = false;
    let mut exit_code: Option<i32> = None;

    'session: loop {
        let (batch, stop_now, exited_now) = {
            let Ok(mut q) = signal.queue.lock() else {
                stopped_by_control = true;
                break;
            };
            while q.logs.is_empty() && !q.stop_requested && !q.child_exited {
                let Ok(next) = signal.changed.wait(q) else {
                    stopped_by_control = true;
                    break 'session;
                };
                q = next;
            }
            let batch: Vec<(LogStream, String)> = q.logs.drain(..).collect();
            if !batch.is_empty() {
                signal.not_full.notify_all();
            }
            exit_code = q.exit_code;
            (batch, q.stop_requested, q.child_exited)
        };

        for (stream, line) in batch {
            if looks_like_error(&line) {
                last_err_line.clone_from(&line);
            }
            if write_response(
                &pipe,
                &write_ev,
                Some(&signal.cancel_io),
                &Response::Log { stream, line },
            )
            .is_err()
            {
                stopped_by_control = true;
                break;
            }
        }

        if stop_now || stopped_by_control {
            stopped_by_control = true;
            break;
        }
        if exited_now {
            break;
        }
    }

    if stopped_by_control {
        signal.request_stop();
        job.terminate();
        signal.wait_exited(STOP_WAIT_TIMEOUT);
    } else {
        // Briefly drain trailing error lines emitted right before core exit.
        let deadline = Instant::now() + Duration::from_millis(200);
        loop {
            let remaining = deadline.saturating_duration_since(Instant::now());
            if remaining.is_zero() {
                break;
            }
            let batch: Vec<(LogStream, String)> = {
                let Ok(mut q) = signal.queue.lock() else {
                    break;
                };
                if q.logs.is_empty() {
                    let Ok((next, _)) = signal.changed.wait_timeout(q, remaining) else {
                        break;
                    };
                    q = next;
                }
                let items: Vec<_> = q.logs.drain(..).collect();
                if !items.is_empty() {
                    signal.not_full.notify_all();
                }
                items
            };
            if batch.is_empty() {
                break;
            }
            let mut failed = false;
            for (stream, line) in batch {
                if looks_like_error(&line) {
                    last_err_line.clone_from(&line);
                }
                if write_response(
                    &pipe,
                    &write_ev,
                    Some(&service_stop),
                    &Response::Log { stream, line },
                )
                .is_err()
                {
                    failed = true;
                    break;
                }
            }
            if failed {
                break;
            }
        }
        signal.request_stop();
    }

    let final_err = if stopped_by_control || exit_code == Some(0) {
        String::new()
    } else if !last_err_line.is_empty() {
        last_err_line
    } else {
        match exit_code {
            Some(c) => format!("core exited with code {c}"),
            None => "core exited unexpectedly".to_string(),
        }
    };

    supervisor.clear_if_session(
        session_id,
        if final_err.is_empty() {
            None
        } else {
            Some(final_err.clone())
        },
    );

    let _ = write_response(
        &pipe,
        &write_ev,
        Some(&service_stop),
        &Response::Exited {
            code: exit_code,
            stopped: stopped_by_control,
            last_error: final_err,
        },
    );
}

fn spawn_log_pump<R: Read + Send + 'static>(
    pipe: R,
    stream: LogStream,
    signal: Arc<SessionSignal>,
) {
    let _ = thread::Builder::new().spawn(move || {
        let mut reader = BufReader::new(pipe);
        let mut line = String::new();
        loop {
            line.clear();
            match reader.read_line(&mut line) {
                Ok(0) | Err(_) => break,
                Ok(_) => {
                    let trimmed = line.trim_end_matches(['\r', '\n']).to_string();
                    if trimmed.is_empty() {
                        continue;
                    }
                    if !signal.push_log(stream, trimmed) {
                        break;
                    }
                }
            }
        }
    });
}

fn looks_like_error(line: &str) -> bool {
    let lower = line.to_ascii_lowercase();
    lower.contains("error") || lower.contains("fatal")
}

struct PipeLineReader {
    pipe: PipeHandle,
    ev: PipeEvent,
    cancel: EventSignal,
    buf: Vec<u8>,
    pos: usize,
    end: usize,
}

impl PipeLineReader {
    fn new(pipe: PipeHandle, ev: PipeEvent, cancel: EventSignal) -> Self {
        Self {
            pipe,
            ev,
            cancel,
            buf: vec![0u8; 4096],
            pos: 0,
            end: 0,
        }
    }

    fn read_bounded_line(&mut self, max_bytes: usize) -> Option<String> {
        let mut out = Vec::new();
        loop {
            if self.pos >= self.end {
                let n = self
                    .pipe
                    .read_cancelable(&mut self.buf, &self.ev, &self.cancel)
                    .ok()?;
                if n == 0 {
                    if self.cancel.is_signaled() || out.is_empty() {
                        return None;
                    }
                    return String::from_utf8(out).ok();
                }
                self.pos = 0;
                self.end = n;
            }
            let chunk = &self.buf[self.pos..self.end];
            if let Some(nl) = chunk.iter().position(|&b| b == b'\n') {
                let take = nl + 1;
                if out.len().saturating_add(take) > max_bytes {
                    return None;
                }
                out.extend_from_slice(&chunk[..take]);
                self.pos += take;
                return String::from_utf8(out).ok();
            }
            if out.len().saturating_add(chunk.len()) > max_bytes {
                return None;
            }
            out.extend_from_slice(chunk);
            self.pos = self.end;
        }
    }
}

fn write_response(
    pipe: &PipeHandle,
    ev: &PipeEvent,
    cancel: Option<&EventSignal>,
    resp: &Response,
) -> io::Result<()> {
    let mut line =
        serde_json::to_string(resp).map_err(|e| io::Error::new(io::ErrorKind::InvalidData, e))?;
    line.push('\n');
    pipe.write_all_cancelable(line.as_bytes(), ev, cancel)
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::win32::connect_pipe_client;

    struct TestClient {
        pipe: PipeHandle,
        wev: PipeEvent,
        reader: PipeLineReader,
    }

    impl TestClient {
        fn connect(pipe_name: &str) -> Result<Self, Box<dyn std::error::Error>> {
            let deadline = Instant::now() + Duration::from_secs(2);
            let pipe = loop {
                match connect_pipe_client(pipe_name) {
                    Ok(p) => break p,
                    Err(e) if e.raw_os_error() == Some(231) && Instant::now() < deadline => {
                        thread::sleep(Duration::from_millis(5));
                    }
                    Err(e) => return Err(e.into()),
                }
            };
            Ok(Self {
                reader: PipeLineReader::new(
                    pipe.clone(),
                    PipeHandle::new_event()?,
                    EventSignal::new()?,
                ),
                pipe,
                wev: PipeHandle::new_event()?,
            })
        }

        fn send(&self, req: &Request) -> io::Result<()> {
            write_raw(
                &self.pipe,
                &self.wev,
                &serde_json::to_string(req).map_err(io::Error::other)?,
            )
        }

        fn next(&mut self) -> Result<Response, Box<dyn std::error::Error>> {
            let line = self
                .reader
                .read_bounded_line(MAX_REQUEST_BYTES)
                .ok_or("pipe EOF")?;
            Ok(serde_json::from_str(line.trim())?)
        }

        fn start_cmd(&mut self, script: &str) -> Result<u32, Box<dyn std::error::Error>> {
            self.send(&Request::Start {
                binary_path: r"C:\Windows\System32\cmd.exe".to_string(),
                config_path: script.to_string(),
                work_dir: String::new(),
            })?;
            match self.next()? {
                Response::Started { pid } if pid > 0 => Ok(pid),
                other => Err(format!("expected Started, got {other:?}").into()),
            }
        }
    }

    fn write_raw(pipe: &PipeHandle, ev: &PipeEvent, json: &str) -> io::Result<()> {
        pipe.write_all(format!("{json}\n").as_bytes(), ev)
    }

    fn spawn_test_server(
        pipe_name: &str,
        stop: &EventSignal,
    ) -> thread::JoinHandle<Result<(), String>> {
        let pipe = pipe_name.to_string();
        let stop = stop.clone();
        let ready = Arc::new((Mutex::new(false), Condvar::new()));
        let ready_tx = Arc::clone(&ready);
        let handle = thread::spawn(move || {
            run_pipe_server_with(
                &pipe,
                stop,
                move || {
                    if let Ok(mut guard) = ready_tx.0.lock() {
                        *guard = true;
                        ready_tx.1.notify_all();
                    }
                },
                |bin, script, _| {
                    if bin != r"C:\Windows\System32\cmd.exe" {
                        return Err("rejected by test validator".to_string());
                    }
                    Ok(ValidatedStart {
                        binary_path: std::path::PathBuf::from(bin),
                        args: vec!["/C".to_string(), script.to_string()],
                    })
                },
            )
        });
        if let Ok(mut guard) = ready.0.lock() {
            while !*guard {
                let Ok((next, res)) = ready.1.wait_timeout(guard, Duration::from_secs(2)) else {
                    break;
                };
                guard = next;
                if res.timed_out() {
                    break;
                }
            }
        }
        handle
    }

    fn query_status(pipe_name: &str) -> Result<Response, Box<dyn std::error::Error>> {
        let mut c = TestClient::connect(pipe_name)?;
        c.send(&Request::Status)?;
        c.next()
    }

    #[test]
    fn pipe_protocol_lifecycle_and_concurrency() -> Result<(), Box<dyn std::error::Error>> {
        let pipe_name = format!(r"\\.\pipe\livery-service-test-{}", std::process::id());
        let stop = EventSignal::new()?;
        let server_thread = spawn_test_server(&pipe_name, &stop);
        thread::sleep(Duration::from_millis(50));

        // Version and malformed JSON handling.
        let mut vc = TestClient::connect(&pipe_name)?;
        vc.send(&Request::Version)?;
        assert!(matches!(
            vc.next()?,
            Response::Ok {
                protocol_version: PROTOCOL_VERSION,
                running: false,
                ..
            }
        ));
        let bad = TestClient::connect(&pipe_name)?;
        write_raw(&bad.pipe, &bad.wev, "{not-json")?;
        let mut bad = bad;
        assert!(matches!(bad.next()?, Response::Error { .. }));

        // Start + log + Status + disconnect cleanup.
        let mut sess = TestClient::connect(&pipe_name)?;
        let pid = sess.start_cmd("echo hello-from-core & ping -n 20 127.0.0.1 >nul")?;
        assert!(matches!(sess.next()?, Response::Log { .. }));
        assert!(
            matches!(query_status(&pipe_name)?, Response::Ok { running: true, pid: p, .. } if p == pid)
        );
        drop(sess);
        let mut stopped = false;
        for _ in 0..30 {
            thread::sleep(Duration::from_millis(50));
            if matches!(
                query_status(&pipe_name)?,
                Response::Ok { running: false, .. }
            ) {
                stopped = true;
                break;
            }
        }
        assert!(stopped, "core should terminate after session pipe drop");

        // Log burst (>256 lines) + in-band Stop on the same duplex pipe must not deadlock.
        let mut burst = TestClient::connect(&pipe_name)?;
        let _ = burst
            .start_cmd("(for /L %i in (1,1,320) do @echo burst-%i) & ping -n 20 127.0.0.1 >nul")?;
        for _ in 0..5 {
            assert!(matches!(burst.next()?, Response::Log { .. }));
        }
        burst.send(&Request::Stop)?;
        let mut saw_stopped = false;
        while let Ok(ev) = burst.next() {
            if matches!(ev, Response::Exited { stopped: true, .. }) {
                saw_stopped = true;
                break;
            }
        }
        assert!(saw_stopped, "expected Exited(stopped=true) after Stop");

        // Replacement Start stops the previous session while keeping the new PID active.
        let mut s1 = TestClient::connect(&pipe_name)?;
        let _ = s1.start_cmd("ping -n 20 127.0.0.1 >nul")?;
        let mut s2 = TestClient::connect(&pipe_name)?;
        let pid2 = s2.start_cmd("ping -n 20 127.0.0.1 >nul")?;
        assert!(matches!(s1.next()?, Response::Exited { stopped: true, .. }));
        assert!(
            matches!(query_status(&pipe_name)?, Response::Ok { running: true, pid: p, .. } if p == pid2)
        );

        // Failing child captures exit code and trailing stderr error.
        let mut failing = TestClient::connect(&pipe_name)?;
        let _ = failing.start_cmd("echo FATAL boom 1>&2 & exit /b 7")?;
        let mut saw_err = false;
        while let Ok(ev) = failing.next() {
            if let Response::Exited {
                code,
                stopped,
                last_error,
            } = ev
            {
                assert_eq!(code, Some(7));
                assert!(!stopped);
                assert!(
                    last_error.contains("FATAL boom"),
                    "unexpected last_error: {last_error:?}"
                );
                saw_err = true;
                break;
            }
        }
        assert!(saw_err, "expected Exited(code=7) from failing child");

        // Stop signal wakes ConnectNamedPipe promptly.
        let t0 = Instant::now();
        stop.signal();
        server_thread
            .join()
            .map_err(|_| "server thread panicked")??;
        assert!(
            t0.elapsed() < Duration::from_secs(2),
            "shutdown took {:?}",
            t0.elapsed()
        );
        Ok(())
    }

    #[test]
    fn concurrent_starts_serialize_and_leave_single_active_core()
    -> Result<(), Box<dyn std::error::Error>> {
        let pipe_name = format!(r"\\.\pipe\livery-service-race-{}", std::process::id());
        let stop = EventSignal::new()?;
        let server_thread = spawn_test_server(&pipe_name, &stop);

        let c1 = TestClient::connect(&pipe_name)?;
        let c2 = TestClient::connect(&pipe_name)?;
        let barrier = Arc::new(std::sync::Barrier::new(2));
        let mut handles = Vec::new();
        for mut c in [c1, c2] {
            let b = Arc::clone(&barrier);
            handles.push(thread::spawn(move || -> Result<(TestClient, u32), String> {
                b.wait();
                let pid = c
                    .start_cmd("ping -n 20 127.0.0.1 >nul")
                    .map_err(|e| e.to_string())?;
                Ok((c, pid))
            }));
        }

        let mut results = Vec::new();
        for h in handles {
            results.push(h.join().map_err(|_| "client thread panicked")??);
        }
        let status = query_status(&pipe_name)?;
        let active_pid = match status {
            Response::Ok {
                running: true, pid, ..
            } => pid,
            other => return Err(format!("expected single running core, got {other:?}").into()),
        };
        assert!(
            results.iter().any(|(_, pid)| *pid == active_pid),
            "active PID {active_pid} not among started sessions"
        );

        // The displaced session must receive Exited { stopped: true }.
        let mut displaced_exited = false;
        for (mut client, pid) in results {
            if pid != active_pid {
                let ev = client.next()?;
                assert!(
                    matches!(ev, Response::Exited { stopped: true, .. }),
                    "expected displaced session to exit cleanly, got {ev:?}"
                );
                displaced_exited = true;
            }
        }
        assert!(displaced_exited, "expected one displaced session");

        // Explicit Stop must complete teardown and leave status running=false immediately.
        let mut stopper = TestClient::connect(&pipe_name)?;
        stopper.send(&Request::Stop)?;
        assert!(matches!(
            stopper.next()?,
            Response::Ok { running: false, .. }
        ));

        stop.signal();
        server_thread
            .join()
            .map_err(|_| "server thread panicked")??;
        Ok(())
    }
}
