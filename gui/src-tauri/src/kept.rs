//! "Open folder" at the message about ignored files that were kept: shows one
//! of the folders into which the daemon moved them (internal/aside) in the
//! file manager. It opens nothing else, whatever path the window hands over.

use std::ffi::OsString;
use std::io::ErrorKind;
use std::path::{Path, PathBuf};
use std::process::{Command, Stdio};
use std::sync::mpsc;
use std::time::Duration;

use crate::daemon;
use crate::forward::{internal, ApiErr};
use crate::platform::clean;

/// Where the daemon puts the sets, below the folder of the pool.
const PARENTS: [&str; 2] = [".stversions", ".blackup-ignored"];

/// xdg-open ends with an error at once if there is no file manager.
const FAILS_WITHIN: Duration = Duration::from_millis(1500);

fn refused() -> ApiErr {
    ApiErr::new("refused", "this is not a folder with files that were kept")
        .with_code("folder_refused")
}

/// Whether `name` is written like the name of a set: 20261231-120000.
fn is_stamp(name: &str) -> bool {
    name.len() == 15
        && name.bytes().enumerate().all(|(i, b)| match i {
            8 => b == b'-',
            _ => b.is_ascii_digit(),
        })
}

/// The folder at `path` if it is a set that is there. A link counts as none:
/// it could lead anywhere. The folder of the pool itself may be behind one.
fn checked(path: &str) -> Result<PathBuf, ApiErr> {
    let folder = PathBuf::from(path);
    // written as the daemon writes it, so without "..", "." and "//"
    let plain = clean(&folder).as_os_str() == folder.as_os_str();
    let stamp = folder.file_name().and_then(|n| n.to_str());
    let parents = PARENTS.iter().collect::<PathBuf>();
    let below = folder.parent().is_some_and(|p| p.ends_with(parents));
    if !plain || !below || !stamp.is_some_and(is_stamp) {
        return Err(refused());
    }
    // the set, .blackup-ignored and .stversions
    for dir in folder.ancestors().take(1 + PARENTS.len()) {
        match std::fs::symlink_metadata(dir) {
            Ok(m) if m.is_dir() => {}
            Ok(_) => return Err(refused()),
            Err(e) if e.kind() == ErrorKind::NotFound => {
                return Err(ApiErr::new("not_found", "the folder is not there any more")
                    .with_code("folder_gone"))
            }
            Err(e) => return Err(internal(format!("{}: {e}", dir.display()))),
        }
    }
    Ok(folder)
}

/// The command that opens `folder`, an absolute path and so never an option.
/// `parent` is the GUI's environment; the program gets it as the daemon does,
/// without what the AppImage has set. The AppImage keeps no earlier values, so
/// there are none to put back.
fn opener(program: &Path, folder: &Path, parent: &[(OsString, OsString)]) -> Command {
    let mut cmd = Command::new(program);
    cmd.arg(folder)
        .current_dir("/") // not in the mount folder of the AppImage
        .env_clear()
        .envs(parent.iter().map(|(k, v)| (k, v)))
        .stdin(Stdio::null())
        .stdout(Stdio::null())
        .stderr(Stdio::null());
    daemon::daemon_env(&mut cmd, None, parent);
    daemon::own_session(&mut cmd);
    cmd
}

/// Starts the command and returns its process ID. An error that it ends with
/// within FAILS_WITHIN is returned; its end is not waited for any longer: some
/// desktops keep xdg-open running as long as the file manager.
fn start(mut cmd: Command) -> Result<u32, ApiErr> {
    let program = Path::new(cmd.get_program()).display().to_string();
    let mut child = cmd
        .spawn()
        .map_err(|e| internal(format!("cannot start {program}: {e}")))?;
    let pid = child.id();
    let (ended, end) = mpsc::channel();
    // reap it whenever it ends, so it never stays a zombie of the GUI
    std::thread::spawn(move || {
        if let Ok(st) = child.wait() {
            let _ = ended.send(st); // nobody listens after FAILS_WITHIN
        }
    });
    match end.recv_timeout(FAILS_WITHIN) {
        Ok(st) if !st.success() => Err(internal(format!("{program} ended with {st}"))),
        _ => Ok(pid),
    }
}

