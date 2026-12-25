package main

import (
	"errors"
	"strings"
	"testing"
)

func TestParseHexAddr(t *testing.T) {
	tests := []struct {
		in      string
		want    uint32
		wantErr bool
	}{
		{in: "1000", want: 0x1000},
		{in: "$1000", want: 0x1000},
		{in: "0x1000", want: 0x1000},
		{in: "0XfF00", want: 0xFF00},
		{in: "FFFFFFFF", want: 0xFFFFFFFF},
		{in: "100000000", wantErr: true},
		{in: "", wantErr: true},
		{in: "$", wantErr: true},
		{in: "xyz", wantErr: true},
		{in: "12zz", wantErr: true},
		{in: "0x12zz", wantErr: true},
		{in: "12 34", wantErr: true},
		{in: " 12", wantErr: true},
		{in: "-1", wantErr: true},
		{in: "1_000", wantErr: true},
		{in: "0x0X12", wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.in, func(t *testing.T) {
			got, err := parseHexAddr(tc.in)
			if (err != nil) != tc.wantErr {
				t.Fatalf("error = %v, wantErr %v", err, tc.wantErr)
			}
			if got != tc.want {
				t.Errorf("got 0x%X, want 0x%X", got, tc.want)
			}
		})
	}
}

func TestCheckFileSize(t *testing.T) {
	tests := []struct {
		name    string
		size    uint64
		wantErr bool
	}{
		{"empty", 0, true},
		{"odd", 3, true},
		{"one word", 2, false},
		{"largest", 1 << 24, false},
		{"over the limit", 1<<24 + 2, true},
		{"wraps to 0 in 32 bits", 1 << 32, true},
		{"wraps to 2 in 32 bits", 1<<32 + 2, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if err := checkFileSize(tc.size); (err != nil) != tc.wantErr {
				t.Errorf("error = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}

func TestDisassembleLines(t *testing.T) {
	// NOP; MOVE.L #$12345678,D0; RTS
	code := []byte{0x4E, 0x71, 0x20, 0x3C, 0x12, 0x34, 0x56, 0x78, 0x4E, 0x75}
	const (
		nop  = "$001000: 4E71                      NOP\n"
		move = "$001002: 203C 1234 5678            MOVE.L #$12345678,D0\n"
		rts  = "$001008: 4E75                      RTS\n"
	)
	tests := []struct {
		name  string
		data  []byte
		start uint32
		n     int
		want  string
	}{
		{"whole file", code, 0x1000, 5, nop + move + rts},
		{"count is instructions", code, 0x1000, 2, nop + move},
		{"start inside file", code, 0x1008, 1, rts},
		{"start at end", code, 0x100A, 1, ""},
		{"truncated instruction", code[:6], 0x1000, 3,
			nop +
				"$001002: 203C                      DC.W $203C\n" +
				"$001004: 1234                      DC.W $1234\n"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var sb strings.Builder
			if err := disassembleLines(&sb, tc.data, 0x1000, tc.start, tc.n); err != nil {
				t.Fatal(err)
			}
			if got := sb.String(); got != tc.want {
				t.Errorf("got:\n%swant:\n%s", got, tc.want)
			}
		})
	}
}

var errWrite = errors.New("write failed")

type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, errWrite }

func TestDisassembleLinesWriteError(t *testing.T) {
	for name, data := range map[string][]byte{
		"instruction": {0x4E, 0x71},
		"truncated":   {0x20, 0x3C},
	} {
		t.Run(name, func(t *testing.T) {
			if err := disassembleLines(failWriter{}, data, 0, 0, 1); !errors.Is(err, errWrite) {
				t.Errorf("error = %v, want %v", err, errWrite)
			}
		})
	}
}
