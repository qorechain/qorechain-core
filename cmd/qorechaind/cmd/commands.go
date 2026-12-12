package cmd

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"

	wasmtypes "github.com/CosmWasm/wasmd/x/wasm/types"
	cmtcfg "github.com/cometbft/cometbft/config"
	dbm "github.com/cosmos/cosmos-db"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"cosmossdk.io/log"

	"github.com/cosmos/cosmos-sdk/client"
	"github.com/cosmos/cosmos-sdk/client/debug"
	"github.com/cosmos/cosmos-sdk/client/keys"
	"github.com/cosmos/cosmos-sdk/client/pruning"
	"github.com/cosmos/cosmos-sdk/client/rpc"
	"github.com/cosmos/cosmos-sdk/client/snapshot"
	"github.com/cosmos/cosmos-sdk/server"
	serverconfig "github.com/cosmos/cosmos-sdk/server/config"
	servertypes "github.com/cosmos/cosmos-sdk/server/types"
	"github.com/cosmos/cosmos-sdk/types/module"
	authcmd "github.com/cosmos/cosmos-sdk/x/auth/client/cli"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	genutilcli "github.com/cosmos/cosmos-sdk/x/genutil/client/cli"

	cosmosevmserver "github.com/cosmos/evm/server"
	cosmosevmserverconfig "github.com/cosmos/evm/server/config"

	"github.com/qorechain/qorechain-core/app"
)

func initConsensusConfig() *cmtcfg.Config {
	cfg := cmtcfg.DefaultConfig()

	// QoreChain: increase max block size to accommodate PQC signatures
	// Dilithium-5 sigs are ~4.6KB vs ECDSA's 64B
	cfg.Consensus.TimeoutCommit = 5_000_000_000 // 5s

	return cfg
}

// QoreChainConfig extends the standard server config with EVM and JSON-RPC sections.
type QoreChainConfig struct {
	serverconfig.Config `mapstructure:",squash"`

	EVM     cosmosevmserverconfig.EVMConfig     `mapstructure:"evm"`
	JSONRPC cosmosevmserverconfig.JSONRPCConfig `mapstructure:"json-rpc"`
	TLS     cosmosevmserverconfig.TLSConfig     `mapstructure:"tls"`
	SVMRPC  SVMRPCConfig                        `mapstructure:"svm-rpc"`

	QoreChain QoreChainNodeConfig `mapstructure:"qorechain"`

	Wasm WasmNodeConfig `mapstructure:"wasm"`
}

// WasmNodeConfig is the [wasm] section of app.toml, read by wasmd's
// ReadNodeConfig. Node-local: query and simulation limits only.
type WasmNodeConfig struct {
	QueryGasLimit      uint64 `mapstructure:"query_gas_limit"`
	MemoryCacheSize    uint32 `mapstructure:"memory_cache_size"`
	SimulationGasLimit uint64 `mapstructure:"simulation_gas_limit"`
}

// DefaultWasmSimulationGasLimit bounds the gas of one tx simulation. With no
// [wasm] simulation_gas_limit and a block max_gas of -1, wasmd would leave the
// simulate gas meter infinite, so one request could burn CPU without bound.
// The template writes it, and the app applies the same value when the key is
// absent (app.DefaultWasmSimulationGasLimit). Node-local: simulation only,
// block execution is untouched.
const DefaultWasmSimulationGasLimit = app.DefaultWasmSimulationGasLimit

// DefaultWasmTemplate is appended to the app.toml template. The query gas
// limit and memory cache keep wasmd's defaults.
const DefaultWasmTemplate = `
###############################################################################
###                                Wasm                                     ###
###############################################################################

[wasm]

# Smart query gas limit is the max gas to be used in a smart query contract call.
query_gas_limit = {{ .Wasm.QueryGasLimit }}

# In-memory cache for Wasm contracts, in MiB. Set to 0 to disable.
memory_cache_size = {{ .Wasm.MemoryCacheSize }}

# Simulation gas limit is the max gas one tx simulation may use. Without it,
# and with no positive block max_gas, a simulation runs without a gas limit.
simulation_gas_limit = {{ .Wasm.SimulationGasLimit }}
`

