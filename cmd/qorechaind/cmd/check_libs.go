package cmd

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/qorechain/qorechain-core/app"
)

// checkLibsCmd verifies the native libraries this binary loads without
// starting the node: a node refuses to
// start with libqorepqc / libqoresvm built from another source, and before
// this the mistake (a staged binary next to an old lib/) showed only at the
// upgrade height. validator-ops run it on the staged binary, as the node's
// user and with the node's environment, before the swap:
//
//	LD_LIBRARY_PATH=<staged>/lib <staged>/qorechaind check-libs
//
// Exit status 0 only when every library passes. A library the loader cannot
// find stops the process before this runs (also a failure). Hidden like
// aratavers: it names the build's libraries.
func checkLibsCmd() *cobra.Command {
	return &cobra.Command{
		Use:    "check-libs",
		Short:  "Verify the native libraries this binary loads (fingerprint, flags, self-test) without starting the node",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			out := cmd.OutOrStdout()
			if app.NativeLibraryChecks == nil {
				fmt.Fprintln(out, "check-libs: community build, no native library to check")
				return nil
			}
			failed := 0
			for _, c := range app.NativeLibraryChecks() {
				status := "OK"
				if c.Err != nil {
					status = "FAIL"
					failed++
				}
				fmt.Fprintf(out, "%s %s\n  path:     %s\n  version:  %s\n  source:   %s\n  expected: %s\n  commit:   %s\n",
					status, c.Name, c.Path, c.Version, c.Loaded, c.Expected, c.Commit)
				if c.Err != nil {
					fmt.Fprintf(out, "  error:    %v\n", c.Err)
				}
			}
			if failed > 0 {
				cmd.SilenceUsage = true
				return fmt.Errorf("check-libs: %d native librar%s would stop this node at start", failed, map[bool]string{true: "y", false: "ies"}[failed == 1])
			}
			fmt.Fprintln(out, "NATIVE_LIBS_OK")
			return nil
		},
	}
}
