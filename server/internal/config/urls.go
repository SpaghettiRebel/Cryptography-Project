package config

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// cause убирает из ошибки чтения файла путь и операцию; путь вызывающий код называет сам.
func cause(err error) error {
	if inner := errors.Unwrap(err); inner != nil {
		return inner
	}
	return err
}

// readPassword читает пароль из файла. Ошибка не содержит его значения.
func readPassword(readFile func(string) ([]byte, error), what, path string) (string, error) {
	raw, err := readFile(path)
	if err != nil {
		return "", fmt.Errorf("config: файл пароля %s %s: %w", what, path, cause(err))
	}
	password := strings.TrimSpace(string(raw))
	if password == "" {
		return "", fmt.Errorf("config: файл пароля %s %s пуст", what, path)
	}
	return password, nil
}

// DatabaseURL строит адрес подключения к базе с паролем из файла.
func (c Config) DatabaseURL(readFile func(string) ([]byte, error)) (string, error) {
	password, err := readPassword(readFile, "базы", c.Database.PasswordFile)
	if err != nil {
		return "", err
	}
	u := url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(c.Database.User, password),
		Host:     c.Database.Host,
		Path:     "/" + c.Database.Name,
		RawQuery: "sslmode=disable",
	}
	return u.String(), nil
}

// BrokerURLs строит по адресу подключения на каждый узел брокера. Пароль читается один раз.
func (c Config) BrokerURLs(readFile func(string) ([]byte, error)) ([]string, error) {
	password, err := readPassword(readFile, "брокера", c.Broker.PasswordFile)
	if err != nil {
		return nil, err
	}
	urls := make([]string, 0, len(c.Broker.Addresses))
	for _, addr := range c.Broker.Addresses {
		u := url.URL{Scheme: "amqp", User: url.UserPassword(c.Broker.User, password), Host: addr, Path: "/"}
		urls = append(urls, u.String())
	}
	return urls, nil
}
