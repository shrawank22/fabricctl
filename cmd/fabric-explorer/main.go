// Command fabric-explorer is a lightweight block explorer for any Fabric network managed by
// fabricctl (or any network, given a connection profile and a member identity).
//
//	fabricctl profile Org1 -O ./profile-org1
//	fabric-explorer -profile ./profile-org1 -user explorer -web ./explorer/web/dist
package main

import (
	"context"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/your-org/fabricctl/internal/explorer"
	"github.com/your-org/fabricctl/internal/gatewayconn"
)

func main() {
	profile := flag.String("profile", "", "fabricctl profile directory (connection-profile.json + wallet/)")
	user := flag.String("user", "orgadmin", "wallet identity (a read-only member is enough)")
	listen := flag.String("listen", ":8090", "HTTP listen address")
	web := flag.String("web", "", "directory of the built web UI (optional)")
	channels := flag.String("channels", "", "comma-separated channels (default: all in the profile)")
	flag.Parse()
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if *profile == "" {
		log.Error("-profile is required")
		os.Exit(2)
	}
	conn, err := gatewayconn.Open(*profile, *user)
	if err != nil {
		log.Error("connect", "error", err)
		os.Exit(1)
	}
	defer conn.Close()
	chs := conn.Channels
	if *channels != "" {
		chs = strings.Split(*channels, ",")
	}
	svc := &explorer.Service{GW: conn.Gateway, Channels: chs}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	srv := &http.Server{Addr: *listen, Handler: explorer.Handler(svc, *web, log), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(c)
	}()
	log.Info("fabric-explorer serving", "listen", *listen, "msp", conn.MSPID, "channels", chs)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Error("serve", "error", err)
		os.Exit(1)
	}
}
