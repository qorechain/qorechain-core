# QoreChain Exchange / Integrator Runbook — Two Withdrawal Rails

> For exchanges, custodians, and payment processors integrating QoreChain (QOR).
> QoreChain supports **two fully-supported integration rails**, and you can pick
> either one:
>
> - **Rail A - EVM:** treat QOR as a standard EVM asset, signed with standard EVM
>   tooling. The account must hold a registered post-quantum key and keep a
>   bounded EVM authorisation window open (opened on the Cosmos lane, see A.0).
> - **Rail B — Cosmos-native (PQC-secured):** quantum-secure withdrawals using the
>   chain's FIPS-204 ML-DSA-87 hybrid signature. **Recommended for the highest
>   security posture.**
>
> Both rails move the *same* QOR token over the *same* shared chain state — they
> are just two lanes onto it. Deposits and balances reconcile across both.

---

## 0. Token & network facts (both rails)

| Fact | Value |
|------|-------|
| Cosmos chain-id | `qorechain-diana` (testnet) / `qorechain-vladi` (mainnet) |
| EVM chain-id (EIP-155) | `9800` testnet (`0x2648`) / `9801` mainnet (`0x2649`) |
| Base denom (Cosmos) | `uqor` — **6 decimals** (1 QOR = 1,000,000 uqor) |
| EVM native currency | QOR — **18 decimals** (the EVM lane scales `uqor` by 1e12) |
| Bech32 prefix | `qor` (accounts `qor1…`, validators `qorvaloper…`) |
| Native RPC / gRPC / REST | `26657` / `9090` / `1317` |
| EVM JSON-RPC / WS | `8545` / `8546` |

> ⚠️ **Decimals trap:** a balance is `uqor`×10⁶ on the Cosmos rail and ×10¹⁸ on
> the EVM rail. `eth_getBalance` returns `(uqor balance) × 10¹²`. Never mix the
> two scales in your accounting.

---

## Rail A - EVM (EVM signatures inside a post-quantum window)

Treat QOR as an ordinary EVM coin: transactions are signed and broadcast exactly
like on Ethereum. The EVM lane is not exempt from the post-quantum requirement,
though: an EVM transaction is admitted only from an account that holds a
registered post-quantum key and has an open **EVM authorisation window**. Outside
the window, or once one of its bounds is used up, the chain refuses the account's
EVM transactions.

### A.0 One-time key registration and the window

```bash
# Register the hot wallet's post-quantum key once (see B.1), then open a window
# on the Cosmos lane, hybrid-signed like any Cosmos transaction:
qorechaind tx pqc open-evm-window <blocks> <max-txs> <max-value> --from hotwallet ...
qorechaind query pqc evm-window <qor1-address>      # remaining blocks, txs, value
```

A window lasts at most 17,280 blocks and 1,000 transactions, and its value bound
counts the transferred QOR plus the maximum fee of each transaction. A hot wallet
re-opens it before it runs out (opening replaces the previous window). See
`qorechaind tx pqc open-evm-window --help` for the scope options
(`--native-only`, `--allowed-targets`).

### A.1 Addresses & the funding gotcha

A single secp256k1 key yields **two different addresses**:
- Cosmos/native: bech32 `qor1…`
- EVM: hex `0x…` (keccak-derived — a *different account* from the bech32 one).

**You fund an EVM `0x…` account by bank-sending to its bech32 form**, because the
EVM and Cosmos views share one account store. Convert between them:

```bash
qorechaind debug addr 0xD6A292ECF6FF6DE9FDC6BC9C6DA2C6D81B52FB8D
#   -> prints the matching qor1… bech32 for that hex account
qorechaind debug addr qor1...           # also works in reverse
```

So to fund an exchange EVM hot wallet `0xHOT`:
1. `qorechaind debug addr 0xHOT` → `qor1hot…`
2. bank-send QOR to `qor1hot…` (any funded account; if that sender is a normal
   Cosmos account it must itself be PQC-hybrid-signed — see Rail B).
3. The balance is now visible via `eth_getBalance(0xHOT)` (×10¹² scaled).

