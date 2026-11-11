package main

import (
	"context"

	"github.com/spf13/cobra"
)

// newDataplaneCmd runs the site gateway and the TURN server in one process.
// Production uses this role (design: one dataplane process, not three worker
// containers); `site` and `turn` remain for isolated development and tests.
func newDataplaneCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "dataplane",
		Short: "Run the site gateway and TURN server in one process",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return serveDataplane(cmd.Context(), defaultSiteOptions(), defaultTurnOptions())
		},
	}
}

// serveDataplane starts both roles and stops the surviving one when either
// exits. Each role installs its own signal context, so SIGINT/SIGTERM cancels
// both and the shutdown stays graceful.
func serveDataplane(parent context.Context, siteOpts siteOptions, turnOpts turnOptions) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()

	errs := make(chan error, 2)
	go func() { errs <- serveSite(ctx, siteOpts) }()
	go func() { errs <- serveTurn(ctx, turnOpts) }()

	first := <-errs
	cancel()
	second := <-errs
	if first != nil {
		return first
	}
	return second
}
