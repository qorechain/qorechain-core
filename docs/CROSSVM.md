# QoreChain Cross-VM Communication (x/crossvm)

## Overview

The `x/crossvm` module enables communication between the EVM and CosmWasm virtual machines running on QoreChain. It supports both synchronous calls (via an EVM precompile) and asynchronous message passing (via an event-based queue).

## Architecture

```
  Solidity Contract                           CosmWasm Contract
       │                                           │
       │  call(0x...0901, abi.encode(...))         │  emit crossvm_request event
       │                                           │
       ▼                                           ▼
  ┌──────────────────────────────────────────────────────┐
  │                    x/crossvm                         │
  │                                                      │
  │  Sync Path (Precompile)     Async Path (Queue)       │
  │  ┌─────────────────┐       ┌─────────────────────┐   │
  │  │ EVM → CosmWasm  │       │ CosmWasm → EVM      │   │
  │  │ Immediate exec  │       │ Queued, next block   │   │
  │  │ via wasm.Execute│       │ via ProcessQueue     │   │
  │  └─────────────────┘       └─────────────────────┘   │
  └──────────────────────────────────────────────────────┘
```

## Communication Paths

### Synchronous: EVM → CosmWasm (Precompile)

Solidity contracts call the precompile at `0x0000000000000000000000000000000000000901` to execute a CosmWasm contract within the same transaction. The canonical ABI is published as [`contracts/abi/IQoreCrossVM.json`](../contracts/abi/IQoreCrossVM.json) with the Solidity interface [`contracts/interfaces/IQoreCrossVM.sol`](../contracts/interfaces/IQoreCrossVM.sol):

```solidity
function executeCrossVMCall(uint8 targetVM, string targetContract, bytes payload)
    external returns (bytes result);   // selector 0x3c11078c
```

```solidity
import {IQoreCrossVM} from "./interfaces/IQoreCrossVM.sol";

IQoreCrossVM constant CROSSVM = IQoreCrossVM(0x0000000000000000000000000000000000000901);

// targetVM 1 = CosmWasm; payload is the contract's JSON execute message.
bytes memory result = CROSSVM.executeCrossVMCall(
    1,
    "qor1...",                                   // allowlisted CosmWasm contract
    bytes('{"transfer":{"recipient":"qor1...","amount":"1"}}')
);
```

The precompile (from the v3.2.5 `crossvm-bridge-abi` switch):
1. Accepts only the selector above, a plain `CALL` with no value, and `targetVM = 1`; `STATICCALL`, `DELEGATECALL` and `CALLCODE` revert, and so do `targetVM` 0 (EVM) and 2 (SVM).
2. Refuses any target not listed in the `bridge_allowed_targets` parameter, and every call while `MsgCrossVMCall` is tripped on the circuit breaker.
3. Executes the contract with the precompile's caller (the contract or account that called `0x0901`, as its `qor1` address) as the CosmWasm sender, on the gas the calling frame has left.
4. Returns the contract's response `data`, ABI-encoded as `bytes`. A refused or failed call reverts with an `Error(string)` reason, and a revert anywhere in the EVM transaction undoes the CosmWasm execution too.
5. Keeps the calling EVM state in step with any bank transfer the contract makes, and refuses every attempt to enter the EVM again from inside the call.

The precompile is reachable only once governance has (a) added `0x...0901` to the x/vm `active_static_precompiles` list and (b) allowlisted at least one target with `MsgUpdateParams` (see Governance below).

### Synchronous: Native or CosmWasm → EVM / SVM / CosmWasm (MsgCrossVMCall)

An account (or a CosmWasm contract, by dispatching the message) sends `MsgCrossVMCall` with `async = false` (the default). The call executes inside the transaction, on the transaction's own gas, and its answer is returned in `MsgCrossVMCallResponse.data`; a failure reverts the whole transaction. The caller's lane is derived by the chain (a CosmWasm contract or a native account), never taken from `source_vm`. From the v3.2.5 `crossvm-lane-bounds` switch a call into a lane is refused while that lane's own entry message is tripped on the circuit breaker (`MsgEthereumTx` for the EVM, `MsgExecuteContract` for CosmWasm, `MsgExecuteProgram` for the SVM).

### Asynchronous (queue)

A `MsgCrossVMCall` with `async = true` is queued instead of executed:

1. A `MsgCrossVMCall` transaction is submitted with the target contract, payload and `async = true`. From the v3.2.5 `crossvm-lane-bounds` switch it prepays a fixed execution budget of 1,000,000 gas
2. The message is stored with `pending` status and added to the processing queue
3. The module's `EndBlocker` processes the queue (from `crossvm-lane-bounds`: each call runs on exactly its prepaid budget, at most 50 calls per block, the rest wait for the next block):
   - Timed-out messages (exceeded `QueueTimeoutBlocks`) are marked `timed_out`
   - Pending messages are executed against the target VM
   - Results are emitted as `crossvm_response` events

From the v3.2.8 `crossvm-failed-call-charged` switch a cross-VM call that fails is charged for the work it did, as one that succeeds is: an EVM call that reverts or runs out of gas consumes the EVM gas it used from the caller's meter before the failure is reported, and a CosmWasm call made through the `0x0901` bridge that fails consumes the gas the contract used from the calling EVM frame. A caller that catches failures (a contract reply, an x/group proposal with `Exec=TRY`, a Solidity `try`) therefore cannot repeat a failing call on the same remaining gas; a contract that wants to survive an expensive failing callee sets `gas_limit` on the submessage. Successful calls cost exactly what they did.

From the v3.2.8 `crossvm-error-text-plain` switch the revert reason the bridge returns to an EVM caller, and the error recorded on a failed queued call, carry no source-file annotation (` [<path>.go:<line>]`), whose path depends on how the node binary was built.

From the v3.2.8 `crossvm-response-charged` switch the data a queued call returns is paid from the call's own 1,000,000-gas budget at the store's write price before it is stored; a call whose response does not fit fails (`out of gas`) and stores no data. A call that needs to return large data should be made synchronously. From `crossvm-record-prune` the records of finished queued calls (executed, failed, timed out) are deleted `record_retention_blocks` after they finish. From `crossvm-async-funds-checked` an async call with funds into a lane that cannot carry them is refused at submission. From `crossvm-queue-fifo` the queue runs in order of creation height, then message ID.

The pending-messages query (`/qorechain/crossvm/v1/pending`) is paginated (`pagination.key`, `pagination.limit`, at most 100 per page) and shows at most the first 1,024 bytes of each payload; the message query returns the whole payload.

From the v3.2.8 `wasm-block-gas-budget` switch the queue's CosmWasm calls count against the block wasm budget: a queued call into CosmWasm runs only while the budget can cover its whole prepaid gas, and otherwise stays pending for a later block (its timeout still applies).

