// Command unifispecs extracts and compares Network field definitions.
package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/uubk/unifi-gnmi/specs"
)

func run(args []string) error {
	if len(args) == 3 {
		switch args[0] {
		case "extract":
			return specs.Extract(args[1], args[2])
		case "diff":
			return diff(os.Stdout, args[1], args[2])
		}
	}
	return errors.New("usage: unifispecs extract PACKAGE.deb FIELDS_DIR | diff OLD_DIR NEW_DIR")
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
