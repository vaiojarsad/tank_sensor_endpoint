package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type failingListener struct{ err error }

func (l failingListener) Accept() (net.Conn, error) { return nil, l.err }
func (l failingListener) Close() error              { return nil }
func (l failingListener) Addr() net.Addr            { return &net.TCPAddr{} }

func TestServeHTTPReturnsUnexpectedError(t *testing.T) {
	want := errors.New("falló Accept")
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	err := serveHTTP(ctx, &http.Server{}, failingListener{err: want}, time.Second)
	if !errors.Is(err, want) {
		t.Fatalf("serveHTTP() = %v; quiero %v", err, want)
	}
}

func TestServeHTTPStopsAfterCancellation(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)
	go func() {
		done <- serveHTTP(ctx, &http.Server{Handler: http.NewServeMux()}, listener, time.Second)
	}()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("serveHTTP() = %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("el servidor no terminó tras cancelar el contexto")
	}
}

func TestRunReportsOccupiedPort(t *testing.T) {
	listener, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	port := listener.Addr().(*net.TCPAddr).Port

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	err = run(ctx, port, filepath.Join(t.TempDir(), "readings.db"))
	if err == nil || !strings.Contains(err.Error(), "escuchar:") {
		t.Fatalf("run() = %v; quiero error de bind", err)
	}
}
