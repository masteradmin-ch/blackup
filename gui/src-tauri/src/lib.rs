//! blackup GUI shell: a thin layer between the Svelte UI and the local
//! blackup daemon (Phase 4 spec §5.1). It holds no business logic.

mod daemon;
mod desktop;
mod forward;
mod kept;
mod platform;
mod settings;
mod sse;
#[cfg(test)]
mod test_support;
mod tray;
mod update;
mod watch;

use tauri::{Manager, WindowEvent};

#[cfg_attr(mobile, tauri::mobile_entry_point)]
pub fn run() {
    let hidden = desktop::hidden_from_args(std::env::args());
    let home = platform::blackup_home(&platform::Env::from_process());
    let mut builder = tauri::Builder::default();
    if desktop::single_instance_wanted(home.as_deref()) {
        // first: a second launch must reach the running one before anything else starts
        builder = builder.plugin(tauri_plugin_single_instance::init(|app, argv, _cwd| {
            if !desktop::hidden_from_args(argv) {
                tray::show_main(app);
            }
        }));
    }
    builder
        .plugin(tauri_plugin_notification::init())
        .plugin(tauri_plugin_dialog::init())
        .plugin(tauri_plugin_clipboard_manager::init())
        .manage(watch::WatchTask::default())
        .manage(desktop::Launch { hidden })
        .manage(update::UpdateTask::default())
        .setup(move |app| {
            // a missing tray host (xvfb, a desktop without StatusNotifier) must
            // not stop the app: the window and notifications still work
            let tray_ok = match tray::create(app.handle()) {
                Ok(()) => true,
                Err(e) => {
                    eprintln!("blackup-gui: no tray icon: {e}");
                    false
                }
            };
            if desktop::show_window_at_start(hidden, tray_ok) {
                tray::show_main(app.handle());
            }
            Ok(())
        })
        .on_window_event(|window, event| {
            // closing only hides; quitting is in the tray menu (spec §5.1)
            if let WindowEvent::CloseRequested { api, .. } = event {
                api.prevent_close();
                let _ = window.hide();
            }
        })
        .invoke_handler(tauri::generate_handler![
            forward::api,
            watch::watch_subscribe,
            tray::set_tray,
            desktop::notify,
            daemon::start_daemon,
            settings::get_settings,
            settings::set_settings,
            settings::get_state,
            settings::set_state,
            desktop::app_info,
            platform::has_battery,
            platform::download_target,
            kept::open_kept_folder,
            update::run_update,
            update::restart_window,
        ])
        .build(tauri::generate_context!())
        .expect("error while building the blackup GUI")
        .run(|app, event| {
            if let tauri::RunEvent::Exit = event {
                app.state::<watch::WatchTask>().stop();
            }
        });
}
