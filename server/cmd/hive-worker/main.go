// Command hive-worker is the data-plane binary for the Hive Go rewrite.
//
//	hive-worker dataplane                   run site + TURN + frps plugin in one process (production)
//	hive-worker site --config ./site.json   start the tenant site reverse proxy
//	hive-worker turn --config ./turn.json   start the embedded TURN server
//	hive-worker tunnel --config ./tunnel.json start the frps server plugin (Login/NewProxy)
//
// Configuration comes from (lowest to highest precedence): built-in defaults,
// environment variables, an optional JSON file passed with --config, and
// explicitly set flags. The command only performs process assembly; all domain
// logic lives in internal/edge/site and internal/edge/webrtc.
package main

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
)

const serviceName = "hive-worker"

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	root := newRootCmd()
	root.SetArgs(args)
	if err := root.Execute(); err != nil {
		fmt.Fprintf(os.Stderr, "hive-worker: %v\n", err)
		return 1
	}
	return 0
}

func newRootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:           "hive-worker",
		Short:         "FDE2E Hive data plane (site reverse proxy + TURN + frps plugin)",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.AddCommand(newDataplaneCmd(), newSiteCmd(), newTurnCmd(), newTunnelCmd())
	return root
}
