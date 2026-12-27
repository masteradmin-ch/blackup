//! "Start daemon" (spec 5.1): the systemd user unit where there is one,
//! else `blackup daemon` detached in its own session. Where a systemd user
//! manager answers, that daemon runs in a transient scope of its own, so
//! quitting the GUI or stopping the GUI's own unit (KDE starts autostart
//! entries as services) does not kill it with the GUI's cgroup.

use std::ffi::OsString;
use std::fs::{self, OpenOptions};
use std::os::unix::ffi::{OsStrExt, OsStringExt};
use std::os::unix::fs::{DirBuilderExt, OpenOptionsExt, PermissionsExt};
use std::os::unix::process::CommandExt;
use std::path::{Path, PathBuf};
use std::process::Stdio;
use std::time::{Duration, Instant};

use crate::forward::{internal, ApiErr};
use crate::platform::{self, Env};
use crate::settings;

/// A daemon that exits within this time did not start.
pub const EARLY_EXIT: Duration = Duration::from_secs(1);
const SYSTEMCTL_TIMEOUT: Duration = Duration::from_secs(30);
/// The probe for a reachable user manager gives up after this time.
const SCOPE_PROBE_TIMEOUT: Duration = Duration::from_secs(5);
/// Looked up through the PATH of the command, which `daemon_env` has
/// already stripped of the AppImage mount: a systemd-run planted there is
/// never run (test `systemd_run_is_resolved_through_the_sanitised_path`).
const SYSTEMD_RUN: &str = "systemd-run";
/// Exists only when systemd is the init system (sd_booted).
const SYSTEMD_BOOTED: &str = "/run/systemd/system";

/// Set by the AppImage runtime for the GUI; a daemon started from it must
/// not inherit them (its libraries and data are the GUI's, not its own).
const APPIMAGE_ENV: &[&str] = &[
    "APPDIR",
    "APPIMAGE",
    "ARGV0",
    "OWD",
    "LD_LIBRARY_PATH",
    "GSETTINGS_SCHEMA_DIR",
    "GTK_PATH",
    "GTK_EXE_PREFIX",
    "GTK_DATA_PREFIX",
    "GIO_MODULE_DIR",
    "GDK_PIXBUF_MODULE_FILE",
    "GDK_PIXBUF_MODULEDIR",
    "PERLLIB",
    "PYTHONHOME",
    "PYTHONPATH",
    "QT_PLUGIN_PATH",
    // set by AppRun and its GTK hook (security review I1)
    "GST_PLUGIN_SYSTEM_PATH",
    "GST_PLUGIN_SYSTEM_PATH_1_0",
    "GI_TYPELIB_PATH",
    "GTK_IM_MODULE_FILE",
    "GTK_THEME",
    "PYTHONDONTWRITEBYTECODE",
];

#[derive(Debug, Clone, Copy, PartialEq)]
pub enum Strategy {
    Systemd,
    Spawn,
}

pub fn choose(blackup_home_set: bool, unit_present: bool) -> Strategy {
    if !blackup_home_set && unit_present {
        Strategy::Systemd
    } else {
        Strategy::Spawn
    }
}

/// How a spawned daemon is started.
#[derive(Debug, Clone, PartialEq)]
pub enum Launcher {
    /// as a plain child of the GUI (no systemd user manager, e.g. the container)
    Direct,
    /// through `systemd-run --user --scope` (this program): systemd-run
    /// moves itself into a new scope and then execs the daemon, so the
    /// daemon keeps the GUI's stdio redirection, environment and session
    /// and stays a child the GUI can watch for an early exit
    Scope(PathBuf),
}

/// The options that make systemd-run put the command into a scope of its
/// own and garbage-collect the scope when the command ends, even failed.
const SCOPE_ARGS: &[&str] = &["--user", "--scope", "--collect", "--quiet"];

/// The command that runs `<bin> daemon` with the launcher.
fn daemon_command(bin: &Path, launcher: &Launcher) -> std::process::Command {
    match launcher {
        Launcher::Direct => {
            let mut cmd = std::process::Command::new(bin);
            cmd.arg("daemon");
            cmd
        }
        Launcher::Scope(systemd_run) => {
            let mut cmd = std::process::Command::new(systemd_run);
            cmd.args(SCOPE_ARGS)
                .arg("--description=blackup daemon (started by the GUI)")
                .arg("--")
                .arg(bin)
                .arg("daemon");
            cmd
        }
    }
}

