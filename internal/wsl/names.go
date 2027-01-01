package wsl

import (
	"bytes"
	"encoding/binary"
	"strings"
	"unicode/utf16"
)

// decode reads what wsl.exe writes: UTF-16, or UTF-8 if WSL_UTF8 is set or the
// text comes from a program of the distribution.
func decode(b []byte) string {
	b = bytes.TrimPrefix(b, []byte{0xFF, 0xFE})
	// Every line break contains a zero in UTF-16, and no text does in UTF-8.
	if len(b)%2 != 0 || bytes.IndexByte(b, 0) < 0 {
		return string(bytes.TrimPrefix(b, []byte{0xEF, 0xBB, 0xBF}))
	}
	units := make([]uint16, len(b)/2)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	return string(utf16.Decode(units))
}

// parseNames reads the answer of "wsl.exe --list --quiet", one name per line.
func parseNames(b []byte) []string {
	var names []string
	for line := range strings.Lines(decode(b)) {
		if name := strings.TrimSpace(line); name != "" {
			names = append(names, name)
		}
	}
	return names
}

// ofDocker recognizes the distributions that Docker Desktop uses internally.
func ofDocker(name string) bool {
	return name == "docker-desktop" || name == "docker-desktop-data"
}