From the v3.2.8 `crossvm-async-gas-priced` switch an async call into CosmWasm runs on a fixed amount of contract execution, `async_gas_limit` in base gas units (250,000 up to what the queue can run in a block, the queue reserve plus half the transactions' pool, 1,875,000 at the default budget; 500,000 when unset), and prepays it times the congestion factor in force (at most 50,000,000; above that the call is refused at submission, retry later or with a lower limit). Every async call also pays a queue-slot fee of 500,000 gas times ((capacity + occupied) / capacity) squared, from 500,000 into an empty queue to 2,000,000 into a full one. The queue runs a call on exactly its units or not at all: it waits while the block wasm budget cannot admit all of it (its timeout still applies), and from the v3.2.8 `wasm-upload-bounds` switch also while its units at the factor in force cost more than it prepaid (it runs once the factor is back at or below the price it paid, or times out as before); a prepay buys one run. The first call of a block is held to the same queue limit as the others. Under congestion fewer queued calls run per block, since the queue holds at most 50,000,000 gas per block.

From the v3.2.8 `crossvm-async-escrow` switch the prepay of an async call into CosmWasm is not charged as gas: it is held in escrow. The sender chooses the highest congestion factor it will pay with `async_max_factor` (in millionths, `--async-max-factor 2.5` on the CLI; default four times the factor at submission, capped at the chain's maximum factor and at what keeps the prepay within 50,000,000 gas; a value below the factor in force is refused at submission, since such a call could only wait). Its units times that factor, at the fee market's minimum gas price (0.1 uqor per gas on both networks), move from the sender to the `crossvm_async_escrow` module account, so the sender needs that much spendable uqor: locked vesting coins, fee grants and fees paid in other tokens through gas abstraction cannot fund an escrow, and such a sender's async call is refused (by design: the escrow is the sender's own money, and it is refunded to the sender). Only the queue-slot fee is charged as gas at submission. On a chain whose fee market has no minimum price (zero) there is nothing to hold an escrow at, and the prepay is charged as gas as below the switch. The call runs while the factor in force is at or below its maximum and otherwise waits (or times out). When it finishes, the gas it used at the factor in force is paid from the escrow to the fee collector (where it joins the block's fees and their usual split) and the rest goes back to the sender; a call that fails pays what it used, and a call that times out or is never run gets all of it back, its slot fee being the processing fee. Settlement and the call's final record are written together, so an escrow is paid out once. The escrow account holds exactly what pending calls record (the `escrow` field of each call, exported and imported with genesis); a finished call records the fee it paid (`escrow_fee`) and the `crossvm_escrow_settled` event gives the fee and refund. With the default maximum a call is never held back by the factor in its own block (the factor rises at most by half per block, and by half at most once in five blocks), the factor must more than quadruple before it waits, and a sender who wants no factor-based wait at all can set the chain's maximum factor and is refunded whatever the call did not use.

The end-of-block walk keeps, for every queued call, its creation height and target lane, and for an escrowed call its units, max factor and load cost, in a small index entry, so calls waiting for the factor to fall or for room in the block are passed over without reading their records. Only runnable calls count against any per-block bound on the calls the walk looks at: a call waiting for the factor to come down to its max is not runnable, takes no visit, and cannot keep a runnable call (on any lane) from running in its block (measured: EndBlock 1.0 ms with 1,000 waiting calls of 65 KB each, 0.3 ms with an empty queue). If the queue ever runs without the atomic walk (a switch turned off with calls pending), finished calls still settle, on the gas they used.

From the v3.2.8 `wasm-code-load-priced` switch every call to a code that is not pinned (instantiate, execute, migrate, sudo, reply, smart query, IBC entry points, also from another contract or the bridge) pays for loading the code before it runs: 1,000 + one budget unit per 550 bytes of the code's conservative compiled size (below; at least one unit per 450 real compiled bytes, real compiled sizes being at most 0.81 of the estimate; loads measured at most 198 ns per unit on Intel and 191 on AMD validator hardware, under the 265 ns design bound) from the block wasm budget (like the call's own execution: the transaction's share and pool, the queue's, or the counter for calls outside transactions) and 18 gas per unit at the price in force. The gas is taken first: a call that cannot pay it fails before the budget or the block's set of loaded codes is touched. Calibrated on measured loads from the node's disk cache (2.7 to 8.8 compiled KB per microsecond on the measuring host, about three times slower on validator hardware): a unit stays within the budget's design bound of 265 ns, and a cold call costs about as much gas per nanosecond as executing code (within 2x). In block execution the load is charged in full on the first call of a code in the block; the next eight calls to the same code in the same block pay neither the units nor the gas (the module is already in the node's memory), whether the earlier transaction succeeded or failed, and every later call in the block pays an eighth of the load (units and gas): queries and simulations served beside the block share the node's memory cache and can evict a code between two calls, so a repeat may load again. The count is the block's own, never the node's cache state. The set of loaded codes is kept in memory in block execution order and starts empty every block, so every node, a restarted one included (it executes the block again from its start), charges the same calls. Free repeats hold while the block's distinct loaded codes total at most 32 MiB of conservative compiled size, an eighth of the minimum memory cache; past that every call is charged again. A node runs with `[wasm] memory_cache_size` of at least 256 MiB: without the key it gets 256, and a smaller value (100 was the default) is raised to 256 with a warning at startup, so an upgraded node with an old app.toml starts; new app.toml files are written with 256. At startup a node also loads the codes governance pinned into its VM's pinned cache. Simulation and CheckTx always charge as for a first call, so estimates are never too low. A smart query served by a node pays only for a code that is not hot (loaded in this block, or recently on this node by a block, a simulation or a query, within half its memory cache size), and such cold loads share a node-local allowance of 1,000,000 units per second. The first cw20 transfer to an unpinned code in a block costs about 530,000 gas and 29,600 budget units; the next eight in the same block about 80,500 gas and 4,600 units, and later ones about 136,700 gas. Pinned codes (governance `MsgPinCodes`) are exempt altogether. An async call into CosmWasm records what loading its target costs at submission: its prepay (and escrow) includes the load gas, its admission the load units; when the load is free in its block the call may use that gas for execution and an escrowed call is refunded what it did not use.

A module's conservative compiled size is the larger of 16 bytes per module byte plus 256 per function, and a per-operator estimate from its inspection: 64 KiB per module, 725 bytes per function, 13 per br_table target, 100 per declared function type and 22 per type parameter (call trampolines), and, per operator, 340 for a call, 380 for an indirect call, 197 for block, loop, if, br_if or br_table, 223 for else, end, br or return, 141 for a memory load, 222 for a store, 150 for a division or remainder, 40 for eqz, clz, ctz or popcnt, 65 for memory.size or memory.grow, 10 for any other. An operator run with more than three values live on the value stack (for a call, below its arguments) adds 40 (any other), 320 (call, indirect call, which save the live values), 200 (branch and flow), 110 (load), 40 (store), 20 (division), 40 (bit count) or 105 (memory.size, memory.grow): the inspection tracks the stack height through every body, and past the registers every operand and result goes through memory (straight-line code at depth 40 compiled to up to 3.2 times the estimate without this). The VM compiles for the machine it runs on: the weights are the larger of the sizes measured on Intel (c6i) and AMD (m6a) validator hardware, which compile identically, on x86-64 under Rosetta and on arm64, with a 1.25x margin; bit counts follow an x86-64 host without the LZCNT/BMI1 instructions, where the compiler emits a longer sequence. Real compiled sizes of every release contract, the 407 distinct testnet codes and the calibration and adversarial shapes (deep-stack chains at depths 0 to 128, many signatures) are at most 0.80 of the estimate on both architectures; the test that checks it (`TestConservativeCompiledSizeCoversCompiled`) must run on x86-64 in CI.

