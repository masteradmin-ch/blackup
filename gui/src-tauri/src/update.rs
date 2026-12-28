//! "Update" (v0.6 spec 5.2): runs `blackup update --yes --json` and hands its
//! JSON lines to the UI. The update restarts the daemon and replaces the
//! GUI's own file, so it runs in a scope and session of its own and goes on
//! when the GUI ends. "Restart window" then starts the new GUI.

use std::path::{Path, PathBuf};
use std::process::Stdio;
use std::sync::atomic::{AtomicBool, Ordering};
use std::time::Duration;

use serde_json::{json, Value};
use tauri::{AppHandle, Emitter, State};
use tokio::io::{AsyncBufReadExt, AsyncReadExt, BufReader};

use crate::daemon::{self, Launcher};
use crate::forward::{internal, ApiErr};
use crate::platform::{self, Env};
use crate::settings;

const EVENT: &str = "update-progress";
/// The helper of `restart_window` must report within this time.
const HELPER_TIMEOUT: Duration = Duration::from_secs(10);

/// Whether an update started by this GUI runs.
#[derive(Default)]
pub struct UpdateTask(AtomicBool);

/// One line of the update's output: a JSON object with a text "step".
fn parse_line(line: &str) -> Option<Value> {
    let v: Value = serde_json::from_str(line).ok()?;
    v.get("step")?.as_str()?;
    Some(v)
}

fn is_last(v: &Value) -> bool {
    matches!(v["step"].as_str(), Some("done" | "failed"))
}

/// Runs the update to its end and passes every step on. Whatever happens,
/// the last one is "done" or "failed".
pub async fn update_steps(
    bin: &Path,
    launcher: &Launcher,
    blackup_home: Option<&Path>,
    mut step: impl FnMut(Value),
) {
    let mut cmd = daemon::launch(bin, launcher, "blackup update (started by the GUI)");
    cmd.args(["update", "--yes", "--json"])
        .current_dir("/")
        .stdin(Stdio::null())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped());
    daemon::daemon_env(&mut cmd, blackup_home, &daemon::parent_env());
    daemon::own_session(&mut cmd);
    let failed = |text: String| json!({"step": "failed", "text": text});
    let mut child = match tokio::process::Command::from(cmd).spawn() {
        Ok(c) => c,
        Err(e) => return step(failed(format!("cannot start {}: {e}", bin.display()))),
    };
    let (Some(out), Some(err)) = (child.stdout.take(), child.stderr.take()) else {
        return step(failed("the update has no output".into()));
    };
    let mut last = false;
    let read_steps = async {
        let mut lines = BufReader::new(out).lines();
        while let Ok(Some(l)) = lines.next_line().await {
            if let Some(v) = parse_line(&l) {
                last = is_last(&v);
                step(v);
            }
        }
    };
    let read_err = async {
        let mut msg = Vec::new();
        let _ = err.take(64 * 1024).read_to_end(&mut msg).await;
        String::from_utf8_lossy(&msg).trim().to_string()
    };
    let ((), msg) = tokio::join!(read_steps, read_err);
    let status = child.wait().await;
    if !last {
        // refused before the first step, or a program without this command
        let msg: String = msg.chars().take(500).collect();
        step(failed(match status {
            _ if !msg.is_empty() => msg.trim_start_matches("error: ").to_string(),
            Ok(st) => format!("the update ended with {st}"),
            Err(e) => format!("the update was lost: {e}"),
        }));
    }
}

