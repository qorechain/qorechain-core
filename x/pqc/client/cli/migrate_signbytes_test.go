package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The migrate-key
// help text told wallets to sign one preimage while the keeper verified
// another. Both now name types.MigrationSignBytes; this keeps them on the same
// function so they cannot drift apart again.
func TestMigrateKeyHelpAndKeeperShareSignBytes(t *testing.T) {
	const fn = "types.MigrationSignBytes("
	cli, err := os.ReadFile("tx.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(cli), fn[:len(fn)-1]) {
		t.Fatalf("migrate-key help no longer names %s", fn)
	}
	bz, err := os.ReadFile(filepath.Join("..", "..", "keeper", "msg_server.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(bz), fn) {
		t.Fatalf("the keeper's migrate handler no longer calls %s", fn)
	}
}