From the v3.2.8 `wasm-upload-compiled-size` switch an upload may define at most 4,096 functions and its conservative compiled size may be at most 32 MiB (release contracts are 5.8 to 17.8 MB, the largest testnet code 17.8 MB; code already stored is never refused for either), it pays 1 gas per 2 bytes of that size, which every node keeps on disk (real compiled sizes are at most 0.58 of the estimate), and it takes from the block's upload pool the larger of its bytes and a 32nd of that size (compiling grows with the compiled code; compiling the release and test contracts cost at most 52 ns per such unit on arm64 and 71 under x86-64 emulation). cw20_base stores for about 9.9M gas, cw721_base for about 22.8M, and the densest upload within the caps (800 KiB at the 32 MiB estimate) for about 32.4M, inside the 50M transaction cap. The upload pool's default is 5,000 basis points of the transactions' pool (1,125,000 units), and an upload within the caps takes at most 1,048,576 units (32 MiB / 32), so every upload within the caps fits an empty block; the first upload of a block may take up to that much even when governance has set a smaller pool. A 727 KB contract with cw20's code mix (estimate 26.3 MB) takes 822,626 units. Uploads can grow every node's disk by at most about 36 MB of estimated compiled code (real compiled sizes are 0.4 to 0.6 of the estimate) and 1.1 MB of state per block, at a cost of at least about 2 QOR per block at 0.1 uqor per gas; an upload refused at compile time pays all of it too.

From the v3.2.8 `wasm-module-shape-bounds` switch an upload is refused when it declares more than 512 function types, 128 exports, 256 globals, 16 element segments, 2,500 element entries in all or 1,024 data segments, and so is every call of stored code over them (as for code the filter refuses; below the switch nothing changes). Every call instantiates the module afresh, binding every export and global and applying every element and data segment, which wasmd prices flat: about 110,000 exports or 99,000 element segments made one call cost hundreds of times a minimal contract's time for the same gas, and many signatures slowed compiling and loading. The largest release, test or testnet contract has 35 types, 24 exports, 3 globals, 1 element segment of 260 entries and 149 data segments. With every bound reached at once (and 700 KiB of data) a call costs about 2.6 times a minimal contract's time per gas on arm64. Imports need no bound here: the VM allows at most 100. The same switch refuses an initial memory of more than 64 pages (4 MiB); release, test and testnet contracts declare 17 to 20 and none declares a maximum.

From the v3.2.8 `wasm-call-setup-priced` switch every call (instantiate, execute, migrate, sudo, reply, smart query, IBC entry points, from a transaction, another contract, the bridge or the queue; pinned codes and repeated calls included) pays for its memory. Before it runs: 350 + 150 per 64 KiB page of initial memory + 9 per data segment. After it runs: 150 per page it grew its memory by, read from the VM (QoreChain's libwasmvm reports the memory size a call ended with, its high-water mark, since Wasm memory never shrinks). Both are block wasm budget units like its execution and as much gas at the price in force (simulations, CheckTx and queries pay the gas). The call has already done the work, so the growth units are taken before its gas: an out-of-gas at the gas step (a submessage with a small gas limit and reply on error, a queued call, a bridge call) cannot skip them. When they do not fit, what is left of the pool, or of the transaction's share, is taken, then the gas, then the transaction is aborted (outside a transaction the call fails), so later calls cannot repeat the work on the same remainder. The growth is also settled before the call's own VM gas, so a call cut short by the budget pays its growth before the transaction aborts. Every call runs in a fresh instance: the operating system faults in and zeroes every 4 KiB page a call touches for the first time (1.26 us on Intel c6i, 1.93 us on AMD m6a, unmetered by the VM). The per-page price is the AMD cost at 265 ns per unit with a 1.25 margin, so every call stays within the design bound: touching the 4 MiB initial-memory cap costs about 2 ms on AMD for 9,950 units, growing to the 32 MiB limit and touching all of it about 15.9 ms for about 81,600 units. A cw20 transfer takes 3,098 setup units and grows by one page: a repeat transfer costs about 83,700 gas and 7,900 units (80,500 and 4,600 before). An async call records its setup with its load cost; its growth comes from the queue's budget when it runs.

When the block wasm budget refuses a transaction's contract work the transaction fails and pays its fee as any failed transaction does. Wallets should simulate first (the estimate carries the congestion margin) and can add a priority fee to land early in a block, before the budget is spent.

If an escrow cannot be paid out (a send the bank refuses), the call finishes as failed, its effects are dropped, and its whole escrow goes to the community pool, recorded as its fee; a call never keeps its queue slot for that reason. If even that move is refused, the call still finishes as failed (or timed out) holding no escrow, its error names the amount, the coins stay in the escrow account and the `crossvm_escrow_settled` event carries them as `escrow_stranded`. An escrowed call never runs on more gas than it prepaid. Genesis import refuses pending calls that record more escrow than the escrow account holds.

Stranded escrow needs governance to recover. The escrow account (`crossvm_async_escrow`) is a plain module account: no transaction, signer or end-of-block step moves coins out of it except the settlement of the call that holds them, and a stranded call is already finished, so nothing ever settles it again. Its coins stay in the account, which from then on holds more than pending calls record (the module checks only that it holds at least as much). Recovery is a governance decision: a software-upgrade proposal whose upgrade handler sends the surplus (the account's balance minus what pending calls record, as `EscrowHeld` sums them) to the sender of the stranded call or to the community pool. The amounts and calls to recover are in the `crossvm_escrow_settled` events that carry `escrow_stranded`, and in the error of each such call. It takes both the payout (to the sender and the fee collector) and the move to the community pool to be refused by the bank, which is not expected in normal operation; operators learn of a stranded escrow by watching for the `escrow_stranded` event attribute.

Storing code costs wasmd's own 3 gas per byte whatever the calibrated price and congestion factor, and is charged to the block wasm budget by size, one budget unit per byte, or from `wasm-upload-compiled-size` per 32 bytes of conservative compiled size when that is more. From the v3.2.8 `wasm-upload-bounds` switch an upload is checked in this order before anything is unpacked or compiled: the sender must be allowed by the upload access rule (the governance authority always is), then the transaction must have gas left for the declared module size (3 + 15 + 1 gas per uncompressed byte plus 200,000) or it fails out of gas at once, then the module is unpacked once, never past its declared size, and inspected in one pass (1 gas per byte); a gzip upload must be exactly one gzip member that unpacks to the size it declares, with nothing after it (an upload whose size field is not its member's own, or that unpacks to more or less, is refused after at most the declared size of work), a module whose custom sections total more than 128 KiB is refused, the upload pool must have room for the upload (otherwise it is refused, its transaction aborted, having paid only for the inspection), storage is charged at 15 gas per uncompressed byte, and only then is the budget charged and the module compiled. A module of wasmd's maximum 800 KiB costs about 15.6M gas, inside the 50M transaction cap. Upload units come from their own pool (`max_block_upload_bps`, default half of the transactions' share of the budget), so uploads never spend the execution pool and never count toward the congestion factor; an upload that is refused or runs out of gas before compiling takes nothing from any pool. Code already stored is never refused for its custom sections. The upload pool is shared by every sender and is charged when compiling starts, so uploads that the VM then refuses at compile time still use it: filling it with such uploads costs about 1.3 to 1.6 QOR per block (about 150 QOR per 100 blocks), about 2 to 5 QOR per block (about 200 to 500 QOR per 100 blocks) with the compiled-size charge of `wasm-upload-compiled-size` and delays only other code uploads, never contract execution or the congestion factor. This is accepted by design; if it happens, governance can raise `max_block_upload_bps`. The mempool admits upload messages only from senders the upload access rule allows. Gas estimates of contract work taken outside block execution (simulation, `eth_estimateGas` through the bridge) are priced at the congestion factor the next block will use plus two exhaustion steps (x2.25), so an estimate survives two blocks' rise; a node restored from a state-sync snapshot takes the factor from the restored state before it answers simulations. Proposers do not drop contract transactions from a proposal once the budget is likely spent: a proposer cannot know a transaction's contract use without executing it, and a cut by declared gas limits would cap ordinary blocks at about a dozen contract transactions. Once governance opens code upload (`code_upload_access` other than Nobody) the mempool admits upload messages too, as contracts may already dispatch them; execution applies the access rule, the code filter and the budget to every route alike.

