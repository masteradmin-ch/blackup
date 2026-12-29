//! The tray icon (spec 5.1): the state as the cursor's colour, tooltip,
//! menu with the pools.

use serde::Deserialize;
use tauri::image::Image;
use tauri::menu::{Menu, MenuItem, PredefinedMenuItem, Submenu};
use tauri::tray::TrayIconBuilder;
use tauri::{AppHandle, Emitter, Manager, Runtime};

use crate::forward::{internal, ApiErr};

pub const TRAY_ID: &str = "main";
const POOL_LABEL_CHARS: usize = 48;
const HEADER_CHARS: usize = 64;
const TOOLTIP_CHARS: usize = 128;

#[derive(Debug, Clone, Copy, PartialEq)]
pub enum TrayState {
    Ok,
    Syncing,
    Problem,
    Down,
    Paused,
}

impl TrayState {
    pub fn parse(s: &str) -> Result<TrayState, ApiErr> {
        match s {
            "ok" => Ok(TrayState::Ok),
            "syncing" => Ok(TrayState::Syncing),
            "problem" => Ok(TrayState::Problem),
            "down" => Ok(TrayState::Down),
            "paused" => Ok(TrayState::Paused),
            _ => Err(ApiErr::new("usage", format!("unknown tray state {s:?}"))),
        }
    }
}

#[derive(Debug, Clone, Deserialize)]
pub struct TrayTexts {
    pub open: String,
    pub pools: String,
    pub start_daemon: String,
    pub quit: String,
    pub pause: String,
    pub pause_hour: String,
    pub pause_morning: String,
    pub pause_open: String,
    pub resume: String,
}

impl TrayTexts {
    /// Until the UI sends its texts (it does right after start).
    fn initial() -> TrayTexts {
        TrayTexts {
            open: "Open blackup".into(),
            pools: "Pools".into(),
            start_daemon: "Start blackup".into(),
            quit: "Quit".into(),
            pause: "Pause".into(),
            pause_hour: "For 1 hour".into(),
            pause_morning: "Until tomorrow morning".into(),
            pause_open: "Until I resume".into(),
            resume: "Resume".into(),
        }
    }
}

#[derive(Debug, Clone, Deserialize)]
pub struct TrayPool {
    pub id: String,
    pub label: String,
}

#[derive(Debug, Clone, PartialEq)]
pub enum Entry {
    /// Disabled first line (Linux trays do not show tooltips).
    Header(String),
    Item {
        id: String,
        label: String,
    },
    Submenu {
        label: String,
        items: Vec<Entry>,
    },
    Separator,
}

