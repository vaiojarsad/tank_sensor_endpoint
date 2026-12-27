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
	"strconv"
	"syscall"
	"time"
)

var version = "dev"
var commit = "unknown"

func main() {
	defaultPort := os.Getenv("PORT")
	if defaultPort == "" {
		defaultPort = "8080"
	}
	portFlag := flag.String("port", defaultPort, "puerto HTTP (PORT o 8080)")
	versionFlag := flag.Bool("version", false, "mostrar la versión y salir")
	flag.Parse()
	if *versionFlag {
		fmt.Printf("tank-sensor-endpoint %s (commit %s)\n", version, commit)
		return
	}
	port, err := strconv.Atoi(*portFlag)
	if err != nil || port < 1 || port > 65535 {
		log.Fatal("el puerto debe estar entre 1 y 65535")
	}
	path := os.Getenv("DB_PATH")
	if path == "" {
		path = "/data/readings.db"
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, port, path); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, port int, path string) (runErr error) {
	initCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	store, err := openStore(initCtx, path)
	cancel()
	if err != nil {
		return fmt.Errorf("abrir base de datos: %w", err)
	}
	defer func() {
		if err := store.Close(); err != nil {
			runErr = errors.Join(runErr, fmt.Errorf("cerrar base de datos: %w", err))
		}
	}()

	listener, err := net.Listen("tcp", ":"+strconv.Itoa(port))
	if err != nil {
		return fmt.Errorf("escuchar: %w", err)
	}
	srv := &http.Server{
		Handler:           newHandler(store),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	return serveHTTP(ctx, srv, listener, 10*time.Second)
}

func serveHTTP(ctx context.Context, srv *http.Server, listener net.Listener, gracePeriod time.Duration) error {
	serveDone := make(chan error, 1)
	go func() { serveDone <- srv.Serve(listener) }()
	log.Printf("Servicio REST escuchando en %s", listener.Addr())

	var serveErr error
	serveFinished := false
	select {
	case serveErr = <-serveDone:
		serveFinished = true
	case <-ctx.Done():
		log.Print("Apagando servidor...")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), gracePeriod)
	defer cancel()
	shutdownErr := srv.Shutdown(shutdownCtx)
	if shutdownErr != nil {
		shutdownErr = errors.Join(fmt.Errorf("apagar servidor HTTP: %w", shutdownErr), srv.Close())
	}
	if !serveFinished {
		serveErr = <-serveDone
	}
	if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
		shutdownErr = errors.Join(shutdownErr, fmt.Errorf("servidor HTTP: %w", serveErr))
	}
	if shutdownErr != nil {
		return shutdownErr
	}
	log.Print("Servidor HTTP detenido")
	return nil
}