When the budget refuses a transaction's contract call, or cuts one short and the call runs out (counting its storage and query gas as well as its execution), the whole transaction fails ("block wasm gas budget") and can be retried in a later block; a submessage's reply cannot catch it, so an IBC packet receive is never turned into a permanent error acknowledgement by it.

**Block gas limit.** With `wasm-block-gas-budget` bounding contract execution separately, the consensus block `max_gas` (set by governance through x/consensus) should be 200,000,000, not 400,000,000: at the EVM's 3.7 to 3.9 ns per gas measured on validator hardware that bounds a block's EVM and native execution to under a second, plus at most about 0.85 s of wasm.

From the v3.2.8 `crossvm-queue-sender-cap` switch one sender may have at most `max_pending_per_sender` calls queued at a time (default 100, a tenth of the default queue), so a single sender cannot fill the shared queue and keep everyone else off the async path. A call over the bound is refused at submission with `ErrQueueFull`; once the sender's calls have run or timed out it may queue again. Synchronous calls are not affected. Calls queued before the switch do not count against the bound.

### Address rules and failure handling (from v3.2.7)

From the v3.2.7 `crossvm-address-shapes` switch a call is refused when it is submitted (queued or synchronous, from a transaction or from the `0x0901` bridge) if its target lane cannot represent the sender or the target:

| Target lane | Sender | `target_contract` |
|-------------|--------|-------------------|
| EVM | a 20-byte account, or a 32-byte derived account (a CosmWasm contract, a group policy); the EVM caller is the last 20 bytes | `0x` followed by 40 hex digits, not a precompile address (`0x...0000` to `0x...ffff`, the bridge `0x0901` included) |
| CosmWasm | a 20-byte or 32-byte account | a 32-byte `qor1...` contract address |
| SVM | a 20-byte account only (a 32-byte account has no SVM identity) | a canonical Base58 32-byte address |

Any other sender length is refused on every lane.

From the v3.2.7 `crossvm-panic-contained` switch a panic inside a call never reaches the block. A queued call that panics is recorded as `failed` with the error `cross-VM call aborted: the target VM panicked during execution`, its writes are dropped, its `crossvm_response` event carries an `error` attribute, and the queue goes on with the next call. On the synchronous path the panic becomes an `ErrExecutionFailed` error and the transaction fails; running out of gas still behaves as running out of gas. The async budget (1,000,000 gas) is charged at submission and is not refunded; coins attached to a CosmWasm call are only moved when the call succeeds.

### Who sent the call (from v3.2.8)

A `MsgCrossVMCall` into the EVM runs as the sender's EVM identity. Three v3.2.8 switches bound who can make that happen:

- `crossvm-below-bridge-own-sender`: below the `0x0901` bridge (a CosmWasm contract the bridge called, and anything that contract dispatches) a `MsgCrossVMCall` is accepted only when its sender is a CosmWasm contract acting as itself, and an authz `MsgExec` there cannot carry a `MsgCrossVMCall` for another account. The EVM-lane account that called the bridge is authorised by its EVM window only; a contract holding an authz grant from it cannot use the bridge call to act in its name. A contract calling out as itself (sync to the SVM, async to the EVM) is unaffected.
- `crossvm-on-behalf-evm-window`: a call into the EVM that the sender did not send itself (it is not one of the transaction's own messages and the sender is not a contract, a group policy or governance acting as itself; in practice, an authz grant exercised by a person, a contract or a group policy) runs under the sender's EVM authorisation window, exactly as the sender's EIP-7702 code would in someone else's transaction. The sender needs a usable post-quantum key and a live window whose scope admits the target (`allowed_targets`, `native_only`, the value-moving precompiles); each such call that succeeds uses one window transaction; native value the sender loses in it, and native allowances it grants, are bounded by and charged to the window's value; the standard precompiles treat the sender as an EVM-lane account (authority methods refused, value-moving precompiles only when listed). Without a window the call is refused, at submission for an async call and again when the queue runs it. A CosmWasm contract or a group policy holds no window, so an authz grant from one cannot carry a call into the EVM. A `MsgCrossVMCall` the account signs itself at top level executes as before.
- Nested authz: under someone else's grant a `MsgExec` whose grantee is a CosmWasm contract or a group policy is refused (it would run the contract's or the policy's own messages without its code or its vote), and every message such a dispatch carries as a self-exec of its signer is decided by the same rules (an ordinary account's call stays held to its window).
- `erc20-convert-on-behalf-evm-window`: a `MsgConvertERC20` executed under an authz grant (direct or nested) runs the token contract with the sender as `msg.sender`, so it is admitted by the sender's EVM window (scope must admit the token contract) and uses one window transaction. A conversion the account sends itself is unchanged.
- `crossvm-truncated-caller-no-value`: see "Native value and 32-byte senders" below.
- **Authz grants are spend authority.** A generic authz grant of `MsgCrossVMCall` is full control of the granter's identity on the CosmWasm and SVM lanes: the grantee can attach the granter's funds to any CosmWasm contract call and act as the granter in any contract. Calls into the EVM are bounded by the granter's EVM window; from v3.2.9 calls into the SVM under such a grant are refused (below). Wallets should warn before signing such a grant, and grant it only to parties trusted with the account.
- **SVM under authz (from v3.2.9).** `crossvm-on-behalf-svm-refused`: a `MsgCrossVMCall` into the SVM that the sender did not send itself (an authz grant exercised by a person or a contract, or a nested self-exec) is refused, at submission for an async call. A call into the SVM signs as the account, so a grant of `MsgCrossVMCall` no longer reaches the account's SVM identity. To let another account run SVM programs as yours, grant `MsgExecuteProgram`: from `svm-execute-on-behalf-window` such a grant acts only within your SVM authorisation window (`MsgOpenSVMWindow`), exactly as a grant reaching the EVM acts within your EVM window, and with a budget of its own: `on_behalf_max_txs` and `on_behalf_max_value` (CLI `--on-behalf-max-txs`, `--on-behalf-max-value`), separate from the Solana key's `max_txs` and `max_value`, so the grantee and the key cannot exhaust each other's budget. The window must be live, its `allowed_programs` must admit the program, and the on-behalf budget must have an execution left (zero, the default, refuses every grant). Each execution uses one; it is settled like a relayed (linked-key) execution: the native QOR leaving every account it touches (gross, a credit elsewhere does not offset it) is charged to `on_behalf_max_value`, together with the SVM flat fee your account pays for the grantee's message, your account and the accounts it owns keep their owner, data and executable flag, a token account may change only when `allowed_programs` names the token program explicitly, and an account of a user program may change only when the scope admits that program; anything else reverts the execution. Without a window the grant is refused. Your own top-level `MsgExecuteProgram`, the relayed (Phantom) path and governance are unchanged. **Batching through a self-exec counts as on behalf:** a `MsgExecuteProgram` (or a `MsgCrossVMCall` into the SVM) wrapped in an authz `MsgExec` whose grantee is the account itself is not one of the transaction's own top-level messages, so it needs a window with an on-behalf budget (the call into the SVM is refused); wallets and SDKs should put the account's own SVM messages directly in the transaction, not inside a self-`MsgExec` (the same rule the EVM lane applies to calls into the EVM). A window without an on-behalf budget encodes exactly as before (`on_behalf_max_value` is omitted when unset). From `svm-window-gross-outflow` a window-signed Solana transaction is settled by the same rules against the window's own `max_value`, and charged the larger of that and the loader and controlled-account rule (lamports that loader instructions and the accounts the window's account controls, such as its token accounts and lookup tables, send or hand to others), with two differences that keep the ordinary wallet flows working: a window whose `allowed_programs` is empty (the default, every program) may change token accounts (SPL transfers and burns, associated token account creation, freeze, thaw, close) and create accounts derived from the window's account with a seed, each counted by the loader and controlled-account rule (a freeze counts all of the token account's lamports, a close the lamports the account holds, lamports leaving a seed-derived account count) and refused when over `max_value`; and lamports returned to the window's own account are not an outflow. A window with an explicit `allowed_programs` list still refuses a program it does not name, the token program included, and the creation of a seed-derived account. Such a default-scope window may not leave a grant behind that outlives it: an `Approve` or `ApproveChecked` delegate on a token account of the window's account, a new owner or close authority of such a token account, and any change of the mint or freeze authority of a mint whose authority is the window's account (for a Token-2022 mint, also its extension authorities) are refused; they need the account's own post-quantum signature, or a window whose `allowed_programs` names the token program (the user's opt-in). This also holds for a token account or mint created, initialized or re-initialized in the same transaction too (it is judged against an empty account): a token account the window's account owns may not end the instruction with a delegate or a close authority other than its owner, a new token account at the window account's associated token address must be owned by it, and a mint the window's account comes to hold an authority of may carry no authority it does not hold (nor, for Token-2022, extension data). An SPL multisig whose signers include the window's account counts as the window's account: grants on what it owns or holds are refused, and lamports leaving a token account it can close count against the window. The same applies to Token-2022 accounts should that program become executable, with Token-2022 named for its own accounts.

**Other SVM messages under authz (from v3.2.9, `svm-execute-on-behalf-window`).** A `MsgCreateAccount` or `MsgDeployProgram` that the sender did not send itself, and a relayed `MsgExecuteProgram` (one carrying a wallet signature) nested under a grant, take value from the sender too (the new account's lamports; the program's rent and the SVM flat fee; the flat fee). Each is admitted on the sender's behalf like an execution: it needs a live window with an on-behalf execution left (it uses one), the window's scope must admit the new account's owner program (for `MsgCreateAccount`) or the loader (for `MsgDeployProgram`), and its value is counted against `on_behalf_max_value`; without a window, or above the budget, it is refused and nothing moves. The account's own top-level messages and a relayer's own top-level relayed execution are unchanged.

**Sizing the on-behalf budget.** Every nested `MsgExecuteProgram` or `MsgDeployProgram` makes the account pay the SVM flat fee (max(1, compute_budget_max / 1000) uqor, 1,400 uqor at the default parameters), and that fee counts against `on_behalf_max_value`. So `on_behalf_max_value` must be at least `on_behalf_max_txs` times the flat fee, plus the value the executions are meant to move; `on_behalf_max_value` = 0 refuses every on-behalf execution.

#### Known limits of the SVM authorisation window

- **Token amounts are not counted in `max_value`.** `max_value` and `on_behalf_max_value` are in uqor and count native QOR (lamports) only. With the default (empty) scope a window key can transfer and burn the account's SPL tokens, and mint with a mint authority the account holds, for the transaction fee alone. To exclude token actions, open the window with an explicit `--allowed-programs` list that does not name the token program; a list that names it admits token actions, including lasting grants.
- **Grants made under an explicit token scope outlive the window.** A delegate, a new token account owner or close authority, or a new mint or freeze authority set through a window whose scope names the token program stays after the window is closed, expires or the post-quantum key is rotated. Revoke them with the account's own signature.
- **What the default scope refuses.** Every delegate (`Approve`, `ApproveChecked`: a new delegate, or a larger delegated amount) on a token account the window's account owns, token account owner and close authority changes, and mint or freeze authority changes: these need the account's own signature or an explicit token scope. This includes a token account or mint created, initialized or re-initialized in the same transaction (through `InitializeAccount`, `InitializeAccount2`, `InitializeAccount3`, the associated token program, `InitializeMint` or `InitializeMint2`, directly or from a program), one moved between SPL Token and Token-2022, one whose ownership is handed to the window's account, and one owned by an SPL multisig whose signers include the window's account. These rules apply at every length the chain's token program accepts: 165-byte token accounts and 82-byte mints, and the 166-byte token accounts and 83-byte mints of the non-transferable layout (with or without the flag). Revoking a delegate, lowering a delegated amount, and creating a token account or mint with no grant (the associated token account included) are not refused.
- **Some honest multi-signer flows are refused under the default scope.** The settlement judges the whole transaction's effect on each account, not which signature authorised each change, so in a transaction that a window key signs it errs toward refusing: (1) a mint over which the window's account holds only the freeze authority is refused any change of its mint authority, even one its holder (a co-signer) makes; (2) a token account handed to the window's account by a co-signer that keeps its own close authority is refused, as a hand-over with a foreign close authority; (3) a new mint whose mint authority is someone else (a program address or a co-creator) and whose freeze authority is the window's account is refused, as a new mint with an authority the window's account does not hold (the launchpad shape; a new mint for someone else with no freeze authority is accepted). No funds are lost; make such changes in a transaction without the window key (the co-signer alone, or the account's own signature), or open the window with the token program in `--allowed-programs`. A new mint whose other authority is held by another window account in the same transaction is accepted whether that window's scope names the token program or not.
- **A co-signer's payment counts against the window.** In a Solana transaction signed by a window key and by another key (a dApp or sponsor that pays in the same transaction), every lamport that ends outside the window's account counts against the window's `max_value`, the co-signer's own payment included: the count can only be too high, never too low. A sponsored flow should have the sponsor pay in a separate transaction (outside the window-signed one), or the user should open a window whose `max_value` covers what the whole transaction moves.

- **Cross-VM SVM results (from v3.2.9).** `crossvm-svm-return-own-program`: the answer of a call into the SVM is the called program's own return data, never data a program it invoked set. `crossvm-svm-stable-error`: a failed call into the SVM records the chain's registered error (codespace, code, fixed description, at most 160 bytes) in the call's record and response, never the SVM runtime's own text, so the record does not depend on how the runtime library was built.

#### Relayed Solana transactions: quotas (from v3.2.9)

A Solana wire-format transaction reaches the chain inside a `MsgSolanaTransaction` that a relayer (a gateway's
Cosmos account) signs. From `ai-solana-payer-rate-limit` the x/ai screen counts such a carrier against the Solana
transaction's fee payer, not against the relayer:

- **Per fee payer.** Each Solana fee payer has the per-sender limit (`max_tx_per_minute`, 600 per 30 blocks at the
  default), apart from any native account. One fee payer cannot use up anyone else's budget.
