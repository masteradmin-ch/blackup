//! Where things live on this machine. The socket rule and the client
//! candidates must match internal/config (paths.go ResolvePaths/envOr,
//! socket.go) exactly: keep both in sync (v0.5.1 spec §3.1, §3.2).

use std::os::unix::fs::{FileTypeExt, MetadataExt};
use std::path::{Component, Path, PathBuf};

use tauri::Manager;

use crate::forward::{internal, ApiErr};

/// The daemon socket's file name in its runtime folder.
const SOCKET_NAME: &str = "blackup.sock";

/// The base of the per-user runtime folders on systemd hosts.
pub const RUN_USER_BASE: &str = "/run/user";

/// The environment the paths depend on. Tests build one by hand; the app
/// uses Env::from_process(). Empty variables count as unset.
#[derive(Debug, Clone, Default)]
pub struct Env {
    pub blackup_home: Option<String>,
    pub xdg_runtime_dir: Option<String>,
    pub xdg_state_home: Option<String>,
    pub xdg_config_home: Option<String>,
    /// Set when the GUI runs from an AppImage without FUSE (autostart must keep it).
    pub appimage_extract_and_run: Option<String>,
    pub home: PathBuf,
    pub cwd: PathBuf,
}

impl Env {
    pub fn from_process() -> Env {
        let var = |k: &str| std::env::var(k).ok().filter(|v| !v.is_empty());
        Env {
            blackup_home: var("BLACKUP_HOME"),
            xdg_runtime_dir: var("XDG_RUNTIME_DIR"),
            xdg_state_home: var("XDG_STATE_HOME"),
            xdg_config_home: var("XDG_CONFIG_HOME"),
            appimage_extract_and_run: var("APPIMAGE_EXTRACT_AND_RUN"),
            home: std::env::var_os("HOME")
                .map(PathBuf::from)
                .unwrap_or_else(|| PathBuf::from("/")),
            cwd: std::env::current_dir().unwrap_or_else(|_| PathBuf::from("/")),
        }
    }
}

/// Lexically cleaned absolute path, like Go's filepath.Abs/Clean.
pub fn clean(p: &Path) -> PathBuf {
    let mut out = PathBuf::from("/");
    for c in p.components() {
        match c {
            Component::Normal(n) => out.push(n),
            Component::ParentDir => {
                out.pop();
            }
            Component::RootDir | Component::CurDir | Component::Prefix(_) => {}
        }
    }
    out
}

/// envOr in internal/config/paths.go: unset, empty or relative values are
/// ignored (XDG Base Directory spec).
fn xdg(v: &Option<String>, def: PathBuf) -> PathBuf {
    match v {
        Some(s) if Path::new(s).is_absolute() => PathBuf::from(s),
        _ => def,
    }
}

/// BLACKUP_HOME as an absolute, clean path (test instances).
pub fn blackup_home(env: &Env) -> Option<PathBuf> {
    let b = env.blackup_home.as_deref().filter(|b| !b.is_empty())?;
    let p = Path::new(b);
    Some(if p.is_absolute() {
        clean(p)
    } else {
        clean(&env.cwd.join(p))
    })
}

/// The daemon's state folder (dir of state.json).
pub fn state_dir(env: &Env) -> PathBuf {
    if let Some(b) = blackup_home(env) {
        return b;
    }
    xdg(&env.xdg_state_home, env.home.join(".local").join("state")).join("blackup")
}

/// The runtime folder (spec §3.1): BLACKUP_HOME for test instances, else
/// XDG_RUNTIME_DIR when absolute and private_own_dir accepts it, else
/// run_user_base/<uid> when private_own_dir accepts it, else the state folder.
pub fn runtime_dir(env: &Env, uid: u32, run_user_base: &Path) -> PathBuf {
    if let Some(b) = blackup_home(env) {
        return b;
    }
    if let Some(x) = env
        .xdg_runtime_dir
        .as_deref()
        .filter(|x| Path::new(x).is_absolute())
    {
        // clean drops a trailing slash, which would make lstat follow a symlink
        let x = clean(Path::new(x));
        if private_own_dir(&x, uid) {
            return x;
        }
    }
    let d = run_user_base.join(uid.to_string());
    if private_own_dir(&d, uid) {
        return d;
    }
    state_dir(env)
}

/// Whether dir is a real folder (no symlink) owned by uid with no group or
/// other permission bits.
fn private_own_dir(dir: &Path, uid: u32) -> bool {
    match std::fs::symlink_metadata(dir) {
        Ok(m) => m.is_dir() && m.uid() == uid && m.mode() & 0o077 == 0,
        Err(_) => false,
    }
}

