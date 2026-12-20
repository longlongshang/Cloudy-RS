fn main() {
    #[cfg(windows)]
    if std::env::var("CARGO_CFG_TARGET_OS").as_deref() == Ok("windows") {
        let icon = "../../resources/windows/cloudy.ico";
        println!("cargo:rerun-if-changed={icon}");
        winresource::WindowsResource::new()
            .set_icon(icon)
            .set("ProductName", "Cloudy-RS")
            .set("FileDescription", "Cloudy-RS")
            .set("OriginalFilename", "cloudy-desktop.exe")
            .set("LegalCopyright", "See LICENSE (AGPL-3.0)")
            .compile()
            .expect("compile the Cloudy-RS icon and version resources");
    }
}
