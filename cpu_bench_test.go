package m68k

import "testing"

// benchProgram is a loop of common instructions. Its work does not depend
// on instruction timing, so the benchmark measures the cost of executing
// the same instructions before and after a timing change.
//
//	$1000  LEA     $8000.L,A0
//	$1006  MOVEQ   #15,D7
//	$1008  MOVEQ   #0,D0          loop
//	$100A  MOVE.L  #$12345678,D1
//	$1010  MOVE.W  D1,(A0)
//	$1012  MOVE.W  (A0)+,D2
//	$1014  ADD.W   D2,D0
//	$1016  SUB.L   D1,D3
//	$1018  ANDI.W  #$00FF,D0
//	$101C  LSL.W   #2,D4
//	$101E  CMP.W   D0,D1
//	$1020  MULU    D1,D2
//	$1022  LEA     8(A0),A1
//	$1026  MOVE.L  (A1),D5
//	$1028  BTST    #3,D0
//	$102C  DBF     D7,loop
//	$1030  BRA.S   $1000
var benchProgram = []uint16{
	0x41F9, 0x0000, 0x8000,
	0x7E0F,
	0x7000,
	0x223C, 0x1234, 0x5678,
	0x3081,
	0x3418,
	0xD042,
	0x9681,
	0x0240, 0x00FF,
	0xE54C,
	0xB240,
	0xC4C1,
	0x43E8, 0x0008,
	0x2A11,
	0x0800, 0x0003,
	0x51CF, 0xFFDA,
	0x60CE,
}

func newBenchCPU(tb testing.TB) *CPU {
	bus := &testBus{}
	for i, w := range benchProgram {
		bus.Write16(0x1000+uint32(i)*2, w)
	}
	cpu := &CPU{bus: bus}
	cpu.SetState(Registers{PC: 0x1000, SR: 0x2700, SSP: 0x10000})
	for range 1000 {
		cpu.Step()
	}
	if cpu.Halted() {
		tb.Fatal("benchmark program halted")
	}
	if pc := cpu.Registers().PC; pc < 0x1000 || pc > 0x1032 {
		tb.Fatalf("benchmark program left its loop: PC = 0x%06X", pc)
	}
	return cpu
}

// BenchmarkStep measures one instruction of the benchmark loop per
// iteration.
func BenchmarkStep(b *testing.B) {
	cpu := newBenchCPU(b)
	b.ResetTimer()
	for range b.N {
		cpu.Step()
	}
}
