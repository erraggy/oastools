// Command corpus downloads the integration test corpus listed in
// internal/corpustest/sources.json, or moves its pins.
//
//	corpus download  fetch each document that is missing, replace a downloaded one
//	                 that differs from its pin, and refuse a vendored one that differs
//	corpus update    pin each document to its branch's current head and rewrite the manifest
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strings"

	"github.com/erraggy/oastools/internal/corpustest"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) != 1 {
		_, _ = fmt.Fprintln(os.Stderr, "usage: corpus download|update")
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	var err error
	switch args[0] {
	case "download":
		err = corpustest.Download(ctx, os.Stdout)
	case "update":
		err = corpustest.Update(ctx, os.Stdout)
	default:
		_, _ = fmt.Fprintln(os.Stderr, "usage: corpus download|update")
		return 2
	}
	if err != nil {
		for line := range strings.SplitSeq(err.Error(), "\n") {
			_, _ = fmt.Fprintf(os.Stderr, "error: %s\n", line)
		}
		return 1
	}
	return 0
}
