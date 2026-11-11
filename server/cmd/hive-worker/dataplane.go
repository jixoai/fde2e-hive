package main

import (
	"context"

	"github.com/spf13/cobra"
)

// newDataplaneCmd runs the site gateway, the TURN server and the frps plugin
// in one process. Production uses this role (design: one dataplane process,
// not three worker containers); the single-role commands remain for isolated
// development and tests.
func newDataplaneCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "dataplane",
		Short: "Run the site gateway, TURN server and frps plugin in one process",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return serveDataplane(cmd.Context(),
				defaultSiteOptions(), defaultTurnOptions(), defaultTunnelOptions())
		},
	}
}

// serveDataplane starts all three roles and stops the survivors when one
// exits. Each role installs its own signal context, so SIGINT/SIGTERM cancels
// all of them and the shutdown stays graceful.
func serveDataplane(parent context.Context, siteOpts siteOptions, turnOpts turnOptions, tunnelOpts tunnelOptions) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()

	roles := []func(context.Context) error{
		func(ctx context.Context) error { return serveSite(ctx, siteOpts) },
		func(ctx context.Context) error { return serveTurn(ctx, turnOpts) },
		func(ctx context.Context) error { return serveTunnel(ctx, tunnelOpts) },
	}
	errs := make(chan error, len(roles))
	for _, role := range roles {
		go func(role func(context.Context) error) { errs <- role(ctx) }(role)
	}

	first := <-errs
	cancel()
	for range roles[1:] {
		if err := <-errs; first == nil && err != nil {
			first = err
		}
	}
	return first
}