#[derive(Debug, Clone, PartialEq)]
pub enum TrayAction {
    Open,
    Pool(String),
    StartDaemon,
    /// One of PAUSE_CHOICES; the UI works out the end.
    Pause(&'static str),
    Resume,
    Quit,
    Nothing,
}

/// The names the UI knows them by (PauseChoice in pause.ts).
const PAUSE_CHOICES: [&str; 3] = ["hour", "morning", "open"];

fn is_combining(c: char) -> bool {
    matches!(c as u32, 0x0300..=0x036F | 0x1AB0..=0x1AFF | 0x1DC0..=0x1DFF | 0x20D0..=0x20FF | 0xFE20..=0xFE2F)
}

/// At most max characters ("…" included), never separating a base
/// character from its combining marks (NFD names from macOS).
pub fn truncate_label(s: &str, max: usize) -> String {
    let chars: Vec<char> = s.chars().collect();
    if chars.len() <= max {
        return s.to_string();
    }
    let mut cut = max.saturating_sub(1);
    while cut > 0 && is_combining(chars[cut]) {
        cut -= 1; // chars[cut] is a mark: its base must go too
    }
    let mut out: String = chars[..cut].iter().collect();
    out.push('…');
    out
}

/// A text for a menu: cut, and with "&" doubled, since a single one would be
/// left out and underline the next letter. The menu library doubles "_" itself.
fn menu_text(s: &str, max: usize) -> String {
    truncate_label(s, max).replace('&', "&&")
}

/// can_pause: blackup runs and is new enough (the UI knows its API level).
pub fn menu_model(
    state: TrayState,
    tooltip: &str,
    texts: &TrayTexts,
    pools: &[TrayPool],
    can_pause: bool,
) -> Vec<Entry> {
    let mut v = Vec::new();
    let header = tooltip.lines().next().unwrap_or("").trim();
    if !header.is_empty() {
        v.push(Entry::Header(menu_text(header, HEADER_CHARS)));
        v.push(Entry::Separator);
    }
    v.push(Entry::Item {
        id: "open".into(),
        label: texts.open.clone(),
    });
    if !pools.is_empty() {
        let items = pools
            .iter()
            .map(|p| Entry::Item {
                id: format!("pool:{}", p.id),
                label: menu_text(&p.label, POOL_LABEL_CHARS),
            })
            .collect();
        v.push(Entry::Submenu {
            label: texts.pools.clone(),
            items,
        });
    }
    match state {
        TrayState::Down => v.push(Entry::Item {
            id: "start_daemon".into(),
            label: texts.start_daemon.clone(),
        }),
        _ if !can_pause => {}
        TrayState::Paused => v.push(Entry::Item {
            id: "resume".into(),
            label: texts.resume.clone(),
        }),
        _ => {
            let labels = [&texts.pause_hour, &texts.pause_morning, &texts.pause_open];
            v.push(Entry::Submenu {
                label: texts.pause.clone(),
                items: PAUSE_CHOICES
                    .iter()
                    .zip(labels)
                    .map(|(choice, label)| Entry::Item {
                        id: format!("pause:{choice}"),
                        label: label.clone(),
                    })
                    .collect(),
            });
        }
    }
    v.push(Entry::Separator);
    v.push(Entry::Item {
        id: "quit".into(),
        label: texts.quit.clone(),
    });
    v
}

pub fn action_for(id: &str) -> TrayAction {
    match id {
        "open" => TrayAction::Open,
        "start_daemon" => TrayAction::StartDaemon,
        "resume" => TrayAction::Resume,
        "quit" => TrayAction::Quit,
        _ => {
            if let Some(choice) = id.strip_prefix("pause:") {
                let known = PAUSE_CHOICES.into_iter().find(|c| *c == choice);
                return known.map_or(TrayAction::Nothing, TrayAction::Pause);
            }
            match id.strip_prefix("pool:") {
                Some(p) if !p.is_empty() => TrayAction::Pool(p.to_string()),
                _ => TrayAction::Nothing,
            }
        }
    }
}

/// The icon as PNG (scripts/gui/icons.sh draws it). Paused and not running
/// are both grey; the menu and the tooltip tell them apart.
pub fn tray_png(state: TrayState) -> &'static [u8] {
    match state {
        TrayState::Ok => include_bytes!("../icons/tray/tray-ok.png"),
        TrayState::Syncing => include_bytes!("../icons/tray/tray-syncing.png"),
        TrayState::Problem => include_bytes!("../icons/tray/tray-problem.png"),
        TrayState::Paused | TrayState::Down => include_bytes!("../icons/tray/tray-off.png"),
    }
}

fn icon(state: TrayState) -> tauri::Result<Image<'static>> {
    Image::from_bytes(tray_png(state))
}

fn build_menu<R: Runtime>(app: &AppHandle<R>, entries: &[Entry]) -> tauri::Result<Menu<R>> {
    let menu = Menu::new(app)?;
    for e in entries {
        match e {
            Entry::Header(text) => menu.append(&MenuItem::with_id(
                app,
                "header",
                text,
                false,
                None::<&str>,
            )?)?,
            Entry::Item { id, label } => {
                menu.append(&MenuItem::with_id(app, id, label, true, None::<&str>)?)?
            }
            Entry::Separator => menu.append(&PredefinedMenuItem::separator(app)?)?,
            Entry::Submenu { label, items } => {
                let sub = Submenu::new(app, label, true)?;
                for it in items {
                    if let Entry::Item { id, label } = it {
                        sub.append(&MenuItem::with_id(app, id, label, true, None::<&str>)?)?;
                    }
                }
                menu.append(&sub)?;
            }
        }
    }
    Ok(menu)
}

/// Shows, unminimizes and focuses the main window.
pub fn show_main<R: Runtime>(app: &AppHandle<R>) {
    if let Some(w) = app.get_webview_window("main") {
        let _ = w.unminimize();
        let _ = w.show();
        let _ = w.set_focus();
    }
}