// QoreChainNodeConfig holds node-local limits on the app-side mempool and on
// PrepareProposal. They change only what this node keeps in memory and what it
// puts in the blocks it proposes, never what a block must contain to be valid.
type QoreChainNodeConfig struct {
	CosmosMempoolMaxTxs     int    `mapstructure:"cosmos-mempool-max-txs"`
	PrepareProposalBudget   string `mapstructure:"prepare-proposal-budget"`
	PrepareProposalMaxSkips int    `mapstructure:"prepare-proposal-max-skips"`
	SimulateTimeout         string `mapstructure:"simulate-timeout"`
}

// DefaultQoreChainNodeTemplate is appended to the app.toml template. An
// app.toml without this section gets the same defaults.
const DefaultQoreChainNodeTemplate = `
###############################################################################
###                       QoreChain node limits                            ###
###############################################################################

[qorechain]

# Maximum number of Cosmos transactions held in the app-side mempool. When it is
# full, a new tx that pays more per gas evicts the lowest-paying one; otherwise
# it is refused. Must be positive (0 or less means the default, 5000).
cosmos-mempool-max-txs = {{ .QoreChain.CosmosMempoolMaxTxs }}

# Time PrepareProposal may spend selecting transactions before it proposes what
# it already has. "0s" disables the budget.
prepare-proposal-budget = "{{ .QoreChain.PrepareProposalBudget }}"

# PrepareProposal stops after this many candidates in a row that do not fit in
# the remaining block bytes (a candidate that misses only on gas does not
# count). 0 disables the cap.
prepare-proposal-max-skips = {{ .QoreChain.PrepareProposalMaxSkips }}

# Wall-clock limit of one transaction simulation (tx Simulate over gRPC, REST
# and ABCI query); a simulation that takes longer is refused. Over ABCI query
# a simulation holds the node's ABCI lock, which block execution shares.
# "0s" disables the limit.
simulate-timeout = "{{ .QoreChain.SimulateTimeout }}"
`