### A.2 Withdrawals — standard `eth_sendRawTransaction`

Sign an EIP-1559 (or legacy) tx with chainId **9800**, then:

```bash
curl -s -X POST -H 'Content-Type: application/json' \
  --data '{"jsonrpc":"2.0","method":"eth_sendRawTransaction","params":["0x<signed-rlp>"],"id":1}' \
  http://127.0.0.1:8545
```

With ethers.js v6:

```javascript
import { JsonRpcProvider, Wallet, parseEther } from "ethers";
const provider = new JsonRpcProvider("http://127.0.0.1:8545", { name: "qorechain", chainId: 9800 });
const hot = new Wallet(process.env.HOT_PRIVKEY, provider);   // 0x… key
const tx = await hot.sendTransaction({ to: "0xRecipient", value: parseEther("1.0") }); // 1 QOR (18-dec)
await tx.wait();
```

Gas/fees behave like Ethereum (EIP-1559). The native gas token is QOR.

### A.3 Deposit detection

Credit a deposit only from a transaction that **executed successfully**, in a
block your own node has committed, and credit the account the funds actually
reached. A transaction in a block is not a successful transfer: a reverted
transaction keeps its value with the sender.

```javascript
// Process each committed block exactly once (persist the last processed height).
const block = await provider.send("eth_getBlockByNumber", ["0x" + height.toString(16), true]);
for (const tx of block.transactions) {
  const to = tx.to?.toLowerCase();
  if (!to || !depositAddrs.has(to)) continue;          // contract creations have no "to"
  const receipt = await provider.getTransactionReceipt(tx.hash);
  if (!receipt || receipt.status !== 1) continue;       // reverted or missing: credit nothing
  if (BigInt(tx.value) === 0n) continue;
  creditOnce(tx.hash, to, BigInt(tx.value));             // credit the DEPOSIT address, keyed by tx hash
}
```

