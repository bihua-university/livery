//! Elevated install, start, and uninstall routines for `LiveryService`.

use std::fs;
use std::path::{Path, PathBuf};

use crate::win32;

/// Returns `%ProgramData%\Livery\service`.
pub fn installed_service_dir() -> PathBuf {
    let program_data = std::env::var_os("ProgramData")
        .unwrap_or_else(|| std::ffi::OsString::from(r"C:\ProgramData"));
    PathBuf::from(program_data).join("Livery").join("service")
}

/// Returns `%ProgramData%\Livery\service\livery-service.exe`.
pub fn installed_service_exe() -> PathBuf {
    installed_service_dir().join("livery-service.exe")
}

/// Installs or upgrades `LiveryService` into the admin-protected directory and starts it.
pub fn install(source_override: Option<PathBuf>) -> Result<(), String> {
    let source = match source_override {
        Some(p) => p,
        None => std::env::current_exe()
            .map_err(|e| format!("failed to locate current executable: {e}"))?,
    };
    if !source.is_file() {
        return Err(format!(
            "source service binary not found: {}",
            source.display()
        ));
    }

    let dir = installed_service_dir();
    let target = installed_service_exe();

    win32::stop_existing_service()?;

    fs::create_dir_all(&dir)
        .map_err(|e| format!("failed to create service directory {}: {e}", dir.display()))?;
    win32::set_protected_dir_acl(&dir)?;

    if !same_path(&source, &target) {
        let tmp = target.with_extension("exe.tmp");
        fs::copy(&source, &tmp).map_err(|e| {
            format!(
                "failed to copy service binary from {} to {}: {e}",
                source.display(),
                tmp.display()
            )
        })?;
        // Remove previous binary if present before renaming into place.
        if target.exists() {
            fs::remove_file(&target).map_err(|e| {
                let _ = fs::remove_file(&tmp);
                format!(
                    "failed to replace existing service binary {}: {e}",
                    target.display()
                )
            })?;
        }
        fs::rename(&tmp, &target).map_err(|e| {
            let _ = fs::remove_file(&tmp);
            format!("failed to move service binary into place: {e}")
        })?;
        // Re-apply directory ACL so inherited permissions cover the newly installed executable.
        win32::set_protected_dir_acl(&dir)?;
    }

    win32::register_and_start_service(&target)
}

/// Starts an already-installed `LiveryService`.
pub fn start() -> Result<(), String> {
    win32::start_existing_service()
}

/// Stops and removes `LiveryService` and cleans up its protected directory.
pub fn uninstall() -> Result<(), String> {
    win32::delete_existing_service()?;

    let dir = installed_service_dir();
    let target = installed_service_exe();
    if target.exists() && fs::remove_file(&target).is_err() {
        win32::schedule_delete_on_reboot(&target);
    }
    let _ = fs::remove_dir(&dir);
    if let Some(parent) = dir.parent() {
        let _ = fs::remove_dir(parent);
    }
    Ok(())
}

fn same_path(a: &Path, b: &Path) -> bool {
    let ca = fs::canonicalize(a).unwrap_or_else(|_| a.to_path_buf());
    let cb = fs::canonicalize(b).unwrap_or_else(|_| b.to_path_buf());
    ca.to_string_lossy()
        .eq_ignore_ascii_case(&cb.to_string_lossy())
}
