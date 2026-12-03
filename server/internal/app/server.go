package app

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"sync"
	"time"

	"go.uber.org/fx"

	"cryptochat/server/internal/accounts"
	"cryptochat/server/internal/bootstrap"
	"cryptochat/server/internal/chats"
	"cryptochat/server/internal/config"
	"cryptochat/server/internal/contacts"
	"cryptochat/server/internal/delivery"
	"cryptochat/server/internal/keyexchange"
	"cryptochat/server/internal/postgres"
	"cryptochat/server/internal/rabbit"
	"cryptochat/server/internal/rpc"
	"cryptochat/server/internal/store"
)

type deliveryParams struct {
	fx.In
	Config config.Config
	Store  store.DeliveryStore
	Chats  store.ChatStore
	Broker delivery.Broker
	Logger *slog.Logger
}

type rpcParams struct {
	fx.In
	Config      config.Config
	Logger      *slog.Logger
	Accounts    *accounts.Service
	Contacts    *contacts.Service
	Chats       *chats.Service
	KeyExchange *keyexchange.Service
	Delivery    *delivery.Service
	DB          *postgres.DB
	Broker      *rabbit.Broker
}

// newRPC создаёт сетевой сервер: только TLS, готовность — база и соединение с брокером.
func newRPC(p rpcParams) (*rpc.Server, error) {
	tlsConfig, err := bootstrap.ServerTLS(p.Config.TLS.Cert, p.Config.TLS.Key)
	if err != nil {
		return nil, err
	}
	return rpc.NewServer(tlsConfig, rpc.Deps{
		Accounts:    p.Accounts,
		Contacts:    p.Contacts,
		Chats:       p.Chats,
		KeyExchange: p.KeyExchange,
		Delivery:    p.Delivery,
		Logger:      p.Logger,
		Ready:       readyAll(p.DB.Ping, func(context.Context) error { return p.Broker.Ready() }),
	}), nil
}

type serverParams struct {
	fx.In
	Lifecycle  fx.Lifecycle
	Shutdowner fx.Shutdowner
	Config     config.Config
	Logger     *slog.Logger
	Server     *rpc.Server
	Delivery   *delivery.Service
}

// startServer открывает порт при запуске и останавливает сервер первым: проверка готовности, новые
// потоки, открытые потоки доставки, затем плавная остановка с пределом.
func startServer(p serverParams) {
	var (
		stopHealth context.CancelFunc
		served     = make(chan struct{})
		mu         sync.Mutex
		stopping   bool
	)
	p.Lifecycle.Append(fx.Hook{
		OnStart: func(context.Context) error {
			lis, err := net.Listen("tcp", p.Config.Listen)
			if err != nil {
				return fmt.Errorf("адрес %s: %w", p.Config.Listen, err)
			}
			var healthCtx context.Context
			healthCtx, stopHealth = context.WithCancel(context.Background())
			go p.Server.RunHealth(healthCtx)
			go func() {
				defer close(served)
				err := p.Server.GRPC.Serve(lis)
				mu.Lock()
				expected := stopping
				mu.Unlock()
				if err != nil && !expected {
					p.Logger.Error("сервер остановился", "err", err)
					_ = p.Shutdowner.Shutdown(fx.ExitCode(1))
				}
			}()
			p.Logger.Info("сервер запущен", "addr", lis.Addr().String())
			return nil
		},
		OnStop: func(context.Context) error {
			mu.Lock()
			stopping = true
			mu.Unlock()
			stopHealth()
			p.Server.Shutdown()
			// Потоки завершаются раньше GracefulStop, иначе он ждал бы их весь предел.
			p.Delivery.Shutdown()
			stopped := make(chan struct{})
			go func() {
				p.Server.GRPC.GracefulStop()
				close(stopped)
			}()
			select {
			case <-stopped:
			case <-time.After(p.Config.Shutdown.Timeout):
				p.Server.GRPC.Stop()
			}
			<-served
			p.Logger.Info("сервер остановлен")
			return nil
		},
	})
}
