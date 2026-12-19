package m68k

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var sstPath = flag.String("sstpath", "", "directory containing SST JSON test files")
var sstStrict = flag.Bool("sststrict", false, "run all SST tests including known failures")

// sstSkip lists JSON files that fail due to documented design choices.
// Remove entries as features are implemented to re-enable those tests.
var sstSkip = map[string]string{
	// The corpus is known not to be fully correct for these two.
	"TAS.json":   "corpus not fully correct for TAS",
	"TRAPV.json": "corpus not fully correct for TRAPV",
}

type sstJSONState struct {
	D0       uint32     `json:"d0"`
	D1       uint32     `json:"d1"`
	D2       uint32     `json:"d2"`
	D3       uint32     `json:"d3"`
	D4       uint32     `json:"d4"`
	D5       uint32     `json:"d5"`
	D6       uint32     `json:"d6"`
	D7       uint32     `json:"d7"`
	A0       uint32     `json:"a0"`
	A1       uint32     `json:"a1"`
	A2       uint32     `json:"a2"`
	A3       uint32     `json:"a3"`
	A4       uint32     `json:"a4"`
	A5       uint32     `json:"a5"`
	A6       uint32     `json:"a6"`
	USP      uint32     `json:"usp"`
	SSP      uint32     `json:"ssp"`
	SR       uint16     `json:"sr"`
	PC       uint32     `json:"pc"`
	Prefetch [2]uint16  `json:"prefetch"`
	RAM      [][]uint32 `json:"ram"`
}

func (s *sstJSONState) toM68kState() cpuState {
	st := cpuState{
		D:   [8]uint32{s.D0, s.D1, s.D2, s.D3, s.D4, s.D5, s.D6, s.D7},
		A:   [7]uint32{s.A0, s.A1, s.A2, s.A3, s.A4, s.A5, s.A6},
		PC:  s.PC,
		SR:  s.SR,
		USP: s.USP,
		SSP: s.SSP,
	}
	for _, entry := range s.RAM {
		st.RAM = append(st.RAM, [2]uint32{entry[0], entry[1]})
	}
	return st
}

type sstJSONTest struct {
	Name         string       `json:"name"`
	Initial      sstJSONState `json:"initial"`
	Final        sstJSONState `json:"final"`
	Transactions []any        `json:"transactions"`
	Length       int          `json:"length"`
}

// sstAccess is one bus cycle: its start clock, kind (r or w), function
// code, address, size (b or w) and data.
type sstAccess struct {
	at   uint64
	kind byte
	fc   uint8
	addr uint32
	size byte
	data uint16
}

func (a sstAccess) String() string {
	return fmt.Sprintf("@%d %c fc%d %06X .%c %04X", a.at, a.kind, a.fc, a.addr, a.size, a.data)
}

// recordBus is a testBus that records every bus cycle with the CPU clock
// and function code at the time of the access.
type recordBus struct {
	testBus
	cpu *CPU
	log []sstAccess
}

func (b *recordBus) add(kind byte, addr uint32, size byte, data uint16) {
	b.log = append(b.log, sstAccess{b.cpu.Cycles(), kind, b.cpu.fc, addr, size, data})
}

func (b *recordBus) Read8(addr uint32) uint8 {
	v := b.testBus.Read8(addr)
	b.add('r', addr, 'b', uint16(v))
	return v
}

func (b *recordBus) Read16(addr uint32) uint16 {
	v := b.testBus.Read16(addr)
	b.add('r', addr, 'w', v)
	return v
}

func (b *recordBus) Read32(addr uint32) uint32 {
	b.add('R', addr, 'l', 0)
	return b.testBus.Read32(addr)
}

func (b *recordBus) Write8(addr uint32, val uint8) {
	b.add('w', addr, 'b', uint16(val))
	b.testBus.Write8(addr, val)
}

func (b *recordBus) Write16(addr uint32, val uint16) {
	b.add('w', addr, 'w', val)
	b.testBus.Write16(addr, val)
}

func (b *recordBus) Write32(addr uint32, val uint32) {
	b.add('W', addr, 'l', 0)
	b.testBus.Write32(addr, val)
}

// sstExpected turns the corpus transaction list into the bus cycles the
// CPU passes to the bus, with their start clocks. Idle runs and cycles
// that raise an address error (not passed to the bus) advance the clock.
func sstExpected(t *testing.T, txs []any) []sstAccess {
	var out []sstAccess
	var at uint64
	for _, raw := range txs {
		tx := raw.([]any)
		kind := tx[0].(string)
		length := uint64(tx[1].(float64))
		if kind == "n" || kind == "re" || kind == "we" {
			at += length
			continue
		}
		if kind != "r" && kind != "w" {
			t.Fatalf("unsupported transaction %v", tx)
		}
		addr := uint32(tx[3].(float64))
		data := uint16(tx[5].(float64))
		size := byte('w')
		if tx[4].(string) == ".b" {
			size = 'b'
			uds := tx[6].(float64) != 0
			if uds {
				data >>= 8
			} else {
				addr |= 1
				data &= 0xFF
			}
		}
		out = append(out, sstAccess{at, kind[0], uint8(tx[2].(float64)), addr & 0xFFFFFF, size, data})
		at += length
	}
	return out
}

