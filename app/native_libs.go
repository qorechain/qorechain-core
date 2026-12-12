package app

// NativeLibCheck is one native library's offline check: what
// `qorechaind check-libs` prints for libqorepqc and libqoresvm.
type NativeLibCheck struct {
	Name     string // libqorepqc / libqoresvm
	Path     string // the file the dynamic loader mapped
	Version  string
	Loaded   string // source fingerprint the loaded library reports
	Expected string // the fingerprint this binary was built for
	Commit   string // build commit the library reports
	Err      error  // nil when the node would start with this library
}

// NativeLibraryChecks runs the same library checks the node runs at start
// (source fingerprint, runtime flags, the PQC known-answer self-test) without
// building the app or opening any data. The network build adds libqoresvm.
var NativeLibraryChecks func() []NativeLibCheck