/// The daemon's API socket by the rule: candidate 1 of socket_candidates.
pub fn socket_path(env: &Env, uid: u32, run_user_base: &Path) -> PathBuf {
    runtime_dir(env, uid, run_user_base).join(SOCKET_NAME)
}

/// The clients' ordered candidates without duplicates (spec §3.2): the
/// rule's socket, the /run/user one if its folder qualifies, the state
/// folder's. Exactly one with BLACKUP_HOME.
pub fn socket_candidates(env: &Env, uid: u32, run_user_base: &Path) -> Vec<PathBuf> {
    let mut cands = vec![socket_path(env, uid, run_user_base)];
    if blackup_home(env).is_some() {
        return cands;
    }
    let mut add = |p: PathBuf| {
        if !cands.contains(&p) {
            cands.push(p);
        }
    };
    let d = run_user_base.join(uid.to_string());
    if private_own_dir(&d, uid) {
        add(d.join(SOCKET_NAME));
    }
    add(state_dir(env).join(SOCKET_NAME));
    cands
}

/// Why a client refuses to connect to the primary socket when no candidate
/// answered (spec §3.2): it exists but is not a socket owned by the current
/// user. Mirrors internal/config UnsafeSocketError.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct UnsafeSocket {
    pub path: PathBuf,
    pub reason: String,
}

impl std::fmt::Display for UnsafeSocket {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        write!(f, "socket {} {}", self.path.display(), self.reason)
    }
}

/// The first candidate whose file is a socket owned by uid (lstat; anything
/// else is skipped without a connect) and where a connect succeeds. When none
/// answers: cands[0], so errors name the primary socket as before, but only
/// when cands[0] does not exist or is an own socket; otherwise UnsafeSocket,
/// so the GUI never connects to it. The probe is a non-blocking connect that
/// answers at once, well below the spec's 1 s per candidate.
pub fn pick_socket(cands: &[PathBuf], uid: u32) -> Result<PathBuf, UnsafeSocket> {
    pick_socket_with(cands, uid, |p| connect_nonblocking(p).map(drop))
}

/// connect(2) on a non-blocking Unix socket: it either connects at once or
/// fails at once (EAGAIN on a full backlog, ECONNREFUSED on a stale file),
/// never waits for the peer. std's UnixStream::connect blocks while the
/// listener's backlog is full.
fn connect_nonblocking(p: &Path) -> std::io::Result<std::os::fd::OwnedFd> {
    use std::os::fd::{AsRawFd, FromRawFd, OwnedFd};
    use std::os::unix::ffi::OsStrExt;
    let path = p.as_os_str().as_bytes();
    // SAFETY: sockaddr_un is plain old data; all zeroes is a valid value.
    let mut addr: libc::sockaddr_un = unsafe { std::mem::zeroed() };
    if path.is_empty() || path.len() >= addr.sun_path.len() || path.contains(&0) {
        return Err(std::io::Error::from(std::io::ErrorKind::InvalidInput));
    }
    addr.sun_family = libc::AF_UNIX as libc::sa_family_t;
    for (d, s) in addr.sun_path.iter_mut().zip(path) {
        *d = *s as libc::c_char;
    }
    // SAFETY: socket(2) has no memory preconditions; the result is checked.
    let fd = unsafe {
        libc::socket(
            libc::AF_UNIX,
            libc::SOCK_STREAM | libc::SOCK_NONBLOCK | libc::SOCK_CLOEXEC,
            0,
        )
    };
    if fd < 0 {
        return Err(std::io::Error::last_os_error());
    }
    // SAFETY: fd is a fresh descriptor owned by nobody else.
    let fd = unsafe { OwnedFd::from_raw_fd(fd) };
    // SAFETY: addr is a valid, NUL-terminated sockaddr_un of the given size.
    let r = unsafe {
        libc::connect(
            fd.as_raw_fd(),
            std::ptr::addr_of!(addr).cast::<libc::sockaddr>(),
            std::mem::size_of::<libc::sockaddr_un>() as libc::socklen_t,
        )
    };
    if r != 0 {
        return Err(std::io::Error::last_os_error());
    }
    Ok(fd)
}

fn pick_socket_with(
    cands: &[PathBuf],
    uid: u32,
    mut dial: impl FnMut(&Path) -> std::io::Result<()>,
) -> Result<PathBuf, UnsafeSocket> {
    for c in cands {
        let own_socket = std::fs::symlink_metadata(c)
            .map(|m| m.file_type().is_socket() && m.uid() == uid)
            .unwrap_or(false);
        if own_socket && dial(c).is_ok() {
            return Ok(c.clone());
        }
    }
    let Some(first) = cands.first() else {
        return Ok(PathBuf::new());
    };
    check_primary(first, uid)?;
    Ok(first.clone())
}