// SVMRPCConfig configures the Solana-compatible JSON-RPC server (consumed by
// @solana/web3.js and other Solana ecosystem tooling). The server lives in
// x/svm/rpc and is only present in the full build; in the community build the
// start hook is a no-op regardless of this setting.
type SVMRPCConfig struct {
	// Enable starts the SVM JSON-RPC server alongside `qorechaind start`.
	Enable bool `mapstructure:"enable"`
	// Address is the host:port the SVM JSON-RPC server binds to (e.g. "127.0.0.1:8899").
	Address string `mapstructure:"address"`
	// Relayer settings (v3.2.9): when RelayerKey is set, sendTransaction
	// accepts signed Solana transactions and submits each one to the chain as
	// MsgSolanaTransaction signed by this account (classical key in the node's
	// keyring, post-quantum key under <home>/pqc). Empty disables relaying.
	RelayerKey            string `mapstructure:"relayer-key"`
	RelayerPQCKey         string `mapstructure:"relayer-pqc-key"`
	RelayerKeyringBackend string `mapstructure:"relayer-keyring-backend"`
	RelayerFee            string `mapstructure:"relayer-fee"`
	RelayerGas            uint64 `mapstructure:"relayer-gas"`
	RelayerMaxGas         uint64 `mapstructure:"relayer-max-gas"`
	RelayerNode           string `mapstructure:"relayer-node"`
	// Gateway limits and the relayer's budget (v3.2.9 phase 1b), node-local.
	RateLimitIPPerMinute  int `mapstructure:"rate-limit-ip-per-minute"`
	RateLimitKeyPerMinute int `mapstructure:"rate-limit-key-per-minute"`
	// Bursts of sendTransaction (a program deploy) and the requestAirdrop
	// class's own rates (v3.2.9 phase 5).
	RateLimitIPBurst             int    `mapstructure:"rate-limit-ip-burst"`
	RateLimitKeyBurst            int    `mapstructure:"rate-limit-key-burst"`
	RateLimitAirdropIPPerMinute  int    `mapstructure:"rate-limit-airdrop-ip-per-minute"`
	RateLimitAirdropKeyPerMinute int    `mapstructure:"rate-limit-airdrop-key-per-minute"`
	RateLimitIPHeader            string `mapstructure:"rate-limit-ip-header"`
	RelayerNetDailyCap           uint64 `mapstructure:"relayer-net-daily-cap-uqor"`
	// RelayerPayerHourlyExposure bounds the carrier surcharge the relayer plans
	// above a transaction's own fee, per fee payer and per client address per
	// hour; 0 = the built-in default (25 QOR).
	RelayerPayerHourlyExposure uint64 `mapstructure:"relayer-payer-hourly-exposure-uqor"`
	// Fair share of the relayer quota (retest R-1): no client (per fee payer,
	// per IPv4 /24, per IPv6 /48) may use more than RelayerClientSharePercent
	// of what this gateway's relayer accounts may carry per minute;
	// RelayerQuotaPerWindow fixes one account's quota (0 = read it from the
	// chain).
	RelayerQuotaPerWindow     int `mapstructure:"relayer-quota-per-window"`
	RelayerClientSharePercent int `mapstructure:"relayer-client-share-percent"`
	// RelayerNewcomerReservePercent is the share of the relayer capacity kept
	// for clients with no recent use (0 = 10, negative = none).
	RelayerNewcomerReservePercent int `mapstructure:"relayer-newcomer-reserve-percent"`
	// Faucet (v3.2.9 phase 1b): requestAirdrop as a Solana transfer from this
	// key's account, relayed through consensus. Never on mainnet.
	FaucetKeypair        string `mapstructure:"faucet-keypair"`
	FaucetMaxLamports    uint64 `mapstructure:"faucet-max-lamports"`
	FaucetRecipientDaily uint64 `mapstructure:"faucet-recipient-daily-lamports"`
	FaucetDailyLamports  uint64 `mapstructure:"faucet-daily-lamports"`
	// Solana JSON-RPC parity (v3.2.9 phase 5), node-local. WSAddress is the
	// websocket (PubSub) listener: empty = the RPC port + 1, as Solana
	// clients expect; "off" = websockets only on the RPC port. The limits
	// bound a public endpoint; 0 = the built-in default, -1 = off.
	WSAddress            string `mapstructure:"ws-address"`
	CostPerSecondPerIP   int    `mapstructure:"cost-per-second-per-ip"`
	CostBurstPerIP       int    `mapstructure:"cost-burst-per-ip"`
	MaxBatch             int    `mapstructure:"max-batch"`
	MaxResponseBytes     int    `mapstructure:"max-response-bytes"`
	MaxConcurrentScans   int    `mapstructure:"max-concurrent-scans"`
	ScanMaxAccounts      int    `mapstructure:"scan-max-accounts"`
	WSMaxConnsPerIP      int    `mapstructure:"ws-max-conns-per-ip"`
	WSMaxConns           int    `mapstructure:"ws-max-conns"`
	WSMaxSubsPerConn     int    `mapstructure:"ws-max-subs-per-conn"`
	WSMaxWatchedAccounts int    `mapstructure:"ws-max-watched-accounts"`
}

