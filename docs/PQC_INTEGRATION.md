# PQC Integration Guide

## Overview

QoreChain implements NIST-standardized post-quantum cryptographic algorithms at the protocol level. Unlike chains that retrofit PQC, QoreChain uses PQC as its primary signature scheme with a hybrid architecture that bridges classical and quantum-resistant cryptography.

## Supported Algorithms

| Algorithm | Standard | Purpose | Key Size |
|-----------|----------|---------|----------|
| Dilithium-5 (ML-DSA-87) | FIPS 204 | Digital signatures | PK: 2592B, SK: 4896B, Sig: 4627B |
| ML-KEM-1024 | FIPS 203 | Key encapsulation | PK: 1568B, CT: 1568B, SS: 32B |

## Architecture

The PQC implementation uses a Rust FFI bridge:

```
Go (x/pqc) -> CGO -> C FFI -> Rust (libqorepqc)
```

The Rust library (`libqorepqc`, source in [`pqc/`](../pqc)) wraps the audited FIPS-standard crates
(`fips204` for ML-DSA-87, `fips203` for ML-KEM-1024) and exposes C-compatible
functions. SHAKE-256 (FIPS-202) is provided by `golang.org/x/crypto/sha3`. These
are the same standard implementations used by the public `qorechain-pqc` library,
so on-chain signatures are **byte-compatible** with any standard ML-DSA-87
verifier (Cloudflare CIRCL, @noble/post-quantum, Bouncy Castle, liboqs).

Build it with `make pqc-lib`, which installs it under `lib/<os>_<arch>/`. The
library carries the SHA-256 of its own source and the binary carries the digest
it was built for (`x/pqc/ffi/fingerprint_expected.go`); the node refuses to
start when the two differ. After changing anything under `pqc/`, run:

```bash
python3 scripts/native-fingerprint.py write-go pqc x/pqc/ffi/fingerprint_expected.go ffi ExpectedSourceDigest
make pqc-lib
```

## Interoperability & client libraries

Because the chain uses the final NIST standards (not a custom variant), standard
tooling interoperates directly:

| Where | Package | Install |
|-------|---------|---------|
| JavaScript/TypeScript | `@qorechain/pqc` | `npm i @qorechain/pqc` |
| Python | `qorechain-pqc` | `pip install qorechain-pqc` (then `import qorpqc`) |
| Rust | `qorechain-pqc` | `cargo add qorechain-pqc` |
| Go | `…/qorechain-pqc/go` | `go get github.com/qorechain/qorechain-pqc/go@v0.1.0` |
| Java | `io.github.qorechain:qorechain-pqc` | Maven Central — add the dependency (`<version>0.1.0</version>`) |
| C | source bindings | see the [qorechain-pqc](https://github.com/qorechain/qorechain-pqc) repo |

**Universal wallet adapter.** `@qorechain/wallet-adapter` lets any Cosmos wallet
(Keplr, Leap, Cosmostation) add QoreChain and sign its PQC-required transactions
with no wallet-side changes: the wallet produces an ordinary `SIGN_MODE_DIRECT`
signature over the final body, into which the adapter has already layered the
standard ML-DSA-87 hybrid extension. MetaMask works unmodified on the EVM lane
inside an EVM authorisation window, which the account opens with a hybrid-signed
Cosmos-lane message after registering its post-quantum key (see
[EVM_WINDOW.md](EVM_WINDOW.md)).

## Key Registration

Accounts register PQC keys via `MsgRegisterPQCKeyV2` (or the legacy
`MsgRegisterPQCKey`), signed with the account's classical key: a registration is
the one transaction a keyless account may send without the hybrid extension. The
chain never registers a key on its own, for example from a public key carried in
a transaction's hybrid extension.

```
Key Types:
  - hybrid: Both Dilithium-5 and secp256k1 (recommended)
  - pqc_only: Dilithium-5 only
  - classical_only: refused (it registers no post-quantum key and would leave
    the account unable to sign)
```

Key-encapsulation algorithms (ML-KEM) cannot be registered as an account's
signing key; publish an ML-KEM key with `MsgRegisterKEMKey` instead
([PQC_KEM_REGISTRY.md](PQC_KEM_REGISTRY.md)).

### Signed-message domains

Every message a post-quantum key signs starts with its own domain tag, so a
signature made for one purpose never verifies for another. These are the exact
preimages the chain verifies (`x/pqc/types`); `‖` is concatenation, `BE32` and
`BE64` are big-endian lengths or integers.

| Purpose | Preimage |
|---------|----------|
| Cosmos transaction (hybrid extension) | `"qorechain-pqc-hybrid-v2" ‖ BE64(len chain_id) ‖ chain_id ‖ BE32(len B0) ‖ B0 ‖ BE32(len auth_info) ‖ auth_info`, where `B0` is the body without the hybrid extension (`HybridSignBytes`) |
| Proof of possession (single key) | `"qorechain-pqc-pop-v1\|<chain-id>\|<algorithm id, decimal>\|<account>\|<hex public key>"` (`ProofOfPossessionSignBytes`) |
| Key rotation (old and new key) | `"qorechain-pqc-rotate-v1\|<chain-id>\|<algorithm id, decimal>\|<account>\|<hex old key>\|<hex new key>"` (`RotationSignBytes`) |
| Algorithm migration (old and new key) | `"qorechain-key-migration-v2" ‖ BE64(len chain_id) ‖ chain_id ‖ BE64(len account) ‖ account ‖ BE32(from) ‖ BE32(to) ‖ BE64(height) ‖ BE32(len old) ‖ old ‖ BE32(len new) ‖ new` (`MigrationSignBytes`) |
| Multisig member signature | `"qorechain-pqc-multisig-v1" ‖ BE64(len chain_id) ‖ chain_id ‖ BE64(account_number) ‖ BE64(sequence) ‖ BE32(len address) ‖ address ‖ BE32(len B0) ‖ B0 ‖ BE32(len A0) ‖ A0` (`MultisigSignBytes`) |
| Multisig member proof of possession | `"qorechain-pqc-multisig-pop-v1\|" ‖ chain_id ‖ "\|" ‖ BE32(algorithm id) ‖ "\|" ‖ account ‖ "\|" ‖ raw public key` (`MultisigMemberPossessionSignBytes`) |
| SVM window key proof (ed25519 Solana key) | `"qorechain-svm-window-key-v1\|<chain-id>\|<sender>\|<base58 key>"`, with `"\|<decimal N>"` appended for the key's N-th later window (see the `MsgOpenSVMWindow` proto) |

The first hybrid form (no domain tag, no chain id) and the first migration form
(`qorechain-key-migration:chain=..`) are verified only for blocks below the
`pqc-sign-bytes-v2` switch, so history replays; new signatures must use the
forms above.

The key derivation tag `qorechain:pqc:v1` is not a signing domain: it is the
prefix of the seed `SHAKE-256("qorechain:pqc:v1|" + address + "|" + mnemonic, 32)`
from which the SDK, the wallet adapter and `tx pqc recover-key` derive an
account's ML-DSA-87 key (canonical lower-case bech32 address, normalised
mnemonic).

