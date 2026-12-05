//! Named Pipe server and session-bound proxy core supervisor.

use std::process::Stdio;
use std::sync::Arc;
use std::sync::atomic::{AtomicU64, Ordering};
use std::time::Duration;

use tokio::io::{AsyncBufReadExt, AsyncWriteExt, BufReader};
use tokio::net::windows::named_pipe::NamedPipeServer;
use tokio::process::Command;
use tokio::sync::{Mutex, mpsc, watch};

use crate::protocol::{
    CoreType, LogStream, PROTOCOL_VERSION, Request, Response, SERVICE_VERSION, ValidatedStart,
    validate_start,
};
use crate::win32::{
    CREATE_NO_WINDOW, ProcessJob, create_pipe_instance, query_process_private_memory,
};

const MAX_REQUEST_BYTES: usize = 64 * 1024;
const LOG_CHANNEL_CAPACITY: usize = 256;

struct ActiveCore {
    session_id: u64,
    core_type: CoreType,
    pid: u32,
    job: Arc<ProcessJob>,
    cancel_tx: watch::Sender<bool>,
}

struct SupervisorState {
    active: Option<ActiveCore>,
    last_error: String,
}

#[derive(Clone)]
pub struct CoreSupervisor {
    state: Arc<Mutex<SupervisorState>>,
    next_session: Arc<AtomicU64>,
}

impl CoreSupervisor {
    pub fn new() -> Self {
        Self {
            state: Arc::new(Mutex::new(SupervisorState {
                active: None,
                last_error: String::new(),
            })),
            next_session: Arc::new(AtomicU64::new(1)),
        }
    }

    pub async fn status_response(&self) -> Response {
        let guard = self.state.lock().await;
        match &guard.active {
            Some(active) => Response::Ok {
                protocol_version: PROTOCOL_VERSION,
                service_version: SERVICE_VERSION.to_string(),
                running: true,
                core_type: Some(active.core_type),
                pid: active.pid,
                memory_bytes: query_process_private_memory(active.pid),
                last_error: String::new(),
            },
            None => Response::Ok {
                protocol_version: PROTOCOL_VERSION,
                service_version: SERVICE_VERSION.to_string(),
                running: false,
                core_type: None,
                pid: 0,
                memory_bytes: 0,
                last_error: guard.last_error.clone(),
            },
        }
    }

    pub async fn stop_active(&self) {
        let prev = {
            let mut guard = self.state.lock().await;
            guard.active.take()
        };
        if let Some(active) = prev {
            let _ = active.cancel_tx.send(true);
            active.job.terminate();
        }
    }

