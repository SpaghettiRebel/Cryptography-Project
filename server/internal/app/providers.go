package app

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"time"

	"go.uber.org/fx"

	"cryptochat/server/internal/accounts"
	"cryptochat/server/internal/config"
	"cryptochat/server/internal/delivery"
	"cryptochat/server/internal/postgres"
	"cryptochat/server/internal/rabbit"
	"cryptochat/server/internal/store"
)

// newLogger создаёт журнал JSON с уровнем из конфигурации.
func newLogger(cfg config.Config) *slog.Logger {
	return slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.SlogLevel()}))
}

// newDB создаёт пул без подключения. Ожидание базы и миграция идут при запуске приложения, поэтому
// граф можно проверить без сети.
func newDB(lc fx.Lifecycle, cfg config.Config, logger *slog.Logger) (*postgres.DB, error) {
	dsn, err := cfg.DatabaseURL(os.ReadFile)
	if err != nil {
		return nil, err
	}
	db, err := postgres.Open(context.Background(), dsn)
	if err != nil {
		return nil, err
	}
	lc.Append(fx.Hook{
		OnStart: func(ctx context.Context) error {
			if err := waitForDB(ctx, db, logger, cfg.Database.StartupTimeout); err != nil {
				return err
			}
			return db.Migrate(ctx)
		},
		OnStop: func(context.Context) error {
			db.Close()
			return nil
		},
	})
	return db, nil
}

// errDBUnavailable возвращается, если база не ответила за время ожидания при запуске.
var errDBUnavailable = errors.New("база недоступна при запуске")

func waitForDB(ctx context.Context, db *postgres.DB, logger *slog.Logger, limit time.Duration) error {
	deadline := time.Now().Add(limit)
	for {
		if err := db.Ping(ctx); err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return errDBUnavailable
		}
		if time.Now().After(deadline) {
			return errDBUnavailable
		}
		logger.Info("ожидание базы")
		select {
		case <-ctx.Done():
			return errDBUnavailable
		case <-time.After(time.Second):
		}
	}
}

// sameStore отдаёт одно хранилище Postgres как интерфейсы всех сервисов.
func sameStore(db *postgres.DB) *postgres.DB { return db }

// newBroker создаёт брокер; соединение держит горутина, запущенная при старте. Сервер работает и без
// брокера, а готовым становится при открытом соединении с любым узлом.
func newBroker(lc fx.Lifecycle, cfg config.Config, logger *slog.Logger) (*rabbit.Broker, error) {
	urls, err := cfg.BrokerURLs(os.ReadFile)
	if err != nil {
		return nil, err
	}
	q := cfg.Broker.Queue
	b := rabbit.New(urls, logger, rabbit.Limits{
		QueueType: q.Type, Replicas: q.Replicas, MaxLength: q.MaxLength, MaxLengthBytes: q.MaxLengthBytes,
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	lc.Append(fx.Hook{
		OnStart: func(context.Context) error {
			go func() {
				defer close(done)
				b.Run(ctx)
			}()
			return nil
		},
		OnStop: func(stopCtx context.Context) error {
			cancel()
			select {
			case <-done:
			case <-stopCtx.Done():
			}
			b.Close()
			return nil
		},
	})
	return b, nil
}

// newAccounts создаёт сервис учётных записей. Конструктор только вычисляет фиктивный хеш и в базу не ходит.
func newAccounts(s store.AccountStore) (*accounts.Service, error) {
	return accounts.New(context.Background(), s)
}

// newDelivery создаёт сервис доставки со сроками из конфигурации.
func newDelivery(p deliveryParams) *delivery.Service {
	d := p.Config.Delivery
	return delivery.New(p.Store, p.Chats, p.Broker, p.Logger, delivery.Options{
		AckTimeout: d.AckTimeout, CheckInterval: d.CheckInterval,
		CleanupInterval: d.CleanupInterval, PublishTimeout: d.PublishTimeout,
	})
}

// startCleanup запускает удаление очередей закрытых чатов.
func startCleanup(lc fx.Lifecycle, svc *delivery.Service) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	lc.Append(fx.Hook{
		OnStart: func(context.Context) error {
			go func() {
				defer close(done)
				svc.RunCleanup(ctx)
			}()
			return nil
		},
		OnStop: func(stopCtx context.Context) error {
			cancel()
			select {
			case <-done:
			case <-stopCtx.Done():
			}
			return nil
		},
	})
}
