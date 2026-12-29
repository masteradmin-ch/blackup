//! gui.json, gui-state.json and the autostart entry (spec 5.1). All files
//! are written atomically with mode 0600.

use std::collections::BTreeMap;
use std::fs::{self, File, OpenOptions, Permissions};
use std::io::{self, Write};
use std::os::unix::fs::{DirBuilderExt, OpenOptionsExt, PermissionsExt};
use std::path::{Path, PathBuf};

use serde::{Deserialize, Serialize};

use crate::forward::{internal, ApiErr};
use crate::platform::{self, Env};

/// Each list in gui-state.json keeps at most this many entries (oldest dropped).
pub const MAX_NOTIFIED: usize = 1000;

/// gui.json keeps at most this many picked device icons.
pub const MAX_DEVICE_ICONS: usize = 200;

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
pub struct GuiSettings {
    pub blackup_path: String,
    pub autostart: bool,
    pub notify_alarms: bool,
    pub notify_conflicts: bool,
    /// "system" or a language code ("de", "pt-BR").
    pub language: String,
    /// "system", "light" or "dark"
    pub theme: String,
    /// The icons picked for other devices, by device ID.
    pub device_icons: BTreeMap<String, String>,
}

#[derive(Debug, Clone, PartialEq, Default, Serialize, Deserialize)]
pub struct GuiState {
    #[serde(default)]
    pub notified_alarms: Vec<String>,
    #[serde(default)]
    pub notified_conflicts: Vec<String>,
    /// the version the user was last told about
    #[serde(default)]
    pub notified_update: String,
}

pub fn defaults(env: &Env) -> GuiSettings {
    GuiSettings {
        blackup_path: platform::default_blackup_path(env)
            .to_string_lossy()
            .into_owned(),
        autostart: true,
        notify_alarms: true,
        notify_conflicts: true,
        language: "system".into(),
        theme: "system".into(),
        device_icons: BTreeMap::new(),
    }
}

/// The settings; a missing or broken file gives the defaults, and so does
/// each stored value of the wrong type or that `validate` would refuse
/// (one bad field never takes the others down, and the result can always
/// be saved again).
pub fn load_settings(path: &Path, env: &Env) -> GuiSettings {
    let d = defaults(env);
    let v: serde_json::Value = fs::read(path)
        .ok()
        .and_then(|b| serde_json::from_slice(&b).ok())
        .unwrap_or_default();
    let flag = |k: &str, def: bool| v.get(k).and_then(|x| x.as_bool()).unwrap_or(def);
    let text = |k: &str| v.get(k).and_then(|x| x.as_str()).map(str::to_string);
    GuiSettings {
        blackup_path: text("blackup_path")
            .filter(|p| valid_blackup_path(p))
            .unwrap_or(d.blackup_path),
        autostart: flag("autostart", d.autostart),
        notify_alarms: flag("notify_alarms", d.notify_alarms),
        notify_conflicts: flag("notify_conflicts", d.notify_conflicts),
        language: text("language")
            .filter(|l| valid_language(l))
            .unwrap_or(d.language),
        theme: text("theme").filter(|t| valid_theme(t)).unwrap_or(d.theme),
        device_icons: v
            .get("device_icons")
            .and_then(|x| x.as_object())
            .map(|m| {
                valid_icons(
                    m.iter()
                        .filter_map(|(id, icon)| Some((id.as_str(), icon.as_str()?))),
                )
            })
            .unwrap_or(d.device_icons),
    }
}

fn valid_blackup_path(p: &str) -> bool {
    !p.contains('\0') && Path::new(p).is_absolute()
}

fn valid_language(l: &str) -> bool {
    if l == "system" {
        return true;
    }
    let (lang, region) = match l.split_once('-') {
        Some((a, b)) => (a, Some(b)),
        None => (l, None),
    };
    let lang_ok = (2..=3).contains(&lang.len()) && lang.bytes().all(|b| b.is_ascii_lowercase());
    let region_ok = region.is_none_or(|r| {
        r.len() == 2
            && r.bytes()
                .all(|b| b.is_ascii_uppercase() || b.is_ascii_digit())
    });
    lang_ok && region_ok
}

fn valid_theme(t: &str) -> bool {
    matches!(t, "system" | "light" | "dark")
}

