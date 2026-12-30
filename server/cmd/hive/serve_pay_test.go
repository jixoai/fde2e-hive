package main

import (
	"testing"
)

func TestServeHasPaySubcommand(t *testing.T) {
	root := newRootCmd()
	serve, _, err := root.Find([]string{"serve"})
	if err != nil || serve == nil || serve.Name() != "serve" {
		t.Fatalf("serve command not found: %v", err)
	}
	payCmd, _, err := root.Find([]string{"serve", "pay"})
	if err != nil || payCmd == nil || payCmd.Name() != "pay" {
		t.Fatalf("serve pay command not found: %v", err)
	}
	if payCmd.Short == "" {
		t.Fatal("serve pay has no short description")
	}
	if newServePayCmd().Use != "pay" {
		t.Fatalf("newServePayCmd().Use = %q", newServePayCmd().Use)
	}
}
