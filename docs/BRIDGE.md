# QoreChain Bridge (QCB) Documentation

## Overview

The QoreChain Bridge implements a hub-and-spoke multi-protocol bridge with PQC-secured operations.

## Supported Chains

The bridge supports **37 default chain configurations** registered in `x/bridge/types/DefaultChainConfigs()` plus 8 IBC chains. All bridge operations are gated by per-chain on-chain licenses (see `x/license`).

### Baseline EVM and major non-EVM (10)

| Chain | Type | Protocol | Status |
|-------|------|----------|--------|
| Ethereum | EVM | QCB Native + IBC | Testnet |
| Solana | Solana | QCB Native + IBC | Testnet |
| TON | TON | QCB Native + IBC | Testnet |
| BSC | EVM | QCB Native + IBC | Testnet |
| Avalanche | EVM | QCB Native + IBC | Testnet |
| Polygon | EVM (PoS) | QCB Native + IBC | Testnet |
| Arbitrum | Ethereum L2 | QCB Native + IBC | Testnet |
| Optimism | Ethereum L2 (OP Stack) | QCB Native | Testnet |
| Base | Ethereum L2 (OP Stack) | QCB Native | Testnet |
| Sui | Move VM | QCB Native + IBC | Testnet |

### Cross-network expansion v2.24.0–v2.34.0 — EVM-family (14)

zkSync Era (L2 ZK), Linea (L2 ZK), Scroll (L2 ZK), Blast (L2 Optimistic, yield-bearing), Mantle (L2), Hyperliquid (HyperEVM L1), Berachain (L1, PoL), Sonic (L1), Sei (parallel EVM L1, dual EVM+IBC), Monad (parallel EVM L1, 30-block finality), Plasma (L1, stablecoin-focused, BTC-anchored), Filecoin FVM, Cronos, Kaia.

### Cross-network expansion v2.24.0–v2.34.0 — non-EVM (5)

| Chain | Architecture | Protocol | Default Confirmations |
|-------|--------------|----------|------------------------|
| Starknet | Cairo VM L2 | Dedicated handler + L1 state-update + STARK proof | 12 (L1) |
| XRP Ledger | UNL consensus | Dedicated handler | 4 ledger closes |
| Stellar | SCP | Dedicated handler | 5 ledger closes |
| Hedera | Hashgraph | Dedicated handler + HCS subscription | 4 consensus rounds |
| Algorand | Pure PoS | Dedicated handler | 4 rounds |

### IBC-connected chains (8)

Cosmos Hub, Osmosis, Noble, Celestia, Stride, Akash, Babylon, Injective. Packet flow via Hermes relayer; no sidecar container required.

### Other (NEAR, Bitcoin, Cardano, Polkadot, Tezos, Tron, Aptos)

These 7 chains have bridge configs but are flagged as `Pending` until production handlers ship.

### License surface

- **74 license feature IDs total** in `x/license/types/feature_ids.go`:
  - 1 umbrella (`qcb_bridge`)
  - 36 per-chain `bridge_*`
  - 37 per-chain `validator_*` (10 baseline + 19 non-IBC v2.27.0 + 8 IBC v2.27.0)
- Helper functions: `AllBridgeFeatureIDs()`, `AllValidatorFeatureIDs()`, `AllFeatureIDs()`, `IsValidFeatureID()`, `ChainFromFeature()`

## Architecture

```
                     PQC Security Perimeter
      +----------------------------------------------+
      |                                              |
ETH <-+-> ETH Bridge    +                           |
      |   (QCB Native)  |                           |
SOL <-+-> SOL Bridge    +-> AI Path -> QoreChain    |
      |   (QCB Native)  |   Optimizer  Hub          |
TON <-+-> TON Bridge    |                           |
      |   (QCB Native)  |                           |
BSC <-+-> EVM Bridge    +                           |
      |   (QCB Native)                               |
POLY<-+-> Polygon Bridge                             |
      |   (QCB Native)                               |
ARB <-+-> Arbitrum Bridge                            |
      |   (QCB Native)                               |
SUI <-+-> Sui Bridge                                 |
      |   (QCB Native)                               |
      |                                              |
IBC chains <-> IBC Module (native, no bridge needed)     |
      |                                              |
      +----------------------------------------------+
```

## Security