// runSSTTest loads the initial state and prefetch queue, executes one Step
// and compares the final state, the prefetch queue and every bus cycle
// (start clock, kind, function code, address, size, data).
func runSSTTest(t *testing.T, jt *sstJSONTest) {
	t.Helper()
	init := jt.Initial.toM68kState()
	want := jt.Final.toM68kState()

	bus := &recordBus{}
	for _, entry := range init.RAM {
		bus.mem[entry[0]&0xFFFFFF] = byte(entry[1])
	}

	var a8 [8]uint32
	copy(a8[:7], init.A[:])
	cpu := &CPU{bus: bus}
	bus.cpu = cpu
	cpu.SetState(Registers{D: init.D, A: a8, PC: init.PC - prefetchOffset, SR: init.SR, USP: init.USP, SSP: init.SSP})
	cpu.irq, cpu.irc = jt.Initial.Prefetch[0], jt.Initial.Prefetch[1]
	bus.log = nil

	gotCycles := cpu.Step()

	exp := sstExpected(t, jt.Transactions)
	for i := 0; i < len(exp) || i < len(bus.log); i++ {
		var got, w sstAccess
		if i < len(bus.log) {
			got = bus.log[i]
		}
		if i < len(exp) {
			w = exp[i]
		}
		if got != w {
			t.Errorf("bus cycle %d = %v, want %v", i, got, w)
			break
		}
	}
	if cpu.irq != jt.Final.Prefetch[0] || cpu.irc != jt.Final.Prefetch[1] {
		t.Errorf("prefetch = %04X %04X, want %04X %04X", cpu.irq, cpu.irc, jt.Final.Prefetch[0], jt.Final.Prefetch[1])
	}

	reg := cpu.Registers()

	for i := 0; i < 8; i++ {
		if reg.D[i] != want.D[i] {
			t.Errorf("D%d = 0x%08X, want 0x%08X", i, reg.D[i], want.D[i])
		}
	}

	for i := 0; i < 7; i++ {
		if reg.A[i] != want.A[i] {
			t.Errorf("A%d = 0x%08X, want 0x%08X", i, reg.A[i], want.A[i])
		}
	}

	if want.SR&0x2000 != 0 {
		if reg.A[7] != want.SSP {
			t.Errorf("A7/SSP = 0x%08X, want 0x%08X", reg.A[7], want.SSP)
		}
		if reg.USP != want.USP {
			t.Errorf("USP = 0x%08X, want 0x%08X", reg.USP, want.USP)
		}
	} else {
		if reg.A[7] != want.USP {
			t.Errorf("A7/USP = 0x%08X, want 0x%08X", reg.A[7], want.USP)
		}
		if reg.SSP != want.SSP {
			t.Errorf("SSP = 0x%08X, want 0x%08X", reg.SSP, want.SSP)
		}
	}

	if cpu.au != want.PC {
		t.Errorf("prefetch address = 0x%08X, want 0x%08X", cpu.au, want.PC)
	}

	if reg.SR != want.SR {
		t.Errorf("SR = 0x%04X, want 0x%04X (diff: %04X)", reg.SR, want.SR, reg.SR^want.SR)
	}

	for _, entry := range want.RAM {
		addr := entry[0] & 0xFFFFFF
		wantVal := byte(entry[1])
		gotVal := bus.mem[addr]
		if gotVal != wantVal {
			t.Errorf("RAM[0x%06X] = 0x%02X, want 0x%02X", addr, gotVal, wantVal)
		}
	}

	if gotCycles != jt.Length {
		t.Errorf("cycles = %d, want %d", gotCycles, jt.Length)
	}
}

func TestSSTRunner(t *testing.T) {
	if *sstPath == "" {
		t.Skip("no -sstpath provided")
	}

	entries, err := os.ReadDir(*sstPath)
	if err != nil {
		t.Fatalf("reading sstpath: %v", err)
	}

	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		fname := entry.Name()
		if reason, ok := sstSkip[fname]; ok && !*sstStrict {
			t.Run(fname, func(t *testing.T) {
				t.Skipf("known failure: %s (use -sststrict to run)", reason)
			})
			continue
		}
		t.Run(fname, func(t *testing.T) {
			t.Parallel()
			data, err := os.ReadFile(filepath.Join(*sstPath, fname))
			if err != nil {
				t.Fatalf("reading %s: %v", fname, err)
			}

			var tests []sstJSONTest
			if err := json.Unmarshal(data, &tests); err != nil {
				t.Fatalf("parsing %s: %v", fname, err)
			}

			for i := range tests {
				jt := &tests[i]
				t.Run(jt.Name, func(t *testing.T) {
					runSSTTest(t, jt)
				})
			}
		})
	}
}