// DefaultSVMRPCTemplate is appended to the app.toml template so operators can
// toggle the Solana-compatible JSON-RPC endpoint.
const DefaultSVMRPCTemplate = `
###############################################################################
###                       SVM (Solana) JSON-RPC                            ###
###############################################################################

[svm-rpc]

# Enable defines whether the Solana-compatible JSON-RPC server starts with the
# node. It serves the getHealth/getVersion/getAccountInfo/getBalance/
# sendTransaction/getSignaturesForAddress/getTransaction methods used by
# @solana/web3.js. Only effective in the full build.
enable = {{ .SVMRPC.Enable }}

# Address defines the host:port the SVM JSON-RPC server binds to.
address = "{{ .SVMRPC.Address }}"

# Relayer for Solana wire-format transactions (v3.2.9). With relayer-key set,
# sendTransaction accepts a signed Solana transaction and submits it to the
# chain as MsgSolanaTransaction, signed by this account and broadcast to the
# mempool: it executes only when a block includes it, never on this node
# alone. The account pays the Cosmos fee and is reimbursed the Solana base fee
# by the transaction's fee payer. relayer-key names a key in the node's
# keyring (relayer-keyring-backend), relayer-pqc-key a post-quantum key under
# <home>/pqc. Empty relayer-key: wire-format sendTransaction is refused.
# Carrier pricing (v3.2.9): with relayer-fee empty (the default) each carrier
# is priced at the chain's fee rate when it is sent: its gas is what the
# Solana transaction's fee pays for, at least relayer-gas (450000, measured
# for a relayed transfer; the gas one signature's base fee pays for) and at
# most relayer-max-gas, and its fee that gas at the fee rate, so the relayer
# is always reimbursed in full. A fixed relayer-fee (e.g. "45000uqor") with
# relayer-gas sends every carrier at that fee and gas.
# Auto-priced carriers planned from a preflight simulation or measured by the
# relayer are signed with a timeout height: within it, the gas covers the
# blockhash's age and the record window's prunes as long as recent blocks
# write no more SVM transaction records than the bound looks over. When
# recent blocks write more records per block than the bound can cover, the
# relayer signs no such carrier and sendTransaction answers "node busy"
# (retry later). The relayer reads that rate over the last 64 blocks: on a
# node whose pruning keeps fewer than 65 recent heights (pruning =
# "everything", or a small pruning-keep-recent) it reads older blocks from
# the last 10,000 SVM records only, so after every start it can answer busy
# for up to 64 blocks while blocks write more than about 150 records each
# (it warns at start); keep at least 65 recent heights on a relaying node.
# With skipPreflight, a transaction whose simulation fails
# is relayed at the gas its signed fee buys, without that bound: the
# client's choice.
# A relayer pool (v3.2.9): relayer-key may name several keys, comma-separated
# (e.g. "relayer1,relayer2,relayer3"), each a funded account with its own
# registered post-quantum key; relayer-pqc-key then names their post-quantum
# keys in the same order. The gateway rotates over them round-robin, and the
# chain bounds each account separately, so the gateway's capacity grows with
# the pool.
relayer-key = "{{ .SVMRPC.RelayerKey }}"
relayer-pqc-key = "{{ .SVMRPC.RelayerPQCKey }}"
relayer-keyring-backend = "{{ .SVMRPC.RelayerKeyringBackend }}"
relayer-fee = "{{ .SVMRPC.RelayerFee }}"
relayer-gas = {{ .SVMRPC.RelayerGas }}
relayer-max-gas = {{ .SVMRPC.RelayerMaxGas }}
# relayer-node is the RPC the relayer broadcasts to: this node's own (the
# default, on a loopback address). The relayer then repairs dropped carriers
# from this node's application mempool index; with a remote node it cannot
# (that index describes this node's mempool), and it probes the remote
# mempool with re-signed copies instead.
relayer-node = "{{ .SVMRPC.RelayerNode }}"

# Gateway limits (v3.2.9), node-local, 0 = off. rate-limit-ip-per-minute and
# rate-limit-key-per-minute bound relayed sendTransaction and requestAirdrop
# calls per client address and per Solana key (fee payer, airdrop recipient).
# rate-limit-ip-header names the header carrying the client address when every
# request comes through a proxy that sets it; prefer one the edge overwrites
# (e.g. "CF-Connecting-IP"). With a header a proxy appends to
# ("X-Forwarded-For") the last value counts, the one the proxy in front of the
# node added. Leave it empty otherwise. relayer-net-daily-cap-uqor caps what the relayer may lose
# per 24 hours (carrier fee minus the Solana fee reimbursed).
rate-limit-ip-per-minute = {{ .SVMRPC.RateLimitIPPerMinute }}
rate-limit-key-per-minute = {{ .SVMRPC.RateLimitKeyPerMinute }}
# Token buckets per method class (v3.2.9): the per-minute values above are
# sendTransaction's sustained rates; rate-limit-ip-burst and
# rate-limit-key-burst are how many may go at once, sized for a program
# deploy (a 1 MB program is about 1,100 writes from one key; 0 = the
# per-minute value). requestAirdrop has its own rates per address and per
# recipient (0 = the sendTransaction rates).
rate-limit-ip-burst = {{ .SVMRPC.RateLimitIPBurst }}
rate-limit-key-burst = {{ .SVMRPC.RateLimitKeyBurst }}
rate-limit-airdrop-ip-per-minute = {{ .SVMRPC.RateLimitAirdropIPPerMinute }}
rate-limit-airdrop-key-per-minute = {{ .SVMRPC.RateLimitAirdropKeyPerMinute }}
rate-limit-ip-header = "{{ .SVMRPC.RateLimitIPHeader }}"
relayer-net-daily-cap-uqor = {{ .SVMRPC.RelayerNetDailyCap }}
# relayer-payer-hourly-exposure-uqor bounds, per fee payer and per client
# address per rolling hour, the carrier surcharge this relayer plans above a
# transaction's own fee (the payer gets back what execution does not use, so a
# transaction made cheaper after the preflight leaves the relayer the rest;
# with svm-solana-signed-carrier-bound the payer pays the planned carrier within
# the fee it signed and this stays as defence in depth).
# 0 = the default, 25,000,000 uqor (25 QOR).
relayer-payer-hourly-exposure-uqor = {{ .SVMRPC.RelayerPayerHourlyExposure }}
# Fair share of the relayer quota (v3.2.9). The chain bounds how many Solana
# transactions one relayer account carries per 30 blocks (x/ai
# max_tx_per_minute; 10 times it in total over all fee payers once
# ai-solana-payer-rate-limit is on), so this gateway carries at most that
# quota times its distinct relayer accounts per minute. A client is a fee
# payer, an IPv4 /24 or an IPv6 /48 (a shared /24 or /48, such as a
# carrier-grade NAT, counts as one client). relayer-newcomer-reserve-percent
# of the capacity (0 = 10, at most 50, negative = none) is kept for clients
# with only a few relays in the last minute, so a new client always gets
# through; the rest is split evenly among the networks active in the last
# minute, so many networks used by one actor still leave every other network
# an equal part. A client above its part gets -32005 and retries later.
# relayer-client-share-percent additionally caps every client at that share
# of the capacity (0 = no fixed cap, a negative value turns the fair share
# off). relayer-quota-per-window fixes one account's quota per window (0 =
# read it from the chain, the default).
relayer-quota-per-window = {{ .SVMRPC.RelayerQuotaPerWindow }}
relayer-client-share-percent = {{ .SVMRPC.RelayerClientSharePercent }}
relayer-newcomer-reserve-percent = {{ .SVMRPC.RelayerNewcomerReservePercent }}

# Faucet (v3.2.9, testnets only, refused on mainnet). With faucet-keypair set
# (a Solana keypair JSON file whose account is funded on chain) and a relayer,
# requestAirdrop sends a System transfer from that account through consensus.
# Caps in lamports (1 QOR = 1,000,000,000): per request, per recipient per 24
# hours (0 = the per-request cap), and in total per 24 hours (0 = no cap).
faucet-keypair = "{{ .SVMRPC.FaucetKeypair }}"
faucet-max-lamports = {{ .SVMRPC.FaucetMaxLamports }}
faucet-recipient-daily-lamports = {{ .SVMRPC.FaucetRecipientDaily }}
faucet-daily-lamports = {{ .SVMRPC.FaucetDailyLamports }}

# Solana JSON-RPC parity (v3.2.9), node-local and read-only. ws-address is the
# websocket (signature/account/slot/logs/program subscriptions) listener;
# empty = the RPC port + 1, as solana-cli and web3.js derive it; "off" = only
# an Upgrade request on the RPC port. Limits of a public endpoint, 0 = the
# built-in default (in parentheses), -1 = off: cost units per second and burst
# per client address (200, 1000; an account read costs 1, a scan 100), the
# requests in one batch (100), the bytes of one response (16 MiB), full-store
# scans at once (2) and accounts one scan may visit (2,000,000), websocket
# connections per address (16) and in total (2048), subscriptions per
# connection (256), distinct accounts watched in total (20,000).
ws-address = "{{ .SVMRPC.WSAddress }}"
cost-per-second-per-ip = {{ .SVMRPC.CostPerSecondPerIP }}
cost-burst-per-ip = {{ .SVMRPC.CostBurstPerIP }}
max-batch = {{ .SVMRPC.MaxBatch }}
max-response-bytes = {{ .SVMRPC.MaxResponseBytes }}
max-concurrent-scans = {{ .SVMRPC.MaxConcurrentScans }}
scan-max-accounts = {{ .SVMRPC.ScanMaxAccounts }}
ws-max-conns-per-ip = {{ .SVMRPC.WSMaxConnsPerIP }}
ws-max-conns = {{ .SVMRPC.WSMaxConns }}
ws-max-subs-per-conn = {{ .SVMRPC.WSMaxSubsPerConn }}
ws-max-watched-accounts = {{ .SVMRPC.WSMaxWatchedAccounts }}
`

