package m68k

import "testing"

// setIPLCPU builds a CPU executing NOPs at 0x1000 with the level-2 autovector
// (vector 26, offset 0x68) pointing at a NOP handler at 0x2000, and the status
// register set to sr. Used to observe whether SetIPL causes the level-2
// interrupt to be taken on the next Step.
func setIPLCPU(sr uint16) (*CPU, *testBus) {
	bus := &testBus{}
	fillNOPs(bus, 0x1000, 8)
	fillNOPs(bus, 0x2000, 8)
	bus.Write32(0x68, 0x2000) // vector 26 = level 2 autovector -> handler
	cpu := &CPU{bus: bus}
	cpu.SetState(Registers{PC: 0x1000, SR: sr, SSP: 0x10000})
	return cpu, bus
}

// TestSetIPLLevelSensitive verifies that SetIPL drives the IPL2-IPL0 inputs as
// a level: a level above the mask is taken, and a level lowered back below the
// mask (including to 0) before the CPU services it is not taken. This mirrors
// the M68000 User's Manual Sec 3.5 (encoded level, level 0 = no request) and
// Sec 6.3.2 (pending level compared to the SR mask between instructions).
func TestSetIPLLevelSensitive(t *testing.T) {
	// Asserted level above the mask is taken: SetIPL(2) with SR mask 0 jumps
	// into the level-2 autovector handler at 0x2000.
	t.Run("asserted level is taken", func(t *testing.T) {
		cpu, _ := setIPLCPU(0x2000) // supervisor, mask 0
		cpu.SetIPL(2, nil)
		cpu.Step()
		if pc := cpu.Registers().PC; pc < 0x2000 || pc > 0x2010 {
			t.Errorf("PC = 0x%06X, want interrupt handler near 0x2000", pc)
		}
		if m := (cpu.Registers().SR >> 8) & 7; m != 2 {
			t.Errorf("SR mask = %d, want 2 (set to acknowledged level)", m)
		}
	})

	// Withdrawal: a request lowered back to 0 before the masked CPU services
	// it must not be taken (level 0 = no interrupt requested). The next Step
	// executes the NOP at 0x1000 instead of jumping to the handler.
	t.Run("withdrawn before service is not taken", func(t *testing.T) {
		cpu, _ := setIPLCPU(0x2000) // supervisor, mask 0
		cpu.SetIPL(2, nil)
		cpu.SetIPL(0, nil)
		cpu.Step()
		if pc := cpu.Registers().PC; pc != 0x1002 {
			t.Errorf("PC = 0x%06X, want 0x1002 (NOP executed, no interrupt)", pc)
		}
	})

	// Lowering to a level at or below the mask is honored: SetIPL(5) then
	// SetIPL(2) with mask 3 leaves level 2, which does not exceed the mask, so
	// nothing is taken. A raise-only latch would keep level 5 and wrongly fire.
	t.Run("lowered level at or below mask is not taken", func(t *testing.T) {
		cpu, _ := setIPLCPU(0x2300) // supervisor, mask 3
		cpu.SetIPL(5, nil)
		cpu.SetIPL(2, nil)
		cpu.Step()
		if pc := cpu.Registers().PC; pc != 0x1002 {
			t.Errorf("PC = 0x%06X, want 0x1002 (level 2 <= mask 3, no interrupt)", pc)
		}
	})
}

// TestSTOPResumesAfterInterrupt verifies that an interrupt taken while the
// CPU is stopped pushes the address of the instruction after STOP, so RTE
// continues past the STOP instead of stopping again (M68000 PRM, STOP).
func TestSTOPResumesAfterInterrupt(t *testing.T) {
	cpu, bus := setIPLCPU(0x2000)
	bus.Write16(0x1000, 0x4E72) // STOP #$2000
	bus.Write16(0x1002, 0x2000)
	bus.Write16(0x2000, 0x4E73) // RTE
	cpu.loadQueue(0x1000)       // the program is written after SetState
	cpu.Step()
	if pc := cpu.Registers().PC; pc != 0x1004 {
		t.Fatalf("PC after STOP = 0x%06X, want 0x001004", pc)
	}
	cpu.Step()
	if pc := cpu.Registers().PC; pc != 0x1004 {
		t.Fatalf("PC while stopped = 0x%06X, want 0x001004", pc)
	}
	cpu.SetIPL(2, nil)
	cpu.Step()
	if pc := cpu.Registers().PC; pc != 0x2000 {
		t.Fatalf("PC after interrupt = 0x%06X, want handler 0x002000", pc)
	}
	sp := cpu.Registers().A[7]
	if ret := bus.Read32(sp + 2); ret != 0x1004 {
		t.Errorf("stacked PC = 0x%06X, want 0x001004", ret)
	}
	cpu.SetIPL(0, nil)
	cpu.Step()
	if pc := cpu.Registers().PC; pc != 0x1004 {
		t.Errorf("PC after RTE = 0x%06X, want 0x001004", pc)
	}
}

