package main

import (
	"context"
	"fmt"
	"time"

	"hexokit/internal/gridstore"
	"hexokit/internal/snapshot"
	"hexokit/internal/validate"

	"github.com/spf13/cobra"
)

const gridImportTimeout = 10 * time.Second

var (
	gridImportCaptureFn = snapshot.CaptureServer
	gridImportStoreFn   = gridstore.OpenDefaultStore
)

func newGridCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "grid",
		Short: "Grid plain-file workspace store utilities",
		Long:  "Utilities for managing HexoKit's plain-file Grid workspace/tab/layout store.",
	}
	cmd.AddCommand(newGridImportTmuxCmd())
	return cmd
}

func newGridImportTmuxCmd() *cobra.Command {
	var slug string
	var name string
	var asJSON bool

	cmd := &cobra.Command{
		Use:   "import-tmux <server> [--slug <slug>] [--name <name>] [--json]",
		Short: "Perform a read-only import of a tmux server into a Grid workspace",
		Long: "Read a tmux server's sessions, windows, panes, and @rk_* options and " +
			"create a new Grid workspace document under $XDG_STATE_HOME/hexokit/grid/.\n\n" +
			"The source tmux server and snapshot store are never modified.",
		Args: usageArgs(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runGridImportTmux(cmd, args[0], slug, name, asJSON)
		},
	}
	cmd.Flags().StringVar(&slug, "slug", "", "Workspace slug override (default: normalized server name)")
	cmd.Flags().StringVar(&name, "name", "", "Workspace display name override (default: server name)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Emit imported workspace metadata as JSON")
	return cmd
}

func runGridImportTmux(cmd *cobra.Command, server, slug, name string, asJSON bool) error {
	if msg := validate.ValidateServerName(server); msg != "" {
		return usageError(fmt.Errorf("%s", msg))
	}
	parent := cmd.Context()
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, gridImportTimeout)
	defer cancel()

	snap, err := gridImportCaptureFn(ctx, server)
	if err != nil {
		return fmt.Errorf("capture tmux server %q: %w", server, err)
	}
	store, err := gridImportStoreFn()
	if err != nil {
		return err
	}
	doc, err := gridstore.ImportTmuxSnapshot(store, snap, gridstore.ImportTmuxOptions{
		Slug: slug,
		Name: name,
	})
	if err != nil {
		return err
	}

	sink := newSink(cmd)
	if asJSON {
		return sink.Envelope(map[string]any{
			"workspace_id": doc.ID,
			"slug":         doc.Slug,
			"name":         doc.Name,
			"tabs":         len(doc.TabOrder),
			"surfaces":     len(doc.Surfaces),
		}, nil)
	}
	sink.Dataf("imported %s -> workspace %s (%s, %d tabs, %d surfaces)\n",
		server, doc.ID, doc.Slug, len(doc.TabOrder), len(doc.Surfaces))
	return nil
}