fn on_menu<R: Runtime>(app: &AppHandle<R>, id: &str) {
    match action_for(id) {
        TrayAction::Open => {
            show_main(app);
            let _ = app.emit("tray://open", ());
        }
        TrayAction::Pool(pool) => {
            show_main(app);
            let _ = app.emit("tray://pool", pool);
        }
        TrayAction::StartDaemon => {
            let _ = app.emit("tray://start-daemon", ());
        }
        // the window stays as it is: the UI notifies if it does not work
        TrayAction::Pause(choice) => {
            let _ = app.emit("tray://pause", choice);
        }
        TrayAction::Resume => {
            let _ = app.emit("tray://resume", ());
        }
        TrayAction::Quit => app.exit(0),
        TrayAction::Nothing => {}
    }
}

/// The icon before the UI reports: the neutral grey cursor, never a state the
/// app does not know yet (final review M9). The menu has no "Start blackup"
/// entry until then.
const START_ICON: TrayState = TrayState::Down;

/// Creates the tray icon at start (neutral until the UI reports).
pub fn create<R: Runtime>(app: &AppHandle<R>) -> tauri::Result<()> {
    let menu = build_menu(
        app,
        &menu_model(TrayState::Syncing, "", &TrayTexts::initial(), &[], false),
    )?;
    TrayIconBuilder::with_id(TRAY_ID)
        .icon(icon(START_ICON)?)
        .menu(&menu)
        .on_menu_event(|app, ev| on_menu(app, ev.id().as_ref()))
        .build(app)?;
    Ok(())
}

