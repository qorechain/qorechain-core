package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestNoICAHostCarriesBridgeMessages: QCB (v3.2.9) requires every bridge
// message to be its signer's own PQC-signed transaction. An interchain-accounts
// host executes messages from IBC packets without the ante handler, so the
// bridge handlers refuse them anyway (the signer is never a verified outer
// signer), but a host must also exclude them from its allowlist so they are
// not even attempted. Today no interchain-accounts module is wired at all;
// this test fails the day one is, so whoever adds it sees the rule.
func TestNoICAHostCarriesBridgeMessages(t *testing.T) {
	roots := []string{"."}
	for _, r := range filepath.SplitList(os.Getenv("QORE_HANDLER_ROOTS")) {
		if r != "" {
			roots = append(roots, filepath.Join(r, "app"))
		}
	}
	for _, root := range roots {
		_ = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			bz, err := os.ReadFile(path)
			if err != nil {
				return nil
			}
			if strings.Contains(string(bz), "27-interchain-accounts") {
				t.Errorf("%s wires interchain accounts: its host allowlist must exclude /qorechain.bridge.v1.* "+
					"(QCB needs the signer's own PQC-signed transaction); update this test with that check", path)
			}
			return nil
		})
	}
}