/// check_primary accepts a missing file (ENOENT) or a socket owned by uid.
fn check_primary(c: &Path, uid: u32) -> Result<(), UnsafeSocket> {
    let unsafe_socket = |reason: String| UnsafeSocket {
        path: c.to_path_buf(),
        reason,
    };
    match std::fs::symlink_metadata(c) {
        Err(e) if e.kind() == std::io::ErrorKind::NotFound => Ok(()),
        Err(e) => Err(unsafe_socket(format!("cannot be checked: {e}"))),
        Ok(m) if !m.file_type().is_socket() => Err(unsafe_socket("is not a socket".into())),
        Ok(m) if m.uid() != uid => Err(unsafe_socket("belongs to another user".into())),
        Ok(_) => Ok(()),
    }
}

/// The socket the GUI talks to right now, decided per connection (spec
/// §3.2): the process environment, the real uid and /run/user.
pub fn resolve_socket() -> Result<PathBuf, UnsafeSocket> {
    let env = Env::from_process();
    // SAFETY: getuid has no preconditions and cannot fail.
    let uid = unsafe { libc::getuid() };
    pick_socket(&socket_candidates(&env, uid, Path::new(RUN_USER_BASE)), uid)
}

fn config_home(env: &Env) -> PathBuf {
    xdg(&env.xdg_config_home, env.home.join(".config"))
}

/// The GUI's settings (spec 5.1).
pub fn gui_settings_path(env: &Env) -> PathBuf {
    match blackup_home(env) {
        Some(b) => b.join("gui").join("gui.json"),
        None => config_home(env).join("blackup").join("gui.json"),
    }
}

/// What the GUI already notified (spec 5.1).
pub fn gui_state_path(env: &Env) -> PathBuf {
    match blackup_home(env) {
        Some(b) => b.join("gui").join("gui-state.json"),
        None => state_dir(env).join("gui-state.json"),
    }
}

/// The XDG autostart entry; test instances keep theirs where no desktop reads it.
pub fn autostart_path(env: &Env) -> PathBuf {
    match blackup_home(env) {
        Some(b) => b.join("gui").join("blackup-gui.desktop"),
        None => config_home(env)
            .join("autostart")
            .join("blackup-gui.desktop"),
    }
}

/// Where a daemon started by the GUI (no systemd) writes its output.
pub fn daemon_log_path(env: &Env) -> PathBuf {
    state_dir(env).join("daemon.log")
}

pub fn default_blackup_path(env: &Env) -> PathBuf {
    match blackup_home(env) {
        Some(b) => b.join("bin").join("blackup"),
        None => env.home.join(".local").join("bin").join("blackup"),
    }
}

/// Whether this device runs on a battery, so that the window shows it as a laptop.
#[tauri::command(async)] // off the main thread: some drivers answer slowly
pub fn has_battery() -> bool {
    battery_in(Path::new("/sys/class/power_supply"))
}

/// A mouse or headset has a battery too; the kernel gives it the scope "Device".
fn battery_in(dir: &Path) -> bool {
    let Ok(entries) = std::fs::read_dir(dir) else {
        return false;
    };
    entries.flatten().any(|e| {
        let is = |file: &str, want: &str| {
            std::fs::read_to_string(e.path().join(file)).is_ok_and(|s| s.trim() == want)
        };
        is("type", "Battery") && !is("scope", "Device")
    })
}

/// The first free path for `name` in the folder `dir`, or else in the user's
/// Downloads folder: `name`, then `name_2` and so on. None without that folder.
/// It creates nothing: the daemon does, and refuses if the name is taken by
/// then.
#[tauri::command(async)] // off the main thread: the folder may be on a slow disk
pub fn download_target(
    app: tauri::AppHandle,
    name: String,
    dir: Option<String>,
) -> Result<Option<String>, ApiErr> {
    let dir = match dir {
        Some(d) => chosen(d),
        None => downloads(app.path().download_dir().ok(), &Env::from_process().home),
    };
    let Some(dir) = dir else {
        return Ok(None);
    };
    // a path that is not UTF-8 cannot be sent to the daemon
    Ok(free_in(&dir, &name)?.to_str().map(String::from))
}

/// The folder that the person has chosen, if it is one.
fn chosen(dir: String) -> Option<PathBuf> {
    Some(PathBuf::from(dir)).filter(|d| d.is_absolute() && d.is_dir())
}

