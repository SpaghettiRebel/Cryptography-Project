package config

import (
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

// Print печатает итоговую конфигурацию: строку слоёв, затем по строке на параметр с источником. Файлы
// секретов не читаются: печатаются только пути к ним.
func Print(w io.Writer, cfg Config, src Sources) error {
	if _, err := fmt.Fprintf(w, "слои: %s\n", strings.Join(src.Layers, ", ")); err != nil {
		return err
	}
	for _, f := range schema {
		source := src.Leaf[f.path]
		if source == "" {
			source = sourceDflt
		}
		if _, err := fmt.Fprintf(w, "%s = %s  (%s)\n", f.path, f.format(&cfg), source); err != nil {
			return err
		}
	}
	return nil
}

func (f field) format(c *Config) string {
	switch p := f.ptr(c).(type) {
	case *string:
		return *p
	case *int:
		return strconv.Itoa(*p)
	case *int64:
		return strconv.FormatInt(*p, 10)
	case *time.Duration:
		return p.String()
	case *[]string:
		return strings.Join(*p, ",")
	}
	return ""
}