### Proof of possession and `possession_proven`

`MsgRegisterPQCKeyV2` may carry `proof_of_possession`: the key's signature over
`qorechain-pqc-pop-v1|<chain-id>|<algorithm id>|<account>|<hex public key>`.
It is optional; when present it must verify.

From v3.2.4 (`pqc-possession-flag`) the account record says whether its current
key was proven: `possession_proven` in `GET /qorechain/pqc/v1/account/{address}`
is true after a registration that carried a valid proof, or after a rotation or
migration (both verify a signature by the new key over bytes naming the chain,
the account and the key). It is false after a registration without a proof, so
a key that changes without one clears it, and false for every record written
before v3.2.4.

A key registered without a proof may be a key whose secret the account does
not hold. Anything that treats a registered key as the account's own should
check `possession_proven`. In particular the `pqcKeyStatus` and `pqcVerify` EVM
precompiles must not be activated for contracts unless the contracts check it
(see [EVM_PRECOMPILES.md](EVM_PRECOMPILES.md)).

## Hybrid Signatures (v1.1.0)

The hybrid signature system adds an ML-DSA-87 signature to every Cosmos transaction alongside the classical secp256k1 signature, without changing how classical wallets build and sign transactions.

### How It Works

1. **TX Extension**: PQC signatures are attached as a `PQCHybridSignature` TX extension. The extension carries:
   - `AlgorithmID`: Identifies the PQC algorithm (e.g., Dilithium-5)
   - `PQCSignature`: The raw ML-DSA-87 signature bytes (4627 bytes for Dilithium-5)
   - `PQCPublicKey` (optional, informational): never used to verify and never registered by the chain. A key is registered only by an explicit `MsgRegisterPQCKey` / `MsgRegisterPQCKeyV2` transaction.

2. **What each signature covers**:
   - The PQC signature covers `B0` (the transaction body with the `PQCHybridSignature` extension removed, every other field and extension kept in order) and the `auth_info` bytes. The chain re-derives `B0` by stripping that one extension from the received body.
   - The classical signature is taken last, over the FINAL body, **including** the PQC extension (SIGN_MODE_DIRECT `SignDoc{body_bytes, auth_info_bytes, chain_id, account_number}`, or the SIGN_MODE_TEXTUAL screens of the same bytes). Attaching the extension after the classical signature changes the signed bytes and the chain refuses the transaction. Amino JSON cannot cover an extension and is refused.

