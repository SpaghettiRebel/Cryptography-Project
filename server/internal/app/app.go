// Пакет app собирает сервер контейнером внедрения зависимостей fx. Каждая часть объявляет свои
// зависимости, а запуск и остановка выражены обработчиками жизненного цикла. fx выполняет обработчики
// остановки в обратном порядке, поэтому сервер останавливается в прежнем порядке: сетевой сервер и потоки,
// очистка очередей, соединение с брокером, база.
package app

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"go.uber.org/fx"
	"go.uber.org/fx/fxevent"

	"cryptochat/server/internal/chats"
	"cryptochat/server/internal/config"
	"cryptochat/server/internal/contacts"
	"cryptochat/server/internal/delivery"
	"cryptochat/server/internal/keyexchange"
	"cryptochat/server/internal/store"
)

const (
	// startMargin добавляется к ожиданию базы: после неё идут миграция и запуск остальных частей.
	startMargin = 15 * time.Second
	// stopMargin добавляется к пределу плавной остановки на остановку брокера и базы. Вместе с пределом
	// не больше 11 с остановка укладывается в stop_grace_period Compose (15 с).
	stopMargin = 3 * time.Second
)

// Options описывает части сервера и порядок их запуска.
func Options(cfg config.Config) fx.Option {
	return fx.Options(
		fx.Supply(cfg),
		fx.Provide(
			newLogger,
			newDB,
			fx.Annotate(sameStore,
				fx.As(new(store.AccountStore)),
				fx.As(new(store.ContactStore)),
				fx.As(new(store.ChatStore)),
				fx.As(new(store.DeliveryStore)),
			),
			fx.Annotate(newBroker, fx.As(fx.Self()), fx.As(new(delivery.Broker))),
			newAccounts,
			contacts.New,
			chats.New,
			keyexchange.New,
			newDelivery,
			newRPC,
		),
		// Очистка регистрируется раньше сетевого сервера и поэтому останавливается после него.
		fx.Invoke(startCleanup),
		fx.Invoke(startServer),
	)
}

// eventLogger направляет служебные записи fx в журнал сервера с уровнем Debug, чтобы они не засоряли журнал
// при уровне info. fx пишет имена типов и функций, но не значения.
func eventLogger(logger *slog.Logger) fxevent.Logger {
	l := &fxevent.SlogLogger{Logger: logger}
	l.UseLogLevel(slog.LevelDebug)
	return l
}

// Run запускает сервер и ждёт сигнала завершения.
func Run(cfg config.Config, src config.Sources) error {
	app := fx.New(
		fx.Invoke(func(logger *slog.Logger) {
			slog.SetDefault(logger)
			// Адреса брокера не пишутся: в адрес подключения подставляется пароль.
			logger.Info("конфигурация", "layers", src.Layers, "queue_type", cfg.Broker.Queue.Type,
				"replicas", cfg.Broker.Queue.Replicas, "brokers", len(cfg.Broker.Addresses))
		}),
		Options(cfg),
		fx.WithLogger(eventLogger),
		fx.StartTimeout(cfg.Database.StartupTimeout+startMargin),
		fx.StopTimeout(cfg.Shutdown.Timeout+stopMargin),
	)
	if err := app.Err(); err != nil {
		return err
	}
	startCtx, cancel := context.WithTimeout(context.Background(), cfg.Database.StartupTimeout+startMargin)
	defer cancel()
	if err := app.Start(startCtx); err != nil {
		return err
	}
	sig := <-app.Wait()
	slog.Info("остановка")
	stopCtx, cancelStop := context.WithTimeout(context.Background(), cfg.Shutdown.Timeout+stopMargin)
	defer cancelStop()
	if err := app.Stop(stopCtx); err != nil {
		return err
	}
	if sig.ExitCode != 0 {
		return errors.New("сервер остановился из-за ошибки")
	}
	return nil
}
