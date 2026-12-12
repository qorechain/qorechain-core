# Running a QoreChain Testnet Node

## Docker Compose (Recommended)

```bash
git clone https://github.com/qorechain/qorechain-core.git
cd qorechain-core
docker compose up -d
```

Services started:
- **qorechain-node**: Port 26657 (RPC), 1317 (REST), 9090 (gRPC)
- **ai-sidecar**: Port 50051 (gRPC)
- **indexer**: Connects to node WebSocket
- **postgres**: Port 5432
- **prometheus**: Port 9091
- **grafana**: Port 3001

## Manual Setup

### Prerequisites
- The release binary of the testnet, with its libraries, as listed in
  `https://download.qore.host/testnet/latest.json`. A binary built from this
  repository alone runs a local chain only: it refuses to start on a public
  network.
- To build from source for a local chain: Go 1.26+, a C compiler (CGO), Rust
  1.93+ and Python 3

### Build (local chain)
```bash
make build
```

### Initialize
```bash
./qorechaind init my-node --chain-id qorechain-diana
```

### Configure
Edit `~/.qorechaind/config/config.toml`:
- Set `persistent_peers` to connect to existing testnet nodes
- Adjust `mempool.size` and `consensus.timeout_commit` as needed

### Start
```bash
./qorechaind start
```

## Joining an existing network: state sync or snapshot only

From v3.2.9 a new node joins `qorechain-diana` or `qorechain-vladi` by **state
sync** or from a **trusted snapshot** of a node on the current release. It
cannot start from the network's original `genesis.json` and replay every block
from height 1 with a v3.2.9 binary:

- since v3.2.9 a chain that starts on this binary applies the v3.2.3
  least-privilege posture at InitChain (the amm, xqore and rdk
  module accounts with reduced permissions, the IBC client allow list pinned
  to `07-tendermint`). The live networks reached that posture later, through
  the v3.2.3 upgrade, so their first blocks were produced on a different
  genesis state;
- the module-account permission table carries the reduced grants too, so an
  account created lazily below the v3.2.3 height would differ from history.

The replay range of a v3.2.9 binary therefore starts well above v3.2.3. Every
release's upgrade handler is still registered, so a node that already holds
the chain's state (from state sync, a snapshot, or its own history) follows
every later upgrade as usual.

Before starting the node:

1. `qorechaind init <moniker> --chain-id <chain-id>` and put the network's
   `genesis.json` in place (state sync still needs it for the chain id and
   the initial validator set).
2. In `config.toml`, `[statesync]`: `enable = true`, `rpc_servers` (two
   trusted RPC endpoints), `trust_height` and `trust_hash` from a recent block
   of a node you trust, and `temp_dir` on the data volume. Or restore a
   trusted snapshot of `data/` instead.
3. Start the node and wait until it reports `catching_up: false`.

Keep a long-retention or archive node per network if you need to answer
queries for old heights.

## Monitoring

- **Prometheus**: Metrics at `:26660/metrics`
- **Grafana**: Dashboards at `:3001` (admin/admin)
- **REST API**: `:1317/node_info`