    async fn clear_if_session(&self, session_id: u64, last_error: Option<String>) {
        let mut guard = self.state.lock().await;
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

/// Runs the local Named Pipe accept loop until `shutdown_rx` signals `true`.
pub async fn run_pipe_server(
    pipe_name: &str,
    mut shutdown_rx: watch::Receiver<bool>,
) -> Result<(), String> {
    let supervisor = CoreSupervisor::new();
    let mut server = create_pipe_instance(pipe_name, true)?;

    loop {
        tokio::select! {
            changed = shutdown_rx.changed() => {
                if changed.is_err() || *shutdown_rx.borrow() {
                    break;
                }
            }
            conn = server.connect() => {
                if let Err(err) = conn {
                    // Recreate the listening instance so transient client disconnects never stall accept.
                    server = create_pipe_instance(pipe_name, false)?;
                    let _ = err;
                    continue;
                }
                let connected = server;
                server = create_pipe_instance(pipe_name, false)?;
                let sup = supervisor.clone();
                let stop_rx = shutdown_rx.clone();
                tokio::spawn(async move {
                    handle_client(connected, sup, stop_rx, validate_start).await;
                });
            }
        }
    }

    supervisor.stop_active().await;
    Ok(())
}

type StartValidator = fn(CoreType, &str, &str, &str) -> Result<ValidatedStart, String>;

async fn handle_client(
    pipe: NamedPipeServer,
    supervisor: CoreSupervisor,
    shutdown_rx: watch::Receiver<bool>,
    validator: StartValidator,
) {
    let (read_half, mut write_half) = tokio::io::split(pipe);
    let mut reader = BufReader::new(read_half);

    let Some(first_line) = read_bounded_line(&mut reader).await else {
        return;
    };
    let req: Request = match serde_json::from_str(first_line.trim()) {
        Ok(r) => r,
        Err(err) => {
            let _ = write_response(
                &mut write_half,
                &Response::Error {
                    message: format!("invalid request JSON: {err}"),
                },
            )
            .await;
            return;
        }
    };

    match req {
        Request::Version | Request::Status => {
            let resp = supervisor.status_response().await;
            let _ = write_response(&mut write_half, &resp).await;
        }
        Request::Stop => {
            supervisor.stop_active().await;
            let resp = supervisor.status_response().await;
            let _ = write_response(&mut write_half, &resp).await;
        }
        Request::Start {
            core_type,
            binary_path,
            config_path,
            work_dir,
        } => {
            let validated = match validator(core_type, &binary_path, &config_path, &work_dir) {
                Ok(v) => v,
                Err(message) => {
                    let _ = write_response(&mut write_half, &Response::Error { message }).await;
                    return;
                }
            };
            run_core_session(validated, reader, write_half, supervisor, shutdown_rx).await;
        }
    }
}

async fn run_core_session<R, W>(
    validated: ValidatedStart,
    mut reader: BufReader<R>,
    mut writer: W,
    supervisor: CoreSupervisor,
    mut shutdown_rx: watch::Receiver<bool>,
) where
    R: tokio::io::AsyncRead + Unpin,
    W: tokio::io::AsyncWrite + Unpin,
{
    supervisor.stop_active().await;

    let mut cmd = Command::new(&validated.binary_path);
    cmd.args(&validated.args)
        .creation_flags(CREATE_NO_WINDOW)
        .stdin(Stdio::null())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped())
        .kill_on_drop(true);

    let mut child = match cmd.spawn() {
        Ok(c) => c,
        Err(err) => {
            let msg = format!("failed to spawn core: {err}");
            let _ = write_response(&mut writer, &Response::Error { message: msg }).await;
            return;
        }
    };

    let Some(pid) = child.id() else {
        let _ = child.kill().await;
        let _ = write_response(
            &mut writer,
            &Response::Error {
                message: "core exited before PID assignment".to_string(),
            },
        )
        .await;
        return;
    };

    let job = match ProcessJob::assign_pid(pid) {
        Ok(j) => Arc::new(j),
        Err(err) => {
            let _ = child.kill().await;
            let _ = write_response(
                &mut writer,
                &Response::Error {
                    message: format!("failed to attach process guard: {err}"),
                },
            )
            .await;
            return;
        }
    };

    let session_id = supervisor.next_session.fetch_add(1, Ordering::Relaxed);
    let (cancel_tx, mut cancel_rx) = watch::channel(false);
    {
        let mut guard = supervisor.state.lock().await;
        guard.last_error.clear();
        guard.active = Some(ActiveCore {
            session_id,
            core_type: validated.core_type,
            pid,
            job: Arc::clone(&job),
            cancel_tx,
        });
    }

    if write_response(&mut writer, &Response::Started { pid })
        .await
        .is_err()
    {
        job.terminate();
        let _ = child.wait().await;
        supervisor.clear_if_session(session_id, None).await;
        return;
    }

    let (log_tx, mut log_rx) = mpsc::channel::<(LogStream, String)>(LOG_CHANNEL_CAPACITY);
    if let Some(stdout) = child.stdout.take() {
        spawn_log_pump(stdout, LogStream::Stdout, log_tx.clone());
    }
    if let Some(stderr) = child.stderr.take() {
        spawn_log_pump(stderr, LogStream::Stderr, log_tx.clone());
    }
    drop(log_tx);

    let mut last_err_line = String::new();
    let mut stopped_by_control = false;
    let mut exit_code: Option<i32> = None;

    let mut client_buf = Vec::new();
    loop {
        tokio::select! {
            changed = shutdown_rx.changed() => {
                if changed.is_err() || *shutdown_rx.borrow() {
                    stopped_by_control = true;
                    break;
                }
            }
            changed = cancel_rx.changed() => {
                if changed.is_err() || *cancel_rx.borrow() {
                    stopped_by_control = true;
                    break;
                }
            }
            // Any EOF, broken pipe, or stop command from the Livery client ends the core session.
            client_res = reader.read_until(b'\n', &mut client_buf) => {
                match client_res {
                    Ok(0) | Err(_) => {
                        stopped_by_control = true;
                        break;
                    }
                    Ok(_) => {
                        let line = String::from_utf8_lossy(&client_buf);
                        if matches!(serde_json::from_str::<Request>(line.trim()), Ok(Request::Stop)) {
                            stopped_by_control = true;
                            break;
                        }
                        client_buf.clear();
                    }
                }
            }
            maybe_log = log_rx.recv() => {
                if let Some((stream, line)) = maybe_log {
                    if looks_like_error(&line) {
                        last_err_line.clone_from(&line);
                    }
                    if write_response(&mut writer, &Response::Log { stream, line }).await.is_err() {
                        stopped_by_control = true;
                        break;
                    }
                }
            }
            wait_res = child.wait() => {
                exit_code = wait_res.ok().and_then(|s| s.code());
                break;
            }
        }
    }

    if stopped_by_control {
        job.terminate();
        let _ = tokio::time::timeout(Duration::from_secs(2), child.wait()).await;
    } else {
        // Briefly drain trailing error lines emitted right before core exit.
        let drain_deadline = tokio::time::Instant::now() + Duration::from_millis(200);
        while let Ok(Some((stream, line))) =
            tokio::time::timeout_at(drain_deadline, log_rx.recv()).await
        {
            if looks_like_error(&line) {
                last_err_line.clone_from(&line);
            }
            if write_response(&mut writer, &Response::Log { stream, line })
                .await
                .is_err()
            {
                break;
            }
        }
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

    supervisor
        .clear_if_session(
            session_id,
            if final_err.is_empty() {
                None
            } else {
                Some(final_err.clone())
            },
        )
        .await;

    let _ = write_response(
        &mut writer,
        &Response::Exited {
            code: exit_code,
            stopped: stopped_by_control,
            last_error: final_err,
        },
    )
    .await;
}

fn spawn_log_pump<R>(pipe: R, stream: LogStream, tx: mpsc::Sender<(LogStream, String)>)
where
    R: tokio::io::AsyncRead + Unpin + Send + 'static,
{
    tokio::spawn(async move {
        let mut reader = BufReader::new(pipe);
        let mut line = String::new();
        loop {
            line.clear();
            match reader.read_line(&mut line).await {
                Ok(0) | Err(_) => break,
                Ok(_) => {
                    let trimmed = line.trim_end_matches(['\r', '\n']).to_string();
                    if trimmed.is_empty() {
                        continue;
                    }
                    if tx.send((stream, trimmed)).await.is_err() {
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

async fn read_bounded_line<R: tokio::io::AsyncRead + Unpin>(
    reader: &mut BufReader<R>,
) -> Option<String> {
    let mut buf = Vec::new();
    let mut total = 0usize;
    loop {
        let chunk = reader.fill_buf().await.ok()?;
        if chunk.is_empty() {
            if buf.is_empty() {
                return None;
            }
            return String::from_utf8(buf).ok();
        }
        if let Some(pos) = chunk.iter().position(|&b| b == b'\n') {
            let take = pos + 1;
            if total.saturating_add(take) > MAX_REQUEST_BYTES {
                return None;
            }
            buf.extend_from_slice(&chunk[..take]);
            reader.consume(take);
            return String::from_utf8(buf).ok();
        }
        let len = chunk.len();
        if total.saturating_add(len) > MAX_REQUEST_BYTES {
            return None;
        }
        buf.extend_from_slice(chunk);
        total += len;
        reader.consume(len);
    }
}

async fn write_response<W: tokio::io::AsyncWrite + Unpin>(
    writer: &mut W,
    resp: &Response,
) -> std::io::Result<()> {
    let mut line = serde_json::to_string(resp)
        .map_err(|e| std::io::Error::new(std::io::ErrorKind::InvalidData, e))?;
    line.push('\n');
    writer.write_all(line.as_bytes()).await?;
    writer.flush().await
}

#[cfg(test)]
mod tests {
    use super::*;
    use tokio::net::windows::named_pipe::ClientOptions;

    #[tokio::test(flavor = "current_thread")]
    async fn pipe_version_status_and_session_disconnect_cleanup()
    -> Result<(), Box<dyn std::error::Error>> {
        let pipe_name = format!(r"\\.\pipe\livery-service-test-{}", std::process::id());
        let (stop_tx, stop_rx) = watch::channel(false);

        let pipe_for_server = pipe_name.clone();
        let server_task = tokio::spawn(async move {
            let supervisor = CoreSupervisor::new();
            let mut server = create_pipe_instance(&pipe_for_server, true)?;
            let mut rx = stop_rx;
            loop {
                tokio::select! {
                    _ = rx.changed() => {
                        if *rx.borrow() {
                            break;
                        }
                    }
                    conn = server.connect() => {
                        conn.map_err(|e| e.to_string())?;
                        let connected = server;
                        server = create_pipe_instance(&pipe_for_server, false)?;
                        let sup = supervisor.clone();
                        let srx = rx.clone();
                        tokio::spawn(async move {
                            // Use a test validator permitting cmd.exe /C timeout for spawn+disconnect test.
                            handle_client(connected, sup, srx, |core_type, bin, _cfg, _work| {
                                Ok(ValidatedStart {
                                    core_type,
                                    binary_path: std::path::PathBuf::from(bin),
                                    args: vec!["/C".to_string(), "echo hello-from-core & ping -n 20 127.0.0.1 >nul".to_string()],
                                })
                            })
                            .await;
                        });
                    }
                }
            }
            supervisor.stop_active().await;
            Ok::<(), String>(())
        });

        tokio::time::sleep(Duration::from_millis(50)).await;

        // 1. Version request returns protocol & service versions.
        let mut client = ClientOptions::new().open(&pipe_name)?;
        client
            .write_all(format!("{}\n", serde_json::to_string(&Request::Version)?).as_bytes())
            .await?;
        let mut reader = BufReader::new(client);
        let mut line = String::new();
        reader.read_line(&mut line).await?;
        let resp: Response = serde_json::from_str(line.trim())?;
        assert!(matches!(
            resp,
            Response::Ok {
                protocol_version: PROTOCOL_VERSION,
                running: false,
                ..
            }
        ));

        // 2. Start a core session, observe Started + Log, then drop client to simulate crash.
        let session_pipe = ClientOptions::new().open(&pipe_name)?;
        let (sr, mut sw) = tokio::io::split(session_pipe);
        let start_req = Request::Start {
            core_type: CoreType::Mihomo,
            binary_path: r"C:\Windows\System32\cmd.exe".to_string(),
            config_path: String::new(),
            work_dir: String::new(),
        };
        sw.write_all(format!("{}\n", serde_json::to_string(&start_req)?).as_bytes())
            .await?;

        let mut sreader = BufReader::new(sr);
        line.clear();
        sreader.read_line(&mut line).await?;
        let started: Response = serde_json::from_str(line.trim())?;
        let pid = match started {
            Response::Started { pid } if pid > 0 => pid,
            other => return Err(format!("expected Started with pid, got {other:?}").into()),
        };

        line.clear();
        sreader.read_line(&mut line).await?;
        let log_ev: Response = serde_json::from_str(line.trim())?;
        assert!(matches!(log_ev, Response::Log { .. }));

        // Verify Status reports running + matching PID.
        let mut status_client = ClientOptions::new().open(&pipe_name)?;
        status_client
            .write_all(format!("{}\n", serde_json::to_string(&Request::Status)?).as_bytes())
            .await?;
        let mut status_reader = BufReader::new(status_client);
        line.clear();
        status_reader.read_line(&mut line).await?;
        let st: Response = serde_json::from_str(line.trim())?;
        assert!(matches!(st, Response::Ok { running: true, pid: p, .. } if p == pid));

        // Drop the session pipe -> service must terminate the core automatically.
        drop(sreader);
        drop(sw);

        let mut stopped = false;
        for _ in 0..30 {
            tokio::time::sleep(Duration::from_millis(50)).await;
            let mut c = ClientOptions::new().open(&pipe_name)?;
            c.write_all(format!("{}\n", serde_json::to_string(&Request::Status)?).as_bytes())
                .await?;
            let mut r = BufReader::new(c);
            line.clear();
            r.read_line(&mut line).await?;
            if let Ok(Response::Ok { running: false, .. }) = serde_json::from_str(line.trim()) {
                stopped = true;
                break;
            }
        }
        assert!(
            stopped,
            "expected core to terminate after session pipe drop"
        );

        let _ = stop_tx.send(true);
        let _ = tokio::time::timeout(Duration::from_secs(3), server_task).await;
        Ok(())
    }
}
