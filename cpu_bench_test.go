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

// newBenchCPU returns a CPU running program, a loop loaded at $1000. The
// loop is run for 1000 instructions to check that it does not halt or take
// an exception.
func newBenchCPU(tb testing.TB, program []uint16) *CPU {
	tb.Helper()
	bus := &testBus{}
	for i, w := range program {
		bus.Write16(0x1000+uint32(i)*2, w)
	}
	cpu := &CPU{bus: bus}
	cpu.SetState(Registers{PC: 0x1000, SR: 0x2700, SSP: 0x10000})
	end := 0x1000 + uint32(len(program))*2
	for range 1000 {
		cpu.Step()
		if cpu.Halted() {
			tb.Fatal("benchmark program halted")
		}
		if pc := cpu.PC(); pc < 0x1000 || pc >= end {
			tb.Fatalf("benchmark program left its loop: PC = 0x%06X", pc)
		}
	}
	return cpu
}

// BenchmarkStep measures one instruction of the benchmark loop per
// iteration.
func BenchmarkStep(b *testing.B) {
	cpu := newBenchCPU(b, benchProgram)
	b.ResetTimer()
	for range b.N {
		cpu.Step()
	}
}

// benchGroups are loops that each exercise one group of instructions, to
// show changes that benchProgram does not cover or averages out. Registers
// and pointers are reloaded in each pass where the results or addresses
// would otherwise drift.
var benchGroups = []struct {
	name    string
	program []uint16
}{
	{"RegLong", []uint16{
		0x223C, 0x1234, 0x5678, // MOVE.L  #$12345678,D1
		0xD081,                 // ADD.L   D1,D0
		0x9481,                 // SUB.L   D1,D2
		0xC681,                 // AND.L   D1,D3
		0x8881,                 // OR.L    D1,D4
		0xB385,                 // EOR.L   D1,D5
		0xB081,                 // CMP.L   D1,D0
		0x0686, 0x0001, 0x0001, // ADDI.L  #$00010001,D6
		0xD5C1, // ADDA.L  D1,A2
		0x2E00, // MOVE.L  D0,D7
		0x4686, // NOT.L   D6
		0x60E0, // BRA.S   $1000
	}},
	{"MemMove", []uint16{
		0x41F9, 0x0000, 0x8000, // LEA     $8000.L,A0
		0x43F9, 0x0000, 0x9000, // LEA     $9000.L,A1
		0x7404,         // MOVEQ   #4,D2
		0x22D8,         // MOVE.L  (A0)+,(A1)+
		0x1028, 0x0004, // MOVE.B  4(A0),D0
		0x2239, 0x0000, 0x8000, // MOVE.L  $8000.L,D1
		0x3301,         // MOVE.W  D1,-(A1)
		0x3630, 0x2002, // MOVE.W  2(A0,D2.W),D3
		0x23C1, 0x0000, 0x8010, // MOVE.L  D1,$8010.L
		0x4A50, // TST.W   (A0)
		0xB290, // CMP.L   (A0),D1
		0x60D4, // BRA.S   $1000
	}},
	{"MemRMW", []uint16{
		0x41F9, 0x0000, 0x8000, // LEA     $8000.L,A0
		0x5250,         // ADDQ.W  #1,(A0)
		0xD190,         // ADD.L   D0,(A0)
		0x0050, 0x0101, // ORI.W   #$0101,(A0)
		0x08D0, 0x0003, // BSET    #3,(A0)
		0x4228, 0x0004, // CLR.B   4(A0)
		0x4468, 0x0004, // NEG.W   4(A0)
		0xE0D0, // ASR.W   (A0)
		0x4690, // NOT.L   (A0)
		0x60E0, // BRA.S   $1000
	}},
	{"MOVEM", []uint16{
		0x41F9, 0x0000, 0x8000, // LEA     $8000.L,A0
		0x48E7, 0xFFFE, // MOVEM.L D0-D7/A0-A6,-(A7)
		0x4CDF, 0x7FFF, // MOVEM.L (A7)+,D0-D7/A0-A6
		0x4890, 0x000F, // MOVEM.W D0-D3,(A0)
		0x4C90, 0x000F, // MOVEM.W (A0),D0-D3
		0x4CD0, 0x0030, // MOVEM.L (A0),D4-D5
		0x60E4, // BRA.S   $1000
	}},
	{"Shift", []uint16{
		0x203C, 0x1234, 0x5678, // MOVE.L  #$12345678,D0
		0x7211, // MOVEQ   #17,D1
		0xE180, // ASL.L   #8,D0
		0xE2A0, // ASR.L   D1,D0
		0xE948, // LSL.W   #4,D0
		0xE2A8, // LSR.L   D1,D0
		0xE358, // ROL.W   #1,D0
		0xE990, // ROXL.L  #4,D0
		0xE270, // ROXR.W  D1,D0
		0x60E8, // BRA.S   $1000
	}},
	{"MulDiv", []uint16{
		0x203C, 0x0012, 0x3456, // MOVE.L  #$00123456,D0
		0x243C, 0xFFED, 0xCBAA, // MOVE.L  #$FFEDCBAA,D2
		0x323C, 0x0123, // MOVE.W  #$0123,D1
		0x80C1, // DIVU    D1,D0
		0x85C1, // DIVS    D1,D2
		0xC7C1, // MULS    D1,D3
		0x60E8, // BRA.S   $1000
	}},
	{"Branch", []uint16{
		0x7000,                 // MOVEQ   #0,D0
		0x6602,                 // BNE.S   $1006 (not taken)
		0x6702,                 // BEQ.S   $1008 (taken)
		0x4E71,                 // NOP (skipped)
		0x4EB9, 0x0000, 0x1016, // JSR     $1016.L
		0x6106, // BSR.S   $1016
		0x4A00, // TST.B   D0
		0x60EC, // BRA.S   $1000
		0x4E71, // NOP (skipped)
		0x4E75, // RTS
	}},
	// D0.W steps through all 65536 values in a scrambled order, so the
	// condition codes do not settle into a short repeating pattern.
	{"RandomData", []uint16{
		0x41F9, 0x0000, 0x8000, // LEA     $8000.L,A0
		0xC0FC, 0x6255, // MULU    #$6255,D0
		0x0680, 0x0000, 0x3619, // ADDI.L  #$00003619,D0
		0x2200, // MOVE.L  D0,D1
		0x3600, // MOVE.W  D0,D3
		0xB150, // EOR.W   D0,(A0)
		0x4650, // NOT.W   (A0)
		0x4A40, // TST.W   D0
		0x1400, // MOVE.B  D0,D2
		0xD840, // ADD.W   D0,D4
		0x9A80, // SUB.L   D0,D5
		0xB840, // CMP.W   D0,D4
		0x60DC, // BRA.S   $1000
	}},
}

// BenchmarkStepGroup measures one instruction per iteration, averaged over
// the loop of each group.
func BenchmarkStepGroup(b *testing.B) {
	for _, g := range benchGroups {
		b.Run(g.name, func(b *testing.B) {
			cpu := newBenchCPU(b, g.program)
			b.ResetTimer()
			for range b.N {
				cpu.Step()
			}
		})
	}
}
