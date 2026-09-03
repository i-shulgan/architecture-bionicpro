package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func env(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

func httpClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			Proxy:               http.ProxyFromEnvironment,
			DialContext:         (&net.Dialer{Timeout: 3 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			TLSHandshakeTimeout: 3 * time.Second,
			MaxIdleConns:        20, MaxIdleConnsPerHost: 10, IdleConnTimeout: 90 * time.Second,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func run() error {
	healthcheck := flag.Bool("healthcheck", false, "check local API readiness")
	flag.Parse()
	if *healthcheck {
		response, err := httpClient(12 * time.Second).Get("http://127.0.0.1:8000/ready")
		if err != nil {
			return errors.New("API is not ready")
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK {
			return errors.New("API is not ready")
		}
		return nil
	}
	password := os.Getenv("CLICKHOUSE_API_PASSWORD")
	if password == "" {
		return errors.New("CLICKHOUSE_API_PASSWORD is required")
	}
	issuer := env("JWT_ISSUER", "http://localhost:8080/realms/reports-realm")
	jwksURL := env("JWT_JWKS_URL", issuer+"/protocol/openid-connect/certs")
	parsed, err := url.Parse(jwksURL)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.User != nil {
		return errors.New("invalid JWT_JWKS_URL")
	}
	scheme := "http"
	if env("CLICKHOUSE_SECURE", "false") == "true" {
		scheme = "https"
	}
	endpoint := scheme + "://" + net.JoinHostPort(env("CLICKHOUSE_HOST", "clickhouse"), env("CLICKHOUSE_PORT", "8123"))
	repository := &clickHouse{endpoint: endpoint, password: password, client: httpClient(10 * time.Second)}
	auth := &authenticator{issuer: issuer, keys: newJWKS(jwksURL, httpClient(5*time.Second))}
	server := &http.Server{
		Addr: ":8000", Handler: newHandler(auth, repository),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second,
		WriteTimeout: 20 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 32 << 10,
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	done := make(chan struct{})
	go func() {
		defer close(done)
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if server.Shutdown(shutdown) != nil {
			_ = server.Close()
		}
	}()
	log.Print("Reports API listening on :8000")
	err = server.ListenAndServe()
	stop()
	<-done
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return errors.New("HTTP server stopped unexpectedly")
}

func main() {
	if err := run(); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}
