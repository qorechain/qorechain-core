package ffi

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// nativeSourceDigest is the fingerprint rule of pqc/build.rs and
// scripts/native-fingerprint.py, in Go.
func nativeSourceDigest(t *testing.T, root string) string {
	t.Helper()
	files := []string{"Cargo.toml", "Cargo.lock", "build.rs"}
	var collect func(rel string)
	collect = func(rel string) {
		entries, err := os.ReadDir(filepath.Join(root, rel))
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), ".") {
				continue
			}
			p := rel + "/" + e.Name()
			switch {
			case e.Type()&os.ModeSymlink != 0:
			case e.IsDir():
				collect(p)
			case e.Type().IsRegular():
				files = append(files, p)
			}
		}
	}
	collect("src")
	sort.Strings(files)
	h := sha256.New()
	for _, rel := range files {
		data, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatal(err)
		}
		h.Write([]byte(rel))
		h.Write([]byte{0})
		h.Write([]byte(strconv.Itoa(len(data))))
		h.Write([]byte{0})
		h.Write(data)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// The loaded libqorepqc was built from the source this binary expects (the
// node's start-up check passes), and a mismatch is refused with both digests.
func TestLibrarySourceFingerprint(t *testing.T) {
	if got := SourceDigest(); len(got) != 64 {
		t.Fatalf("library fingerprint %q", got)
	}
	if err := CheckSourceFingerprint(); err != nil {
		t.Fatalf("%v (rebuild the library: make pqc-lib)", err)
	}
	if SourceCommit() == "" {
		t.Fatal("no build commit in the library")
	}
	err := compareFingerprint("libqorepqc", strings.Repeat("0", 64), "c0ffee", ExpectedSourceDigest)
	if err == nil || !strings.Contains(err.Error(), ExpectedSourceDigest) || !strings.Contains(err.Error(), "c0ffee") {
		t.Fatalf("mismatch not refused clearly: %v", err)
	}
}

// The constant compiled into the binary is the digest of the crate in this
// repository (a stale constant fails here).
func TestExpectedFingerprintMatchesSource(t *testing.T) {
	root := filepath.Join("..", "..", "..", "pqc")
	if got := nativeSourceDigest(t, root); got != ExpectedSourceDigest {
		t.Fatalf("pqc is %s, ExpectedSourceDigest is %s: run scripts/native-fingerprint.py write-go", got, ExpectedSourceDigest)
	}
}
