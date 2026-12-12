package cli

import "testing"

func TestSVMWindowQueryArgumentKind(t *testing.T) {
	if !isBech32Account("qor1zyg3zyg3zyg3zyg3zyg3zyg3zyg3zyg34kqp8d") {
		t.Fatal("bech32 address taken for a key")
	}
	for _, k := range []string{"9C6hybhQ6Aycep9jaUnP6uL9ZYvDjUp1aSkFWPUFJtpj", "11111111111111111111111111111111"} {
		if isBech32Account(k) {
			t.Fatalf("base58 key %s taken for an address", k)
		}
	}
	if GetCmdQuerySVMWindow().Use == "" {
		t.Fatal("command")
	}
}