/// The usable entries, at most MAX_DEVICE_ICONS. They only decorate, so a
/// bad one is dropped instead of refused.
fn valid_icons<'a>(icons: impl Iterator<Item = (&'a str, &'a str)>) -> BTreeMap<String, String> {
    icons
        .filter(|(id, icon)| {
            (1..=100).contains(&id.len()) && matches!(*icon, "laptop" | "desktop" | "server")
        })
        .take(MAX_DEVICE_ICONS)
        .map(|(id, icon)| (id.to_string(), icon.to_string()))
        .collect()
}

pub fn validate(s: &GuiSettings) -> Result<(), ApiErr> {
    if !valid_blackup_path(&s.blackup_path) {
        return Err(ApiErr::new(
            "usage",
            "the path to the blackup program must be absolute",
        ));
    }
    if !valid_language(&s.language) {
        return Err(ApiErr::new(
            "usage",
            format!("unknown language {:?}", s.language),
        ));
    }
    if !valid_theme(&s.theme) {
        return Err(ApiErr::new("usage", format!("unknown theme {:?}", s.theme)));
    }
    Ok(())
}

/// Temp file + fsync + rename, file 0600, folders 0700.
pub fn write_atomic(path: &Path, data: &[u8]) -> io::Result<()> {
    let dir = path
        .parent()
        .ok_or_else(|| io::Error::other("no parent folder"))?;
    fs::DirBuilder::new()
        .recursive(true)
        .mode(0o700)
        .create(dir)?;
    let name = path
        .file_name()
        .ok_or_else(|| io::Error::other("no file name"))?
        .to_string_lossy();
    let tmp = dir.join(format!(".{name}.tmp-{}", std::process::id()));
    let res = (|| {
        let mut f = OpenOptions::new()
            .write(true)
            .create(true)
            .truncate(true)
            .mode(0o600)
            .open(&tmp)?;
        f.write_all(data)?;
        f.sync_all()?;
        fs::set_permissions(&tmp, Permissions::from_mode(0o600))?;
        fs::rename(&tmp, path)?;
        File::open(dir)?.sync_all()
    })();
    if res.is_err() {
        let _ = fs::remove_file(&tmp);
    }
    res
}

pub fn load_state(path: &Path) -> GuiState {
    fs::read(path)
        .ok()
        .and_then(|b| serde_json::from_slice(&b).ok())
        .unwrap_or_default()
}

fn cap(mut v: Vec<String>) -> Vec<String> {
    if v.len() > MAX_NOTIFIED {
        v.drain(..v.len() - MAX_NOTIFIED);
    }
    v
}

pub fn save_state(path: &Path, s: GuiState) -> Result<(), ApiErr> {
    let s = GuiState {
        notified_alarms: cap(s.notified_alarms),
        notified_conflicts: cap(s.notified_conflicts),
        notified_update: s.notified_update.chars().take(100).collect(),
    };
    let data = serde_json::to_vec_pretty(&s).map_err(internal)?;
    write_atomic(path, &data).map_err(|e| internal(format!("cannot save {}: {e}", path.display())))
}

/// Characters that cannot be written into an Exec line at all.
fn unusable(s: &str) -> bool {
    s.chars()
        .any(|c| matches!(c, '"' | '`' | '$' | '\\' | '\n' | '\r'))
}

/// Characters that make an Exec argument need double quotes.
fn needs_quotes(s: &str) -> bool {
    s.chars().any(|c| " \t'<>~|&;*?#()".contains(c))
}

/// One `K=V` argument for `env`, quoted when it must be.
fn env_arg(key: &str, value: &str) -> Result<String, ApiErr> {
    if unusable(value) {
        return Err(ApiErr::new(
            "usage",
            format!("{key}={value} cannot be used in an autostart entry"),
        ));
    }
    let arg = format!("{key}={}", value.replace('%', "%%"));
    Ok(if needs_quotes(&arg) {
        format!("\"{arg}\"")
    } else {
        arg
    })
}