// DefaultQueryGasLimit is the query-gas-limit written to a new app.toml.
const DefaultQueryGasLimit uint64 = 50_000_000

// DefaultJSONRPCAPIs are the JSON-RPC namespaces a new app.toml enables. txpool
// is left out: it publishes this node's pending transactions,
// and wallets and exchanges need only eth, net and web3. Operators who want it
// add it to json-rpc.api.
var DefaultJSONRPCAPIs = []string{"eth", "net", "web3"}

// initAppConfig returns the app.toml template and defaults. chainID is the
// --chain-id of the running command, when it has one (init does): for a public
// network it sets the [evm] evm-chain-id default to that network's pinned EVM
// chain ID, so a home initialised without QORE_EVM_CHAIN_ID passes the start-up
// cross-check instead of carrying the testnet value.
func initAppConfig(chainID string) (string, interface{}) {
	srvCfg := serverconfig.DefaultConfig()
	srvCfg.MinGasPrices = "0uqor" // base denom: uqor (10^6 = 1 QOR)
	// Bound the gas one gRPC/REST query may use. The SDK default
	// of 0 means unlimited, so an unpaginated list query walked its whole table.
	// The value is far above any legitimate query, including eth_estimateGas,
	// whose binary search re-reads EVM state on the same query gas meter.
	// Node-local: queries are not part of consensus.
	srvCfg.QueryGasLimit = DefaultQueryGasLimit

	evmCfg := cosmosevmserverconfig.DefaultEVMConfig()
	// Align the JSON-RPC backend's EIP-155 chain ID with the value the EVM keeper
	// resolves at runtime (app.resolveEVMChainID). The cosmos/evm default (262144)
	// otherwise leaks into the RPC backend (rpc/backend EvmChainID) and the
	// tx-conversion layer, so every eth_sendRawTransaction is rejected with
	// "incorrect chain-id; expected 262144". Default to the pinned EVM chain ID of
	// a public network named by --chain-id, else the testnet EVM chain ID;
	// QORE_EVM_CHAIN_ID overrides it (e.g. 9801 for mainnet) — the same env var the
	// keeper honors, keeping both layers in agreement on a single binary.
	evmCfg.EVMChainID = app.EVMChainIDTestnet
	if pinned, ok := app.PinnedEVMChainID(chainID); ok {
		evmCfg.EVMChainID = pinned
	}
	if v := os.Getenv(app.EnvEVMChainID); v != "" {
		if n, err := strconv.ParseUint(v, 10, 64); err == nil && n != 0 {
			evmCfg.EVMChainID = n
		}
	}
	jsonrpcCfg := cosmosevmserverconfig.DefaultJSONRPCConfig()
	// Enable JSON-RPC by default for QoreChain testnet
	jsonrpcCfg.Enable = true
	jsonrpcCfg.API = DefaultJSONRPCAPIs
	// No RPC caller may make the node sign with, list or write to its own
	// keyring unless the operator opts in.
	jsonrpcCfg.AllowInsecureUnlock = false
	tlsCfg := cosmosevmserverconfig.DefaultTLSConfig()

	qoreConfig := QoreChainConfig{
		Config:  *srvCfg,
		EVM:     *evmCfg,
		JSONRPC: *jsonrpcCfg,
		TLS:     *tlsCfg,
		// Solana-compatible JSON-RPC enabled by default so @solana/web3.js works
		// out of the box (full build only). Disable or move the port on multi-node
		// single-host setups to avoid 8899 conflicts.
		SVMRPC: SVMRPCConfig{Enable: true, Address: "127.0.0.1:8899",
			RelayerKeyringBackend: "file", RelayerFee: "", RelayerGas: 450_000, RelayerMaxGas: 50_000_000,
			RelayerNode: "http://127.0.0.1:26657", RateLimitIPPerMinute: 600, RateLimitKeyPerMinute: 600,
			RateLimitIPBurst: 2000, RateLimitKeyBurst: 1500, RateLimitAirdropIPPerMinute: 10, RateLimitAirdropKeyPerMinute: 5,
			FaucetMaxLamports: 2_000_000_000},
		QoreChain: QoreChainNodeConfig{
			CosmosMempoolMaxTxs:     app.DefaultCosmosMempoolMaxTxs,
			PrepareProposalBudget:   app.DefaultPrepareProposalBudget.String(),
			SimulateTimeout:         app.DefaultSimulateTimeout.String(),
			PrepareProposalMaxSkips: app.DefaultPrepareProposalMaxSkips,
		},
		Wasm: WasmNodeConfig{
			QueryGasLimit:      wasmtypes.DefaultNodeConfig().SmartQueryGasLimit,
			MemoryCacheSize:    app.MinWasmMemoryCacheMiB,
			SimulationGasLimit: DefaultWasmSimulationGasLimit,
		},
	}

	// Combine the standard SDK template with the EVM + SVM-RPC config templates
	customAppTemplate := serverconfig.DefaultConfigTemplate +
		cosmosevmserverconfig.DefaultEVMConfigTemplate +
		DefaultSVMRPCTemplate +
		DefaultQoreChainNodeTemplate +
		DefaultWasmTemplate

	return customAppTemplate, qoreConfig
}

