package main

import (
	"context"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/uubk/gnxi-kit/v2/metrics"
	"github.com/uubk/unifi-gnmi/internal/gateway"
)

func main() {
	var c gateway.Config
	c.Access.Register(flag.CommandLine,
		"the controller's API key under "+gateway.APIKeyKey+", or the password of the user "+gateway.GatewayFile+" names under "+gateway.PasswordKey+", and the gNSI Certz profiles and rotated passwords",
		"It holds "+gateway.GatewayFile+" with the controller connection, and the gNSI authorization policy")
	flag.StringVar(&c.MetricsListen, metrics.FlagListen, "", metrics.ListenUsage)
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := gateway.Run(ctx, c, log); err != nil {
		log.Error("gateway stopped", "error", err)
		os.Exit(1)
	}
}
