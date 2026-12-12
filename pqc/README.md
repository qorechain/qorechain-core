# libqorepqc

The Rust library behind `x/pqc`: ML-DSA-87 (FIPS 204) and ML-KEM-1024
(FIPS 203) through a C interface. Build it with `make pqc-lib` at the top of the
repository.

`build.rs` embeds the SHA-256 of `Cargo.toml`, `Cargo.lock`, `build.rs` and
`src/` in the library. These files are kept byte for byte as they were built for
the networks, so the digest printed by

```bash
python3 scripts/native-fingerprint.py digest pqc
python3 scripts/native-fingerprint.py lib <path to libqorepqc.so> qorepqc
```

is the same for this source and for the library shipped with a release.

Licence: like the rest of this repository, Apache-2.0 (see `LICENSE` at the top).
The `license` field of `Cargo.toml` still names the crate's earlier terms only
because changing it would change that digest; it is updated with the next build
of the library.
