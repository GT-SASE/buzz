// Command buzzctl is the operator's tool for the backend: migrate, and discord
// register.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
)

const usage = "usage: buzzctl migrate up|adopt buzz|bot | buzzctl discord register <guild-id> [<guild-id>...] | buzzctl discord register --print"

func main() {
	if err := run(context.Background(), os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "buzzctl:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) > 0 {
		switch args[0] {
		case "discord":
			return discord(ctx, args[1:], os.Stdout)
		case "migrate":
			return migrateCommand(ctx, args[1:], os.Stdout)
		}
	}
	return errors.New(usage)
}