/// The probe: systemd-run creates a scope for `true`, in the daemon's
/// sanitised environment (`parent` = the GUI's), output discarded.
fn probe_command(systemd_run: &Path, parent: &[(OsString, OsString)]) -> std::process::Command {
    let mut probe = std::process::Command::new(systemd_run);
    probe
        .args(SCOPE_ARGS)
        .args(["--", "true"])
        .stdin(Stdio::null())
        .stdout(Stdio::null())
        .stderr(Stdio::null());
    daemon_env(&mut probe, None, parent);
    probe
}

/// The scope launcher if systemd runs (`booted`) and its user manager
/// creates a scope for `true` within `timeout`; otherwise the direct spawn.
pub async fn pick_launcher(booted: bool, systemd_run: &Path, timeout: Duration) -> Launcher {
    if !booted {
        return Launcher::Direct;
    }
    let mut probe = tokio::process::Command::from(probe_command(systemd_run, &parent_env()));
    probe.kill_on_drop(true);
    let why = match tokio::time::timeout(timeout, probe.status()).await {
        Ok(Ok(st)) if st.success() => return Launcher::Scope(systemd_run.to_path_buf()),
        Ok(Ok(st)) => format!("it ended with {st}"),
        Ok(Err(e)) => format!("it cannot run: {e}"),
        Err(_) => format!("it did not answer within {timeout:?}"),
    };
    // the daemon then shares the GUI's cgroup and ends with it (G4)
    eprintln!(
        "blackup-gui: no systemd user scope for the daemon ({} --user --scope: {why}); starting it directly",
        systemd_run.display()
    );
    Launcher::Direct
}

async fn systemctl(args: &[&str]) -> Result<std::process::Output, ApiErr> {
    // like the daemon: no AppImage libraries or mount in PATH for systemctl
    let mut cmd = std::process::Command::new("systemctl");
    cmd.arg("--user").args(args).stdin(Stdio::null());
    daemon_env(&mut cmd, None, &parent_env());
    let fut = tokio::process::Command::from(cmd).output();
    match tokio::time::timeout(SYSTEMCTL_TIMEOUT, fut).await {
        Ok(Ok(out)) => Ok(out),
        Ok(Err(e)) => Err(internal(format!("cannot run systemctl: {e}"))),
        Err(_) => Err(internal("systemctl did not finish in time")),
    }
}

/// Whether `systemctl --user show -p LoadState --value blackup.service`
/// (exit status, stdout) names an installed unit. `show` exits 0 for a
/// missing unit and prints "not-found"; `cat` is no test, because on Fedora
/// it exits 0 for any unit name (G15).
fn unit_loaded(success: bool, stdout: &str) -> bool {
    success && stdout.trim() == "loaded"
}

async fn unit_present() -> bool {
    match systemctl(&["show", "-p", "LoadState", "--value", "blackup.service"]).await {
        Ok(out) => unit_loaded(out.status.success(), &String::from_utf8_lossy(&out.stdout)),
        Err(_) => false,
    }
}

/// `path` without its trailing slashes.
fn trim_slashes(path: &[u8]) -> &[u8] {
    let end = path.iter().rposition(|b| *b != b'/').map_or(0, |i| i + 1);
    &path[..end]
}

/// Whether entry lies in the folder appdir (both without trailing slash).
fn under(entry: &[u8], appdir: &[u8]) -> bool {
    entry == appdir
        || entry
            .strip_prefix(appdir)
            .is_some_and(|rest| rest.first() == Some(&b'/'))
}