/// Opens the folder `path` in the file manager.
#[tauri::command]
pub async fn open_kept_folder(path: String) -> Result<(), ApiErr> {
    // on a thread for this: the folder may be on a slow disk, and start waits
    tauri::async_runtime::spawn_blocking(move || {
        let folder = checked(&path)?;
        start(opener(
            Path::new("xdg-open"),
            &folder,
            &daemon::parent_env(),
        ))
        .map(|_| ())
    })
    .await
    .map_err(internal)?
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::test_support::write_executable;
    use std::fs;
    use std::os::unix::fs::symlink;
    use std::time::Instant;

    const SET: &str = ".stversions/.blackup-ignored/20261231-120000";

    /// A pool with one set in it.
    fn pool() -> (tempfile::TempDir, PathBuf) {
        let dir = tempfile::tempdir().unwrap();
        let set = dir.path().join(SET);
        fs::create_dir_all(&set).unwrap();
        (dir, set)
    }

    fn code(path: impl AsRef<Path>) -> String {
        let e = checked(path.as_ref().to_str().unwrap()).unwrap_err();
        e.code.unwrap_or(e.kind)
    }

    #[test]
    fn a_set_is_opened() {
        let (_dir, set) = pool();
        assert_eq!(checked(set.to_str().unwrap()).unwrap(), set);
    }

    #[test]
    fn any_other_path_is_refused() {
        let (dir, set) = pool();
        let d = dir.path().display().to_string();
        for sub in [
            "20261231-120000/House",
            "other",
            "20261231-12000",
            "20261231-1200000",
            "20261231_120000",
            "2026123a-120000",
        ] {
            fs::create_dir_all(set.with_file_name(sub)).unwrap();
        }
        fs::create_dir_all(dir.path().join("x/.blackup-ignored/20261231-120000")).unwrap();
        fs::create_dir_all(
            dir.path()
                .join("a.stversions/.blackup-ignored/20261231-120000"),
        )
        .unwrap();
        for p in [
            String::new(),
            "/".into(),
            SET.into(),
            format!("file://{d}/{SET}"),
            d.clone(),
            format!("{d}/.stversions/.blackup-ignored"),
            format!("{d}/{SET}/"),
            format!("{d}/{SET}/House"),
            format!("{d}/{SET}/.."),
            format!("{d}/{SET}/../20261231-120000"),
            format!("{d}/x/../{SET}"),
            format!("{d}/./{SET}"),
            format!("{d}//{SET}"),
            format!("{d}/.stversions/.blackup-ignored/other"),
            format!("{d}/.stversions/.blackup-ignored/20261231-12000"),
            format!("{d}/.stversions/.blackup-ignored/20261231-1200000"),
            format!("{d}/.stversions/.blackup-ignored/20261231_120000"),
            format!("{d}/.stversions/.blackup-ignored/2026123a-120000"),
            format!("{d}/x/.blackup-ignored/20261231-120000"),
            format!("{d}/a.stversions/.blackup-ignored/20261231-120000"),
        ] {
            assert_eq!(code(&p), "folder_refused", "{p}");
        }
    }

    #[test]
    fn a_link_or_a_file_is_refused() {
        // the set, .blackup-ignored and .stversions, each as a link to a real one
        for depth in 0..3 {
            let (dir, set) = pool();
            let at = set.ancestors().nth(depth).unwrap();
            let real = dir.path().join("real");
            fs::rename(at, &real).unwrap();
            symlink(&real, at).unwrap();
            assert!(set.is_dir());
            assert_eq!(code(&set), "folder_refused", "{}", at.display());
        }
        let (_dir, set) = pool();
        fs::remove_dir(&set).unwrap();
        fs::write(&set, "").unwrap();
        assert_eq!(code(&set), "folder_refused");
    }

    #[test]
    fn a_folder_that_is_gone_is_said_so() {
        let (dir, set) = pool();
        fs::remove_dir(&set).unwrap();
        assert_eq!(code(&set), "folder_gone");
        fs::remove_dir_all(dir.path().join(".stversions")).unwrap();
        assert_eq!(code(&set), "folder_gone");
    }

    /// The file manager is a program of the system: with the libraries of the
    /// AppImage it may not start, and its mount folder goes with the window.
    #[test]
    fn the_program_gets_one_argument_and_nothing_of_the_appimage() {
        let (dir, set) = pool();
        let mount = tempfile::tempdir().unwrap();
        let m = mount.path().display().to_string();
        let sys = dir.path().join("sys");
        let planted = mount.path().join("usr/bin");
        for (d, who) in [(&planted, "planted"), (&sys, "system")] {
            fs::create_dir_all(d).unwrap();
            write_executable(
                &d.join("xdg-open"),
                &format!("#!/bin/sh\necho \"who={who} n=$# arg=$1 cwd=$(pwd)\"\nexport\n"),
            );
        }
        let parent: Vec<(OsString, OsString)> = [
            ("APPDIR", m.clone()),
            ("APPIMAGE", "/x/blackup-gui".into()),
            (
                "PATH",
                format!("{}:{}:/usr/bin:/bin", planted.display(), sys.display()),
            ),
            ("LD_LIBRARY_PATH", format!("{m}/usr/lib/:/opt/lib")),
            ("GTK_PATH", format!("{m}//usr/lib/gtk-3.0")),
            ("GTK_THEME", "Adwaita:light".into()),
            ("GIO_MODULE_DIR", format!("{m}//usr/lib/gio/modules")),
            ("QT_PLUGIN_PATH", format!("{m}/usr/lib/qt5/plugins/:")),
            ("XDG_DATA_DIRS", format!("{m}/usr/share:/usr/share")),
            ("WAYLAND_DISPLAY", "wayland-0".into()),
        ]
        .into_iter()
        .map(|(k, v)| (k.into(), v.into()))
        .collect();
        let got = opener(Path::new("xdg-open"), &set, &parent)
            .stdout(Stdio::piped())
            .output()
            .unwrap();
        let got = String::from_utf8_lossy(&got.stdout);
        let first = format!("who=system n=1 arg={} cwd=/\n", set.display());
        assert!(got.starts_with(&first), "{got}");
        assert!(!got.contains(&m), "{got}");
        for gone in ["LD_LIBRARY_PATH", "GTK_", "GIO_", "QT_", "APPIMAGE"] {
            assert!(!got.contains(gone), "{gone}: {got}");
        }
        for kept in ["XDG_DATA_DIRS='/usr/share'", "WAYLAND_DISPLAY='wayland-0'"] {
            let plain = kept.replace('\'', "");
            let quoted = kept.replace('\'', "\"");
            assert!(
                [kept, &plain, &quoted].iter().any(|k| got.contains(*k)),
                "{kept}: {got}"
            );
        }
    }

    #[test]
    fn it_is_not_waited_for_and_leaves_no_zombie() {
        let dir = tempfile::tempdir().unwrap();
        let bin = dir.path().join("open");
        write_executable(&bin, "#!/bin/sh\nsleep 4\n");
        let before = Instant::now();
        let pid = start(opener(&bin, dir.path(), &daemon::parent_env())).unwrap();
        assert!(before.elapsed() < Duration::from_millis(3500));
        let proc = PathBuf::from(format!("/proc/{pid}"));
        assert!(proc.exists());
        while proc.exists() {
            assert!(before.elapsed() < Duration::from_secs(20), "still there");
            std::thread::sleep(Duration::from_millis(20));
        }
    }

    /// xdg-open says so within some milliseconds if there is no file manager.
    #[test]
    fn a_program_that_fails_is_an_error() {
        let dir = tempfile::tempdir().unwrap();
        let bin = dir.path().join("open");
        write_executable(&bin, "#!/bin/sh\nsleep 0.1\nexit 3\n");
        let e = start(opener(&bin, dir.path(), &daemon::parent_env())).unwrap_err();
        assert_eq!(e.code, None); // the window then shows the words
        assert!(e.message.contains(&bin.display().to_string()), "{e}");
        assert!(e.message.ends_with("exit status: 3"), "{e}");
    }

    #[test]
    fn a_program_that_ends_well_has_opened_the_folder() {
        let dir = tempfile::tempdir().unwrap();
        let bin = dir.path().join("open");
        write_executable(&bin, "#!/bin/sh\nexit 0\n");
        let before = Instant::now();
        start(opener(&bin, dir.path(), &daemon::parent_env())).unwrap();
        assert!(before.elapsed() < Duration::from_millis(1400)); // not the whole time
    }

    #[test]
    fn a_program_that_is_missing_is_named() {
        let dir = tempfile::tempdir().unwrap();
        let bin = dir.path().join("no-open");
        let e = start(opener(&bin, dir.path(), &daemon::parent_env())).unwrap_err();
        assert_eq!(e.code, None); // the window then shows the words
        assert!(e.message.contains(&bin.display().to_string()), "{e}");
    }
}
