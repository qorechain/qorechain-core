# QoreChain headless server-side signer (PQC rail)

A standalone Node.js script that performs a **Cosmos-native, PQC-secured**
QOR withdrawal end-to-end with no browser and no Keplr:

1. derives the classical secp256k1 hot-wallet key from a mnemonic,
2. resolves / derives the FIPS-204 **ML-DSA-87** keypair (the PQC half),
3. builds a `bank.MsgSend`,
4. layers the ML-DSA-87 **hybrid signature** into the tx-body extension (the
   exact framing the chain's PQC ante chain re-derives), then adds the classical
   secp256k1 signature,
5. broadcasts the assembled `TxRaw` over the native RPC.

It is the programmatic equivalent of:

```bash
qorechaind tx bank send <from> <to> 1000000uqor --generate-only > tx.json
qorechaind tx pqc cosign tx.json --from <from> --pqc-key <name> --chain-id qorechain-diana
```

…but built on the published npm packages `@qorechain/wallet-adapter` and
`@qorechain/pqc`, so it drops straight into an exchange withdrawal worker.

## Install

```bash
cd qorechain-core/examples/server-signer
npm install
```

This pulls the published `@qorechain/wallet-adapter` and `@qorechain/pqc`
together with the `@cosmjs/*` peer deps.

## One-time on-chain bootstrap (per hot wallet)

The chain requires every Cosmos tx to carry an ML-DSA-87 hybrid signature, but
the **registration tx itself is classical-exempt** so you can bootstrap. Do this
once for the hot wallet:

```bash
# (a) derive the ML-DSA-87 key from the hot wallet's mnemonic (canonical,
#     address-bound derivation; the same key this script derives) and print its
#     pubkey hex. The mnemonic is read from stdin.
echo "$QORE_MNEMONIC" | qorechaind tx pqc recover-key hotwallet <qor1-hot-wallet-address>
#   -> recovered Dilithium-5 private key: ~/.qorechaind/pqc/hotwallet.dilithium
#   -> public_key_hex: <PUB_HEX>

# (b) register that pubkey on-chain as a hybrid key (classical-signed, exempt);
#     --pqc-key attaches a proof of possession of the key
qorechaind tx pqc register-key-v2 dilithium5 <PUB_HEX> hybrid --pqc-key hotwallet \
  --from hotwallet --chain-id qorechain-diana --fees 100000uqor --gas 400000
```

`tx pqc gen-key` would instead draw a **random** key: it is not derived from the
mnemonic and can never be re-derived from it, so this script could not produce
it. If you use gen-key, back up the key file and pass its secret key hex as
`QORE_PQC_SK_HEX`.

After registration, every further tx from that account MUST be hybrid-signed.

> Without `QORE_PQC_SK_HEX` this script **derives** the ML-DSA-87 key as
> `SHAKE-256("qorechain:pqc:v1|" + address + "|" + mnemonic, 32)`, with the
> address in canonical lower-case bech32 form and the mnemonic normalised (lower
> case, single spaces): the derivation of the SDK, the wallet adapter and
> `tx pqc recover-key`. It prints the public key it derived; it must match the
> registered one. To reuse a random key from `gen-key` instead, export its secret
> key hex as `QORE_PQC_SK_HEX`.

## Run

```bash
export QORE_RPC=http://127.0.0.1:26657
export QORE_CHAIN_ID=qorechain-diana
export QORE_MNEMONIC="word1 word2 ... word24"   # hot-wallet seed
export QORE_TO=qor1recipient...
export QORE_AMOUNT=1000000                       # uqor (6 dec) -> 1 QOR
# optional: export QORE_PQC_SK_HEX=<registered ml-dsa-87 secret key hex>
node sign-and-broadcast.mjs
```

Expected output ends with `code: 0 (success)` and a `txhash`.

## Syntax check (no node required)

```bash
node --check sign-and-broadcast.mjs   # prints nothing, exit 0 if valid
```

## Notes

- **Denominations:** the Cosmos/bank denom is `uqor` (6 decimals; 1 QOR =
  1,000,000 uqor). The EVM lane uses an 18-decimal view — irrelevant here, this
  is the native rail.
- **Fees:** the minimum gas price is 0.1 uqor per gas; the script pays 100,000
  uqor for 400,000 gas. Check the node's current price before going live.
- **Hybrid framing** is identical to the chain's `tx pqc cosign`:
  `B0` = the tx body without the `PQCHybridSignature` extension (every other
  field kept); `sigP` = ML-DSA-87 signature over the chain-bound v2 hybrid sign
  bytes of `B0` and the auth info (see `HybridSignBytes` in `x/pqc/types`);
  the extension `PQCHybridSignature{algorithmId=1, sigP}` is baked into the body
  BEFORE the classical secp256k1 signature is taken over the final `SignDoc`.
  All of that lives in `@qorechain/wallet-adapter`'s `QoreChainSigner`.
- **Security:** keep `QORE_MNEMONIC` (and `QORE_PQC_SK_HEX` if used) in a secrets
  manager / HSM, never on disk in plaintext. This example reads env vars only.

See `../../docs/EXCHANGE_INTEGRATION.md` for the full two-rail integration
runbook (EVM lane inside a post-quantum window vs. Cosmos-native PQC).
