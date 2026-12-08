package main

import (
	"log"
	"os"

	"github.com/uubk/unifi-gnmi/internal/yanggen"
	"github.com/uubk/unifi-gnmi/state"
)

func main() {
	for _, m := range state.Modules() {
		if err := yanggen.Write(os.Args[1], m); err != nil {
			log.Fatal(err)
		}
	}
}