// initCmdWithQoreChainDenoms wraps the standard `init` command so that the
// freshly written genesis is configured for the native uqor token: bank denom
// metadata for uqor and the EVM coin pointed at uqor/aqor. The stock InitCmd
// emits upstream default denoms, which leave x/vm InitGenesis unable to find
// denom metadata for the EVM coin, so the node cannot start.
func initCmdWithQoreChainDenoms(basicManager module.BasicManager) *cobra.Command {
	cmd := genutilcli.InitCmd(basicManager, app.DefaultNodeHome)
	stockRunE := cmd.RunE
	cmd.RunE = func(c *cobra.Command, args []string) error {
		if err := stockRunE(c, args); err != nil {
			return err
		}
		clientCtx := client.GetClientContextFromCmd(c)
		genFile := filepath.Join(clientCtx.HomeDir, "config", "genesis.json")
		return app.PatchGenesisFileDenoms(clientCtx.Codec, genFile)
	}
	return cmd
}

func initRootCmd(
	rootCmd *cobra.Command,
	txConfig client.TxConfig,
	basicManager module.BasicManager,
) {
	// Wrap newApp for SDK commands that expect servertypes.AppCreator
	sdkNewApp := func(l log.Logger, d dbm.DB, w io.Writer, o servertypes.AppOptions) servertypes.Application {
		return newApp(l, d, w, o)
	}

	rootCmd.AddCommand(
		initCmdWithQoreChainDenoms(basicManager),
		debug.Cmd(),
		pruning.Cmd(sdkNewApp, app.DefaultNodeHome),
		snapshot.Cmd(sdkNewApp),
	)

	// Use QoreChain EVM's custom server commands which include JSON-RPC support.
	// This replaces server.AddCommandsWithStartCmdOptions with an EVM-aware
	// start command that runs the JSON-RPC, WebSocket, and EVM indexer servers.
	//
	// The customizer wires the sidecar orchestrator into the start command's
	// PreRunE — no-op in public builds, real orchestrator + Docker client in
	// extended builds.
	cosmosevmserver.AddCommands(
		rootCmd,
		cosmosevmserver.NewDefaultStartOptions(newApp, app.DefaultNodeHome),
		appExport,
		WireSidecarHooks,
	)
	// A community build refuses to start on a public network unless told to.
	wireBuildFlavorGuard(rootCmd)
	wireRPCEVMChainIDPin(rootCmd)

	rootCmd.AddCommand(
		server.StatusCommand(),
		genesisCommand(txConfig, basicManager),
		queryCommand(basicManager),
		txCommand(basicManager),
		keys.Commands(),
		qoreBuildInfoCmd(),
		checkLibsCmd(),
	)

	// Security: the standard `version` command added by cosmosevmserver.AddCommands
	// is neutered (prints nothing, hidden from help) so the build cannot be
	// fingerprinted from the CLI. The real version is only via `aratavers`.
	hideVersionCommand(rootCmd)
}