// ackBus is a testBus that records interrupt acknowledge levels.
type ackBus struct {
	testBus
	acks []uint8
}

func (b *ackBus) AcknowledgeInterrupt(level uint8) {
	b.acks = append(b.acks, level)
}

// TestInterruptAcknowledge verifies that a bus implementing
// InterruptAcknowledger is told the level of each interrupt taken, and is
// not called for a request the mask holds off.
func TestInterruptAcknowledge(t *testing.T) {
	bus := &ackBus{}
	fillNOPs(&bus.testBus, 0x1000, 8)
	fillNOPs(&bus.testBus, 0x2000, 8)
	bus.Write32(0x78, 0x2000) // level 6 autovector
	bus.Write32(0, 0x10000)
	bus.Write32(4, 0x1000)
	cpu := New(bus)

	cpu.SetIPL(6, nil) // masked by SR $2700 after reset
	cpu.Step()
	if len(bus.acks) != 0 {
		t.Fatalf("acks = %v while masked, want none", bus.acks)
	}
	if pc := cpu.Registers().PC; pc != 0x1002 {
		t.Fatalf("PC = 0x%06X, want 0x001002", pc)
	}

	regs := cpu.Registers()
	regs.SR = 0x2000
	cpu.SetState(regs)
	cpu.SetIPL(6, nil)
	cpu.Step()
	if len(bus.acks) != 1 || bus.acks[0] != 6 {
		t.Fatalf("acks = %v, want [6]", bus.acks)
	}
	if pc := cpu.Registers().PC; pc != 0x2002 {
		t.Errorf("PC = 0x%06X, want 0x002002 (first handler NOP run)", pc)
	}
}

// TestZeroVector verifies that an exception or interrupt through a vector
// holding 0 jumps to address 0. The CPU does not test the vector's
// contents: vector 15 is a number an uninitialized peripheral supplies and
// vector 24 is taken when no device responds (M68000 User's Manual Sec
// 6.3.3, 6.3.4), so neither replaces a zero vector.
func TestZeroVector(t *testing.T) {
	t.Run("exception", func(t *testing.T) {
		for _, v15 := range []uint32{0, 0x3000} {
			bus := &testBus{}
			bus.Write16(0x1000, 0x4E40) // TRAP #0 (vector 32, left 0)
			bus.Write32(15*4, v15)      // uninitialized interrupt vector
			bus.Write32(24*4, 0x4000)   // spurious interrupt vector
			cpu := &CPU{bus: bus}
			cpu.SetState(Registers{PC: 0x1000, SR: 0x2700, SSP: 0x10000})
			cpu.Step()
			if cpu.Halted() {
				t.Fatalf("vector 15 = 0x%X: CPU halted", v15)
			}
			if pc := cpu.Registers().PC; pc != 0 {
				t.Errorf("vector 15 = 0x%X: PC = 0x%06X, want 0", v15, pc)
			}
		}
	})
	t.Run("interrupt", func(t *testing.T) {
		cpu, bus := setIPLCPU(0x2000)
		bus.Write32(0x68, 0)      // level 2 autovector
		bus.Write32(24*4, 0x4000) // spurious interrupt vector
		bus.Write32(15*4, 0x3000) // uninitialized interrupt vector
		bus.Write16(0, 0x4E71)    // NOP at the handler address 0
		cpu.SetIPL(2, nil)
		cpu.Step() // takes the interrupt and runs the first handler instruction
		if cpu.Halted() {
			t.Fatal("CPU halted")
		}
		if pc := cpu.Registers().PC; pc != 2 {
			t.Errorf("PC = 0x%06X, want 0x000002 (NOP at 0 run)", pc)
		}
	})
}
