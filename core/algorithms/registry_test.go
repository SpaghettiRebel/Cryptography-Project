package algorithms

import (
	"errors"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"cryptochat/core/cipher"
)

func TestUnavailable(t *testing.T) {
	for _, a := range []cipher.Algorithm{255} {
		if _, err := New(a, 128); !errors.Is(err, cipher.ErrAlgorithmUnavailable) {
			t.Errorf("%s: %v, ожидалась ErrAlgorithmUnavailable", a, err)
		}
	}
	if got := Available(); !slices.Equal(got, []cipher.Algorithm{cipher.MAGENTA, cipher.RC6}) {
		t.Errorf("Available() = %v, ожидались MAGENTA и RC6", got)
	}
}

// Шаблон указывает весь модуль: тест запускается из папки пакета, и ./... охватил бы только её.
func TestNoStubInReleaseBuild(t *testing.T) {
	if testing.Short() {
		t.Skip("запуск go list")
	}
	out, err := exec.Command("go", "list", "-f", `{{.ImportPath}}: {{join .Deps " "}}`, "cryptochat/core/...").CombinedOutput()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, out)
	}
	checked := 0
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		pkg, deps, ok := strings.Cut(line, ": ")
		if !ok {
			pkg, deps, _ = strings.Cut(line, ":")
		}

		checked++
		if strings.Contains(deps, "stubcipher") {
			t.Errorf("тестовый шифр попал в зависимости %s ", pkg)
		}
	}
	if checked < 8 {
		t.Fatalf("проверено всего %d пакетов:\n%s", checked, out)
	}
}
