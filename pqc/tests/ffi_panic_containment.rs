//! (v3.2.9) Every exported C function of
//! the PQC library runs its body under the panic guard (`ffi_guard` /
//! `ffi_guard_ptr`, catch_unwind), so no panic unwinds into Go over cgo, which
//! would abort the node. This test reads the library source, so an export
//! added later without the guard fails it until the guard is added.

const SRC: &str = include_str!("../src/lib.rs");

/// Exports that only return a pointer to a static string (nothing to contain):
/// the source fingerprint and commit, added to this
/// list at the v3.2.9 final merge.
const CONSTANT_EXPORTS: &[&str] = &["qore_pqc_source_digest", "qore_pqc_source_commit"];

/// The body of every `extern "C" fn` in src, by name.
fn exports(src: &str) -> Vec<(String, String)> {
    let mut out = Vec::new();
    let mut rest = src;
    while let Some(i) = rest.find("extern \"C\" fn ") {
        let after = &rest[i + "extern \"C\" fn ".len()..];
        let name: String = after.chars().take_while(|c| c.is_alphanumeric() || *c == '_').collect();
        let open = after.find('{').expect("function body");
        // Body up to its matching brace.
        let bytes = after.as_bytes();
        let mut depth = 0usize;
        let mut end = open;
        for (j, &b) in bytes.iter().enumerate().skip(open) {
            if b == b'{' {
                depth += 1;
            } else if b == b'}' {
                depth -= 1;
                if depth == 0 {
                    end = j;
                    break;
                }
            }
        }
        out.push((name, after[open + 1..end].trim().to_string()));
        rest = &after[end..];
    }
    out
}

#[test]
fn every_export_runs_under_the_panic_guard() {
    let ex = exports(SRC);
    assert!(ex.len() >= 14, "found only {} exports; the scanner is broken", ex.len());
    for (name, body) in ex {
        if CONSTANT_EXPORTS.contains(&name.as_str()) {
            assert!(
                body.lines().filter(|l| !l.trim_start().starts_with("//")).collect::<String>().trim()
                    == "SOURCE_DIGEST.as_ptr().cast()"
                    || body.trim() == "SOURCE_COMMIT.as_ptr().cast()",
                "constant export {name} does more than return its static string"
            );
            continue;
        }
        assert!(
            body.starts_with("ffi_guard(") || body.starts_with("ffi_guard_ptr("),
            "export {name} does not run its body under ffi_guard/ffi_guard_ptr"
        );
    }
}

#[test]
fn release_profile_unwinds() {
    // catch_unwind catches nothing under panic = "abort".
    let toml = include_str!("../Cargo.toml");
    let settings: Vec<&str> = toml
        .lines()
        .map(|l| l.split('#').next().unwrap_or("").trim())
        .filter(|l| l.starts_with("panic"))
        .collect();
    assert!(!settings.is_empty(), "Cargo.toml must set panic = \"unwind\"");
    for l in settings {
        assert_eq!(l.replace(' ', ""), "panic=\"unwind\"", "Cargo.toml sets {l}");
    }
}
