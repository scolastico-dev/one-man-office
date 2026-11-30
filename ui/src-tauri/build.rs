fn main() {
    tauri_build::try_build(tauri_build::Attributes::new().app_manifest(
        tauri_build::AppManifest::new().commands(&[
            "get_setup",
            "connect",
            "disconnect",
            "recover",
            "local_connect",
            "relay_connect",
            "get_forwards",
            "preview_forward",
            "open_proxy_browser",
            "expose_forward",
            "stop_forward",
            "set_link_hosts",
            "set_ports",
            "set_terminal",
            "answer_device_approval",
        ]),
    ))
    .expect("Tauri build configuration failed");
}