/// Starts the update; its steps arrive as events. False if one runs already.
#[tauri::command]
pub async fn run_update(app: AppHandle, task: State<'_, UpdateTask>) -> Result<bool, ApiErr> {
    if task.0.swap(true, Ordering::SeqCst) {
        return Ok(false);
    }
    let env = Env::from_process();
    let bin = settings::load_settings(&platform::gui_settings_path(&env), &env).blackup_path;
    let launcher = daemon::default_launcher().await;
    tauri::async_runtime::spawn(async move {
        use tauri::Manager;
        let mut end = None;
        update_steps(
            Path::new(&bin),
            &launcher,
            platform::blackup_home(&env).as_deref(),
            |v| {
                if is_last(&v) {
                    end = Some(v); // only when another one could start
                } else if let Err(e) = app.emit(EVENT, v) {
                    eprintln!("blackup-gui: cannot show the update's progress: {e}");
                }
            },
        )
        .await;
        app.state::<UpdateTask>().0.store(false, Ordering::SeqCst);
        if let Some(v) = end {
            let _ = app.emit(EVENT, v);
        }
    });
    Ok(true)
}

/// Says "ready", waits until the GUI is gone (end of its input) and becomes
/// the new GUI. It is ready only once it is out of the GUI's cgroup, which
/// systemd may clear when the GUI ends.
const HELPER: &str = r#"[ -f "$0" ] && [ -x "$0" ] || exit 1; echo ready; read -r _; exec "$0" </dev/null >/dev/null"#;

/// Starts the helper that starts `exe` when the returned input is closed.
async fn start_helper(
    exe: &Path,
    launcher: &Launcher,
    blackup_home: Option<&Path>,
    cwd: &Path,
) -> Result<tokio::process::ChildStdin, ApiErr> {
    let mut cmd = daemon::launch(Path::new("/bin/sh"), launcher, "blackup-gui");
    cmd.args(["-c", HELPER])
        .arg(exe)
        .current_dir(cwd)
        .stdin(Stdio::piped())
        .stdout(Stdio::piped());
    daemon::daemon_env(&mut cmd, blackup_home, &daemon::parent_env());
    daemon::own_session(&mut cmd);
    let mut child = tokio::process::Command::from(cmd)
        .spawn()
        .map_err(internal)?;
    let (Some(input), Some(out)) = (child.stdin.take(), child.stdout.take()) else {
        return Err(internal("the helper has no input or output"));
    };
    let mut line = String::new();
    let mut out = BufReader::new(out);
    match tokio::time::timeout(HELPER_TIMEOUT, out.read_line(&mut line)).await {
        Ok(Ok(_)) if line == "ready\n" => Ok(input),
        _ => {
            let _ = child.start_kill();
            Err(internal("cannot prepare the restart of the window"))
        }
    }
}

/// The GUI that install.sh and the update put next to the daemon's program;
/// without one the file this GUI runs from.
fn installed_gui(blackup_path: &str, running: PathBuf) -> PathBuf {
    let gui = Path::new(blackup_path).with_file_name("blackup-gui");
    if gui.is_absolute() && gui.is_file() {
        gui
    } else {
        running
    }
}

