//! The tray icon (spec 5.1): four states, tooltip, menu with the pools.

use serde::Deserialize;
use tauri::image::Image;
use tauri::menu::{Menu, MenuItem, PredefinedMenuItem, Submenu};
use tauri::tray::TrayIconBuilder;
use tauri::{AppHandle, Emitter, Manager, Runtime};

use crate::forward::{internal, ApiErr};

pub const TRAY_ID: &str = "main";
pub const ICON_SIZE: u32 = 32;
const POOL_LABEL_CHARS: usize = 48;
const HEADER_CHARS: usize = 64;
const TOOLTIP_CHARS: usize = 128;

#[derive(Debug, Clone, Copy, PartialEq)]
pub enum TrayState {
    Ok,
    Syncing,
    Problem,
    Down,
}

impl TrayState {
    pub fn parse(s: &str) -> Result<TrayState, ApiErr> {
        match s {
            "ok" => Ok(TrayState::Ok),
            "syncing" => Ok(TrayState::Syncing),
            "problem" => Ok(TrayState::Problem),
            "down" => Ok(TrayState::Down),
            _ => Err(ApiErr::new("usage", format!("unknown tray state {s:?}"))),
        }
    }

    pub fn color(self) -> [u8; 3] {
        match self {
            TrayState::Ok => [46, 158, 91],
            TrayState::Syncing => [47, 127, 209],
            TrayState::Problem => [217, 130, 43],
            TrayState::Down => [138, 143, 152],
        }
    }
}

#[derive(Debug, Clone, Deserialize)]
pub struct TrayTexts {
    pub open: String,
    pub pools: String,
    pub start_daemon: String,
    pub quit: String,
}

impl TrayTexts {
    /// Until the UI sends its texts (it does right after start).
    fn initial() -> TrayTexts {
        TrayTexts {
            open: "Open blackup".into(),
            pools: "Pools".into(),
            start_daemon: "Start daemon".into(),
            quit: "Quit".into(),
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
    Quit,
    Nothing,
}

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

pub fn menu_model(
    state: TrayState,
    tooltip: &str,
    texts: &TrayTexts,
    pools: &[TrayPool],
) -> Vec<Entry> {
    let mut v = Vec::new();
    let header = tooltip.lines().next().unwrap_or("").trim();
    if !header.is_empty() {
        v.push(Entry::Header(truncate_label(header, HEADER_CHARS)));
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
                label: truncate_label(&p.label, POOL_LABEL_CHARS),
            })
            .collect();
        v.push(Entry::Submenu {
            label: texts.pools.clone(),
            items,
        });
    }
    if state == TrayState::Down {
        v.push(Entry::Item {
            id: "start_daemon".into(),
            label: texts.start_daemon.clone(),
        });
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
        "quit" => TrayAction::Quit,
        _ => match id.strip_prefix("pool:") {
            Some(p) if !p.is_empty() => TrayAction::Pool(p.to_string()),
            _ => TrayAction::Nothing,
        },
    }
}

/// RGBA pixels of a filled dot in the state's colour, transparent around.
pub fn dot_icon(state: TrayState) -> Vec<u8> {
    let [r, g, b] = state.color();
    let mut px = vec![0u8; (ICON_SIZE * ICON_SIZE * 4) as usize];
    let c = (ICON_SIZE as f32 - 1.0) / 2.0;
    let radius = ICON_SIZE as f32 * 0.4;
    for y in 0..ICON_SIZE {
        for x in 0..ICON_SIZE {
            let (dx, dy) = (x as f32 - c, y as f32 - c);
            if dx * dx + dy * dy <= radius * radius {
                let i = ((y * ICON_SIZE + x) * 4) as usize;
                px[i..i + 4].copy_from_slice(&[r, g, b, 255]);
            }
        }
    }
    px
}

fn icon(state: TrayState) -> Image<'static> {
    Image::new_owned(dot_icon(state), ICON_SIZE, ICON_SIZE)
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
        TrayAction::Quit => app.exit(0),
        TrayAction::Nothing => {}
    }
}

/// The icon before the UI reports: the neutral grey dot, never a state the
/// app does not know yet (final review M9). The menu has no "Start daemon"
/// entry until then.
const START_ICON: TrayState = TrayState::Down;

/// Creates the tray icon at start (neutral until the UI reports).
pub fn create<R: Runtime>(app: &AppHandle<R>) -> tauri::Result<()> {
    let menu = build_menu(
        app,
        &menu_model(TrayState::Syncing, "", &TrayTexts::initial(), &[]),
    )?;
    TrayIconBuilder::with_id(TRAY_ID)
        .icon(icon(START_ICON))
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
) -> Result<(), ApiErr> {
    let st = TrayState::parse(&state)?;
    // no tray host (e.g. xvfb in gui-e2e): create() only warned, so do nothing
    let Some(tray) = app.tray_by_id(TRAY_ID) else {
        return Ok(());
    };
    let menu = build_menu(&app, &menu_model(st, &tooltip, &texts, &pools)).map_err(internal)?;
    tray.set_menu(Some(menu)).map_err(internal)?;
    tray.set_icon(Some(icon(st))).map_err(internal)?;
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
            start_daemon: "Start daemon".into(),
            quit: "Quit".into(),
        }
    }

    #[test]
    fn states_parse() {
        assert_eq!(TrayState::parse("ok").unwrap(), TrayState::Ok);
        assert_eq!(TrayState::parse("down").unwrap(), TrayState::Down);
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
        let m = menu_model(TrayState::Ok, "All in sync\nsecond line", &texts(), &pools);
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
        let m = menu_model(TrayState::Down, "", &texts(), &[]);
        assert_eq!(
            m,
            vec![
                Entry::Item {
                    id: "open".into(),
                    label: "Open".into()
                },
                Entry::Item {
                    id: "start_daemon".into(),
                    label: "Start daemon".into()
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
    }

    #[test]
    fn the_start_icon_is_neutral_grey() {
        assert_eq!(START_ICON, TrayState::Down);
    }

    #[test]
    fn icons_are_coloured_dots() {
        for st in [
            TrayState::Ok,
            TrayState::Syncing,
            TrayState::Problem,
            TrayState::Down,
        ] {
            let px = dot_icon(st);
            assert_eq!(px.len(), (ICON_SIZE * ICON_SIZE * 4) as usize);
            let at = |x: u32, y: u32| {
                let i = ((y * ICON_SIZE + x) * 4) as usize;
                [px[i], px[i + 1], px[i + 2], px[i + 3]]
            };
            let [r, g, b] = st.color();
            assert_eq!(at(16, 16), [r, g, b, 255]);
            assert_eq!(at(0, 0)[3], 0);
        }
        assert_ne!(TrayState::Ok.color(), TrayState::Problem.color());
    }
}
