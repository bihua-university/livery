//! Wire protocol and strict start-request validation shared between Livery and `livery-service`.

use std::path::{Component, Path, PathBuf};

use serde::{Deserialize, Serialize};

pub const PROTOCOL_VERSION: u32 = 1;
pub const SERVICE_VERSION: &str = env!("CARGO_PKG_VERSION");
pub const SERVICE_NAME: &str = "LiveryService";
pub const SERVICE_DISPLAY_NAME: &str = "Livery Core Service";
pub const SERVICE_DESCRIPTION: &str =
    "Manages Livery proxy core with elevated privileges for TUN mode.";
pub const PIPE_NAME: &str = r"\\.\pipe\livery-core-service";

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
pub enum CoreType {
    #[serde(rename = "mihomo")]
    Mihomo,
    #[serde(rename = "sing-box")]
    SingBox,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "snake_case")]
pub enum LogStream {
    Stdout,
    Stderr,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(tag = "op", rename_all = "snake_case")]
pub enum Request {
    Version,
    Status,
    Start {
        core_type: CoreType,
        binary_path: String,
        config_path: String,
        work_dir: String,
    },
    Stop,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(tag = "event", rename_all = "snake_case")]
pub enum Response {
    Ok {
        protocol_version: u32,
        service_version: String,
        running: bool,
        #[serde(skip_serializing_if = "Option::is_none")]
        core_type: Option<CoreType>,
        pid: u32,
        memory_bytes: u64,
        last_error: String,
    },
    Error {
        message: String,
    },
    Started {
        pid: u32,
    },
    Log {
        stream: LogStream,
        line: String,
    },
    Exited {
        #[serde(skip_serializing_if = "Option::is_none")]
        code: Option<i32>,
        stopped: bool,
        last_error: String,
    },
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct ValidatedStart {
    pub core_type: CoreType,
    pub binary_path: PathBuf,
    pub args: Vec<String>,
}

/// Validates a `start` request against the trust boundary before spawning as `LocalSystem`.
///
/// The service never accepts arbitrary command-line arguments: it validates that `binary_path`
/// points to an existing known core executable, `config_path` is a YAML/JSON file, `work_dir` is
/// an existing directory, and then constructs a fixed argument template for the selected core.
pub fn validate_start(
    core_type: CoreType,
    binary_path: &str,
    config_path: &str,
    work_dir: &str,
) -> Result<ValidatedStart, String> {
    let bin = validate_clean_abs_path(binary_path, "binary_path")?;
    let cfg = validate_clean_abs_path(config_path, "config_path")?;
    let work = validate_clean_abs_path(work_dir, "work_dir")?;

    let bin_meta =
        std::fs::metadata(&bin).map_err(|e| format!("binary_path is not accessible: {e}"))?;
    if !bin_meta.is_file() {
        return Err("binary_path must be a regular file".to_string());
    }
    let file_name = bin
        .file_name()
        .and_then(|n| n.to_str())
        .map(str::to_ascii_lowercase)
        .ok_or_else(|| "binary_path has an invalid file name".to_string())?;
    if !is_allowed_core_filename(core_type, &file_name) {
        return Err(format!(
            "binary_path {file_name:?} is not an allowed executable for {core_type:?}"
        ));
    }

    let cfg_meta =
        std::fs::metadata(&cfg).map_err(|e| format!("config_path is not accessible: {e}"))?;
    if !cfg_meta.is_file() {
        return Err("config_path must be a regular file".to_string());
    }
    let cfg_ext = cfg
        .extension()
        .and_then(|e| e.to_str())
        .map(str::to_ascii_lowercase)
        .unwrap_or_default();
    if !matches!(cfg_ext.as_str(), "yaml" | "yml" | "json") {
        return Err("config_path must be a .yaml, .yml, or .json file".to_string());
    }

    let work_meta =
        std::fs::metadata(&work).map_err(|e| format!("work_dir is not accessible: {e}"))?;
    if !work_meta.is_dir() {
        return Err("work_dir must be an existing directory".to_string());
    }

    let cfg_str = cfg
        .to_str()
        .ok_or_else(|| "config_path contains non-UTF-8 characters".to_string())?
        .to_string();
    let work_str = work
        .to_str()
        .ok_or_else(|| "work_dir contains non-UTF-8 characters".to_string())?
        .to_string();

    let args = match core_type {
        CoreType::Mihomo => vec!["-d".to_string(), work_str, "-f".to_string(), cfg_str],
        CoreType::SingBox => vec![
            "run".to_string(),
            "-c".to_string(),
            cfg_str,
            "-D".to_string(),
            work_str,
        ],
    };

    Ok(ValidatedStart {
        core_type,
        binary_path: bin,
        args,
    })
}

fn validate_clean_abs_path(raw: &str, field: &str) -> Result<PathBuf, String> {
    let trimmed = raw.trim();
    if trimmed.is_empty() {
        return Err(format!("{field} is required"));
    }
    if trimmed.contains('\0') {
        return Err(format!("{field} contains NUL byte"));
    }
    let path = Path::new(trimmed);
    if !path.is_absolute() {
        return Err(format!("{field} must be an absolute path"));
    }
    for comp in path.components() {
        if matches!(comp, Component::ParentDir) {
            return Err(format!("{field} must not contain parent traversal"));
        }
    }
    Ok(path.to_path_buf())
}

fn is_allowed_core_filename(core_type: CoreType, lower_name: &str) -> bool {
    let Some(stem) = lower_name.strip_suffix(".exe") else {
        return false;
    };
    match core_type {
        CoreType::Mihomo => {
            stem == "mihomo"
                || stem.starts_with("mihomo-")
                || stem == "clash-meta"
                || stem.starts_with("clash-meta-")
        }
        CoreType::SingBox => stem == "sing-box" || stem.starts_with("sing-box-"),
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn validates_mihomo_and_rejects_arbitrary_binaries() -> Result<(), Box<dyn std::error::Error>> {
        let dir = std::env::temp_dir().join(format!("livery-proto-test-{}", std::process::id()));
        std::fs::create_dir_all(&dir)?;
        let mihomo = dir.join("mihomo.exe");
        let cmd_exe = dir.join("cmd.exe");
        let cfg = dir.join("runtime.yaml");
        std::fs::write(&mihomo, b"stub")?;
        std::fs::write(&cmd_exe, b"stub")?;
        std::fs::write(&cfg, b"port: 7890\n")?;

        let ok = validate_start(
            CoreType::Mihomo,
            mihomo.to_str().ok_or("utf8")?,
            cfg.to_str().ok_or("utf8")?,
            dir.to_str().ok_or("utf8")?,
        );
        assert!(ok.is_ok(), "expected valid mihomo request, got {ok:?}");
        if let Ok(v) = ok {
            assert_eq!(v.args.first().map(String::as_str), Some("-d"));
            assert_eq!(v.args.get(2).map(String::as_str), Some("-f"));
        }

        let bad_bin = validate_start(
            CoreType::Mihomo,
            cmd_exe.to_str().ok_or("utf8")?,
            cfg.to_str().ok_or("utf8")?,
            dir.to_str().ok_or("utf8")?,
        );
        assert!(bad_bin.is_err(), "cmd.exe must be rejected");

        let bad_traversal = validate_start(
            CoreType::Mihomo,
            r"C:\foo\..\mihomo.exe",
            cfg.to_str().ok_or("utf8")?,
            dir.to_str().ok_or("utf8")?,
        );
        assert!(bad_traversal.is_err(), "parent traversal must be rejected");

        let _ = std::fs::remove_dir_all(&dir);
        Ok(())
    }

    #[test]
    fn round_trips_protocol_messages() -> Result<(), Box<dyn std::error::Error>> {
        let req = Request::Start {
            core_type: CoreType::SingBox,
            binary_path: r"C:\bin\sing-box.exe".to_string(),
            config_path: r"C:\data\runtime.json".to_string(),
            work_dir: r"C:\data".to_string(),
        };
        let encoded = serde_json::to_string(&req)?;
        let decoded: Request = serde_json::from_str(&encoded)?;
        assert_eq!(decoded, req);
        Ok(())
    }
}