- **Per relayer, in aggregate.** A relayer account may carry at most 10 times the per-sender limit (6,000 per 30
  blocks at the default) over all the fee payers it carries for, and keeps its own 600 for its own transactions.
  So one Cosmos account carries up to 11 times the old per-account budget. This is by design: what stops a flood
  of carriers is the fee, since every relayed transaction pays its carrier (`svm-solana-signed-carrier-bound`), the
  same as for many native accounts sending at once.
- **Idle fee payers are forgotten.** The screening state of a fee payer (its rate counts and history) is deleted
  once the payer has had no transaction for a whole window: when it sends again, and by a bounded sweep that every
  relayed transaction moves forward by 4 payers (at most 4 x 63 keys). A relayed transaction creates at most one
  new payer, so the cleanup always keeps ahead of creation. Both happen only when a block is executed, never in
  the mempool check. Nothing a payer is allowed changes, since its count in the window is 0 either way. If the
  switch is turned off again, this state is left in place untouched (nothing reads it while the switch is off),
  and it is cleaned up once the switch is back on.
- **Large deploys from one key.** The per-payer limit is below what a large program deploy sends from one key: a
  1 MB program is about 1,100 loader writes, and the gateway lets a deploy burst through, but the chain refuses
  the writes past 600 within a minute (`sender sol:<payer> has sent 600 transactions in the last 30 blocks`).
  The refused writes cost nothing. The limit is unchanged in v3.2.9. For a program larger than about 500 KB
  from one key, write the buffer first (`solana program write-buffer`); if it stops at the limit, wait a minute
  and run it again with the same buffer (`--buffer`, or the keypair recovered from the seed phrase solana-cli
  prints), then deploy from the buffer. Paying the buffer write and the deploy from different fee payers
  (`--fee-payer`) also splits the count.
- **A carrier can be refused after it was accepted.** The mempool checks a waiting carrier again after each block.
  If its fee payer meanwhile used up its own quota through another gateway, the carrier is refused at that check
  and the same relayer's later carriers are sent again with fresh sequence numbers. A client should resend a
  transaction that has not landed before its blockhash expires, as Solana wallets already do.

A gateway (`[svm-rpc]`, node-local) also shares its relayers' capacity among its clients: a client is a fee
payer, an IPv4 /24 or an IPv6 /48 (a shared /24 or /48, such as a carrier-grade NAT, is one client). 10 percent is
kept for clients with only a few relays in the last minute, so a new client always gets through, and the rest is
split evenly among the networks active in the last minute. A client above its part gets `-32005` and retries later,
or relays through another gateway.

### Native value and 32-byte senders (dApp authors)

A CosmWasm contract or a group policy calls the EVM as the last 20 bytes of its address. Native QOR an EVM contract pays to `msg.sender` in such a call (a refund, an unwrap, a withdrawal) would land on the bank account with those 20 bytes, which is not the contract, and no cross-VM path carries native value back out of it. From the v3.2.8 `crossvm-truncated-caller-no-value` switch such a call fails instead (and is charged the gas it used): the sender's EVM identity may not end the call holding more native QOR than it started with. Calls that move no native value to the caller, ERC-20 transfers included, are unaffected, and so are 20-byte senders.

EVM contracts meant to be called from CosmWasm should therefore not pay native QOR to `msg.sender`: pay an ERC-20 token, or let the recipient name a 20-byte account to be paid. CosmWasm contracts should not call EVM functions that refund or unwrap to the caller; the call will fail.

## Message Types

### MsgCrossVMCall

Triggers a cross-VM contract call.

| Field | Type | Description |
|-------|------|-------------|
| `sender` | string | Bech32 address of the sender |
| `source_vm` | string | Source VM type (`evm` or `cosmwasm`) |
| `target_vm` | string | Target VM type (must differ from source) |
| `target_contract` | string | Target contract address |
| `payload` | bytes | Encoded call data |
| `funds` | Coins | Coins to transfer with the call |

### MsgProcessQueue

Triggers manual processing of the pending message queue. Normally the EndBlocker handles this automatically. Only governance may send it (a passed proposal), and it runs one more pass of the queue in the block it executes in, with the same per-call budgets, timeouts and per-pass bounds (at most 50 calls executed, 200 visits) as the EndBlocker's pass; the EndBlocker still runs its own pass at the end of that block, so such a block may execute up to twice the per-pass bound.

| Field | Type | Description |
|-------|------|-------------|
| `authority` | string | Module authority address |

## Message Lifecycle

```
  Submitted ──► Pending ──┬──► Executed (success)
                          ├──► Failed (execution error)
                          └──► Timed Out (exceeded timeout blocks)
```

Each message transitions through these states:
- **pending**: Stored in queue, awaiting processing
- **executed**: Successfully executed on the target VM
- **failed**: Execution failed (error stored in message)
- **timed_out**: Exceeded `QueueTimeoutBlocks` without execution

## Events

| Event Type | Attributes | Description |
|-----------|-----------|-------------|
| `crossvm_request` | message_id, source_vm, target_vm, target_contract, sender | New cross-VM message submitted |
| `crossvm_response` | message_id, status (and error for a failed call, from v3.2.7) | Message execution completed |
| `crossvm_timeout` | message_id | Message timed out |

## Parameters

