//go:build !full

package app

// FullBuild reports whether this is the network build: every module with its
// implementation, and the patched dependencies. This is the community build,
// where some modules are interfaces only. The network build supplies its own
// value.
const FullBuild = false
