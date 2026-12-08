package main

import (
	"log"
	"os"

	"github.com/uubk/unifi-gnmi/internal/yanggen"
	"github.com/uubk/unifi-gnmi/models"
)

func main() {
	if err := yanggen.Write(os.Args[1], models.All()...); err != nil {
		log.Fatal(err)
	}
}
