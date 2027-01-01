package wsl

import (
	"encoding/binary"
	"reflect"
	"testing"
	"unicode/utf16"
)

func TestParseNames(t *testing.T) {
	utf16LE := func(s string) []byte {
		var b []byte
		for _, unit := range utf16.Encode([]rune(s)) {
			b = binary.LittleEndian.AppendUint16(b, unit)
		}
		return b
	}
	const text = "Ubuntu\r\nLa mia distribuzione\r\n发行版\r\ndocker-desktop\r\n"
	want := []string{"Ubuntu", "La mia distribuzione", "发行版", "docker-desktop"}
	for name, answer := range map[string][]byte{
		"UTF-16":          utf16LE(text),
		"UTF-16 with BOM": append([]byte{0xFF, 0xFE}, utf16LE(text)...),
		"UTF-8":           []byte(text),
	} {
		if got := parseNames(answer); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %q", name, got)
		}
	}
	if got := parseNames(nil); got != nil {
		t.Errorf("empty answer: %q", got)
	}
}

func TestOfDocker(t *testing.T) {
	for name, want := range map[string]bool{
		"docker-desktop": true, "docker-desktop-data": true, "Ubuntu": false, "docker-desktop mia": false,
	} {
		if got := ofDocker(name); got != want {
			t.Errorf("ofDocker(%q) = %v", name, got)
		}
	}
}