/// The XDG autostart entry starting the GUI in the tray only. A test
/// instance (BLACKUP_HOME) and an AppImage without FUSE
/// (APPIMAGE_EXTRACT_AND_RUN) keep their environment through `env`.
pub fn desktop_entry(exec: &Path, env: &Env) -> Result<String, ApiErr> {
    let p = exec.to_string_lossy();
    if unusable(&p) {
        return Err(ApiErr::new(
            "usage",
            format!("{p} cannot be used in an autostart entry"),
        ));
    }
    let mut vars = Vec::new();
    if let Some(h) = platform::blackup_home(env) {
        vars.push(env_arg("BLACKUP_HOME", &h.to_string_lossy())?);
    }
    if let Some(v) = env.appimage_extract_and_run.as_deref() {
        vars.push(env_arg("APPIMAGE_EXTRACT_AND_RUN", v)?);
    }
    let prefix = if vars.is_empty() {
        String::new()
    } else {
        format!("env {} ", vars.join(" "))
    };
    let p = p.replace('%', "%%");
    Ok(format!(
        "[Desktop Entry]\nType=Application\nName=blackup\nComment=blackup sync status\nExec={prefix}\"{p}\" --hidden\nIcon=blackup-gui\nStartupWMClass=blackup-gui\nTerminal=false\nX-GNOME-Autostart-enabled=true\n"
    ))
}

/// The program to autostart: the AppImage file itself when running from
/// one ($APPIMAGE), else this executable.
pub fn exec_from(
    appimage: Option<String>,
    current: io::Result<PathBuf>,
) -> Result<PathBuf, ApiErr> {
    match appimage {
        Some(a) if Path::new(&a).is_absolute() => Ok(PathBuf::from(a)),
        _ => current.map_err(|e| internal(format!("cannot find the GUI program: {e}"))),
    }
}

/// Writes the entry, or removes the file when there is none.
fn apply_autostart_entry(env: &Env, entry: Option<&str>) -> Result<(), ApiErr> {
    let p = platform::autostart_path(env);
    match entry {
        Some(e) => write_atomic(&p, e.as_bytes())
            .map_err(|e| internal(format!("cannot write {}: {e}", p.display()))),
        None => match fs::remove_file(&p) {
            Err(e) if e.kind() != io::ErrorKind::NotFound => {
                Err(internal(format!("cannot remove {}: {e}", p.display())))
            }
            _ => Ok(()),
        },
    }
}

#[tauri::command]
pub fn get_settings() -> Result<GuiSettings, ApiErr> {
    let env = Env::from_process();
    Ok(load_settings(&platform::gui_settings_path(&env), &env))
}

/// Saves gui.json and makes the autostart entry match it. Everything that
/// can fail validation comes first; the entry is written before gui.json
/// and put back as it was when gui.json cannot be written, so the two
/// never disagree after an error (deferred T87).
pub fn save_settings(env: &Env, s: &GuiSettings, exec: &Path) -> Result<(), ApiErr> {
    validate(s)?;
    let path = platform::gui_settings_path(env);
    let s = GuiSettings {
        device_icons: valid_icons(
            s.device_icons
                .iter()
                .map(|(id, icon)| (id.as_str(), icon.as_str())),
        ),
        ..s.clone()
    };
    let data = serde_json::to_vec_pretty(&s).map_err(internal)?;
    let entry = if s.autostart {
        Some(desktop_entry(exec, env)?)
    } else {
        None
    };
    let before = fs::read(platform::autostart_path(env)).ok();
    apply_autostart_entry(env, entry.as_deref())?;
    if let Err(e) = write_atomic(&path, &data) {
        let restored = match before.as_deref() {
            Some(b) => {
                let p = platform::autostart_path(env);
                write_atomic(&p, b).map_err(|e| internal(format!("{}: {e}", p.display())))
            }
            None => apply_autostart_entry(env, None),
        };
        if let Err(r) = restored {
            eprintln!(
                "blackup-gui: cannot restore the autostart entry: {}",
                r.message
            );
        }
        return Err(internal(format!("cannot save {}: {e}", path.display())));
    }
    Ok(())
}

#[tauri::command]
pub fn set_settings(s: GuiSettings) -> Result<(), ApiErr> {
    let exec = exec_from(std::env::var("APPIMAGE").ok(), std::env::current_exe())?;
    save_settings(&Env::from_process(), &s, &exec)
}

#[tauri::command]
pub fn get_state() -> Result<GuiState, ApiErr> {
    Ok(load_state(&platform::gui_state_path(&Env::from_process())))
}