1. **7-of-10 Multisig**: Bridge validator set requires 7 PQC signatures from 10 validators
2. **24-hour Challenge Period**: Large withdrawals (>100K QOR equivalent) have a 24h delay
3. **Circuit Breaker**: Per-chain limits on single transfers and daily aggregates
4. **PQC Attestations**: All bridge validator signatures use Dilithium-5
5. **ML-KEM Commitments**: Quantum-safe commitment scheme for bridge operations
6. **AI Path Optimization**: Optimal route selection across bridge paths

## Operations

### Deposit (External -> QoreChain)
1. User locks assets on external chain
2. Bridge validators observe the lock transaction
3. Validators submit PQC-signed attestations
4. When threshold (7/10) is met, minted assets are created on QoreChain
5. Large deposits enter 24h challenge period

### Withdrawal (QoreChain -> External)
1. User initiates withdrawal on QoreChain
2. Minted assets are burned
3. Bridge validators attest to the withdrawal
4. When threshold is met, assets are unlocked on external chain

## Post-Deploy Chain Activation (no governance, no upgrade)

All chain configs ship in genesis as `pending` with placeholder contracts. A
chain's bridge is activated **after deploy** by an authorized **`bridge_admin`**
key (set in genesis under `bridge.config.bridge_admin`) **or** any holder of the
`qcb_bridge` umbrella license — via two authorized messages, no governance
proposal and no chain upgrade:

```bash
# 1. Set the real contract, confirmations, and the active trustless verifier.
#    verifier ∈ light_client | wormhole | ed25519 | bls | starknet | l2_anchored | bitcoin_spv | "" (PQC-attestation)
qorechaind tx bridge update-chain-config <chain-id> \
  --status active --verifier wormhole \
  --contract <external-contract-addr> --confirmations 32 \
  --from <bridge-admin-key>

# 2. Install the verifier's trust root (per architecture).
#    kind ∈ wormhole | ed25519 | bls | bitcoin | starknet  (Ethereum uses update-eth-light-client)
qorechaind tx bridge set-verifier-bootstrap wormhole <chain-id> \
  --guardians <hex,hex,...> --quorum <n> \
  --from <bridge-admin-key>
```

Until a chain is activated it falls back to the PQC-attestation (validator-quorum)
path. Activation is one signed tx per chain; the trustless verifiers
(Wormhole VAA / ed25519 / BLS / Starknet Pedersen / Bitcoin SPV / Ethereum
light-client / L2-anchored) are wired in the deploying binary.

### Validators on external networks (license-gated)

A QoreChain validator that holds a `validator_<chain>` (or `qcb_bridge`) license
may also run that network's client as a co-located, orchestrated sidecar — the
orchestrator refuses to start a sidecar without the matching on-chain license.
The operator supplies the external stake/keys/endpoints; QoreChain ships the
framework + the enforced license gate. (Only the subset of networks with a
permissionless validator role can be validated by stake; the rest run as
full nodes for the bridge.)

## QCB (from v3.2.9): submitter and recipient rules

- **Own message.** Every bridge message, legacy or QCB, must be one of its signer's own top-level transaction messages (`qcb-pqc-submitter-own-message`), whatever the `require_pqc_submitter` param says. A copy dispatched by a contract, an authz grantee or a group proposal is refused, even when the account signed the surrounding transaction. With `require_pqc_submitter` on, the account must also have signed with its post-quantum key. Governance-executed messages are exempt.
- **Recipient the bank does not pay.** A deposit whose recipient is a module account can never be minted. When it reaches its attestation quorum and would be minted, it is recorded `undeliverable` (nothing is minted and it is never re-queued). A guardian may challenge it, and governance rules on it: it approves the deposit with a `new_recipient`, or rejects it, which drops the record. The deposited funds stay in the counterparty vault until then.
- **Legacy operations.** Under the v3.2.9 lockdown no legacy operation is attested or executed (`qcb-legacy-attestation-lockdown`). The v3.2.9 upgrade closes every legacy operation not executed: a withdrawal gets its escrowed `bridge/<chain>/<asset>` coins back, a deposit is closed with nothing minted (event `bridge_legacy_operation_closed`).

## API Endpoints

```
GET /qorechain/bridge/v1/chains
GET /qorechain/bridge/v1/chains/{chain_id}
GET /qorechain/bridge/v1/validators
GET /qorechain/bridge/v1/operations
GET /qorechain/bridge/v1/operations/{op_id}
GET /qorechain/bridge/v1/locked/{chain}/{asset}
GET /qorechain/bridge/v1/limits/{chain}
GET /qorechain/bridge/v1/estimate?from=ethereum&to=qorechain&asset=ETH&amount=1.0
```