| Parameter | Type | Default | Description |
|-----------|------|---------|-------------|
| `max_message_size` | uint64 | 65,536 | Maximum payload size in bytes |
| `max_queue_size` | uint32 | 1,000 | Maximum pending messages in queue |
| `queue_timeout_blocks` | int64 | 100 | Blocks before a message times out |
| `enabled` | bool | true | Module enable/disable switch |
| `bridge_allowed_targets` | string[] | empty | Targets the EVM bridge precompile may call, each `cosmwasm:<qor1 contract address>`. Empty keeps the bridge shut. |
| `bridge_target_pins` | {target, code_id, history_len}[] | empty | From v3.2.8: the CosmWasm code ID each pinned allowlist entry must run, and the length of its code history when it was pinned, for the bridge to call it. |
| `max_pending_per_sender` | uint32 | 0 (= 100) | From v3.2.8: how many async calls one sender may have queued at a time. |
| `max_cosmos_tx_gas` | uint64 | 0 (= 50,000,000) | From v3.2.8 (`cosmos-tx-gas-cap`): the most gas one Cosmos-lane transaction may declare; 10,000,000 to 1,000,000,000 when set. A transaction above it is refused before its fee is taken. Kept here because these params are the chain's lane-level execution bounds. |
| `max_block_wasm_gas` | uint64 | 0 (= 3,000,000) | From v3.2.8 (`wasm-block-gas-budget`): the CosmWasm execution (VM gas, in SDK gas units) one block may use, failed transactions, the async queue and proposal execution included; 1,000,000 to 50,000,000 when set. Once spent, further contract calls in the block fail ("block wasm gas budget exhausted") and the next block starts full. On validator hardware (Intel c6i, AMD m6a) the slowest admitted operator costs about 265 ns per unit, so the default bounds a block's wasm execution to about 0.85 s; an ordinary cw20 transfer uses about 4,600. EVM and native transactions are not counted. |
| `max_tx_wasm_share_bps` | uint32 | 0 (= 5,000) | From v3.2.8: the share of the block wasm budget one transaction may use, in basis points (1 to 10,000). At the default one transaction may use up to 1,500,000; a single contract call needing more cannot run on this chain until governance raises the budget or the share. |
| `max_block_level_wasm_gas` | uint64 | 0 (= 10,000,000) | From v3.2.8: the CosmWasm execution all contract calls made outside transactions may use together in one block (a governance proposal executed at the end of the block, with every submessage and reply it makes); 1,000,000 to 100,000,000 when set. A separate counter, reset every block: transactions cannot spend it. A proposal whose contract calls run out of it fails; the chain goes on. |
| `queue_wasm_reserve_bps` | uint32 | 0 (= 2,500) | From v3.2.8: the share of the block wasm budget reserved for the async queue (1 to 9,000); transactions cannot spend it. A queued CosmWasm call is admitted on what the reserve and the transactions' leftover hold, its prepaid gas at most and 250,000 at least; below that it stays pending. |
| `max_block_upload_bps` | uint32 | 0 (= 5,000) | From v3.2.8 (`wasm-upload-bounds`): the block wasm budget units code uploads may use per block, as a share of the transactions' pool (1 to 10,000); separate from what contract execution uses. |
| `wasm_congestion_max_factor` | uint32 | 0 (= 20) | From v3.2.8 (`wasm-congestion-pricing`): the most the congestion factor may reach (1 to 100). |
| `wasm_congestion_target_bps` | uint32 | 0 (= 5,000) | From v3.2.8: after a block that used more than this share of its wasm budget the congestion factor rises by 1/8 (by half when the transactions' pool was exhausted, less than 5 percent left, by at least two fee payers each using 5 percent of the budget or more), after one that used less it falls by 1/9. The half step is taken at most once in five blocks; an exhausted block in between raises the factor by 1/8 (the height of the last half step is kept with the factor and exported in genesis as `wasm_congestion_exhausted_height`). The factor (kept in state, shown by the params query in millionths) multiplies the SDK gas one unit of contract execution costs; storage, setup and code upload are not affected, so an ordinary cw20 transfer costs about 80,500 gas at factor 1, 85,000 at 2, 122,000 at 10 and 168,000 at 20. |
| `record_retention_blocks` | uint64 | 0 (= 100,000) | From v3.2.8 (`crossvm-record-prune`): how long the record of a finished queued call is kept before it is pruned (at most 200 records per block). |
| `max_queue_timeouts_per_block` | uint32 | 0 (= 100) | From v3.2.8 (`crossvm-queue-height-index`): how many queued calls one block times out, oldest first (at most 1,000 when set); the rest time out in the following blocks and never run. The queue is indexed by creation height, so a block reads only the timed-out calls it handles and at most 200 others, of which it executes at most 50. From `crossvm-queue-sender-round-robin` those 200 are chosen from up to 2,000 index keys one call per sender per round (each sender's calls oldest first), so one sender with many calls ahead cannot keep another's call waiting until it times out; and only calls the block admits count against the 200 (a call waiting for its price or its lane's budget is skipped, from its index entry when that says so, otherwise after reading it, within the 2,000 keys scanned; an undecoded call into the EVM or the SVM is passed over the same way once the queue's gas for the block cannot admit it, when its index entry records its lane). From v3.2.8 `max_queue_size` is at most 2,000 in genesis and in every update, so one block's scan covers the whole queue (the upgrade brings a larger stored value down to 2,000). |

### Governance

From the v3.2.5 `crossvm-params-update` switch, `MsgUpdateParams` (signed by the governance module account, so it runs only from a passed proposal) replaces all parameters at once. It is refused unless every value is within bounds: `max_message_size` at most 1 MiB, `max_queue_size` at most 10,000, `queue_timeout_blocks` at most 100,000, and at most 64 distinct `bridge_allowed_targets`, each a valid CosmWasm contract address. Every field must be set, because a field left out becomes zero.

```json
{
  "@type": "/qorechain.crossvm.v1.MsgUpdateParams",
  "authority": "<gov module address>",
  "max_message_size": "65536",
  "max_queue_size": 1000,
  "queue_timeout_blocks": "100",
  "enabled": true,
  "bridge_allowed_targets": ["cosmwasm:qor1..."]
}
```

Allowlist only contracts that have been reviewed: a contract reached through the bridge acts with the EVM caller's identity as sender and runs inside an EVM transaction.

#### Allowlist entries are bound to code (from v3.2.8)

An allowlist entry names a contract address, but what governance reviewed is the contract's code. A contract whose admin is an account can be migrated by that admin to any code it may instantiate, which would put unreviewed code behind a reviewed entry. From the v3.2.8 `crossvm-bridge-code-pin` switch:

- `bridge_target_pins` pins an entry to a code ID and to the length of the contract's code history (`qorechaind q wasm contract-history <addr>`: one entry for instantiation, one per migration). The bridge calls a pinned entry only while its contract runs that code with that history; after any migration the call is refused, including a migration to other code and back (which could have rewritten the contract's state).
- An entry whose contract has an admin other than the governance module account must be pinned. A contract with no admin, or with governance as admin, may be listed unpinned, as before; if its admin is later changed to an account, the bridge refuses it until it is pinned. An unpinned entry naming no contract is refused at call time.
- Every entry must name an existing contract, and a pin must name the code and history length the contract has when the update executes. To move a pinned contract to new code, put the `MsgMigrateContract` (or the admin's migration) first and then a `MsgUpdateParams` carrying the new code ID and the history length plus one; the same proposal can do both.
- The v3.2.8 upgrade pins every existing entry to the code and history its contract has at the upgrade height, so every target that answered before still answers, and removes entries that name no contract (event `crossvm_bridge_target_removed`). When resubmitting the parameters, copy `bridge_target_pins` from the params query along with the allowlist.

```json
{
  "@type": "/qorechain.crossvm.v1.MsgUpdateParams",
  "authority": "<gov module address>",
  "max_message_size": "65536",
  "max_queue_size": 1000,
  "queue_timeout_blocks": "100",
  "enabled": true,
  "bridge_allowed_targets": ["cosmwasm:qor1..."],
  "bridge_target_pins": [{"target": "cosmwasm:qor1...", "code_id": "5", "history_len": "1"}],
  "max_pending_per_sender": 100
}
```

Below their switches `bridge_target_pins` and `max_pending_per_sender` must be left empty; an update that sets them is refused.

#### SVM programs as bridge targets (from v3.2.10)

From the v3.2.10 `crossvm-bridge-svm` switch, `executeCrossVMCall(2, "<program base58>", payload)` reaches SVM programs listed as `svm:<program base58>` (the canonical base58 of the 32-byte program address). The call is synchronous; an EVM revert after it undoes it. The payload is the cross-VM instruction encoding (accounts with signer and writable flags, then the instruction data).

- **Allowlist and pins.** An `svm:` entry is pinned with `svm_code_hash` (SHA-256 of the program's code; base64 in JSON) and `svm_deploy_slot` (the program's last deploy slot; every upgrade moves it, so an upgrade away and back no longer matches). An unpinned entry is admitted only while nobody but governance can upgrade the program (no upgrade authority, or governance's SVM address); a built-in program (System, the token programs, the associated token program, Memo) is listed unpinned and cannot be pinned. `code_id` and `history_len` stay zero on an SVM pin. Below the switch every `svm:` entry and SVM pin field is refused.
- **Who acts.** The caller is the EVM frame's caller. A contract (code that is not an EIP-7702 designator) acts as its own canonical SVM address and may mark only that address as a signer. An account with no code, or an EIP-7702-delegated one, acts only within both of its windows: its EVM window must list `0x0901` (EVM-lane transactions) and its SVM window must admit the program and have a bridge call left (`bridge_max_txs`, set only by the account's own `MsgOpenSVMWindow`, CLI `--bridge-max-txs` / `--bridge-max-value`), which the call uses; the outflow is charged to `bridge_max_value`. The on-behalf budget (authz grantees) is never used for it, and a window opened before v3.2.10 has no bridge budget; no token account changes unless `allowed_programs` names the token program, and the account cannot hand itself or a seed-derived account to a program.
- **What a pin covers, and strict CPI mode.** A pin binds the top-level program's code and deploy slot only. An allowlisted program can invoke any program with the caller's signature; put its entry in `bridge_svm_strict_cpi` to refuse a call when any program it invoked is not built in and is not on the allowlist with its own pin holding (each invoked program gets the same call-time check as a program called directly). An update that takes a listed entry out of strict mode must set `clear_bridge_svm_strict_cpi` (MsgUpdateParams replaces every parameter, so a proposal written without `bridge_svm_strict_cpi`, by an older client, is refused instead of silently making every entry permissive; diff Query/Params before and after). An entry taken off the allowlist while strict is remembered: listed again later (by another message of the same proposal, or another proposal), it must be strict again, or that update must set `clear_bridge_svm_strict_cpi`, which forgets every such entry. Strict mode never admits the program loaders (upgradeable and BPF), the one built-in that hands over control of code: a caller that is some program's upgrade authority cannot be made to sign SetAuthority, Upgrade or Close through a strict entry. Off by default. A pin does not protect a program's own accounts from its upgrade authority: list programs that are immutable or upgradable by governance, and pin a third-party-upgradable one knowingly. Legacy-ABI programs (deployed without the Solana ABI marker) are refused as targets. `qorechaind q crossvm bridge-svm-program <program>` (REST `/qorechain/crossvm/v1/bridge_svm_program/{program}`) returns the code hash, deploy slot and authority a proposal needs.
- **Fees.** Every successful call pays the SVM flat fee (what a `MsgExecuteProgram` pays) and a per-byte charge on the answer, on top of the EVM gas. A failed call pays its EVM gas, the SVM compute included (a failed SVM run is charged its whole compute budget, as on every SVM path), but not the flat fee: a failed precompile call reverts its frame's state, the fee transfer with it, as a nested `MsgExecuteProgram` reverts its fee.
- **Refused:** a target not listed or not matching its pin, DELEGATECALL and STATICCALL, attached value, and every call while `MsgCrossVMCall`, `MsgExecuteProgram` or `MsgSolanaTransaction` is tripped.
- **Gas and answers.** The SVM compute runs on the frame's remaining gas and is charged to it, failed or not. The answer is ABI `bytes` (the called program's own return data); a failure reverts with `Error(string)` carrying the stable SVM error text.
- Asynchronous calls into the SVM from the bridge are not offered.

```json
{
  "bridge_allowed_targets": ["cosmwasm:qor1...", "svm:11111111111111111111111111111111", "svm:<program>"],
  "bridge_target_pins": [{"target": "svm:<program>", "svm_code_hash": "<base64 of the 32-byte hash>", "svm_deploy_slot": "1234"}]
}
```

## CLI Commands

### Transactions

```bash
# Submit a cross-VM call
qorechaind tx crossvm call \
  --source-vm cosmwasm \
  --target-vm evm \
  --target-contract 0xdeadbeef \
  --payload '{"method":"transfer","args":[...]}' \
  --from mykey

# Process the queue manually (authority only)
qorechaind tx crossvm process-queue --from authority
```

### Queries

```bash
# Query a cross-VM message by ID
qorechaind query crossvm message <message-id>

# List pending messages
qorechaind query crossvm pending

# Query module params (including the bridge allowlist)
qorechaind query crossvm params
# or over REST
curl https://<api>/qorechain/crossvm/v1/params
```

## JSON-RPC Integration

The `qor_` JSON-RPC namespace includes a cross-VM message query:

```bash
curl -X POST http://localhost:8545 \
  -H "Content-Type: application/json" \
  -d '{
    "jsonrpc": "2.0",
    "method": "qor_getCrossVMMessage",
    "params": ["<message-id>"],
    "id": 1
  }'
```

Response:
```json
{
  "jsonrpc": "2.0",
  "id": 1,
  "result": {
    "message_id": "abc123...",
    "source_vm": "cosmwasm",
    "target_vm": "evm",
    "target_contract": "0xdeadbeef",
    "status": "executed",
    "created_height": 1000,
    "executed_height": 1001
  }
}
```

## Store Keys

| Key | Format | Description |
|-----|--------|-------------|
| `crossvm/msg/{id}` | JSON-encoded CrossVMMessage | Message storage |
| `crossvm/queue/{id}` | Message ID bytes | Pending queue |
| `crossvm/params` | JSON-encoded Params | Module parameters |
| `crossvm/qsender/{length-prefixed sender address bytes}/{id}` | `0x01` | From v3.2.8: pending async call indexed by its sender (per-sender bound; one bucket per account however its address is spelled) |
| `crossvm/qdone/{8-byte height}{id}` | `0x01` | From v3.2.8 (`crossvm-record-prune`): finished queued call, by the height it finished at, for pruning |
| `crossvm/qcreated/{id}` | 8-byte height | From v3.2.8 (`crossvm-queue-lazy-decode`): creation height of a queued call, so the end-of-block walk decodes only the calls it times out or executes |

## Open-Core Architecture

The cross-VM module follows QoreChain's open-core pattern:

- **Public build** (`!internal`): Stub keeper that returns safe defaults. The module registers in genesis but cross-VM calls return "not available in public build" errors.
- **Internal build** (`internal`): Full keeper with precompile registration, CosmWasm execution via `PermissionedKeeper`, event queue processing, and PQC-signed cross-VM messages.

## Security

- Cross-VM messages are validated before queue insertion (valid VMs, non-empty payload, size limits)
- The precompile path runs within the EVM gas context - gas metering applies to CosmWasm execution
- Queue timeout prevents message accumulation from stalled VMs
- The module can be disabled via the `enabled` parameter without chain restart
- PQC signing is available for cross-VM attestations via the `x/pqc` module integration
- A CosmWasm contract that calls the EVM (with `MsgCrossVMCall`) appears there as the last 20 bytes of its 32-byte address. Tokens and approvals an EVM contract gives to `msg.sender` in such a call are held by that 20-byte identity, which only that contract can act as (through the cross-VM module). From v3.2.8 (`crossvm-truncated-caller-no-value`) a call that would credit native QOR to it fails; native QOR it already holds can still leave it through the contract's own calls (a payment its EVM code makes, a precompile such as staking acting for it). Finding another key or contract whose address ends in the same 20 bytes takes a 2^160 search, or about 2^80 work for someone who grinds both a CosmWasm instantiate2 salt and an EVM CREATE2 salt to give two of their own contracts the same EVM identity. That only matters to a dApp that trusts such an address as "contract C": EVM contracts that authorize a CosmWasm caller should treat the 20-byte identity as an address, not as proof of which contract it is, and check the call's origin where it matters.
- A `MsgEthereumTx` executes only as a top-level message of an EVM-lane transaction. From v3.2.2 the handler refuses a context the EVM-lane ante handler did not mark; from the v3.2.8 `evm-dispatch-top-level-only` switch it also counts the transaction's own top-level `MsgEthereumTx`, so a contract reached through the bridge (whose context inherits the mark) cannot dispatch a previously signed Ethereum transaction either.