#[tauri::command]
pub fn set_tray(
    app: AppHandle,
    state: String,
    tooltip: String,
    texts: TrayTexts,
    pools: Vec<TrayPool>,
    can_pause: bool,
) -> Result<(), ApiErr> {
    let st = TrayState::parse(&state)?;
    // no tray host (e.g. xvfb in gui-e2e): create() only warned, so do nothing
    let Some(tray) = app.tray_by_id(TRAY_ID) else {
        return Ok(());
    };
    let menu =
        build_menu(&app, &menu_model(st, &tooltip, &texts, &pools, can_pause)).map_err(internal)?;
    tray.set_menu(Some(menu)).map_err(internal)?;
    tray.set_icon(Some(icon(st).map_err(internal)?))
        .map_err(internal)?;
    tray.set_tooltip(Some(truncate_label(&tooltip, TOOLTIP_CHARS)))
        .map_err(internal)?;
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;

    fn texts() -> TrayTexts {
        TrayTexts {
            open: "Open".into(),
            pools: "Pools".into(),
            start_daemon: "Start blackup".into(),
            quit: "Quit".into(),
            pause: "Pause".into(),
            pause_hour: "For 1 hour".into(),
            pause_morning: "Until tomorrow morning".into(),
            pause_open: "Until I resume".into(),
            resume: "Resume".into(),
        }
    }

    fn item(id: &str, label: &str) -> Entry {
        Entry::Item {
            id: id.into(),
            label: label.into(),
        }
    }

    fn pause_menu() -> Entry {
        Entry::Submenu {
            label: "Pause".into(),
            items: vec![
                item("pause:hour", "For 1 hour"),
                item("pause:morning", "Until tomorrow morning"),
                item("pause:open", "Until I resume"),
            ],
        }
    }

    /// Between "Open" and "Quit", without header and separators.
    fn middle(state: TrayState, can_pause: bool) -> Vec<Entry> {
        let m = menu_model(state, "", &texts(), &[], can_pause);
        assert_eq!(m.first(), Some(&item("open", "Open")), "{state:?}");
        assert_eq!(m.last(), Some(&item("quit", "Quit")), "{state:?}");
        m[1..m.len() - 2].to_vec()
    }

    #[test]
    fn running_offers_a_pause_and_a_paused_one_to_resume() {
        // also while it starts again (syncing) or did not (problem): pausing again is possible
        for st in [TrayState::Ok, TrayState::Syncing, TrayState::Problem] {
            assert_eq!(middle(st, true), vec![pause_menu()], "{st:?}");
        }
        assert_eq!(
            middle(TrayState::Paused, true),
            vec![item("resume", "Resume")]
        );
    }

    #[test]
    fn an_older_or_stopped_blackup_offers_neither() {
        for st in [
            TrayState::Ok,
            TrayState::Syncing,
            TrayState::Problem,
            TrayState::Paused,
        ] {
            assert_eq!(middle(st, false), vec![], "{st:?}");
        }
        for can_pause in [true, false] {
            assert_eq!(
                middle(TrayState::Down, can_pause),
                vec![item("start_daemon", "Start blackup")]
            );
        }
    }

    #[test]
    fn a_paused_menu_says_until_when() {
        let pools = [TrayPool {
            id: "p1".into(),
            label: "docs – Paused".into(),
        }];
        let tooltip = "blackup – Paused until 18:00\n1 file in docs has several versions";
        assert_eq!(
            menu_model(TrayState::Paused, tooltip, &texts(), &pools, true),
            vec![
                Entry::Header("blackup – Paused until 18:00".into()),
                Entry::Separator,
                item("open", "Open"),
                Entry::Submenu {
                    label: "Pools".into(),
                    items: vec![item("pool:p1", "docs – Paused")],
                },
                item("resume", "Resume"),
                Entry::Separator,
                item("quit", "Quit"),
            ]
        );
    }

    #[test]
    fn a_name_with_an_ampersand_is_shown_as_it_is() {
        let pools = [TrayPool {
            id: "p1".into(),
            label: "R&D_x && more".into(),
        }];
        let m = menu_model(TrayState::Ok, "a & b", &texts(), &pools, false);
        assert_eq!(m[0], Entry::Header("a && b".into()));
        let Entry::Submenu { items, .. } = &m[3] else {
            panic!("{m:?}")
        };
        assert_eq!(items[0], item("pool:p1", "R&&D_x &&&& more"));
        // cut by what is shown, not by what is written
        let long = [TrayPool {
            id: "p1".into(),
            label: "&".repeat(POOL_LABEL_CHARS),
        }];
        let m = menu_model(TrayState::Ok, "", &texts(), &long, false);
        let Entry::Submenu { items, .. } = &m[1] else {
            panic!("{m:?}")
        };
        assert_eq!(items[0], item("pool:p1", &"&&".repeat(POOL_LABEL_CHARS)));
    }

    #[test]
    fn the_longest_pause_header_is_not_cut() {
        let h = "blackup – Pausiert bis Mi., 30. Sept. 2026, 06:00";
        let m = menu_model(TrayState::Paused, h, &texts(), &[], true);
        assert_eq!(m[0], Entry::Header(h.into()));
    }

    /// Names of events, choices and texts must be the same on both sides.
    #[test]
    fn the_ui_knows_the_same_names() {
        let ipc = include_str!("../../src/lib/ipc.ts");
        let rust = include_str!("tray.rs");
        for event in ["open", "pool", "start-daemon", "pause", "resume"] {
            let name = format!("'tray://{event}'");
            assert!(ipc.contains(&name), "{name} in ipc.ts");
            let name = format!("app.emit(\"tray://{event}\"");
            assert!(rust.contains(&name), "{name} in tray.rs");
        }
        let choices = include_str!("../../src/lib/pause.ts")
            .lines()
            .find_map(|l| l.strip_prefix("export type PauseChoice = "))
            .unwrap();
        let ours = PAUSE_CHOICES.map(|c| format!("'{c}'")).join(" | ");
        assert_eq!(choices, format!("{ours};"));

        let at = ipc.find("export interface TrayTexts {").unwrap();
        let body = &ipc[at..at + ipc[at..].find('}').unwrap()];
        let json: serde_json::Map<String, serde_json::Value> = body[body.find('{').unwrap() + 1..]
            .split(';')
            .filter_map(|f| f.trim().strip_suffix(": string"))
            .map(|k| (k.to_string(), k.into()))
            .collect();
        let t: TrayTexts = serde_json::from_value(json.into()).unwrap();
        assert_eq!(
            [
                t.pause,
                t.pause_hour,
                t.pause_morning,
                t.pause_open,
                t.resume
            ],
            [
                "pause",
                "pause_hour",
                "pause_morning",
                "pause_open",
                "resume"
            ]
        );
    }

    #[test]
    fn states_parse() {
        assert_eq!(TrayState::parse("ok").unwrap(), TrayState::Ok);
        assert_eq!(TrayState::parse("down").unwrap(), TrayState::Down);
        assert_eq!(TrayState::parse("paused").unwrap(), TrayState::Paused);
        assert_eq!(TrayState::parse("connecting").unwrap_err().kind, "usage");
    }

    #[test]
    fn labels_are_cut_by_characters_never_inside_one() {
        assert_eq!(truncate_label("projects", 48), "projects");
        assert_eq!(truncate_label("äöü-long-name", 5), "äöü-…");
        // NFD: "A" + combining diaeresis must not be separated
        let nfd = "Ä\u{0308}rzte".replace('Ä', "A");
        assert_eq!(nfd.chars().count(), 6);
        assert_eq!(truncate_label(&nfd, 2), "…");
        assert_eq!(truncate_label(&nfd, 3), "A\u{0308}…");
        let long = "x".repeat(300);
        assert_eq!(truncate_label(&long, 48).chars().count(), 48);
        assert!(truncate_label(&long, 48).ends_with('…'));
    }

    #[test]
    fn menu_when_running() {
        let pools = vec![TrayPool {
            id: "p1".into(),
            label: "projects – in sync".into(),
        }];
        let tooltip = "All in sync\nsecond line";
        let m = menu_model(TrayState::Ok, tooltip, &texts(), &pools, false);
        assert_eq!(
            m,
            vec![
                Entry::Header("All in sync".into()),
                Entry::Separator,
                Entry::Item {
                    id: "open".into(),
                    label: "Open".into()
                },
                Entry::Submenu {
                    label: "Pools".into(),
                    items: vec![Entry::Item {
                        id: "pool:p1".into(),
                        label: "projects – in sync".into()
                    }],
                },
                Entry::Separator,
                Entry::Item {
                    id: "quit".into(),
                    label: "Quit".into()
                },
            ]
        );
    }

    #[test]
    fn menu_when_down_offers_start_and_no_empty_parts() {
        let m = menu_model(TrayState::Down, "", &texts(), &[], false);
        assert_eq!(
            m,
            vec![
                Entry::Item {
                    id: "open".into(),
                    label: "Open".into()
                },
                Entry::Item {
                    id: "start_daemon".into(),
                    label: "Start blackup".into()
                },
                Entry::Separator,
                Entry::Item {
                    id: "quit".into(),
                    label: "Quit".into()
                },
            ]
        );
    }

    #[test]
    fn menu_actions() {
        assert_eq!(action_for("open"), TrayAction::Open);
        assert_eq!(
            action_for("pool:abc-123"),
            TrayAction::Pool("abc-123".into())
        );
        assert_eq!(action_for("start_daemon"), TrayAction::StartDaemon);
        assert_eq!(action_for("quit"), TrayAction::Quit);
        assert_eq!(action_for("header"), TrayAction::Nothing);
        assert_eq!(action_for("pool:"), TrayAction::Nothing);
        assert_eq!(action_for("resume"), TrayAction::Resume);
        assert_eq!(action_for("pause:"), TrayAction::Nothing);
        assert_eq!(action_for("pause:week"), TrayAction::Nothing);
        for c in PAUSE_CHOICES {
            assert_eq!(action_for(&format!("pause:{c}")), TrayAction::Pause(c));
        }
        // a pool ID never becomes another action
        assert_eq!(
            action_for("pool:pause:hour"),
            TrayAction::Pool("pause:hour".into())
        );
    }

    #[test]
    fn the_start_icon_is_neutral_grey() {
        assert_eq!(START_ICON, TrayState::Down);
    }

    /// A colour of the dark theme: the icon's tile is black like it.
    fn token(name: &str) -> [u8; 4] {
        let css = include_str!("../../src/app.css");
        let dark = &css[css.find(":root[data-theme=\"dark\"] {").unwrap()..];
        let dark = &dark[..dark.find('}').unwrap()];
        let at = dark.find(&format!("--{name}: #")).unwrap() + name.len() + 5;
        let hex = |i: usize| u8::from_str_radix(&dark[at + 2 * i..at + 2 * i + 2], 16).unwrap();
        [hex(0), hex(1), hex(2), 255]
    }

    #[test]
    fn the_cursor_of_the_tray_icon_is_the_state() {
        for (st, name) in [
            (TrayState::Ok, "ok"),
            (TrayState::Syncing, "sync"),
            (TrayState::Problem, "warn"),
            (TrayState::Paused, "mut"),
            (TrayState::Down, "mut"),
        ] {
            let img = Image::from_bytes(tray_png(st)).unwrap();
            assert_eq!((img.width(), img.height()), (44, 44), "{st:?}");
            let at = |x: usize, y: usize| &img.rgba()[(y * 44 + x) * 4..][..4];
            assert_eq!(at(32, 21), token(name), "{st:?}: cursor");
            assert_eq!(at(0, 0), [0, 0, 0, 255], "{st:?}: tile");
            assert_eq!(at(9, 19), [255; 4], "{st:?}: stem of the b");
        }
    }
}
