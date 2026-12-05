//! Entry point for `livery-service.exe`, the Windows privileged Core Service for Livery.

#![cfg_attr(not(test), windows_subsystem = "windows")]

mod install;
mod protocol;
mod server;
mod win32;

use std::path::PathBuf;
use std::process::ExitCode;

use protocol::{PIPE_NAME, PROTOCOL_VERSION, SERVICE_VERSION};

fn main() -> ExitCode {
    let args: Vec<String> = std::env::args().skip(1).collect();
    let cmd = args.first().map(String::as_str).unwrap_or("run");
    let error_file = flag_value(&args, "--error-file").map(PathBuf::from);

    let result = match cmd {
        "version" => {
            println!(
                r#"{{"protocol_version":{PROTOCOL_VERSION},"service_version":"{SERVICE_VERSION}"}}"#
            );
            Ok(())
        }
        "run" => win32::run_service_dispatcher(service_entry),
        "install" => install::install(flag_value(&args, "--source").map(PathBuf::from)),
        "start" => install::start(),
        "uninstall" => install::uninstall(),
        other => Err(format!("unknown subcommand: {other}")),
    };

    match result {
        Ok(()) => ExitCode::SUCCESS,
        Err(msg) => {
            if let Some(path) = error_file {
                let _ = std::fs::write(path, &msg);
            }
            eprintln!("{msg}");
            ExitCode::FAILURE
        }
    }
}

fn flag_value(args: &[String], name: &str) -> Option<String> {
    let mut iter = args.iter();
    while let Some(arg) = iter.next() {
        if arg == name {
            return iter.next().cloned();
        }
        if let Some(rest) = arg.strip_prefix(name).and_then(|s| s.strip_prefix('=')) {
            return Some(rest.to_string());
        }
    }
    None
}

fn service_entry(stop_rx: tokio::sync::watch::Receiver<bool>) {
    let rt = match tokio::runtime::Builder::new_current_thread()
        .enable_all()
        .build()
    {
        Ok(rt) => rt,
        Err(_) => return,
    };
    let _ = rt.block_on(server::run_pipe_server(PIPE_NAME, stop_rx));
}
