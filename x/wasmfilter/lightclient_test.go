package wasmfilter

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	wasmtestdata "github.com/CosmWasm/wasmd/x/wasm/keeper/testdata"
)

// ibc-wasm-light-client-code-checked: 08-wasm light client code is held to
// the x/wasm upload checks, under the light client VM's own size limit.
func TestCheckLightClientCode(t *testing.T) {
	const lcMax = 3 * 1024 * 1024
	hackatom := wasmtestdata.HackatomContractWasm()
	floats := mkModule([][]byte{t0}, body(0x43, 0, 0, 0, 0, 0x1A, 0x0B)) // f32.const 0; drop
	custom := append(nopsModule(1), section(0, append(ccName("x"), bytes.Repeat([]byte{0}, MaxUploadCustomBytes+1)...))...)
	many := make([][]byte, MaxUploadFunctions+1)
	for i := range many {
		many[i] = body(0x0B)
	}
	cases := []struct {
		name string
		code []byte
		max  uint64
		want string // "" = accepted
	}{
		{"hackatom", hackatom, lcMax, ""},
		{"hackatom gzip", gz(t, hackatom), lcMax, ""},
		{"small module", nopsModule(10), lcMax, ""},
		{"not wasm", []byte("not a module"), lcMax, "code filter"},
		{"float operator", floats, lcMax, ErrFloatOpcode.Error()},
		{"module shape", shapeModule(shapeSpec{globals: MaxModuleGlobals + 1}), lcMax, ErrModuleShape.Error()},
		{"custom sections", custom, lcMax, ErrCustomSections.Error()},
		{"functions", mkModule([][]byte{t0}, many...), lcMax, ErrTooManyFunctions.Error()},
		{"over the size limit", nopsModule(1000), 900, ErrUploadSize.Error()},
		{"within a size limit over wasmd's", nopsModule(1000), 2000, ""},
		{"gzip lying about its size", withSizeField(gz(t, nopsModule(10))[:len(gz(t, nopsModule(10)))-4], 5), lcMax, ErrUploadSize.Error()},
		{"gzip with a byte after the member", append(gz(t, nopsModule(10)), 0), lcMax, ErrUploadSize.Error()},
	}
	for _, c := range cases {
		err := CheckLightClientCode(c.code, c.max)
		if c.want == "" {
			if err != nil {
				t.Errorf("%s: refused: %v", c.name, err)
			}
			continue
		}
		if err == nil || !errors.Is(err, ErrCodeRefused) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want a refusal naming %q", c.name, err, c.want)
		}
	}
}
