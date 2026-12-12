package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	sdkmath "cosmossdk.io/math"

	"github.com/cosmos/cosmos-sdk/client"
	"github.com/cosmos/cosmos-sdk/client/flags"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/module"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	govtypes "github.com/cosmos/cosmos-sdk/x/gov/types"
	govv1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1"

	ratelimit "github.com/cosmos/ibc-apps/modules/rate-limiting/v10"
	ratelimittypes "github.com/cosmos/ibc-apps/modules/rate-limiting/v10/types"
)

const addRateLimitURL = "/ratelimit.v1.MsgAddRateLimit"

// rootClientContext is rootClientRegistry's context, whole.
func rootClientContext(t *testing.T) client.Context {
	t.Helper()
	root := NewRootCmd()
	root.PersistentFlags().String(flags.FlagHome, t.TempDir(), "node home")
	var out client.Context
	root.AddCommand(&cobra.Command{Use: "probe-context", RunE: func(cmd *cobra.Command, _ []string) error {
		out = client.GetClientContextFromCmd(cmd)
		return nil
	}})
	root.SetArgs([]string{"probe-context"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	return out
}

func govAddress() string { return authtypes.NewModuleAddress(govtypes.ModuleName).String() }

func addRateLimit() *ratelimittypes.MsgAddRateLimit {
	return &ratelimittypes.MsgAddRateLimit{
		Authority: govAddress(), Denom: "uqor", ChannelOrClientId: "channel-0",
		MaxPercentSend: sdkmath.NewInt(10), MaxPercentRecv: sdkmath.NewInt(10), DurationHours: 24,
	}
}

// Every message the application accepts resolves in the client registry, the
// one the CLI encodes with and the node's REST gateway renders with. The
// ICS-20 rate limiter's messages (/ratelimit.v1.Msg*) were missing: a
// governance proposal carrying one broke every gov proposal query over REST,
// and the CLI could not build a transaction with one.
func TestClientRegistryResolvesEveryAppMsg(t *testing.T) {
	appReg := sharedTestApp(t).InterfaceRegistry()
	cliReg := rootClientRegistry(t)
	for _, reg := range []codectypes.InterfaceRegistry{appReg, cliReg} {
		if _, err := reg.Resolve(addRateLimitURL); err != nil {
			t.Fatalf("%s: %v", addRateLimitURL, err)
		}
	}
	var missing []string
	for _, url := range appReg.ListImplementations(sdk.MsgInterfaceProtoName) {
		if _, err := cliReg.Resolve(url); err != nil {
			missing = append(missing, url)
		}
	}
	if len(missing) > 0 {
		t.Fatalf("the client registry cannot resolve %d messages the app accepts: %s", len(missing), strings.Join(missing, ", "))
	}
}

// The registry-only basics bring no genesis section and no command: `init`
// and the genesis commands write the file they wrote before.
func TestRegistryOnlyBasicHasNoGenesis(t *testing.T) {
	b := module.AppModuleBasic(registryOnlyBasic{ratelimit.AppModuleBasic{}})
	if _, ok := b.(module.HasGenesisBasics); ok {
		t.Fatal("a registry-only basic has a genesis")
	}
	if _, ok := b.(interface{ GetTxCmd() *cobra.Command }); ok {
		t.Fatal("a registry-only basic has tx commands")
	}
}

// A proposal carrying MsgAddRateLimit renders over the JSON codec the REST
// gateway uses (/cosmos/gov/v1/proposals/{id} and the proposal lists).
func TestGovProposalWithRateLimitRendersOverREST(t *testing.T) {
	clientCtx := rootClientContext(t)
	anyMsg, err := codectypes.NewAnyWithValue(addRateLimit())
	if err != nil {
		t.Fatal(err)
	}
	resp := &govv1.QueryProposalResponse{Proposal: &govv1.Proposal{
		Id: 42, Messages: []*codectypes.Any{anyMsg, anyMsg, anyMsg},
		Status: govv1.StatusVotingPeriod, Title: "rate limits", Summary: "three limits",
	}}
	bz, err := clientCtx.Codec.MarshalJSON(resp)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if !bytes.Contains(bz, []byte(addRateLimitURL)) || !bytes.Contains(bz, []byte(`"channel_or_client_id":"channel-0"`)) {
		t.Fatalf("rendered %s", bz)
	}
	// And back: the gateway's JSON decodes into the same proposal.
	var back govv1.QueryProposalResponse
	if err := clientCtx.Codec.UnmarshalJSON(bz, &back); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(back.Proposal.Messages) != 3 || back.Proposal.Messages[0].TypeUrl != addRateLimitURL {
		t.Fatalf("decoded %+v", back.Proposal.Messages)
	}
}

// `tx gov submit-proposal` with a MsgAddRateLimit message encodes with
// --generate-only.
func TestSubmitProposalWithRateLimitGenerateOnly(t *testing.T) {
	clientCtx := rootClientContext(t)
	msgJSON, err := clientCtx.Codec.MarshalInterfaceJSON(addRateLimit())
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	prop := filepath.Join(dir, "proposal.json")
	body := `{"messages":[` + string(msgJSON) + `],"deposit":"10000000uqor","title":"rate limit","summary":"add a rate limit"}`
	if err := os.WriteFile(prop, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	from := sdk.AccAddress(bytes.Repeat([]byte{7}, 20)).String()
	root := NewRootCmd()
	root.PersistentFlags().String(flags.FlagHome, dir, "node home")
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"tx", "gov", "submit-proposal", prop, "--generate-only", "--from", from,
		"--offline", "--account-number", "1", "--sequence", "0",
		"--keyring-backend", "test"})
	// The generated transaction is printed to the process's stdout.
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout := os.Stdout
	os.Stdout = w
	runErr := root.Execute()
	os.Stdout = stdout
	w.Close()
	if _, err := out.ReadFrom(r); err != nil {
		t.Fatal(err)
	}
	if runErr != nil {
		t.Fatalf("submit-proposal --generate-only: %v\n%s", runErr, out.String())
	}
	if !strings.Contains(out.String(), addRateLimitURL) {
		t.Fatalf("generated tx does not carry the message:\n%s", out.String())
	}
}