/// Ends this GUI and starts the installed one with its window open.
#[tauri::command]
pub async fn restart_window(app: AppHandle) -> Result<(), ApiErr> {
    let env = Env::from_process();
    let running = settings::exec_from(std::env::var("APPIMAGE").ok(), std::env::current_exe())?;
    let bin = settings::load_settings(&platform::gui_settings_path(&env), &env).blackup_path;
    let exe = installed_gui(&bin, running);
    let launcher = daemon::default_launcher().await;
    let home = platform::blackup_home(&env);
    let input = start_helper(&exe, &launcher, home.as_deref(), &env.home).await?;
    std::mem::forget(input); // closed by the end of this process, not before
    app.exit(0);
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::test_support::write_executable;

    fn script(dir: &Path, body: &str) -> PathBuf {
        let p = dir.join("blackup");
        write_executable(&p, &format!("#!/bin/sh\n{body}\n"));
        p
    }

    async fn steps(bin: &Path, home: Option<&Path>) -> Vec<Value> {
        let mut got = Vec::new();
        update_steps(bin, &Launcher::Direct, home, |v| got.push(v)).await;
        got
    }

    #[tokio::test]
    async fn passes_the_steps_on_and_ignores_broken_lines() {
        let dir = tempfile::tempdir().unwrap();
        let bin = script(
            dir.path(),
            r#"[ "$*" = "update --yes --json" ] || exit 9
echo '{"step":"check","text":"a"}'
echo 'no json'
echo '{"text":"no step"}'
echo '["step"]'
echo '{"step":"done","text":"b","to":"v2.0.0","home":"'$BLACKUP_HOME'"}'"#,
        );
        let got = steps(&bin, Some(Path::new("/x/y"))).await;
        assert_eq!(
            got,
            vec![
                json!({"step":"check","text":"a"}),
                json!({"step":"done","text":"b","to":"v2.0.0","home":"/x/y"})
            ]
        );
    }

    #[tokio::test]
    async fn always_ends_with_done_or_failed() {
        let dir = tempfile::tempdir().unwrap();
        for (body, want) in [
            (
                "echo 'error: not installed here' >&2; exit 2",
                "not installed here",
            ),
            (
                r#"echo '{"step":"download","text":"x"}'; exit 1"#,
                "exit status: 1",
            ),
        ] {
            let got = steps(&script(dir.path(), body), None).await;
            let last = got.last().unwrap();
            assert_eq!(last["step"], "failed");
            assert!(last["text"].as_str().unwrap().contains(want), "{last}");
        }
        let got = steps(&dir.path().join("missing"), None).await;
        assert_eq!(got.len(), 1);
        assert_eq!(got[0]["step"], "failed");
    }

    /// The update must outlive the GUI: it is not in the GUI's session, and
    /// losing its reader does not matter to `blackup update` (Go test).
    #[tokio::test]
    async fn runs_in_a_session_of_its_own() {
        let dir = tempfile::tempdir().unwrap();
        let bin = script(
            dir.path(),
            r#"echo '{"step":"done","sid":"'$(cut -d' ' -f6 /proc/$$/stat)'","pid":"'$$'"}'"#,
        );
        let got = steps(&bin, None).await;
        assert_eq!(got[0]["sid"], got[0]["pid"]);
    }

    #[tokio::test]
    async fn the_helper_refuses_a_gui_that_is_not_there() {
        let dir = tempfile::tempdir().unwrap();
        for exe in [dir.path().join("blackup-gui (deleted)"), dir.path().into()] {
            let got = start_helper(&exe, &Launcher::Direct, None, dir.path()).await;
            assert!(got.is_err(), "{}", exe.display());
        }
    }

    #[test]
    fn the_installed_gui_is_preferred() {
        let dir = tempfile::tempdir().unwrap();
        let bin = dir.path().join("blackup");
        let bin = bin.to_str().unwrap();
        let running = PathBuf::from("/downloads/gui");
        assert_eq!(installed_gui(bin, running.clone()), running);
        let gui = dir.path().join("blackup-gui");
        std::fs::write(&gui, "").unwrap();
        assert_eq!(installed_gui(bin, running.clone()), gui);
        assert_eq!(installed_gui("blackup", running.clone()), running);
    }

    #[tokio::test]
    async fn the_helper_starts_the_gui_only_when_this_one_is_gone() {
        let dir = tempfile::tempdir().unwrap();
        let gui = script(
            dir.path(),
            r#"echo "$BLACKUP_HOME $#" >"$(dirname "$0")/started""#,
        );
        let started = dir.path().join("started");
        let input = start_helper(&gui, &Launcher::Direct, Some(Path::new("/h")), dir.path())
            .await
            .unwrap();
        tokio::time::sleep(Duration::from_millis(300)).await;
        assert!(!started.exists());
        drop(input);
        for _ in 0..100 {
            if std::fs::read_to_string(&started).is_ok_and(|s| s == "/h 0\n") {
                return;
            }
            tokio::time::sleep(Duration::from_millis(50)).await;
        }
        panic!("the new GUI was not started");
    }
}
