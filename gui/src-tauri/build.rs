fn main() {
    tauri_build::try_build(tauri_build::Attributes::new().app_manifest(
        tauri_build::AppManifest::new().commands(&[
            "api",
            "watch_subscribe",
            "set_tray",
            "notify",
            "start_daemon",
            "get_settings",
            "set_settings",
            "get_state",
            "set_state",
            "app_info",
            "has_battery",
            "download_target",
            "open_kept_folder",
            "run_update",
            "restart_window",
        ]),
    ))
    .expect("failed to run tauri-build");
}