/// The daemon's environment: the GUI's (`parent`) without the AppImage
/// variables, and without any entry of a `:` list (PATH, XDG_DATA_DIRS, …)
/// inside the AppImage's mount folder, plus BLACKUP_HOME for a test
/// instance. The runtime removes the mount folder when the GUI exits; a
/// daemon still searching it for syncthing, borg or ssh would run whatever
/// another local user puts there later (security review I1). The daemon
/// inherits every variable, so names and values are compared as bytes:
/// one that is not UTF-8 is cleaned like any other (P4-103-env).
fn daemon_env(
    cmd: &mut std::process::Command,
    blackup_home: Option<&Path>,
    parent: &[(OsString, OsString)],
) {
    for k in APPIMAGE_ENV {
        cmd.env_remove(k);
    }
    let appdir = parent
        .iter()
        .find(|(k, _)| k == "APPDIR")
        .map(|(_, v)| trim_slashes(v.as_bytes()))
        .filter(|d| d.first() == Some(&b'/') && d.len() > 1);
    if let Some(appdir) = appdir {
        for (k, v) in parent {
            let v = v.as_bytes();
            if APPIMAGE_ENV.iter().any(|a| a.as_bytes() == k.as_bytes())
                || !v.windows(appdir.len()).any(|w| w == appdir)
            {
                continue;
            }
            let kept: Vec<&[u8]> = v
                .split(|b| *b == b':')
                .filter(|e| !e.is_empty() && !under(trim_slashes(e), appdir))
                .collect();
            if kept.is_empty() {
                cmd.env_remove(k);
            } else {
                cmd.env(k, OsString::from_vec(kept.join(&b':')));
            }
        }
    }
    if let Some(h) = blackup_home {
        cmd.env("BLACKUP_HOME", h);
    }
}

/// The GUI's environment, the daemon's starting point (it inherits it).
fn parent_env() -> Vec<(OsString, OsString)> {
    std::env::vars_os().collect()
}

/// Starts `<bin> daemon` with the launcher in its own session (working
/// folder `cwd`, no AppImage environment), output appended to log.
pub async fn spawn_daemon(
    bin: &Path,
    launcher: &Launcher,
    log: &Path,
    blackup_home: Option<&Path>,
    cwd: &Path,
    early: Duration,
) -> Result<(), ApiErr> {
    let meta = fs::metadata(bin).map_err(|_| {
        ApiErr::new(
            "usage",
            format!("the blackup program was not found at {}", bin.display()),
        )
    })?;
    if !meta.is_file() || meta.permissions().mode() & 0o111 == 0 {
        return Err(ApiErr::new(
            "usage",
            format!("{} is not an executable program", bin.display()),
        ));
    }
    if let Some(dir) = log.parent() {
        fs::DirBuilder::new()
            .recursive(true)
            .mode(0o700)
            .create(dir)
            .map_err(internal)?;
    }
    let out = OpenOptions::new()
        .create(true)
        .append(true)
        .mode(0o600)
        .open(log)
        .map_err(|e| internal(format!("cannot open {}: {e}", log.display())))?;
    let err = out.try_clone().map_err(internal)?;
    let mut cmd = daemon_command(bin, launcher);
    cmd.current_dir(cwd)
        .stdin(Stdio::null())
        .stdout(out)
        .stderr(err);
    daemon_env(&mut cmd, blackup_home, &parent_env());
    // SAFETY: setsid is async-signal-safe; nothing else runs between fork and exec.
    unsafe {
        cmd.pre_exec(|| {
            if libc::setsid() == -1 {
                return Err(std::io::Error::last_os_error());
            }
            Ok(())
        });
    }
    let program = Path::new(cmd.get_program()).to_path_buf();
    let mut child = cmd
        .spawn()
        .map_err(|e| internal(format!("cannot start {}: {e}", program.display())))?;
    let deadline = Instant::now() + early;
    while Instant::now() < deadline {
        if let Some(st) = child.try_wait().map_err(internal)? {
            if st.success() {
                return Ok(());
            }
            return Err(internal(format!(
                "the blackup daemon exited at once ({st}); see {}",
                log.display()
            )));
        }
        tokio::time::sleep(Duration::from_millis(50)).await;
    }
    // reap it whenever it ends, so it never stays a zombie of the GUI
    std::thread::spawn(move || {
        let _ = child.wait();
    });
    Ok(())
}

