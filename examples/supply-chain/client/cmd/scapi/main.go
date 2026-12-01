// Command scapi serves the supply chain chaincode as a REST API for one org identity.
//
//	fabricctl profile Manufacturer -O ./profile-manufacturer
//	scapi -profile ./profile-manufacturer -user plant-operator -listen :8081
package main

import (
	"context"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	client "supplychain/client"
)

func main() {
	profile := flag.String("profile", "", "fabricctl profile directory (connection-profile.json + wallet/)")
	user := flag.String("user", "", "wallet identity to act as")
	listen := flag.String("listen", ":8080", "HTTP listen address")
	channel := flag.String("channel", "supplychain", "channel name")
	chaincode := flag.String("chaincode", "supplychain", "chaincode name")
	public := flag.Bool("public", false, "serve the unauthenticated read-only /public trace endpoints")
	publicURL := flag.String("public-url", "http://localhost:8080", "base URL encoded into QR codes")
	flag.Parse()
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if *profile == "" || *user == "" {
		log.Error("-profile and -user are required")
		os.Exit(2)
	}
	gw, conn, msp, err := client.Connect(*profile, *user)
	if err != nil {
		log.Error("connect", "error", err)
		os.Exit(1)
	}
	defer func() { _ = conn.Close(); _ = gw.Close() }()
	network := gw.GetNetwork(*channel)
	api := &client.API{Contract: network.GetContract(*chaincode), Network: network, MSPID: msp, Public: *public, PublicURL: *publicURL, Log: log}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go api.ListenEvents(ctx, *chaincode)

	srv := &http.Server{Addr: *listen, Handler: api.Routes(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		shut, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shut)
	}()
	log.Info("serving", "msp", msp, "user", *user, "listen", *listen, "public", *public)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Error("serve", "error", err)
		os.Exit(1)
	}
}
