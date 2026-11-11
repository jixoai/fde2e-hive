package main

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/jixoai/fde2e-hive/server/internal/spec"
)

func newSpecCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "spec",
		Short: "OpenAPI contract emit/check (drift gate)",
		Long: "The OpenAPI document is derived from the real huma registrations.\n" +
			"Run `hive spec emit` after changing handlers and commit the diff;\n" +
			"`hive spec check` fails when the committed file is stale.",
	}
	cmd.AddCommand(newSpecEmitCmd(), newSpecCheckCmd())
	return cmd
}

func newSpecEmitCmd() *cobra.Command {
	var out string
	cmd := &cobra.Command{
		Use:   "emit",
		Short: "Regenerate the committed OpenAPI document",
		RunE: func(_ *cobra.Command, _ []string) error {
			n, err := spec.Emit(out)
			if err != nil {
				return err
			}
			fmt.Printf("spec emitted: %s (%d bytes)\n", out, n)
			return nil
		},
	}
	cmd.Flags().StringVarP(&out, "out", "o", spec.DefaultPath, "output path (relative to the server module root)")
	return cmd
}

func newSpecCheckCmd() *cobra.Command {
	var out string
	cmd := &cobra.Command{
		Use:   "check",
		Short: "Fail when the committed OpenAPI document is stale",
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := spec.Check(out); err != nil {
				return err
			}
			fmt.Printf("spec check: OK (%s)\n", out)
			return nil
		},
	}
	cmd.Flags().StringVarP(&out, "out", "o", spec.DefaultPath, "committed contract path (relative to the server module root)")
	return cmd
}
