fn main() {
    // A relocatable install name for the macOS library: the Go binary finds it
    // through its rpath (x/pqc/ffi cgo flags) or DYLD_LIBRARY_PATH, never at the
    // absolute path of the tree it was built in.
    if std::env::var("CARGO_CFG_TARGET_OS").as_deref() == Ok("macos") {
        println!("cargo:rustc-cdylib-link-arg=-Wl,-install_name,@rpath/libqorepqc.dylib");
    }
    emit_source_fingerprint();
}

// ── Source fingerprint (v3.2.9, INCIDENT-VARIANTS V7) ───────────────────────
//
// The library carries the SHA-256 of the source it was built from, and the
// node refuses to start unless it equals the digest compiled into the Go
// binary (generated from the same source at commit). A library missing a fix
// can no longer start just because it reports the same runtime flags.
//
// The digest (same rule in scripts/native-fingerprint.py and the Go tests):
// the files Cargo.toml, Cargo.lock, build.rs and every regular file under
// src/ (names starting with '.' skipped), as '/'-separated paths relative to
// the crate, sorted bytewise; for each: path, NUL, decimal byte length, NUL,
// the bytes. Lowercase hex of the SHA-256 of that stream.
fn source_digest(root: &std::path::Path) -> String {
    use sha2::{Digest, Sha256};
    fn collect(root: &std::path::Path, rel: &str, out: &mut Vec<String>) {
        let mut entries: Vec<_> = std::fs::read_dir(root.join(rel))
            .unwrap_or_else(|e| panic!("source fingerprint: read {rel}: {e}"))
            .map(|e| e.expect("source fingerprint: dir entry"))
            .collect();
        entries.sort_by_key(|e| e.file_name());
        for e in entries {
            let name = e.file_name().into_string().expect("source fingerprint: non-UTF-8 file name");
            if name.starts_with('.') {
                continue;
            }
            let path = format!("{rel}/{name}");
            let ft = e.file_type().expect("source fingerprint: file type");
            if ft.is_dir() {
                collect(root, &path, out);
            } else if ft.is_file() {
                out.push(path);
            }
        }
    }
    let mut files: Vec<String> = vec!["Cargo.toml".into(), "Cargo.lock".into(), "build.rs".into()];
    collect(root, "src", &mut files);
    files.sort();
    let mut h = Sha256::new();
    for rel in &files {
        let data = std::fs::read(root.join(rel)).unwrap_or_else(|e| panic!("source fingerprint: read {rel}: {e}"));
        h.update(rel.as_bytes());
        h.update([0u8]);
        h.update(data.len().to_string().as_bytes());
        h.update([0u8]);
        h.update(&data);
    }
    h.finalize().iter().map(|b| format!("{b:02x}")).collect()
}

// The commit the library was built from, for the operator: QORE_GIT_COMMIT
// when the build script passes it (a source tarball has no .git), else git,
// else "unknown". Informational: the start-up check compares the digest.
fn source_commit(root: &std::path::Path) -> String {
    if let Ok(c) = std::env::var("QORE_GIT_COMMIT") {
        if !c.trim().is_empty() {
            return c.trim().to_string();
        }
    }
    let git = |args: &[&str]| {
        std::process::Command::new("git")
            .args(args)
            .current_dir(root)
            .output()
            .ok()
            .filter(|o| o.status.success())
            .map(|o| String::from_utf8_lossy(&o.stdout).trim().to_string())
    };
    match git(&["rev-parse", "HEAD"]) {
        Some(c) if !c.is_empty() => {
            let dirty = git(&["status", "--porcelain", "--", "."]).map(|s| !s.is_empty()).unwrap_or(false);
            if dirty { format!("{c}-dirty") } else { c }
        }
        _ => "unknown".to_string(),
    }
}

fn emit_source_fingerprint() {
    let root = std::path::PathBuf::from(std::env::var("CARGO_MANIFEST_DIR").expect("CARGO_MANIFEST_DIR"));
    println!("cargo:rerun-if-changed=src/");
    println!("cargo:rerun-if-changed=Cargo.toml");
    println!("cargo:rerun-if-changed=Cargo.lock");
    println!("cargo:rerun-if-changed=build.rs");
    println!("cargo:rerun-if-env-changed=QORE_GIT_COMMIT");
    println!("cargo:rustc-env=QORE_SOURCE_DIGEST={}", source_digest(&root));
    println!("cargo:rustc-env=QORE_SOURCE_COMMIT={}", source_commit(&root));
}
