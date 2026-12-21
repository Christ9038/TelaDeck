// Command teladeck is a web UI and API server for the tela inference engine.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"teladeck/internal/api"
	"teladeck/internal/config"
	"teladeck/internal/jobs"
	"teladeck/internal/matte"
	"teladeck/internal/models"
	"teladeck/internal/resident"
	"teladeck/web"
)

var version = "0.5.26"

type list []string

func (l *list) String() string     { return strings.Join(*l, ",") }
func (l *list) Set(v string) error { *l = append(*l, v); return nil }

func main() {
	// The server runs background removal as a copy of itself.
	if len(os.Args) > 1 && os.Args[1] == matte.Command {
		os.Exit(matte.Main(os.Args[2:]))
	}
	home, _ := os.UserHomeDir()
	var roots list
	listen := flag.String("listen", "0.0.0.0:8080", "address to listen on")
	data := flag.String("data", filepath.Join(home, ".teladeck"), "data directory")
	tela := flag.String("tela", "", "path to the tela binary (default: PATH, then ~/.local/bin/tela)")
	auth := flag.Bool("auth", false, "require an access token (off by default)")
	openV1 := flag.Bool("open-v1", false, "serve the tela-compatible routes (/v1, /health, /free, /render) without a token when --auth is on")
	cert := flag.String("tls-cert", "", "TLS certificate file")
	key := flag.String("tls-key", "", "TLS key file")
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Var(&roots, "root", "extra directory the UI may read (repeatable)")
	flag.Parse()
	if *showVersion {
		fmt.Println("teladeck", version)
		return
	}

	cfg, err := config.New(*data, *tela, roots)
	if err != nil {
		log.Fatal(err)
	}
	res := resident.New(cfg)
	manager, err := jobs.NewManager(cfg, res)
	if err != nil {
		log.Fatal(err)
	}
	manager.Version = version
	srv := &api.Server{Cfg: cfg, Jobs: manager, Resident: res, Models: models.New(cfg), Web: web.FS(),
		OpenV1: *openV1, Version: version}
	if *auth {
		if srv.Token, err = cfg.Token(); err != nil {
			log.Fatal(err)
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		log.Fatal(err)
	}
	if err := res.Start(); err != nil {
		log.Print("resident mode: ", err)
	}
	worker := make(chan struct{})
	go func() { manager.Run(ctx); close(worker) }()

	server := &http.Server{Handler: srv.Handler(), ReadHeaderTimeout: 30 * time.Second}
	scheme := map[bool]string{true: "https", false: "http"}[*cert != ""]
	log.Printf("TelaDeck %s listening on %s://%s (tela: %s)", version, scheme, ln.Addr(), cfg.TelaBin)
	if srv.Token != "" {
		log.Printf("access token: %s", srv.Token)
	} else {
		log.Print("no access token: anyone who can reach this port controls the server (use --auth to require one)")
	}
	go func() {
		var err error
		if *cert != "" {
			err = server.ServeTLS(ln, *cert, *key)
		} else {
			err = server.Serve(ln)
		}
		if !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	}()
	<-ctx.Done()
	server.Close()
	<-worker
	res.Stop()
}