func genesisCommand(txConfig client.TxConfig, basicManager module.BasicManager, cmds ...*cobra.Command) *cobra.Command {
	cmd := genutilcli.Commands(txConfig, basicManager, app.DefaultNodeHome)
	for _, subCmd := range cmds {
		cmd.AddCommand(subCmd)
	}
	return cmd
}

func queryCommand(basicManager module.BasicManager) *cobra.Command {
	cmd := &cobra.Command{
		Use:                        "query",
		Aliases:                    []string{"q"},
		Short:                      "Querying subcommands",
		DisableFlagParsing:         false,
		SuggestionsMinimumDistance: 2,
		RunE:                       client.ValidateCmd,
	}

	cmd.AddCommand(
		rpc.WaitTxCmd(),
		server.QueryBlockCmd(),
		authcmd.QueryTxsByEventsCmd(),
		server.QueryBlocksCmd(),
		authcmd.QueryTxCmd(),
		server.QueryBlockResultsCmd(),
	)

	// Wire the per-module query commands (GetQueryCmd). The custom QoreChain
	// modules are registered manually rather than via depinject, so autocli's
	// EnhanceRootCommand does not see them; AddQueryCommands picks up every
	// module in the basic manager that implements GetQueryCmd.
	basicManager.AddQueryCommands(cmd)

	return cmd
}

