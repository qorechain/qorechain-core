#!/bin/bash
set -euo pipefail

# Join an existing QoreChain network as a full node.
#
# For exchanges and integrators who only need to follow QoreChain: sync the
# chain, query balances/blocks, and submit transactions. Unlike init-testnet.sh
# (which bootstraps a fresh single-node chain), this script joins the live
# network using its published genesis and peers. It never creates a new chain.
#
# No validator key, AI sidecar, bridge relayer, or external-network component is
# required — this is a plain full node.

CHAIN_ID="${CHAIN_ID:-qorechain-diana}"
MONIKER="${MONIKER:-qorechain-node}"
HOME_DIR="${HOME_DIR:-/home/qorechaind/.qorechaind}"
CONFIG_DIR="$HOME_DIR/config"
GENESIS_FILE="$CONFIG_DIR/genesis.json"

# 1. One-time initialization. On a fresh volume there is no node key yet; create
#    the home directory and config. On restarts this is skipped so existing keys
#    and state are preserved.
FIRST_RUN=false
if [ ! -f "$CONFIG_DIR/node_key.json" ]; then
    FIRST_RUN=true
    echo "Initializing node home for chain '$CHAIN_ID' (moniker: $MONIKER)..."
    qorechaind init "$MONIKER" --chain-id "$CHAIN_ID" --home "$HOME_DIR"
fi

# 2. Install the network genesis. `init` writes a throwaway local genesis, so on
#    the first run we replace it with the real network genesis. Joining requires
#    the network's own genesis — we never start from the local one.
if [ "$FIRST_RUN" = "true" ]; then
    if [ -n "${GENESIS_URL:-}" ]; then
        echo "Downloading network genesis from $GENESIS_URL"
        curl -fsSL "$GENESIS_URL" -o "$GENESIS_FILE"
    elif [ -f "/genesis/genesis.json" ]; then
        echo "Using mounted network genesis at /genesis/genesis.json"
        cp /genesis/genesis.json "$GENESIS_FILE"
    else
        echo "ERROR: no network genesis available."
        echo "Set GENESIS_URL=<url>, or mount the network genesis at /genesis/genesis.json."
        exit 1
    fi
    qorechaind genesis validate --home "$HOME_DIR" || {
        echo "ERROR: the provided genesis failed validation."; exit 1;
    }
fi

# 3. Peers. Applied on every start so operators can update them via env without
#    rebuilding. Format: "<node_id>@<host>:<port>,<node_id>@<host>:<port>".
if [ -n "${SEEDS:-}" ]; then
    sed -i "s|^seeds = .*|seeds = \"$SEEDS\"|" "$CONFIG_DIR/config.toml"
fi
if [ -n "${PERSISTENT_PEERS:-}" ]; then
    sed -i "s|^persistent_peers = .*|persistent_peers = \"$PERSISTENT_PEERS\"|" "$CONFIG_DIR/config.toml"
fi

if [ -z "${SEEDS:-}" ] && [ -z "${PERSISTENT_PEERS:-}" ]; then
    echo "WARNING: no SEEDS or PERSISTENT_PEERS set — the node has no one to dial."
    echo "         Set SEEDS and/or PERSISTENT_PEERS so the node can discover the network."
fi

