package ciphers

import (
	"slices"
	"testing"

	"cryptochat/core/algorithms"
	"cryptochat/core/cipher"
)

func TestInfoFollowsBuild(t *testing.T) {
	for _, a := range []cipher.Algorithm{cipher.MAGENTA, cipher.RC6} {
		if !slices.Contains(algorithms.Available(), a) || Info(a) != (Status{Available: true}) {
			t.Fatalf("шифр %s недоступен", a)
		}
		impl, err := Resolve(a)
		if impl != a || err != nil {
			t.Fatalf("Resolve(%s): %v %v", a, impl, err)
		}
	}
	if _, err := Resolve(cipher.Algorithm(255)); err != ErrUnavailable {
		t.Fatal(err)
	}
}

func TestOptions(t *testing.T) {
	o := Options()
	if len(o.Algorithms) != 2 || o.Algorithms[0].ID != "MAGENTA" || o.Algorithms[1].ID != "RC6" {
		t.Fatalf("%+v", o.Algorithms)
	}
	for _, a := range o.Algorithms {
		if a.Info != Info(a.Algorithm) {
			t.Errorf("%s: %+v", a.ID, a)
		}
	}
	if !slices.Equal(o.KeyBits, []int{128, 192, 256}) {
		t.Fatalf("%v", o.KeyBits)
	}
	modes := []string{"ECB", "CBC", "PCBC", "CFB", "OFB", "CTR", "RANDOM_DELTA"}
	pads := []string{"ZEROS", "ANSI_X923", "PKCS7", "ISO_10126"}
	check := func(kind string, got []Option, ids []string, warned string) {
		if len(got) != len(ids) {
			t.Fatalf("%s: %d вариантов", kind, len(got))
		}
		for i, opt := range got {
			if opt.ID != ids[i] || opt.Title == "" {
				t.Errorf("%s %d: %+v", kind, i, opt)
			}
			if (opt.Warning != "") != (opt.ID == warned) {
				t.Errorf("%s %s: предупреждение %q", kind, opt.ID, opt.Warning)
			}
			if n, ok := numberOf(kind, opt.ID); !ok || n != i+1 {
				t.Errorf("%s %s: номер enum %d", kind, opt.ID, n)
			}
		}
	}
	check("mode", o.CipherModes, modes, "ECB")
	check("padding", o.Paddings, pads, "ZEROS")
}

func numberOf(kind, id string) (int, bool) {
	if kind == "mode" {
		n, ok := ModeNumber(id)
		return n, ok && ModeID(n) == id
	}
	n, ok := PaddingNumber(id)
	return n, ok && PaddingID(n) == id
}

func TestParse(t *testing.T) {
	if a, ok := AlgorithmByID("RC6"); !ok || a != cipher.RC6 {
		t.Fatal("RC6")
	}
	if a, ok := AlgorithmByID("MAGENTA"); !ok || a != cipher.MAGENTA {
		t.Fatal("MAGENTA")
	}
	for _, bad := range []string{"", "AES", "rc6"} {
		if _, ok := AlgorithmByID(bad); ok {
			t.Errorf("%q принят", bad)
		}
	}
	if _, ok := ModeNumber("XTS"); ok {
		t.Fatal("неизвестный режим принят")
	}
	if ModeID(0) != "" || PaddingID(5) != "" {
		t.Fatal("номер вне enum")
	}
}