func txCommand(basicManager module.BasicManager) *cobra.Command {
	cmd := &cobra.Command{
		Use:                        "tx",
		Short:                      "Transactions subcommands",
		DisableFlagParsing:         false,
		SuggestionsMinimumDistance: 2,
		RunE:                       client.ValidateCmd,
	}

	cmd.AddCommand(
		authcmd.GetSignCommand(),
		authcmd.GetSignBatchCommand(),
		authcmd.GetMultiSignCommand(),
		authcmd.GetMultiSignBatchCmd(),
		authcmd.GetValidateSignaturesCommand(),
		authcmd.GetBroadcastCommand(),
		authcmd.GetEncodeCommand(),
		authcmd.GetDecodeCommand(),
		authcmd.GetSimulateCmd(),
	)

	// Wire the per-module tx commands (GetTxCmd) for the manually-registered
	// custom modules, which autocli does not see.
	basicManager.AddTxCommands(cmd)

	return cmd
}

func newApp(
	logger log.Logger,
	db dbm.DB,
	traceStore io.Writer,
	appOpts servertypes.AppOptions,
) cosmosevmserver.Application {
	baseappOptions := server.DefaultBaseappOptions(appOpts)
	qoreApp := app.NewQoreChainApp(
		logger, db, traceStore, true,
		appOpts,
		baseappOptions...,
	)
	// Start the Solana-compatible JSON-RPC only when actually running a node
	// (`start`), not for pruning/snapshot which also build the app. No-op in the
	// community build (the SVM RPC server lives in the full-build overlay).
	if isStartCommand() {
		qoreApp.LogStartupIdentity(logger)
		startSVMRPCIfEnabled(logger, qoreApp, appOpts)
	}
	return qoreApp
}

// isStartCommand reports whether the process was invoked as `qorechaind start`,
// so node-lifetime servers are not launched by app-building subcommands like
// pruning or snapshot.
func isStartCommand() bool {
	for _, a := range os.Args[1:] {
		if a == "start" {
			return true
		}
		// stop at the first non-flag token (the subcommand)
		if len(a) > 0 && a[0] != '-' {
			return false
		}
	}
	return false
}

func appExport(
	logger log.Logger,
	db dbm.DB,
	traceStore io.Writer,
	height int64,
	forZeroHeight bool,
	jailAllowedAddrs []string,
	appOpts servertypes.AppOptions,
	modulesToExport []string,
) (servertypes.ExportedApp, error) {
	viperAppOpts, ok := appOpts.(*viper.Viper)
	if !ok {
		return servertypes.ExportedApp{}, errors.New("appOpts is not viper.Viper")
	}

	viperAppOpts.Set(server.FlagInvCheckPeriod, 1)
	appOpts = viperAppOpts

	var qoreApp *app.QoreChainApp
	if height != -1 {
		qoreApp = app.NewQoreChainApp(logger, db, traceStore, false, appOpts)

		if err := qoreApp.LoadHeight(height); err != nil {
			return servertypes.ExportedApp{}, err
		}
	} else {
		qoreApp = app.NewQoreChainApp(logger, db, traceStore, true, appOpts)
	}

	return qoreApp.ExportAppStateAndValidators(forZeroHeight, jailAllowedAddrs, modulesToExport)
}

// NewTestnetCmd creates a root testnet command.
func NewTestnetCmd(mbm module.BasicManager, genBalIterator banktypes.GenesisBalancesIterator) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "testnet",
		Short: "subcommands for starting or configuring local testnets",
	}
	return cmd
}
