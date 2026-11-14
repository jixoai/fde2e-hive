// Command hive is the FDE2E Hive command-line client.
//
// This binary is intentionally independent of the server module: it only
// speaks the public HTTP contract (server/api/openapi.json) and never links
// server internals. The command projection table is generated from that
// contract's x-hive-* extensions (`hive gen`). See cli/README.md.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/jixoai/fde2e-hive/cli/internal/cmd"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	app := cmd.NewApp()
	app.Ctx = ctx
	os.Exit(app.Run(os.Args[1:]))
}
