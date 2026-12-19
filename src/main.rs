//! Developer entry point. MyGo still owns the window and packages the
//! desktop executable, resources, icon, manifest and Windows installer.
use std::{env, fs, io, path::Path, process::Command};

fn main() -> io::Result<()> {
    if !cfg!(all(windows, target_arch = "x86_64")) {
        return Err(io::Error::other(
            "The first hybrid build targets Windows x64",
        ));
    }
    let root = Path::new(env!("CARGO_MANIFEST_DIR"));
    // A clean cargo run builds the library as a dependency, which need
    // not put the DLL next to the binary. Request the public artifact.
    let target = root.join("target");
    let status = Command::new("cargo")
        .current_dir(root)
        .args(["build", "--locked", "--lib", "--release", "--target-dir"])
        .arg(&target)
        .status()?;
    if !status.success() {
        return Err(io::Error::other("Rust library build failed"));
    }
    let dll = target.join("release/cloudy_core.dll");
    let staging = root.join("resources/windows-amd64");
    fs::create_dir_all(&staging)?;
    fs::copy(&dll, staging.join("cloudy_core.dll"))?;

    let status = Command::new("go")
        .current_dir(root)
        .env("CGO_ENABLED", "0")
        .env("GOWORK", "off")
        .args(["tool", "mygo", "build", "-platform", "windows/amd64"])
        .status()?;
    if !status.success() {
        return Err(io::Error::other("MyGo build failed"));
    }
    let dir = root.join("build/windows-amd64");
    let app = dir.join("Cloudy-RS.exe");
    if !app.is_file() || fs::read(dir.join("cloudy_core.dll"))? != fs::read(dll)? {
        return Err(io::Error::other("Incomplete Cloudy-RS package"));
    }
    fs::copy(root.join("LICENSE"), dir.join("LICENSE"))?;
    println!("Built {}", app.display());
    let mut args = env::args_os().skip(1).peekable();
    if args.peek().is_some_and(|arg| arg == "--build-only") {
        return Ok(());
    }
    let status = Command::new(app).current_dir(dir).args(args).status()?;
    if !status.success() {
        return Err(io::Error::other(format!("Cloudy-RS exited with {status}")));
    }
    Ok(())
}
