// Консольный сервер курсового проекта.
package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"

	"cryptochat/server/internal/app"
	"cryptochat/server/internal/bootstrap"
	"cryptochat/server/internal/config"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "ошибка:", err)
		os.Exit(1)
	}
}

// run выбирает команду. Все команды читают одни и те же слои конфигурации.
func run(args []string) error {
	cfg, src, err := config.Load(os.Getenv, os.ReadFile)
	if err != nil {
		return err
	}
	command := ""
	if len(args) > 0 {
		command = args[0]
	}
	switch command {
	case "":
		return app.Run(cfg, src)
	case "init":
		return bootstrap.Init(cfg.Secrets.Dir, cfg.Secrets.CertsOut, cfg.Secrets.Owner)
	case "healthcheck":
		return healthcheck(cfg)
	case "config":
		return config.Print(os.Stdout, cfg, src)
	}
	return fmt.Errorf("неизвестная команда %q", command)
}

func healthcheck(cfg config.Config) error {
	tlsConfig, err := bootstrap.ClientTLS(cfg.TLS.Cert, "localhost")
	if err != nil {
		return err
	}
	conn, err := grpc.NewClient(cfg.HealthAddr, grpc.WithTransportCredentials(credentials.NewTLS(tlsConfig)))
	if err != nil {
		return err
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	r, err := healthpb.NewHealthClient(conn).Check(ctx, &healthpb.HealthCheckRequest{})
	if err != nil {
		return err
	}
	if r.GetStatus() != healthpb.HealthCheckResponse_SERVING {
		return fmt.Errorf("состояние %s", r.GetStatus())
	}
	return nil
}