3. **Ante Handler**: The `PQCHybridVerifyDecorator` runs in the ante handler chain after `PQCVerify` and before `AIAnomaly`:
   ```
   PQCVerify → PQCHybridVerify → AIAnomaly → ... → SigVerify
   ```

4. **Verification paths** (per signer):
   - **Account has a PQC key + extension present**: the PQC signature is verified against the registered key.
   - **Account has a PQC key + no extension**: refused in `HybridRequired` mode, except key maintenance that the rules allow without it.
   - **No PQC key + extension present**: nothing can be verified. In `HybridRequired` mode the transaction is refused unless it is a registration; otherwise the extension is ignored. The key is NOT registered from the extension.
   - **No PQC key + no extension**: classical only in `HybridOptional`; in `HybridRequired` only a key registration (or an unjail of a keyless validator) is admitted, so a new account can register its first key with its classical signature.

### Hybrid Signature Modes

Governance controls the enforcement level via the `HybridSignatureMode` parameter:

| Mode | Value | Behavior |
|------|-------|----------|
| Disabled | 0 | Classical only; PQC extensions ignored |
| Optional | 1 (default) | PQC verified if present; classical fallback allowed |
| Required | 2 | Both signatures mandatory; classical-only transactions rejected |

### Querying the Mode

```bash
# CLI
qorechaind query pqc hybrid-mode

# JSON-RPC
curl -X POST http://localhost:8545 -H "Content-Type: application/json" \
  -d '{"jsonrpc":"2.0","id":1,"method":"qor_getHybridSignatureMode","params":[]}'
```

### Events

| Event | Description |
|-------|-------------|
| `pqc_hybrid_verify` | Both classical and PQC signatures verified |
| `pqc_hybrid_classical_only` | Transaction processed with classical signature only |

## SHAKE-256 — Default QoreChain Hash

SHAKE-256 (the SHA-3 / Keccak family extendable-output function, FIPS 202) is the
**default application-level hash** for every QoreChain-controlled commitment and
identifier. Together with Dilithium-5 (signatures) and ML-KEM-1024 (key
encapsulation) it completes the chain's post-quantum baseline: the three
documented PQC algorithms are all implemented *and* default.

The canonical implementation is the `qorehash` package (pure Go,
`golang.org/x/crypto/sha3`, no FFI, no build tags — byte-for-byte reproducible in
both community and full builds):

- `qorehash.Sum256(data)` / `qorehash.Sum(data)` — 32-byte digest (drop-in for `sha256.Sum256`)
- `qorehash.New()` — streaming `hash.Hash` with 32-byte output (drop-in for `sha256.New()`)
- `qorehash.SumN(data, n)` — variable-length XOF output
- `qorehash.ConcatHash(left, right)` — second-preimage-resistant Merkle node hash (length-prefixed)
- `qorehash.DomainHash(domain, data)` — domain-separated hash

The `x/pqc` module additionally exposes the original `SHAKE256*` helpers, which
produce identical output.

**Where SHAKE-256 is the default (QoreChain-controlled, producer = verifier):**
multilayer state-anchor `canonicalTransitionRoot`; rdk withdrawal Merkle roots,
DA content-addressing and optimistic `batchTransitionRoot`; the in-tree STARK
prover/verifier transcript and Merkle commitments; cross-VM message IDs; SVM
address/program/account derivation; QCA reputation-weighted proposer selection;
abstract-account address derivation.

**Where native hashes are deliberately retained (hybrid only at network egress):**
external-chain verification keeps each foreign chain's own format — Bitcoin
`sha256d`, Ethereum MPT `keccak256`, Ethereum Beacon SSZ `sha256`, BLS/Pedersen
(bridge light-clients). Framework hashing owned by Cosmos SDK / QoreChain Consensus Engine / IAVL,
EVM ABI selectors (keccak256), the SVM tx-signature that mirrors the QoreChain Consensus Engine's tx
hash, and Solana SVM syscalls (`sol_sha256`/`sol_keccak256`) are unchanged so
existing bytecode and tooling keep working.

## Building with PQC

```bash
# The PQC library must be available in lib/{os}_{arch}/
# Download from releases or build from qorechain-internal repo

# Build with CGO
CGO_ENABLED=1 go build -o qorechaind ./cmd/qorechaind/

# The library is loaded at runtime
export LD_LIBRARY_PATH=$PWD/lib/linux_amd64  # Linux
export DYLD_LIBRARY_PATH=$PWD/lib/darwin_arm64  # macOS ARM
```

## Bridge PQC Integration

All bridge validator attestations use Dilithium-5 signatures. Bridge operations include ML-KEM commitments for quantum-safe verification.