# 3b. How the node gets the chain's state (v3.2.9). A v3.2.9 binary cannot
#     replay the live networks from their original genesis (a chain started on
#     it applies the v3.2.3 least-privilege steps at InitChain),
#     so a node with no state joins by state sync or from a restored snapshot:
#       STATESYNC_RPC="https://rpc1:443,https://rpc2:443"  two different trusted RPC servers (required)
#       TRUST_HEIGHT=<height>  TRUST_HASH=<block hash at that height>
#     or restore a trusted snapshot of data/ before the first start.
#     ALLOW_GENESIS_REPLAY=1 lets a node of a chain that was itself started on
#     this release (a local devnet) sync from its genesis.
if [ ! -d "$HOME_DIR/data/application.db" ]; then
    if [ -n "${STATESYNC_RPC:-}" ]; then
        # The light client of state sync needs two distinct RPC servers (a primary and a witness);
        # with one, the node refuses state sync at start.
        NSRV=$(printf '%s' "$STATESYNC_RPC" | tr ',' '\n' | sed 's/^ *//;s/ *$//' | grep -v '^$' | sort -u | wc -l | tr -d ' ')
        if [ "$NSRV" -lt 2 ]; then
            echo "ERROR: STATESYNC_RPC needs at least two different RPC servers, comma-separated (got $NSRV)."
            exit 1
        fi
        if [ -z "${TRUST_HEIGHT:-}" ] || [ -z "${TRUST_HASH:-}" ]; then
            echo "ERROR: state sync needs TRUST_HEIGHT and TRUST_HASH (a recent block from a node you trust)."
            exit 1
        fi
    fi
    if [ -n "${STATESYNC_RPC:-}" ] && [ -n "${TRUST_HEIGHT:-}" ] && [ -n "${TRUST_HASH:-}" ]; then
        echo "Configuring state sync from $STATESYNC_RPC (trust height $TRUST_HEIGHT)"
        mkdir -p "$HOME_DIR/data/statesync-tmp"
        awk -v rpc="$STATESYNC_RPC" -v th="$TRUST_HEIGHT" -v hash="$TRUST_HASH" \
            -v period="${TRUST_PERIOD:-168h0m0s}" -v tmp="$HOME_DIR/data/statesync-tmp" '
            /^\[/ { sec = $0 }
            sec == "[statesync]" && /^enable *=/        { print "enable = true"; next }
            sec == "[statesync]" && /^rpc_servers *=/   { print "rpc_servers = \"" rpc "\""; next }
            sec == "[statesync]" && /^trust_height *=/  { print "trust_height = " th; next }
            sec == "[statesync]" && /^trust_hash *=/    { print "trust_hash = \"" hash "\""; next }
            sec == "[statesync]" && /^trust_period *=/  { print "trust_period = \"" period "\""; next }
            sec == "[statesync]" && /^temp_dir *=/      { print "temp_dir = \"" tmp "\""; next }
            { print }' "$CONFIG_DIR/config.toml" > "$CONFIG_DIR/config.toml.new"
        mv "$CONFIG_DIR/config.toml.new" "$CONFIG_DIR/config.toml"
    elif [ "${ALLOW_GENESIS_REPLAY:-}" != "1" ]; then
        echo "ERROR: this node has no chain state, and v3.2.9 cannot replay the network from its genesis."
        echo "       Set STATESYNC_RPC, TRUST_HEIGHT and TRUST_HASH for state sync, or restore a trusted"
        echo "       snapshot of data/ first (docs/RUNNING_TESTNET.md, 'Joining an existing network')."
        exit 1
    fi
fi

# 4. Double-sign guard file. `qorechaind start` refuses to boot without
#    data/priv_validator_state.json, but `init` only writes it on a fresh home.
#    An operator who restores a published snapshot arrives with config/ already
#    populated, so step 1 is skipped and the file may be absent — the node then
#    crashloops before it ever dials a peer. Create it only when missing: on a
#    validator this file is the double-sign guard, and overwriting a real one
#    with height 0 would let the node sign a block it has already signed.
STATE_FILE="$HOME_DIR/data/priv_validator_state.json"
if [ ! -f "$STATE_FILE" ]; then
    echo "Creating missing $STATE_FILE (fresh signing state)"
    mkdir -p "$HOME_DIR/data"
    echo '{"height":"0","round":0,"step":0}' > "$STATE_FILE"
fi

# The REST API listen address has no start flag, so bind it to all interfaces in
# app.toml (default is localhost-only, unreachable from outside the container).
sed -i 's|address = "tcp://localhost:1317"|address = "tcp://0.0.0.0:1317"|' "$CONFIG_DIR/app.toml" 2>/dev/null || true

echo "Starting QoreChain full node ($CHAIN_ID)..."
exec qorechaind start \
    --home "$HOME_DIR" \
    --rpc.laddr "tcp://0.0.0.0:26657" \
    --p2p.laddr "tcp://0.0.0.0:26656" \
    --grpc.enable --grpc.address "0.0.0.0:9090" \
    --api.enable \
    --json-rpc.enable \
    --json-rpc.address "0.0.0.0:8545" \
    --json-rpc.ws-address "0.0.0.0:8546" \
    --json-rpc.allow-insecure-unlock=false \
    --minimum-gas-prices "${MIN_GAS_PRICE:-0.001uqor}"