/// The configured folder, else ~/Downloads. The home folder itself means that
/// there is none (xdg-user-dirs).
fn downloads(configured: Option<PathBuf>, home: &Path) -> Option<PathBuf> {
    match configured {
        Some(d) if clean(&d) == clean(home) => None,
        Some(d) => Some(d),
        None => Some(home.join("Downloads")),
    }
    .filter(|d| d.is_absolute() && d.is_dir())
}

fn free_in(dir: &Path, name: &str) -> Result<PathBuf, ApiErr> {
    if matches!(name, "" | "." | "..") || name.contains(['/', '\0']) {
        return Err(ApiErr::new("usage", "not a plain name"));
    }
    for n in 1..=1000 {
        let path = dir.join(if n == 1 {
            name.to_string()
        } else {
            format!("{name}_{n}")
        });
        // a link that leads nowhere is in the way too
        match std::fs::symlink_metadata(&path) {
            Err(e) if e.kind() == std::io::ErrorKind::NotFound => return Ok(path),
            Err(e) => return Err(internal(e)),
            Ok(_) => {}
        }
    }
    Err(ApiErr::new("conflict", "too many copies with this name"))
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::path::PathBuf;

    fn env() -> Env {
        Env {
            home: PathBuf::from("/home/u"),
            cwd: PathBuf::from("/work"),
            ..Env::default()
        }
    }

    /// A /run/user base that never exists: the rule falls through to the state folder.
    const NO_RUN_USER: &str = "/nonexistent/run/user";

    fn sock(e: &Env) -> PathBuf {
        socket_path(e, 1000, Path::new(NO_RUN_USER))
    }

    fn uid() -> u32 {
        // SAFETY: getuid has no preconditions and cannot fail.
        unsafe { libc::getuid() }
    }

    /// Creates base/<uid> with mode perm and returns it.
    fn user_dir(base: &Path, uid: u32, perm: u32) -> PathBuf {
        use std::os::unix::fs::PermissionsExt;
        let d = base.join(uid.to_string());
        std::fs::create_dir(&d).unwrap();
        std::fs::set_permissions(&d, std::fs::Permissions::from_mode(perm)).unwrap();
        d
    }

    /// A new folder with mode 0700, one the socket rule accepts as a
    /// runtime folder (mirrors privateDir in internal/config).
    fn private_dir() -> tempfile::TempDir {
        use std::os::unix::fs::PermissionsExt;
        let d = tempfile::tempdir().unwrap();
        std::fs::set_permissions(d.path(), std::fs::Permissions::from_mode(0o700)).unwrap();
        d
    }

    /// A live unix listener at path: connects land in its backlog, no
    /// accept needed for the probe.
    fn listen(path: &Path) -> std::os::unix::net::UnixListener {
        std::os::unix::net::UnixListener::bind(path).unwrap()
    }

    #[test]
    fn a_battery_is_this_devices_own() {
        let dir = tempfile::tempdir().unwrap();
        let supply = |name: &str, files: &[(&str, &str)]| {
            let d = dir.path().join(name);
            std::fs::create_dir(&d).unwrap();
            for (file, text) in files {
                std::fs::write(d.join(file), format!("{text}\n")).unwrap();
            }
        };
        assert!(!battery_in(&dir.path().join("missing")));
        assert!(!battery_in(dir.path()));
        supply("AC", &[("type", "Mains")]);
        supply(
            "hidpp_battery_0",
            &[("type", "Battery"), ("scope", "Device")],
        );
        assert!(!battery_in(dir.path()));
        supply("BAT0", &[("type", "Battery")]);
        assert!(battery_in(dir.path()));
        std::fs::write(dir.path().join("BAT0/scope"), "System\n").unwrap();
        assert!(battery_in(dir.path()));
    }

    #[test]
    fn a_free_name_in_a_folder() {
        let dir = tempfile::tempdir().unwrap();
        let free = |name: &str| free_in(dir.path(), name).unwrap();
        let name = "docs_2026-12-20_10-41";
        assert_eq!(free(name), dir.path().join(name));
        assert_eq!(free(name), dir.path().join(name)); // it created nothing
        std::fs::create_dir(dir.path().join(name)).unwrap();
        assert_eq!(free(name), dir.path().join(format!("{name}_2")));
        std::os::unix::fs::symlink("nowhere", dir.path().join(format!("{name}_2"))).unwrap();
        assert_eq!(free(name), dir.path().join(format!("{name}_3")));
        std::fs::write(dir.path().join("file"), "").unwrap();
        assert_eq!(free("file"), dir.path().join("file_2"));
        assert_eq!(free("..x"), dir.path().join("..x"));
    }

    #[test]
    fn a_chosen_folder_must_be_one() {
        let dir = tempfile::tempdir().unwrap();
        let file = dir.path().join("f");
        std::fs::write(&file, "").unwrap();
        let text = |p: &Path| p.to_str().unwrap().to_string();
        assert_eq!(chosen(text(dir.path())), Some(dir.path().to_path_buf()));
        assert_eq!(chosen(text(&file)), None);
        assert_eq!(chosen(text(&dir.path().join("gone"))), None);
        assert_eq!(chosen(".".into()), None);
    }

    #[test]
    fn only_a_plain_name_gets_a_target() {
        let dir = tempfile::tempdir().unwrap();
        for name in ["", ".", "..", "a/b", "/etc", "../x", "x/", "a\0b"] {
            assert_eq!(
                free_in(dir.path(), name).unwrap_err().kind,
                "usage",
                "{name:?}"
            );
        }
        assert_eq!(
            free_in(dir.path(), &"x".repeat(300)).unwrap_err().kind,
            "internal"
        );
    }

    #[test]
    fn the_downloads_folder() {
        let home = tempfile::tempdir().unwrap();
        let home = home.path();
        let other = home.join("Heruntergeladen");
        assert_eq!(downloads(None, home), None);
        assert_eq!(downloads(Some(other.clone()), home), None);
        std::fs::create_dir(home.join("Downloads")).unwrap();
        std::fs::create_dir(&other).unwrap();
        assert_eq!(downloads(None, home), Some(home.join("Downloads")));
        assert_eq!(downloads(Some(other.clone()), home), Some(other));
        assert_eq!(downloads(Some(home.join("")), home), None); // switched off
        assert_eq!(downloads(Some(PathBuf::from("Downloads")), home), None);
        std::fs::write(home.join("file"), "").unwrap();
        assert_eq!(downloads(Some(home.join("file")), home), None);
    }

    #[test]
    fn socket_defaults_to_the_state_dir_without_runtime_dir() {
        assert_eq!(
            sock(&env()),
            PathBuf::from("/home/u/.local/state/blackup/blackup.sock")
        );
    }

    #[test]
    fn socket_uses_an_absolute_runtime_dir() {
        let x = private_dir();
        let e = Env {
            xdg_runtime_dir: Some(x.path().to_str().unwrap().into()),
            ..env()
        };
        assert_eq!(
            socket_path(&e, uid(), Path::new(NO_RUN_USER)),
            x.path().join("blackup.sock")
        );
    }

    #[test]
    fn relative_xdg_dirs_are_ignored() {
        let e = Env {
            xdg_runtime_dir: Some("run".into()),
            xdg_state_home: Some("state".into()),
            ..env()
        };
        assert_eq!(
            sock(&e),
            PathBuf::from("/home/u/.local/state/blackup/blackup.sock")
        );
    }

    #[test]
    fn socket_falls_back_to_xdg_state_home() {
        let e = Env {
            xdg_state_home: Some("/data/state".into()),
            ..env()
        };
        assert_eq!(sock(&e), PathBuf::from("/data/state/blackup/blackup.sock"));
        assert_eq!(state_dir(&e), PathBuf::from("/data/state/blackup"));
    }

    #[test]
    fn blackup_home_wins_over_everything() {
        let base = tempfile::tempdir().unwrap();
        user_dir(base.path(), uid(), 0o700);
        let e = Env {
            blackup_home: Some("/t/home/".into()),
            xdg_runtime_dir: Some("/run/user/1000".into()),
            ..env()
        };
        assert_eq!(
            socket_path(&e, uid(), base.path()),
            PathBuf::from("/t/home/blackup.sock")
        );
        assert_eq!(
            socket_candidates(&e, uid(), base.path()),
            vec![PathBuf::from("/t/home/blackup.sock")]
        );
        assert_eq!(state_dir(&e), PathBuf::from("/t/home"));
    }

    #[test]
    fn runtime_dir_xdg() {
        let base = tempfile::tempdir().unwrap();
        user_dir(base.path(), uid(), 0o700);
        let x = private_dir();
        let xs = x.path().to_str().unwrap();
        let e = Env {
            xdg_runtime_dir: Some(xs.into()),
            ..env()
        };
        assert_eq!(runtime_dir(&e, uid(), base.path()), x.path());
        let e = Env {
            xdg_runtime_dir: Some(format!("{xs}/")),
            ..env()
        };
        assert_eq!(runtime_dir(&e, uid(), base.path()), x.path());
        let e = Env {
            xdg_runtime_dir: Some("x".into()),
            ..env()
        };
        assert_eq!(
            runtime_dir(&e, uid(), Path::new(NO_RUN_USER)),
            PathBuf::from("/home/u/.local/state/blackup")
        );
    }

    /// S2: XDG_RUNTIME_DIR passes the same check as /run/user/<uid> (a real
    /// folder of the uid, no group/other bits); otherwise rules 2/3 apply.
    #[test]
    fn runtime_dir_xdg_rejected() {
        use std::os::unix::fs::PermissionsExt;
        let state = PathBuf::from("/home/u/.local/state/blackup");
        let none = Path::new(NO_RUN_USER);
        let with = |x: &str| Env {
            xdg_runtime_dir: Some(x.into()),
            ..env()
        };
        // foreign owner: the folder is ours, so ask for another uid
        let x = private_dir();
        let xs = x.path().to_str().unwrap();
        assert_eq!(runtime_dir(&with(xs), uid() + 1, none), state);
        // group/other bits
        let x = private_dir();
        std::fs::set_permissions(x.path(), std::fs::Permissions::from_mode(0o755)).unwrap();
        let xs = x.path().to_str().unwrap();
        assert_eq!(runtime_dir(&with(xs), uid(), none), state);
        // symlink to a private folder, also with a trailing slash
        let real = private_dir();
        let links = tempfile::tempdir().unwrap();
        let link = links.path().join("link");
        std::os::unix::fs::symlink(real.path(), &link).unwrap();
        let ls = link.to_str().unwrap();
        assert_eq!(runtime_dir(&with(ls), uid(), none), state);
        assert_eq!(runtime_dir(&with(&format!("{ls}/")), uid(), none), state);
        // missing
        assert_eq!(runtime_dir(&with("/nonexistent/xdg"), uid(), none), state);
        // falls through to run/user
        let base = tempfile::tempdir().unwrap();
        let d = user_dir(base.path(), uid(), 0o700);
        assert_eq!(runtime_dir(&with(xs), uid(), base.path()), d);
    }

    /// Review focus 2: the hub's service user via sudo -u has no
    /// XDG_RUNTIME_DIR but a systemd-managed /run/user/<uid>.
    #[test]
    fn runtime_dir_run_user() {
        let base = tempfile::tempdir().unwrap();
        let d = user_dir(base.path(), uid(), 0o700);
        assert_eq!(runtime_dir(&env(), uid(), base.path()), d);
        assert_eq!(
            socket_path(&env(), uid(), base.path()),
            d.join("blackup.sock")
        );
    }

    #[test]
    fn runtime_dir_run_user_rejected() {
        let state = PathBuf::from("/home/u/.local/state/blackup");
        // group/other bits
        let base = tempfile::tempdir().unwrap();
        user_dir(base.path(), uid(), 0o755);
        assert_eq!(runtime_dir(&env(), uid(), base.path()), state);
        // symlink to a private folder: the target alone would pass, so the
        // case isolates the symlink check (T1)
        let base = tempfile::tempdir().unwrap();
        let other = tempfile::tempdir().unwrap();
        let real = user_dir(other.path(), uid(), 0o700);
        std::os::unix::fs::symlink(&real, base.path().join(uid().to_string())).unwrap();
        assert_eq!(runtime_dir(&env(), uid(), base.path()), state);
        // foreign owner: the folder is ours, so ask for another uid
        let base = tempfile::tempdir().unwrap();
        let d = user_dir(base.path(), uid(), 0o700);
        std::fs::rename(&d, base.path().join((uid() + 1).to_string())).unwrap();
        assert_eq!(runtime_dir(&env(), uid() + 1, base.path()), state);
        // missing
        let base = tempfile::tempdir().unwrap();
        assert_eq!(runtime_dir(&env(), uid(), base.path()), state);
        // regular file
        std::fs::write(base.path().join(uid().to_string()), b"").unwrap();
        assert_eq!(runtime_dir(&env(), uid(), base.path()), state);
    }

    #[test]
    fn socket_candidates_order_and_dedup() {
        let base = tempfile::tempdir().unwrap();
        let run = user_dir(base.path(), uid(), 0o700);
        let own = run.join("blackup.sock");
        let state = PathBuf::from("/x/state/blackup/blackup.sock");
        let with = |xdg: Option<&str>| Env {
            xdg_runtime_dir: xdg.map(String::from),
            xdg_state_home: Some("/x/state".into()),
            ..env()
        };
        let run_s = run.to_str().unwrap();
        assert_eq!(
            socket_candidates(&with(Some(run_s)), uid(), base.path()),
            vec![own.clone(), state.clone()]
        );
        let other = private_dir();
        assert_eq!(
            socket_candidates(&with(other.path().to_str()), uid(), base.path()),
            vec![
                other.path().join("blackup.sock"),
                own.clone(),
                state.clone()
            ]
        );
        assert_eq!(
            socket_candidates(&with(None), uid(), base.path()),
            vec![own, state.clone()]
        );
        // no qualifying /run/user folder: the state socket only once
        assert_eq!(
            socket_candidates(&with(None), uid(), Path::new(NO_RUN_USER)),
            vec![state]
        );
    }

    #[test]
    fn pick_socket_prefers_live_own_socket() {
        let dir = tempfile::tempdir().unwrap();
        let missing = dir.path().join("missing.sock");
        let file = dir.path().join("file.sock");
        std::fs::write(&file, b"").unwrap();
        let live = dir.path().join("live.sock");
        let _ln = listen(&live);
        let cands = [missing, file, live.clone()];
        let mut dialed = vec![];
        let got = pick_socket_with(&cands, uid(), |p| {
            dialed.push(p.to_path_buf());
            std::os::unix::net::UnixStream::connect(p).map(drop)
        });
        assert_eq!(got, Ok(live.clone()));
        // missing and non-socket files are skipped without a connect
        assert_eq!(dialed, vec![live.clone()]);
        assert_eq!(pick_socket(&cands, uid()), Ok(live));
    }

    /// A wedged daemon whose accept backlog is full must not hang the probe
    /// (spec §3.2: at most 1 s per candidate); a blocking connect would wait.
    #[test]
    fn pick_socket_does_not_block_on_a_full_backlog() {
        use std::os::fd::AsRawFd;
        let dir = tempfile::tempdir().unwrap();
        let full = dir.path().join("full.sock");
        let ln = listen(&full);
        // SAFETY: plain listen(2) on a valid listening socket: shrink the backlog.
        assert_eq!(unsafe { libc::listen(ln.as_raw_fd(), 0) }, 0);
        let mut held = vec![];
        while let Ok(c) = probe_with_stream(&full) {
            held.push(c);
            assert!(held.len() < 64, "backlog never filled");
        }
        let (tx, rx) = std::sync::mpsc::channel();
        let cands = vec![full.clone()];
        std::thread::spawn(move || tx.send(pick_socket(&cands, uid())).unwrap());
        let got = rx
            .recv_timeout(std::time::Duration::from_secs(2))
            .expect("probe blocked on a full backlog");
        assert_eq!(got, Ok(full)); // none answered: the first candidate
    }

    /// A non-blocking connect that keeps the connection open.
    fn probe_with_stream(p: &Path) -> std::io::Result<std::os::unix::net::UnixStream> {
        connect_nonblocking(p).map(std::os::unix::net::UnixStream::from)
    }

    #[test]
    fn pick_socket_falls_back_to_first() {
        let dir = tempfile::tempdir().unwrap();
        let first = dir.path().join("first.sock");
        // a stale socket file nobody listens on
        let stale = dir.path().join("stale.sock");
        stale_socket(&stale);
        assert_eq!(
            pick_socket(&[first.clone(), stale], uid()),
            Ok(first.clone())
        );
        // Review focus 3: a live socket of another owner is never connected to
        let live = dir.path().join("live.sock");
        let _ln = listen(&live);
        let mut dialed = false;
        let got = pick_socket_with(&[first.clone(), live], uid() + 1, |_| {
            dialed = true;
            Ok(())
        });
        assert_eq!(got, Ok(first));
        assert!(!dialed, "dialed a foreign-owned socket");
        assert_eq!(pick_socket(&[], uid()), Ok(PathBuf::new()));
    }

    /// A socket file at path that nobody ever listened on: mknod creates
    /// the node without any socket, so no listening fd exists that a child
    /// forked by another test (daemon.rs, pre_exec) could inherit until
    /// exec; a connect always gets ECONNREFUSED.
    fn stale_socket(path: &Path) {
        use std::os::unix::ffi::OsStrExt;
        let c = std::ffi::CString::new(path.as_os_str().as_bytes()).unwrap();
        // SAFETY: c is a valid NUL-terminated path; mknod has no other preconditions.
        let r = unsafe { libc::mknod(c.as_ptr(), libc::S_IFSOCK | 0o600, 0) };
        assert_eq!(
            r,
            0,
            "mknod {}: {}",
            path.display(),
            std::io::Error::last_os_error()
        );
    }

    /// S1: nothing answered and the primary socket is an own stale socket:
    /// returned as before, so the GUI reports "daemon not running".
    #[test]
    fn pick_socket_own_stale_first() {
        let dir = tempfile::tempdir().unwrap();
        let first = dir.path().join("first.sock");
        stale_socket(&first);
        assert_eq!(pick_socket(std::slice::from_ref(&first), uid()), Ok(first));
    }

    /// S1: a live socket of another user at candidate 1 with no live
    /// fallback is refused with a typed error, never dialed.
    #[test]
    fn pick_socket_foreign_first_not_dialed() {
        let dir = tempfile::tempdir().unwrap();
        let first = dir.path().join("first.sock");
        let _ln = listen(&first);
        let mut dialed = false;
        let got = pick_socket_with(
            &[first.clone(), dir.path().join("state.sock")],
            uid() + 1,
            |_| {
                dialed = true;
                Ok(())
            },
        );
        let e = got.unwrap_err();
        assert_eq!(e.path, first);
        assert_eq!(
            e.to_string(),
            format!("socket {} belongs to another user", first.display())
        );
        assert!(!dialed, "dialed a foreign-owned socket");
    }

    /// S1: a regular file at candidate 1 is refused, never dialed.
    #[test]
    fn pick_socket_regular_file_first_not_dialed() {
        let dir = tempfile::tempdir().unwrap();
        let first = dir.path().join("first.sock");
        std::fs::write(&first, b"").unwrap();
        let mut dialed = false;
        let got = pick_socket_with(std::slice::from_ref(&first), uid(), |_| {
            dialed = true;
            Ok(())
        });
        assert_eq!(
            got.unwrap_err().to_string(),
            format!("socket {} is not a socket", first.display())
        );
        assert!(!dialed, "dialed a regular file");
    }

    /// S1: a symlink at candidate 1 (even to an own live socket) is not a socket.
    #[test]
    fn pick_socket_symlink_first_not_dialed() {
        let dir = tempfile::tempdir().unwrap();
        let live = dir.path().join("live.sock");
        let _ln = listen(&live);
        let first = dir.path().join("first.sock");
        std::os::unix::fs::symlink(&live, &first).unwrap();
        let e = pick_socket(&[first], uid()).unwrap_err();
        assert_eq!(e.reason, "is not a socket");
    }

    #[test]
    fn relative_blackup_home_is_made_absolute_and_clean() {
        let e = Env {
            blackup_home: Some("./a/../tst".into()),
            ..env()
        };
        assert_eq!(blackup_home(&e), Some(PathBuf::from("/work/tst")));
        assert_eq!(sock(&e), PathBuf::from("/work/tst/blackup.sock"));
    }

    #[test]
    fn empty_blackup_home_counts_as_unset() {
        let e = Env {
            blackup_home: Some(String::new()),
            ..env()
        };
        assert_eq!(blackup_home(&e), None);
    }

    #[test]
    fn gui_files_follow_xdg() {
        let e = Env {
            xdg_config_home: Some("/cfg".into()),
            ..env()
        };
        assert_eq!(
            gui_settings_path(&e),
            PathBuf::from("/cfg/blackup/gui.json")
        );
        assert_eq!(
            autostart_path(&e),
            PathBuf::from("/cfg/autostart/blackup-gui.desktop")
        );
        assert_eq!(
            gui_state_path(&e),
            PathBuf::from("/home/u/.local/state/blackup/gui-state.json")
        );
        assert_eq!(
            daemon_log_path(&e),
            PathBuf::from("/home/u/.local/state/blackup/daemon.log")
        );
        assert_eq!(
            default_blackup_path(&e),
            PathBuf::from("/home/u/.local/bin/blackup")
        );
    }

    #[test]
    fn gui_files_default_to_home() {
        assert_eq!(
            gui_settings_path(&env()),
            PathBuf::from("/home/u/.config/blackup/gui.json")
        );
        assert_eq!(
            autostart_path(&env()),
            PathBuf::from("/home/u/.config/autostart/blackup-gui.desktop")
        );
    }

    #[test]
    fn test_instances_keep_gui_files_under_blackup_home() {
        let e = Env {
            blackup_home: Some("/t".into()),
            xdg_config_home: Some("/cfg".into()),
            ..env()
        };
        assert_eq!(gui_settings_path(&e), PathBuf::from("/t/gui/gui.json"));
        assert_eq!(gui_state_path(&e), PathBuf::from("/t/gui/gui-state.json"));
        assert_eq!(
            autostart_path(&e),
            PathBuf::from("/t/gui/blackup-gui.desktop")
        );
        assert_eq!(daemon_log_path(&e), PathBuf::from("/t/daemon.log"));
        assert_eq!(default_blackup_path(&e), PathBuf::from("/t/bin/blackup"));
    }
}