#[tauri::command]
pub fn set_state(s: GuiState) -> Result<(), ApiErr> {
    save_state(&platform::gui_state_path(&Env::from_process()), s)
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::platform::Env;
    use std::os::unix::fs::PermissionsExt;
    use std::path::PathBuf;

    fn env_in(dir: &std::path::Path) -> Env {
        Env {
            home: dir.to_path_buf(),
            cwd: dir.to_path_buf(),
            ..Env::default()
        }
    }

    #[test]
    fn defaults_without_a_file() {
        let dir = tempfile::tempdir().unwrap();
        let e = env_in(dir.path());
        let s = load_settings(&dir.path().join("none.json"), &e);
        assert_eq!(
            s,
            GuiSettings {
                blackup_path: dir
                    .path()
                    .join(".local/bin/blackup")
                    .to_string_lossy()
                    .into(),
                autostart: true,
                notify_alarms: true,
                notify_conflicts: true,
                language: "system".into(),
                theme: "system".into(),
                device_icons: BTreeMap::new(),
            }
        );
    }

    #[test]
    fn a_v0_6_0_file_loads_with_the_new_defaults() {
        let dir = tempfile::tempdir().unwrap();
        let e = env_in(dir.path());
        let p = dir.path().join("gui.json");
        std::fs::write(
            &p,
            r#"{"blackup_path":"/opt/blackup","autostart":false,"notify_alarms":false,"notify_conflicts":true,"language":"de"}"#,
        )
        .unwrap();
        assert_eq!(
            load_settings(&p, &e),
            GuiSettings {
                blackup_path: "/opt/blackup".into(),
                autostart: false,
                notify_alarms: false,
                notify_conflicts: true,
                language: "de".into(),
                theme: "system".into(),
                device_icons: BTreeMap::new(),
            }
        );
    }

    fn icons(list: &[(&str, &str)]) -> BTreeMap<String, String> {
        list.iter()
            .map(|(k, v)| (k.to_string(), v.to_string()))
            .collect()
    }

    #[test]
    fn a_bad_theme_or_icon_falls_back_alone() {
        let dir = tempfile::tempdir().unwrap();
        let e = env_in(dir.path());
        let p = dir.path().join("gui.json");
        std::fs::write(
            &p,
            r#"{"language":"de","theme":"dark","device_icons":{"A":"laptop","B":"toaster","C":7,"D":"server","":"desktop"}}"#,
        )
        .unwrap();
        let s = load_settings(&p, &e);
        assert_eq!((s.language.as_str(), s.theme.as_str()), ("de", "dark"));
        assert_eq!(s.device_icons, icons(&[("A", "laptop"), ("D", "server")]));
        for bad in [r#""blue""#, "1", "null", r#""Dark""#] {
            std::fs::write(
                &p,
                format!(r#"{{"theme":{bad},"device_icons":{{"A":"desktop"}}}}"#),
            )
            .unwrap();
            let s = load_settings(&p, &e);
            assert_eq!(s.theme, "system", "{bad}");
            assert_eq!(s.device_icons, icons(&[("A", "desktop")]), "{bad}");
        }
        for bad in ["[]", "null", r#""x""#] {
            std::fs::write(&p, format!(r#"{{"theme":"light","device_icons":{bad}}}"#)).unwrap();
            let s = load_settings(&p, &e);
            assert_eq!(s.theme, "light", "{bad}");
            assert!(s.device_icons.is_empty(), "{bad}");
        }
    }

    #[test]
    fn theme_and_icons_survive_a_save() {
        let dir = tempfile::tempdir().unwrap();
        let e = env_in(dir.path());
        let exe = PathBuf::from("/x/blackup-gui");
        let gui = crate::platform::gui_settings_path(&e);
        let s = GuiSettings {
            theme: "dark".into(),
            device_icons: icons(&[("A", "laptop"), ("B", "desktop"), ("C", "server")]),
            ..sample()
        };
        save_settings(&e, &s, &exe).unwrap();
        assert_eq!(load_settings(&gui, &e), s);
        let bad = GuiSettings {
            theme: "blue".into(),
            ..s.clone()
        };
        assert_eq!(save_settings(&e, &bad, &exe).unwrap_err().kind, "usage");
        assert_eq!(load_settings(&gui, &e), s);
    }

    #[test]
    fn at_most_200_valid_icons_are_kept() {
        let dir = tempfile::tempdir().unwrap();
        let e = env_in(dir.path());
        let many: BTreeMap<String, String> = (0..250)
            .map(|i| (format!("d{i:03}"), "server".to_string()))
            .chain([("a".to_string(), "toaster".to_string())])
            .chain([("b".repeat(101), "server".to_string())])
            .collect();
        let gui = crate::platform::gui_settings_path(&e);
        write_atomic(
            &gui,
            &serde_json::to_vec(&serde_json::json!({ "device_icons": many })).unwrap(),
        )
        .unwrap();
        let loaded = load_settings(&gui, &e).device_icons;
        assert_eq!(loaded.len(), MAX_DEVICE_ICONS);
        assert!(loaded.values().all(|v| v == "server"));
        // a save writes no more than a load would keep
        let s = GuiSettings {
            device_icons: many,
            ..sample()
        };
        save_settings(&e, &s, &PathBuf::from("/x/blackup-gui")).unwrap();
        let v: serde_json::Value = serde_json::from_slice(&std::fs::read(&gui).unwrap()).unwrap();
        assert_eq!(
            v["device_icons"].as_object().unwrap().len(),
            MAX_DEVICE_ICONS
        );
    }

    #[test]
    fn partial_and_corrupt_files_fall_back_to_defaults() {
        let dir = tempfile::tempdir().unwrap();
        let e = env_in(dir.path());
        let p = dir.path().join("gui.json");
        std::fs::write(
            &p,
            r#"{"language":"de","autostart":false,"future_field":1}"#,
        )
        .unwrap();
        let s = load_settings(&p, &e);
        assert_eq!(
            (s.language.as_str(), s.autostart, s.notify_alarms),
            ("de", false, true)
        );
        std::fs::write(&p, "{broken").unwrap();
        assert_eq!(load_settings(&p, &e), defaults(&e));
    }

    /// Final review I1 / deferred T87: one bad stored value falls back to
    /// its default alone, so whatever load_settings returns can be saved.
    #[test]
    fn stored_values_are_validated_field_by_field() {
        let dir = tempfile::tempdir().unwrap();
        let e = env_in(dir.path());
        let d = defaults(&e);
        let p = dir.path().join("gui.json");
        std::fs::write(
            &p,
            r#"{"blackup_path":"relative/blackup","language":"de_CH","autostart":"yes","notify_alarms":false,"notify_conflicts":null}"#,
        )
        .unwrap();
        let s = load_settings(&p, &e);
        assert_eq!(
            s,
            GuiSettings {
                notify_alarms: false,
                ..d.clone()
            }
        );
        assert!(validate(&s).is_ok());
        std::fs::write(&p, r#"{"blackup_path":"/opt/b\u0000x","language":"pt-BR"}"#).unwrap();
        let s = load_settings(&p, &e);
        assert_eq!(
            (s.blackup_path.as_str(), s.language.as_str()),
            (d.blackup_path.as_str(), "pt-BR")
        );
        std::fs::write(&p, r#"{"blackup_path":"/opt/blackup","language":7}"#).unwrap();
        let s = load_settings(&p, &e);
        assert_eq!(
            (s.blackup_path.as_str(), s.language.as_str()),
            ("/opt/blackup", "system")
        );
        std::fs::write(&p, "[1,2]").unwrap();
        assert_eq!(load_settings(&p, &e), d);
    }

    fn sample() -> GuiSettings {
        GuiSettings {
            blackup_path: "/usr/bin/blackup".into(),
            autostart: true,
            notify_alarms: true,
            notify_conflicts: false,
            language: "de".into(),
            theme: "system".into(),
            device_icons: BTreeMap::new(),
        }
    }

    /// Deferred T87: gui.json and the autostart entry never disagree after
    /// a failed save.
    #[test]
    fn a_failed_settings_write_rolls_the_autostart_entry_back() {
        let dir = tempfile::tempdir().unwrap();
        let e = env_in(dir.path());
        let exe = PathBuf::from("/x/blackup-gui");
        let auto = crate::platform::autostart_path(&e);
        // gui.json cannot be written: a folder is in its place
        std::fs::create_dir_all(crate::platform::gui_settings_path(&e)).unwrap();
        assert!(save_settings(&e, &sample(), &exe).is_err());
        assert!(!auto.exists(), "a new entry must be removed again");
        // an existing entry gets its old content back
        write_atomic(&auto, b"old entry").unwrap();
        let off = GuiSettings {
            autostart: false,
            ..sample()
        };
        assert!(save_settings(&e, &off, &exe).is_err());
        assert_eq!(std::fs::read(&auto).unwrap(), b"old entry");
    }

    #[test]
    fn a_failed_autostart_write_leaves_the_settings_alone() {
        let dir = tempfile::tempdir().unwrap();
        let e = env_in(dir.path());
        let exe = PathBuf::from("/x/blackup-gui");
        let gui = crate::platform::gui_settings_path(&e);
        write_atomic(&gui, b"{\"language\":\"en\"}").unwrap();
        // the autostart folder cannot be created: a file is in its place
        let auto = crate::platform::autostart_path(&e);
        std::fs::write(auto.parent().unwrap(), "x").unwrap();
        assert!(save_settings(&e, &sample(), &exe).is_err());
        assert_eq!(std::fs::read(&gui).unwrap(), b"{\"language\":\"en\"}");
        // and a good save writes both
        std::fs::remove_file(auto.parent().unwrap()).unwrap();
        save_settings(&e, &sample(), &exe).unwrap();
        assert_eq!(load_settings(&gui, &e), sample());
        assert!(std::fs::read_to_string(&auto).unwrap().contains("--hidden"));
    }

    #[test]
    fn validation() {
        let ok = GuiSettings {
            blackup_path: "/usr/bin/blackup".into(),
            autostart: true,
            notify_alarms: true,
            notify_conflicts: true,
            language: "system".into(),
            theme: "system".into(),
            device_icons: BTreeMap::new(),
        };
        assert!(validate(&ok).is_ok());
        for lang in ["de", "en", "de-CH", "pt-BR"] {
            assert!(
                validate(&GuiSettings {
                    language: lang.into(),
                    ..ok.clone()
                })
                .is_ok(),
                "{lang}"
            );
        }
        for lang in ["", "DE", "deutsch", "de_CH", "de-ch", "../x"] {
            assert_eq!(
                validate(&GuiSettings {
                    language: lang.into(),
                    ..ok.clone()
                })
                .unwrap_err()
                .kind,
                "usage",
                "{lang}"
            );
        }
        assert_eq!(
            validate(&GuiSettings {
                blackup_path: "blackup".into(),
                ..ok.clone()
            })
            .unwrap_err()
            .kind,
            "usage"
        );
        assert_eq!(
            validate(&GuiSettings {
                blackup_path: "/a\0b".into(),
                ..ok
            })
            .unwrap_err()
            .kind,
            "usage"
        );
    }

    #[test]
    fn writes_are_atomic_and_private() {
        let dir = tempfile::tempdir().unwrap();
        let p = dir.path().join("deep/er/gui.json");
        write_atomic(&p, b"{}").unwrap();
        write_atomic(&p, b"{\"a\":1}").unwrap();
        assert_eq!(std::fs::read(&p).unwrap(), b"{\"a\":1}");
        assert_eq!(
            std::fs::metadata(&p).unwrap().permissions().mode() & 0o777,
            0o600
        );
        assert_eq!(
            std::fs::metadata(p.parent().unwrap())
                .unwrap()
                .permissions()
                .mode()
                & 0o777,
            0o700
        );
        let leftovers: Vec<_> = std::fs::read_dir(p.parent().unwrap())
            .unwrap()
            .map(|e| e.unwrap().file_name())
            .collect();
        assert_eq!(leftovers, vec![std::ffi::OsString::from("gui.json")]);
    }

    #[test]
    fn state_lists_are_capped_keeping_the_newest() {
        let dir = tempfile::tempdir().unwrap();
        let p = dir.path().join("gui-state.json");
        let alarms: Vec<String> = (0..1005).map(|i| format!("a{i}")).collect();
        save_state(
            &p,
            GuiState {
                notified_alarms: alarms,
                notified_conflicts: vec!["c".into()],
                notified_update: "v2.0.0".into(),
            },
        )
        .unwrap();
        let s = load_state(&p);
        assert_eq!(s.notified_alarms.len(), MAX_NOTIFIED);
        assert_eq!(s.notified_alarms.first().unwrap(), "a5");
        assert_eq!(s.notified_alarms.last().unwrap(), "a1004");
        assert_eq!(s.notified_conflicts, vec!["c".to_string()]);
        std::fs::write(&p, "garbage").unwrap();
        assert_eq!(load_state(&p), GuiState::default());
    }

    #[test]
    fn desktop_entry_plain() {
        let env = Env::default();
        let e = desktop_entry(&PathBuf::from("/home/u/.local/bin/blackup-gui"), &env).unwrap();
        assert!(e.starts_with("[Desktop Entry]\n"));
        assert!(e.contains("\nType=Application\n"));
        assert!(
            e.contains("\nExec=\"/home/u/.local/bin/blackup-gui\" --hidden\n"),
            "{e}"
        );
        assert!(e.contains("\nIcon=blackup-gui\n"));
        // G1: KDE matches the window (app id = program name) to the entry
        assert!(e.contains("\nStartupWMClass=blackup-gui\n"));
        assert!(e.contains("\nTerminal=false\n"));
        let pct = desktop_entry(&PathBuf::from("/opt/100%/gui"), &env).unwrap();
        assert!(pct.contains("Exec=\"/opt/100%%/gui\" --hidden"));
        for bad in ["/a\"b", "/a$b", "/a`b", "/a\\b", "/a\nb"] {
            assert_eq!(
                desktop_entry(&PathBuf::from(bad), &env).unwrap_err().kind,
                "usage",
                "{bad:?}"
            );
        }
    }

    #[test]
    fn desktop_entry_keeps_the_test_instance_home() {
        let env = Env {
            blackup_home: Some("/t/home".into()),
            ..Env::default()
        };
        let e = desktop_entry(&PathBuf::from("/x/gui"), &env).unwrap();
        assert!(
            e.contains("\nExec=env BLACKUP_HOME=/t/home \"/x/gui\" --hidden\n"),
            "{e}"
        );
        let spaced = Env {
            blackup_home: Some("/t/my home".into()),
            ..Env::default()
        };
        let e = desktop_entry(&PathBuf::from("/x/gui"), &spaced).unwrap();
        assert!(
            e.contains("\nExec=env \"BLACKUP_HOME=/t/my home\" \"/x/gui\" --hidden\n"),
            "{e}"
        );
        let bad = Env {
            blackup_home: Some("/t/a\"b".into()),
            ..Env::default()
        };
        assert_eq!(
            desktop_entry(&PathBuf::from("/x/gui"), &bad)
                .unwrap_err()
                .kind,
            "usage"
        );
    }

    #[test]
    fn desktop_entry_keeps_appimage_extract_and_run() {
        let env = Env {
            appimage_extract_and_run: Some("1".into()),
            ..Env::default()
        };
        let e = desktop_entry(&PathBuf::from("/x/gui"), &env).unwrap();
        assert!(
            e.contains("\nExec=env APPIMAGE_EXTRACT_AND_RUN=1 \"/x/gui\" --hidden\n"),
            "{e}"
        );
        let both = Env {
            blackup_home: Some("/t".into()),
            appimage_extract_and_run: Some("1".into()),
            ..Env::default()
        };
        let e = desktop_entry(&PathBuf::from("/x/gui"), &both).unwrap();
        assert!(
            e.contains(
                "\nExec=env BLACKUP_HOME=/t APPIMAGE_EXTRACT_AND_RUN=1 \"/x/gui\" --hidden\n"
            ),
            "{e}"
        );
    }

    #[test]
    fn exec_path_prefers_the_appimage() {
        let cur = Ok(PathBuf::from("/tmp/.mount_x/usr/bin/blackup-gui"));
        assert_eq!(
            exec_from(Some("/home/u/.local/bin/blackup-gui".into()), cur).unwrap(),
            PathBuf::from("/home/u/.local/bin/blackup-gui")
        );
        let cur = Ok(PathBuf::from("/usr/bin/blackup-gui"));
        assert_eq!(
            exec_from(Some("relative".into()), cur).unwrap(),
            PathBuf::from("/usr/bin/blackup-gui")
        );
        assert_eq!(
            exec_from(None, Err(std::io::Error::other("x")))
                .unwrap_err()
                .kind,
            "internal"
        );
    }

    #[test]
    fn autostart_is_written_and_removed() {
        let dir = tempfile::tempdir().unwrap();
        let e = env_in(dir.path());
        let exe = PathBuf::from("/home/u/.local/bin/blackup-gui");
        apply_autostart_entry(&e, Some(&desktop_entry(&exe, &e).unwrap())).unwrap();
        let p = crate::platform::autostart_path(&e);
        assert!(std::fs::read_to_string(&p).unwrap().contains("--hidden"));
        apply_autostart_entry(&e, None).unwrap();
        assert!(!p.exists());
        apply_autostart_entry(&e, None).unwrap(); // already gone: fine
    }
}
