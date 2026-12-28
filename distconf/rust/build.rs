// =============================================================================
// ESSENTIAL PROCESS:
// Cargo build script for distconf-rs, locating, compiling, and linking libdistconf.
//
// DATA FLOW:
// 1. Input: Target OS and manifest directory environment variables.
// 2. Logic: Locates libdistconf shared library and sets rustc search and link flags.
// 3. Output: Cargo build instructions for native dynamic linking.

// KEY PARAMETERS:
// - LIBDISTCONF_PATH / LIBDISTCONF_DIR: Optional environment override paths.
// =============================================================================

use std::env;
use std::path::PathBuf;
use std::process::Command;

fn main() {
    println!("cargo:rerun-if-env-changed=LIBDISTCONF_PATH");
    println!("cargo:rerun-if-env-changed=LIBDISTCONF_DIR");

    let ext = if cfg!(target_os = "macos") {
        "dylib"
    } else if cfg!(target_os = "windows") {
        "dll"
    } else {
        "so"
    };
    let lib_name = format!("libdistconf.{}", ext);

    if let Ok(path) = env::var("LIBDISTCONF_PATH") {
        let p = PathBuf::from(&path);
        if p.is_file() || p.join(&lib_name).is_file() {
            println!("cargo:rerun-if-changed={}", p.display());
            return;
        }
    }

    if let Ok(home) = env::var("HOME").or_else(|_| env::var("USERPROFILE")) {
        let user_lib = PathBuf::from(home).join(".bastien").join("lib").join(&lib_name);
        if user_lib.is_file() {
            println!("cargo:rerun-if-changed={}", user_lib.display());
            return;
        }
    }

    let manifest_dir = PathBuf::from(
        env::var("CARGO_MANIFEST_DIR").unwrap_or_else(|_| env::current_dir().unwrap().to_string_lossy().into_owned()),
    );
    let root_dir = manifest_dir
        .parent()
        .and_then(|p| p.parent())
        .map(|p| p.to_path_buf())
        .unwrap_or_else(|| manifest_dir.clone());
    let lib_dir = root_dir.join("distconf").join("libdistconf");
    let lib_path = lib_dir.join(&lib_name);

    if !lib_path.exists() && root_dir.join("Makefile").exists() {
        println!("cargo:warning=Shared library missing, attempting to build via root Makefile...");
        let status = Command::new("make")
            .arg("-C")
            .arg(&root_dir)
            .arg("build-lib")
            .status()
            .expect("Failed to execute make command");

        if !status.success() {
            panic!("Failed to build libdistconf via root Makefile");
        }
    }

    println!("cargo:rerun-if-changed={}", lib_path.display());
}
