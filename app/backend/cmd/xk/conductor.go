package main

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
)

func newConductorCmd() *cobra.Command {
	var jsonOutput bool
	cmd := &cobra.Command{
		Use:   "conductor [--json]",
		Short: "Start or locate the Host Operator agent (deprecated alias for `xk operator`)",
		Long: `Deprecated alias for 'xk operator'.

Conductor is unified into the singleton Host Operator in the _rk-operator
session on the rk-daemon tmux server.`,
		Hidden:     true,
		Deprecated: "use `xk operator` instead (Conductor is unified into the Host Operator on rk-daemon)",
		Args:       cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runOperatorWithExitCode(cmd, operatorOpts{asJSON: jsonOutput})
		},
	}
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "Print one machine-readable receipt on stdout")
	cmd.SetOut(conductorAliasOutput{
		cmd:     cmd,
		warning: fmt.Sprintf("Command %q is deprecated, %s\n", cmd.Name(), cmd.Deprecated),
	})
	return cmd
}

// Cobra writes deprecation warnings to cmd.OutOrStdout(). Route the warning
// to stderr so stdout remains a single clean JSON document under --json.
type conductorAliasOutput struct {
	cmd     *cobra.Command
	warning string
}

func (w conductorAliasOutput) Write(p []byte) (int, error) {
	if string(p) == w.warning {
		return w.cmd.ErrOrStderr().Write(p)
	}
	if parent := w.cmd.Parent(); parent != nil {
		return parent.OutOrStdout().Write(p)
	}
	return os.Stdout.Write(p)
}
