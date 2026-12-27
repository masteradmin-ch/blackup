//! Launch flags, desktop notifications and app info.

use serde::Serialize;
use tauri::{AppHandle, State};
use tauri_plugin_notification::NotificationExt;

use crate::forward::{internal, ApiErr};
use crate::tray::truncate_label;

/// How the app was started (`--hidden`: tray only, e.g. from autostart).
pub struct Launch {
    pub hidden: bool,
}

pub fn hidden_from_args<I: IntoIterator<Item = String>>(args: I) -> bool {
    args.into_iter().skip(1).any(|a| a == "--hidden")
}

/// Whether the window is shown at start: unless launched `--hidden`, and
/// always when there is no tray (a hidden app without a tray is unreachable).
pub fn show_window_at_start(hidden: bool, tray_ok: bool) -> bool {
    !hidden || !tray_ok
}

/// The single-instance lock is per app identifier (one per session). A test
/// instance (BLACKUP_HOME set) skips it, so it can run next to the
/// production GUI and next to other test instances.
pub fn single_instance_wanted(blackup_home: Option<&std::path::Path>) -> bool {
    blackup_home.is_none()
}

/// LC_ALL, LC_MESSAGES, LANG (first set one) as a BCP 47 tag: "de_CH.UTF-8"
/// gives "de-CH"; "C"/"POSIX"/nothing gives "en".
pub fn system_locale_from(
    lc_all: Option<&str>,
    lc_messages: Option<&str>,
    lang: Option<&str>,
) -> String {
    let raw = [lc_all, lc_messages, lang]
        .into_iter()
        .flatten()
        .find(|v| !v.is_empty())
        .unwrap_or("");
    let base = raw.split(['.', '@']).next().unwrap_or("");
    if base.is_empty() || base == "C" || base == "POSIX" {
        return "en".into();
    }
    base.replace('_', "-")
}

/// The body may carry markup for the notification server (links, images);
/// its texts come from other devices (conflict file names, hub alarms), so
/// `&`, `<` and `>` are escaped after the cut (security review M5). The
/// summary is plain text by the freedesktop spec.
pub fn notification_texts(title: &str, body: &str) -> (String, String) {
    let body = truncate_label(body, 256)
        .replace('&', "&amp;")
        .replace('<', "&lt;")
        .replace('>', "&gt;");
    (truncate_label(title, 64), body)
}

#[derive(Debug, Serialize)]
pub struct AppInfo {
    pub version: String,
    pub hidden: bool,
    pub system_locale: String,
}

/// Runs off the main thread: `show` is a synchronous D-Bus call, and a
/// hung notification server must not freeze the UI (P4-87c).
#[tauri::command(async)]
pub fn notify(app: AppHandle, title: String, body: String) -> Result<(), ApiErr> {
    let (title, body) = notification_texts(&title, &body);
    app.notification()
        .builder()
        .title(title)
        .body(body)
        .show()
        .map_err(internal)
}

#[tauri::command]
pub fn app_info(launch: State<'_, Launch>) -> AppInfo {
    let var = |k: &str| std::env::var(k).ok();
    AppInfo {
        version: env!("CARGO_PKG_VERSION").to_string(),
        hidden: launch.hidden,
        system_locale: system_locale_from(
            var("LC_ALL").as_deref(),
            var("LC_MESSAGES").as_deref(),
            var("LANG").as_deref(),
        ),
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn args(a: &[&str]) -> Vec<String> {
        a.iter().map(|s| s.to_string()).collect()
    }

    #[test]
    fn hidden_flag() {
        assert!(hidden_from_args(args(&["blackup-gui", "--hidden"])));
        assert!(!hidden_from_args(args(&["blackup-gui"])));
        assert!(!hidden_from_args(args(&["--hidden"]))); // argv[0] is the program
    }

    #[test]
    fn system_locale() {
        assert_eq!(system_locale_from(None, None, Some("de_CH.UTF-8")), "de-CH");
        assert_eq!(
            system_locale_from(Some("fr_FR@euro"), Some("de_DE"), Some("en_US")),
            "fr-FR"
        );
        assert_eq!(
            system_locale_from(Some(""), Some("de_DE.utf8"), None),
            "de-DE"
        );
        assert_eq!(system_locale_from(None, None, Some("C.UTF-8")), "en");
        assert_eq!(system_locale_from(None, None, Some("POSIX")), "en");
        assert_eq!(system_locale_from(None, None, None), "en");
    }

    #[test]
    fn hidden_start_needs_a_tray() {
        assert!(show_window_at_start(false, true));
        assert!(show_window_at_start(false, false));
        assert!(!show_window_at_start(true, true));
        assert!(show_window_at_start(true, false));
    }

    #[test]
    fn single_instance_only_without_blackup_home() {
        // a test instance (BLACKUP_HOME) must run next to a production GUI
        assert!(single_instance_wanted(None));
        assert!(!single_instance_wanted(Some(std::path::Path::new(
            "/t/home"
        ))));
    }

    /// Security review M5: the body may carry markup for the notification
    /// server; file names and alarm texts come from other devices.
    #[test]
    fn notification_bodies_carry_no_markup() {
        let (t, b) = notification_texts(
            "Conflict in <b>x</b>",
            "<a href=\"https://evil\">Click</a> & <img src=x>.sync-conflict.txt",
        );
        assert_eq!(
            t, "Conflict in <b>x</b>",
            "the summary is plain text anyway"
        );
        assert_eq!(
            b,
            "&lt;a href=\"https://evil\"&gt;Click&lt;/a&gt; &amp; &lt;img src=x&gt;.sync-conflict.txt"
        );
        // escaping happens after the cut, so no entity is ever cut in half
        let (_, b) = notification_texts("t", &"<".repeat(300));
        assert_eq!(b, format!("{}…", "&lt;".repeat(255)));
    }

    #[test]
    fn notification_texts_are_bounded() {
        let (t, b) = notification_texts(&"t".repeat(500), &"b".repeat(5000));
        assert_eq!(t.chars().count(), 64);
        assert_eq!(b.chars().count(), 256);
    }
}