#[tauri::command]
pub async fn start_daemon() -> Result<String, ApiErr> {
    let env = Env::from_process();
    let home = platform::blackup_home(&env);
    let unit = home.is_none() && unit_present().await;
    match choose(home.is_some(), unit) {
        Strategy::Systemd => {
            let out = systemctl(&["start", "blackup"]).await?;
            if !out.status.success() {
                let msg = String::from_utf8_lossy(&out.stderr);
                let msg: String = msg.trim().chars().take(300).collect();
                return Err(internal(format!(
                    "systemctl --user start blackup failed: {msg}"
                )));
            }
            Ok("systemd".into())
        }
        Strategy::Spawn => {
            let s = settings::load_settings(&platform::gui_settings_path(&env), &env);
            let launcher = pick_launcher(
                Path::new(SYSTEMD_BOOTED).is_dir(),
                Path::new(SYSTEMD_RUN),
                SCOPE_PROBE_TIMEOUT,
            )
            .await;
            spawn_daemon(
                Path::new(&s.blackup_path),
                &launcher,
                &platform::daemon_log_path(&env),
                home.as_deref(),
                &env.home,
                EARLY_EXIT,
            )
            .await?;
            Ok("spawn".into())
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::os::unix::fs::PermissionsExt;
    use std::path::Path;
    use std::time::Duration;

    /// Writes an executable file at p through a child process. Written by
    /// this process, the file could be exec'd while another test thread is
    /// between fork and exec and so still holds the inherited write fd:
    /// exec then fails with ETXTBSY ("Text file busy"). A rename does not
    /// help (the fd refers to the same inode). Here only `sh` ever has the
    /// file open for writing, and it has exited before we return.
    fn write_executable(p: &Path, content: &str) {
        use std::io::Write;
        let mut sh = std::process::Command::new("/bin/sh")
            .args(["-c", "cat > \"$1\" && chmod 755 \"$1\"", "sh"])
            .arg(p)
            .stdin(Stdio::piped())
            .spawn()
            .unwrap();
        sh.stdin
            .take()
            .unwrap()
            .write_all(content.as_bytes())
            .unwrap();
        assert!(sh.wait().unwrap().success(), "cannot write {}", p.display());
    }

    fn script(dir: &Path, body: &str) -> std::path::PathBuf {
        let p = dir.join("blackup");
        write_executable(&p, &format!("#!/bin/sh\n{body}\n"));
        p
    }

    #[test]
    fn strategy() {
        assert_eq!(choose(false, true), Strategy::Systemd);
        assert_eq!(choose(false, false), Strategy::Spawn);
        // a test instance never starts the production unit
        assert_eq!(choose(true, true), Strategy::Spawn);
    }

    /// G15: on Fedora `systemctl --user cat` exits 0 for a unit that does
    /// not exist (it prints the global drop-in
    /// /usr/lib/systemd/user/service.d/10-timeout-abort.conf), so only the
    /// load state tells whether blackup.service is installed.
    #[test]
    fn the_unit_is_present_only_when_its_load_state_is_loaded() {
        assert!(unit_loaded(true, "loaded\n"));
        // `show` exits 0 for a unit that does not exist, too
        assert!(!unit_loaded(true, "not-found\n"));
        assert!(!unit_loaded(true, "masked\n"));
        assert!(!unit_loaded(true, "error\n"));
        // what the old `cat` check took for "present" on Fedora
        assert!(!unit_loaded(
            true,
            "# /usr/lib/systemd/user/service.d/10-timeout-abort.conf\n[Service]\nTimeoutStopFailureMode=abort\n"
        ));
        assert!(!unit_loaded(true, ""));
        // no user manager: systemctl fails
        assert!(!unit_loaded(false, "loaded\n"));
    }

    #[tokio::test]
    async fn spawns_detached_with_log_and_blackup_home() {
        let dir = tempfile::tempdir().unwrap();
        let out = dir.path().join("out");
        let bin = script(
            dir.path(),
            &format!(
                "echo \"args=$* home=$BLACKUP_HOME sid=$(ps -o sid= -p $$ | tr -d ' ') pid=$$\" > {}\necho started\nsleep 2",
                out.display()
            ),
        );
        let log = dir.path().join("state/daemon.log");
        spawn_daemon(
            &bin,
            &Launcher::Direct,
            &log,
            Some(Path::new("/t/home")),
            dir.path(),
            Duration::from_millis(300),
        )
        .await
        .unwrap();
        tokio::time::sleep(Duration::from_millis(200)).await;
        let got = std::fs::read_to_string(&out).unwrap();
        assert!(got.starts_with("args=daemon home=/t/home "), "{got}");
        let sid = got.split("sid=").nth(1).unwrap().split(' ').next().unwrap();
        let pid = got.split("pid=").nth(1).unwrap().trim();
        assert_eq!(sid, pid, "the daemon must lead its own session");
        assert!(std::fs::read_to_string(&log).unwrap().contains("started"));
        assert_eq!(
            std::fs::metadata(&log).unwrap().permissions().mode() & 0o777,
            0o600
        );
    }

    /// A stand-in for systemd-run in dir: appends its arguments to `args`
    /// next to it, then runs `body`.
    fn fake_systemd_run(dir: &Path, body: &str) -> std::path::PathBuf {
        let p = dir.join("systemd-run");
        let args = dir.join("args");
        write_executable(
            &p,
            &format!("#!/bin/sh\necho \"$*\" >> {}\n{body}\n", args.display()),
        );
        p
    }

    fn args_of(cmd: &std::process::Command) -> Vec<String> {
        cmd.get_args()
            .map(|a| a.to_string_lossy().into_owned())
            .collect()
    }

    /// G4: started directly, the daemon stays in the GUI's cgroup and dies
    /// with it; through systemd-run it gets a scope of its own.
    #[test]
    fn the_scope_launcher_wraps_the_daemon_in_systemd_run() {
        let bin = Path::new("/home/u/.local/bin/blackup");
        let direct = daemon_command(bin, &Launcher::Direct);
        assert_eq!(direct.get_program(), bin.as_os_str());
        assert_eq!(args_of(&direct), ["daemon"]);

        let scope = daemon_command(bin, &Launcher::Scope("systemd-run".into()));
        assert_eq!(scope.get_program(), "systemd-run");
        assert_eq!(
            args_of(&scope),
            [
                "--user",
                "--scope",
                "--collect",
                "--quiet",
                "--description=blackup daemon (started by the GUI)",
                "--",
                "/home/u/.local/bin/blackup",
                "daemon",
            ]
        );
    }

    /// Review G4 minor 2: systemd-run (a bare name) is resolved through the
    /// sanitised PATH, never through the AppImage mount that the GUI's PATH
    /// lists first. Covers the probe and the launch command.
    #[test]
    fn systemd_run_is_resolved_through_the_sanitised_path() {
        let mount = tempfile::tempdir().unwrap();
        let sys = tempfile::tempdir().unwrap();
        let planted = mount.path().join("usr/bin");
        std::fs::create_dir_all(&planted).unwrap();
        for (dir, who) in [(planted.as_path(), "planted"), (sys.path(), "system")] {
            let p = dir.join("systemd-run");
            write_executable(&p, &format!("#!/bin/sh\necho {who} \"$*\"\n"));
        }
        let parent: Vec<(OsString, OsString)> = vec![
            ("APPDIR".into(), mount.path().into()),
            (
                "PATH".into(),
                format!("{}:{}", planted.display(), sys.path().display()).into(),
            ),
            (
                "LD_LIBRARY_PATH".into(),
                mount.path().join("usr/lib").into(),
            ),
        ];
        let mut probe = probe_command(Path::new("systemd-run"), &parent);
        let got = probe.stdout(Stdio::piped()).output().unwrap();
        assert_eq!(
            String::from_utf8_lossy(&got.stdout).trim(),
            "system --user --scope --collect --quiet -- true"
        );
        let mut launch = daemon_command(
            Path::new("/opt/blackup"),
            &Launcher::Scope("systemd-run".into()),
        );
        daemon_env(&mut launch, None, &parent);
        let got = launch.output().unwrap();
        let got = String::from_utf8_lossy(&got.stdout);
        assert!(got.starts_with("system --user --scope "), "{got}");
        assert!(got.trim_end().ends_with("-- /opt/blackup daemon"), "{got}");
    }

    /// Review G4 minor 1: a launcher that cannot be started is named, not
    /// the blackup program behind it.
    #[tokio::test]
    async fn a_missing_launcher_is_named_in_the_error() {
        let dir = tempfile::tempdir().unwrap();
        let bin = script(dir.path(), "sleep 2");
        let gone = dir.path().join("no-systemd-run");
        let e = spawn_daemon(
            &bin,
            &Launcher::Scope(gone.clone()),
            &dir.path().join("d.log"),
            None,
            dir.path(),
            Duration::from_millis(100),
        )
        .await
        .unwrap_err();
        assert!(
            e.message
                .contains(&format!("cannot start {}", gone.display())),
            "{}",
            e.message
        );
    }

    #[tokio::test]
    async fn the_scope_is_used_when_the_user_manager_answers() {
        let dir = tempfile::tempdir().unwrap();
        let fake = fake_systemd_run(dir.path(), "exit 0");
        let got = pick_launcher(true, &fake, Duration::from_secs(5)).await;
        assert_eq!(got, Launcher::Scope(fake.clone()));
        let args = std::fs::read_to_string(dir.path().join("args")).unwrap();
        assert_eq!(args.trim(), "--user --scope --collect --quiet -- true");
    }

    #[tokio::test]
    async fn without_a_user_manager_the_daemon_is_spawned_directly() {
        let dir = tempfile::tempdir().unwrap();
        // not booted with systemd (container): no probe at all
        let fake = fake_systemd_run(dir.path(), "exit 0");
        let got = pick_launcher(false, &fake, Duration::from_secs(5)).await;
        assert_eq!(got, Launcher::Direct);
        assert!(!dir.path().join("args").exists(), "probed without systemd");
        // systemd-run present but no user manager reachable
        let fake = fake_systemd_run(
            dir.path(),
            "echo 'Failed to connect to user scope bus' >&2\nexit 1",
        );
        let got = pick_launcher(true, &fake, Duration::from_secs(5)).await;
        assert_eq!(got, Launcher::Direct);
        // systemd-run not installed
        let got = pick_launcher(true, &dir.path().join("nope"), Duration::from_secs(5)).await;
        assert_eq!(got, Launcher::Direct);
    }

    #[tokio::test]
    async fn a_hanging_probe_falls_back_in_time() {
        let dir = tempfile::tempdir().unwrap();
        let fake = fake_systemd_run(dir.path(), "exec sleep 30");
        let t = Instant::now();
        let got = pick_launcher(true, &fake, Duration::from_millis(300)).await;
        assert_eq!(got, Launcher::Direct);
        assert!(t.elapsed() < Duration::from_secs(5), "{:?}", t.elapsed());
    }

    /// The daemon runs through the launcher with the same log, session,
    /// working folder and sanitised environment as a direct spawn.
    #[tokio::test]
    async fn spawns_through_the_scope_launcher() {
        let dir = tempfile::tempdir().unwrap();
        let out = dir.path().join("out");
        let bin = script(
            dir.path(),
            &format!(
                "echo \"args=$* home=$BLACKUP_HOME sid=$(ps -o sid= -p $$ | tr -d ' ') pid=$$\" > {}\necho started\nsleep 2",
                out.display()
            ),
        );
        // like systemd-run --scope: drop the options, exec the command
        let fake = fake_systemd_run(
            dir.path(),
            "while [ \"$1\" != -- ]; do shift; done\nshift\nexec \"$@\"",
        );
        let log = dir.path().join("state/daemon.log");
        spawn_daemon(
            &bin,
            &Launcher::Scope(fake),
            &log,
            Some(Path::new("/t/home")),
            dir.path(),
            Duration::from_millis(300),
        )
        .await
        .unwrap();
        tokio::time::sleep(Duration::from_millis(200)).await;
        let got = std::fs::read_to_string(&out).unwrap();
        assert!(got.starts_with("args=daemon home=/t/home "), "{got}");
        let sid = got.split("sid=").nth(1).unwrap().split(' ').next().unwrap();
        let pid = got.split("pid=").nth(1).unwrap().trim();
        assert_eq!(sid, pid, "the daemon must lead its own session");
        assert!(std::fs::read_to_string(&log).unwrap().contains("started"));
        let args = std::fs::read_to_string(dir.path().join("args")).unwrap();
        assert!(
            args.contains("--scope") && args.contains(&format!("-- {} daemon", bin.display())),
            "{args}"
        );
    }

    #[test]
    fn the_appimage_environment_is_not_inherited() {
        let dir = tempfile::tempdir().unwrap();
        let bin = script(
            dir.path(),
            "echo \"appdir=${APPDIR-unset} appimage=${APPIMAGE-unset} argv0=${ARGV0-unset} home=${BLACKUP_HOME-unset}\"",
        );
        // the variables are set on the child command only, never on this process
        let mut cmd = std::process::Command::new(&bin);
        cmd.env("APPDIR", "/tmp/.mount_x")
            .env("APPIMAGE", "/x/gui.AppImage")
            .env("ARGV0", "x");
        daemon_env(&mut cmd, Some(Path::new("/t/home")), &[]);
        let out = cmd.output().unwrap();
        let got = String::from_utf8_lossy(&out.stdout);
        assert_eq!(
            got.trim(),
            "appdir=unset appimage=unset argv0=unset home=/t/home"
        );
    }

    /// Security review I1: the AppImage runtime puts its mount folder first
    /// in PATH (and in XDG_DATA_DIRS etc.); a daemon outliving the GUI must
    /// not resolve syncthing, borg or ssh from a folder another user could
    /// recreate under /tmp.
    #[test]
    fn the_appimage_mount_is_stripped_from_path_lists() {
        let dir = tempfile::tempdir().unwrap();
        let bin = script(
            dir.path(),
            "echo \"path=$PATH|xdg=${XDG_DATA_DIRS-unset}|gi=${GI_TYPELIB_PATH-unset}|theme=${GTK_THEME-unset}|py=${PYTHONDONTWRITEBYTECODE-unset}|gst=${GST_PLUGIN_SYSTEM_PATH_1_0-unset}|other=${OTHER-unset}|lang=${LANG-unset}\"",
        );
        let parent: Vec<(OsString, OsString)> = [
            ("APPDIR", "/tmp/.mount_blackuX/"),
            (
                "PATH",
                "/tmp/.mount_blackuX/usr/bin/:/tmp/.mount_blackuX/usr/sbin/:/usr/bin:/bin:/tmp/.mount_blackuX/bin/",
            ),
            ("XDG_DATA_DIRS", "/tmp/.mount_blackuX/usr/share/:/usr/share"),
            ("GI_TYPELIB_PATH", "/tmp/.mount_blackuX/usr/lib/girepository-1.0"),
            ("GTK_THEME", "Adwaita"),
            ("PYTHONDONTWRITEBYTECODE", "1"),
            ("GST_PLUGIN_SYSTEM_PATH_1_0", "/tmp/.mount_blackuX/usr/lib/gstreamer-1.0"),
            ("OTHER", "/tmp/.mount_blackuXY/z:/opt"),
            ("LANG", "de_CH.UTF-8"),
        ]
        .iter()
        .map(|(k, v)| (k.into(), v.into()))
        .collect();
        let mut cmd = std::process::Command::new(&bin);
        cmd.envs(parent.iter().map(|(k, v)| (k, v)));
        daemon_env(&mut cmd, None, &parent);
        let out = cmd.output().unwrap();
        let got = String::from_utf8_lossy(&out.stdout);
        assert_eq!(
            got.trim(),
            "path=/usr/bin:/bin|xdg=/usr/share|gi=unset|theme=unset|py=unset|gst=unset|other=/tmp/.mount_blackuXY/z:/opt|lang=de_CH.UTF-8"
        );
    }

    /// The child's environment as `env -0` prints it, after `daemon_env`
    /// with `parent` (also the child's inherited environment).
    fn child_env(parent: &[(OsString, OsString)]) -> Vec<(Vec<u8>, Vec<u8>)> {
        let mut cmd = std::process::Command::new("/usr/bin/env");
        cmd.arg("-0")
            .env_clear()
            .envs(parent.iter().map(|(k, v)| (k, v)));
        daemon_env(&mut cmd, None, parent);
        let out = cmd.output().unwrap();
        assert!(out.status.success());
        out.stdout
            .split(|b| *b == 0)
            .filter(|e| !e.is_empty())
            .map(|e| {
                let i = e.iter().position(|b| *b == b'=').unwrap();
                (e[..i].to_vec(), e[i + 1..].to_vec())
            })
            .collect()
    }

    /// Review P4-103-env: the daemon inherits every variable, UTF-8 or not,
    /// so a non-UTF-8 one listing the mount folder is cleaned too, byte by
    /// byte; UTF-8 ones keep the behaviour above.
    #[test]
    fn non_utf8_variables_lose_the_appimage_mount_too() {
        let os = |b: &[u8]| OsString::from_vec(b.to_vec());
        let parent: Vec<(OsString, OsString)> = vec![
            (os(b"APPDIR"), os(b"/tmp/.mount_blackuX/")),
            (
                os(b"MIXED"),
                os(b"/tmp/.mount_blackuX/usr/lib/\xff:/opt/caf\xe9:/tmp/.mount_blackuX"),
            ),
            (os(b"ONLY"), os(b"/tmp/.mount_blackuX/\xfe/x")),
            (os(b"ELSE"), os(b"/opt/\xff:/tmp/.mount_blackuXY/\xfe")),
            (os(b"K\xff"), os(b"/tmp/.mount_blackuX/bin:/usr/bin")),
            (
                os(b"PATH"),
                os(b"/tmp/.mount_blackuX/usr/bin:/usr/bin:/bin"),
            ),
            (os(b"LANG"), os(b"de_CH.UTF-8")),
        ];
        let got = child_env(&parent);
        let kv = |k: &[u8], v: &[u8]| (k.to_vec(), v.to_vec());
        let mut want = vec![
            kv(b"MIXED", b"/opt/caf\xe9"),
            kv(b"ELSE", b"/opt/\xff:/tmp/.mount_blackuXY/\xfe"),
            kv(b"K\xff", b"/usr/bin"),
            kv(b"PATH", b"/usr/bin:/bin"),
            kv(b"LANG", b"de_CH.UTF-8"),
        ];
        let mut got = got;
        got.sort();
        want.sort();
        assert_eq!(got, want);
    }

    /// A non-UTF-8 mount folder (APPDIR) is matched byte by byte as well.
    #[test]
    fn a_non_utf8_mount_folder_is_stripped() {
        let os = |b: &[u8]| OsString::from_vec(b.to_vec());
        let parent: Vec<(OsString, OsString)> = vec![
            (os(b"APPDIR"), os(b"/tmp/.mount_\xff")),
            (os(b"PATH"), os(b"/tmp/.mount_\xff/usr/bin:/usr/bin")),
            (os(b"XDG_DATA_DIRS"), os(b"/tmp/.mount_\xff/usr/share")),
        ];
        let got = child_env(&parent);
        assert_eq!(got, vec![(b"PATH".to_vec(), b"/usr/bin".to_vec())]);
    }

    #[tokio::test]
    async fn runs_in_the_home_folder() {
        let dir = tempfile::tempdir().unwrap();
        let home = tempfile::tempdir().unwrap();
        let out = dir.path().join("out");
        let bin = script(
            dir.path(),
            &format!("echo \"cwd=$(pwd)\" > {}\nsleep 2", out.display()),
        );
        spawn_daemon(
            &bin,
            &Launcher::Direct,
            &dir.path().join("d.log"),
            None,
            home.path(),
            Duration::from_millis(300),
        )
        .await
        .unwrap();
        let got = std::fs::read_to_string(&out).unwrap();
        let want = std::fs::canonicalize(home.path()).unwrap();
        assert!(got.contains(&format!("cwd={}", want.display())), "{got}");
    }

    #[tokio::test]
    async fn an_immediate_failure_is_reported_with_the_log() {
        let dir = tempfile::tempdir().unwrap();
        let bin = script(dir.path(), "echo boom >&2\nexit 3");
        let log = dir.path().join("daemon.log");
        let e = spawn_daemon(
            &bin,
            &Launcher::Direct,
            &log,
            None,
            dir.path(),
            Duration::from_millis(500),
        )
        .await
        .unwrap_err();
        assert_eq!(e.kind, "internal");
        assert!(
            e.message.contains("exited at once") && e.message.contains("daemon.log"),
            "{}",
            e.message
        );
        assert!(std::fs::read_to_string(&log).unwrap().contains("boom"));
    }

    #[tokio::test]
    async fn a_missing_program_is_a_usage_error() {
        let dir = tempfile::tempdir().unwrap();
        let e = spawn_daemon(
            &dir.path().join("nope"),
            &Launcher::Direct,
            &dir.path().join("l"),
            None,
            dir.path(),
            Duration::from_millis(100),
        )
        .await
        .unwrap_err();
        assert_eq!(e.kind, "usage");
        let not_exec = dir.path().join("plain");
        std::fs::write(&not_exec, "x").unwrap();
        let e = spawn_daemon(
            &not_exec,
            &Launcher::Direct,
            &dir.path().join("l"),
            None,
            dir.path(),
            Duration::from_millis(100),
        )
        .await
        .unwrap_err();
        assert_eq!(e.kind, "usage");
    }
}