This sees plain QOR transfers only. QOR sent to a deposit address by a contract
(an internal transfer) or from the Cosmos lane does not appear as a top-level
EVM transaction: reconcile against `eth_getBalance` of each deposit address (or
the native rail's events, B.4) and investigate any difference rather than
crediting it blindly. Amounts are 18-decimal wei; convert to `uqor` by dividing
by 10^12 only for amounts that are exact multiples.

For ERC-20 token-pair deposits, subscribe to logs:

```javascript
const logs = await provider.send("eth_getLogs", [{ fromBlock, toBlock, address: tokenAddr,
  topics: [TRANSFER_TOPIC, null, padTo32(depositAddr)] }]);
```

Use confirmations = a few blocks (QoreChain has instant finality at the consensus
layer; a 1–2 block buffer guards against RPC lag).

### A.4 Rail A pros / cons

| | |
|---|---|
| ✅ Reuse existing Ethereum integration (ethers/web3/viem, MetaMask, hardware signers). |
| ⚠️ Needs a registered post-quantum key and an open EVM window per hot wallet (A.0). |
| ✅ `eth_*` deposit detection identical to any EVM chain. |
| ⚠️ The funding gotcha: fund `0x…` accounts via their bech32 form. |
| ⚠️ Each EVM transaction is signed with secp256k1/ECDSA only; the post-quantum key bounds it through the window (blocks, count, value) but does not sign it. |
| ⚠️ Watch the 18-dec vs 6-dec scaling in accounting. |

---

## Rail B — Cosmos-native (PQC-secured) — **recommended**

The native rail enforces QoreChain's defining security feature: every Cosmos tx
carries a FIPS-204 **ML-DSA-87** hybrid signature (in a tx-body extension) in
addition to the classical secp256k1 signature. This makes withdrawals
**quantum-secure**. It is the recommended rail for a custodial hot wallet.

### B.1 One-time bootstrap of the hot wallet

The PQC-key **registration tx is classical-exempt**, so you can bootstrap a fresh
account before it has a PQC key. Do this once per hot wallet.

> **Back up the key file.** `gen-key` draws a **random** key: it is not derived
> from your mnemonic and cannot be re-derived from it. Losing
> `<home>/pqc/<name>.dilithium` loses the account's post-quantum key for good.
> If you want a key you can recreate from the mnemonic, use
> `echo "<mnemonic>" | qorechaind tx pqc recover-key <name> <qor1-address>`
> instead of `gen-key`: it derives the key from the canonical (lower-case)
> address and the mnemonic, the same derivation as the SDK and wallet adapter.

```bash
# 1. Generate + store an ML-DSA-87 (Dilithium-5) key; prints its pubkey hex.
qorechaind tx pqc gen-key hotwallet --from hotwallet
#   stored Dilithium-5 private key: ~/.qorechaind/pqc/hotwallet.dilithium
#   public_key_hex: <PUB_HEX>

# 2. Register that pubkey on-chain as a HYBRID key (this tx is classical-exempt).
qorechaind tx pqc register-key <PUB_HEX> hybrid --from hotwallet \
  --chain-id qorechain-diana --yes
```

`register-key` takes `[pubkey-hex] [key-type]` where key-type is one of
`hybrid` (recommended), `pqc_only`, or `classical_only`. After this, every
further tx from `hotwallet` **must** be hybrid-signed.

### B.2 Withdrawals — generate-only + cosign

Every withdrawal is two steps: build an unsigned tx, then hybrid-sign + broadcast
it with `tx pqc cosign`. **These are the real, verified CLI flags:**

```bash
# 1. Build the unsigned bank transfer (1 QOR = 1000000 uqor).
qorechaind tx bank send <from> <to> 1000000uqor \
  --generate-only > tx.json

# 2. PQC + classical co-sign and broadcast.
qorechaind tx pqc cosign tx.json \
  --from <from> \
  --pqc-key hotwallet \
  --chain-id qorechain-diana \
  --yes
```

- `cosign` takes the unsigned-tx file as its **single positional arg**.
- `--pqc-key <name>` (required) names the key created by `gen-key`
  (stored at `<home>/pqc/<name>.dilithium`).
- `--from`, `--chain-id`, and the rest are standard Cosmos tx flags.

Under the hood `cosign` takes `B0` = the transaction body without the
`PQCHybridSignature` extension (every other body field kept), ML-DSA-87-signs the
hybrid sign bytes over `B0` and the auth info (the chain-bound v2 form on both
networks),
bakes the `PQCHybridSignature` extension into the body, then adds the classical
secp256k1 signature over the final `SignDoc` and broadcasts the `TxRaw`.

### B.3 Programmatic / headless signing (no CLI)

For a withdrawal worker, use the published packages instead of the CLI. A
complete, runnable example lives at
[`../examples/server-signer/`](../examples/server-signer/): it builds a
`bank.MsgSend`, layers the ML-DSA-87 hybrid sig via
`@qorechain/wallet-adapter`'s `QoreChainSigner`, and broadcasts over RPC — no
browser, no Keplr. The JS hybrid framing is byte-identical to `tx pqc cosign`.

### B.4 Deposit detection

Use the native RPC `tx_search` on your own node to find candidate transactions,
then credit only what the executed transaction actually moved:

```bash
# Candidates: transactions with a transfer to the deposit address (paged).
curl -s "http://127.0.0.1:26657/tx_search?query=\"transfer.recipient='qor1deposit...'\"&page=1&per_page=50" \
  > page.json

# For each tx: skip it unless the transaction succeeded (code 0), then sum the
# transfer events whose recipient is EXACTLY the deposit address, counting only
# the exact denom "uqor" (an amount attribute can list several coins, and an
# IBC or factory denom merely containing "uqor" is a different token).
jq -r --arg addr qor1deposit... '
  .result.txs[] | select(.tx_result.code == 0) | . as $t
  | [ .tx_result.events[] | select(.type == "transfer")
      | (reduce .attributes[] as $a ({}; .[$a.key] = $a.value))
      | select(.recipient == $addr) | .amount | split(",")[]
      | capture("^(?<n>[0-9]+)(?<d>.+)$") | select(.d == "uqor") | (.n | tonumber) ]
  | add // 0 | select(. > 0) | "\($t.hash) \($t.height) \(.)"' page.json
```

Rules for a deposit pipeline:
- Credit from the **events of the executed transaction**, never from the
  message you decode out of the transaction body: a message's amount is what was
  asked for, the events are what happened (a transaction can carry several
  messages, fail, or route funds elsewhere).
- Key every credit by (tx hash, deposit address) so a re-scan never credits twice.
- The jq sketch above is for inspection: jq numbers are exact only up to 2^53.
  In production parse amounts with a big-integer type.
- On a shared deposit address, match the user by the transaction **memo** and
  credit nothing on a missing or unknown memo (hold it for manual review).
- Read only from a node you run, after the block is committed (finality is
  immediate; a 1-2 block buffer only guards against your node lagging).
- Use the REST balance endpoint
  (`/cosmos/bank/v1beta1/balances/qor1deposit...`) for reconciliation, not for
  crediting.

For a live feed, subscribe to the native WebSocket (`ws://host:26657/websocket`,
`tm.event='Tx'`) or run the repo's block indexer
(`qorechain-core/indexer/`) and read its Postgres `transactions`/`events` tables.

### B.5 Rail B pros / cons

| | |
|---|---|
| ✅ **Quantum-secure** — FIPS-204 ML-DSA-87 hybrid signature on every withdrawal. |
| ✅ Native Cosmos semantics: precise `uqor` (6-dec) amounts, event-based deposit detection, no decimal scaling. |
| ✅ Bootstrap is one-time and classical-exempt; CLI + npm SDK both supported. |
| ⚠️ Requires PQC key management (generate, register, protect the ML-DSA-87 secret). |
| ⚠️ Slightly larger txs (ML-DSA-87 signature ≈ 4.6 KB) and a two-step sign flow. |

---

## Decision table — which rail?

| Dimension | Rail A - EVM | Rail B - Cosmos-native (PQC) |
|-----------|-----------------------|------------------------------|
| Security posture | secp256k1/ECDSA signatures, bounded by a post-quantum window | **Quantum-secure** (ML-DSA-87 hybrid on every tx) - recommended |
| Signing | Standard EVM signer (ethers/web3/HSM), inside an open EVM window | `gen-key` (or `recover-key`) + `register-key` once, then `cosign` per tx (or npm SDK) |
| Deposit detection | `eth_getBlockByNumber` / `eth_getLogs` | `tx_search` / REST / indexer events |
| Decimals | 18 (EVM wei view) | 6 (`uqor`) |
| Ops complexity | Low-moderate - reuse Ethereum tooling, plus one PQC key and window renewals | Moderate - manage one extra PQC key per hot wallet |
| Latency / finality | Instant finality; 1–2 block confirm buffer | Instant finality; same |
| Funding gotcha | Fund `0x…` via its `qor1…` bech32 (`qorechaind debug addr`) | None — native addresses throughout |
| Best for | Fast onboarding with existing EVM stack | Custodial wallets wanting the hardened, future-proof path |

**Recommendation:** integrate **Rail B (PQC)** for the security guarantee that
distinguishes QoreChain — it is the recommended secure option. **Rail A (EVM) is
fully supported** and is the fastest path if you already operate EVM
infrastructure; both rails settle the same QOR on the same chain.

---

## See also

- [`../examples/server-signer/`](../examples/server-signer/) — headless Node.js
  PQC signer (Rail B), runnable example with README.
- [`PQC_INTEGRATION.md`](./PQC_INTEGRATION.md) — the hybrid-signature ante chain
  internals, plus the per-language client coordinate table.
- [`SDK.md`](./SDK.md) — node endpoint/port reference (RPC, gRPC, REST, EVM RPC/WS)
  for wiring deposit watchers and dashboards.
- [`EVM.md`](./EVM.md) — EVM lane details and precompiles.
- `@qorechain/wallet-adapter` (npm) — `QoreChainSigner`, `qoreChainInfo()`,
  `qoreEvmChainParams()`, `addQoreEvmToWallet()`.
