package m68k

// Bus cycle level access. Every bus access is a word or byte bus cycle of 4
// clocks charged when it is made, so Cycles() read from a bus callback is
// the clock the access starts at. Long accesses are two word cycles. The
// prefetch queue holds the instruction word (irq) and the word after it
// (irc); au is the address of the next prefetch. irq becomes the next
// instruction word at the final prefetch, which can come before the
// instruction's last write; ir keeps the executing instruction's word.

// Function codes (FC2-FC0) of a bus cycle.
const (
	fcUserData       uint8 = 1
	fcUserProgram    uint8 = 2
	fcSuperData      uint8 = 5
	fcSuperProgram   uint8 = 6
	fcInterruptAck   uint8 = 7
	busCycleClocks         = 4
	addressErrorBits       = 0x1F
)

// addressError is the panic value that aborts an instruction at a word or
// long access to an odd address. The access is not passed to the bus (AS is
// not asserted) but its bus cycle is charged.
type addressError struct {
	addr  uint32
	read  bool
	instr bool
	fc    uint8
}

// fcData returns the function code of a data access in the current mode.
func (c *CPU) fcData() uint8 {
	if c.reg.SR&flagS != 0 {
		return fcSuperData
	}
	return fcUserData
}

// fcProgram returns the function code of a program access in the current
// mode.
func (c *CPU) fcProgram() uint8 {
	if c.reg.SR&flagS != 0 {
		return fcSuperProgram
	}
	return fcUserProgram
}

// idle charges n internal clocks.
func (c *CPU) idle(n uint64) {
	c.cycles += n
}

// read16 runs a word read bus cycle.
func (c *CPU) read16(addr uint32, fc uint8, instr bool) uint16 {
	if addr&1 != 0 {
		c.cycles += busCycleClocks
		panic(addressError{addr: addr, read: true, instr: instr, fc: fc})
	}
	c.fc = fc
	v := c.bus.Read16(addr & 0xFFFFFF)
	c.cycles += busCycleClocks
	return v
}

// read8 runs a byte read bus cycle.
func (c *CPU) read8(addr uint32, fc uint8) uint8 {
	c.fc = fc
	v := c.bus.Read8(addr & 0xFFFFFF)
	c.cycles += busCycleClocks
	return v
}

// write16 runs a word write bus cycle.
func (c *CPU) write16(addr uint32, val uint16, fc uint8) {
	if addr&1 != 0 {
		c.cycles += busCycleClocks
		panic(addressError{addr: addr, fc: fc})
	}
	c.fc = fc
	c.bus.Write16(addr&0xFFFFFF, val)
	c.cycles += busCycleClocks
}

// write8 runs a byte write bus cycle.
func (c *CPU) write8(addr uint32, val uint8, fc uint8) {
	c.fc = fc
	c.bus.Write8(addr&0xFFFFFF, val)
	c.cycles += busCycleClocks
}

// readBus reads a data operand. A long is two word cycles, high word first.
func (c *CPU) readBus(sz size, addr uint32) uint32 {
	return c.readSpace(sz, addr, c.fcData())
}

// readProgram reads an operand from program space (PC relative modes).
func (c *CPU) readProgram(sz size, addr uint32) uint32 {
	return c.readSpace(sz, addr, c.fcProgram())
}

func (c *CPU) readSpace(sz size, addr uint32, fc uint8) uint32 {
	switch sz {
	case sizeByte:
		return uint32(c.read8(addr, fc))
	case sizeWord:
		return uint32(c.read16(addr, fc, false))
	}
	hi := c.read16(addr, fc, false)
	lo := c.read16(addr+2, fc, false)
	return uint32(hi)<<16 | uint32(lo)
}

// writeBus writes a data operand. A long is two word cycles, high word
// first.
func (c *CPU) writeBus(sz size, addr uint32, val uint32) {
	fc := c.fcData()
	switch sz {
	case sizeByte:
		c.write8(addr, uint8(val), fc)
	case sizeWord:
		c.write16(addr, uint16(val), fc)
	default:
		c.write16(addr, uint16(val>>16), fc)
		c.write16(addr+2, uint16(val), fc)
	}
}

// writeBusLowFirst writes a data operand with a long as two word cycles,
// low word first (predecrement destinations).
func (c *CPU) writeBusLowFirst(sz size, addr uint32, val uint32) {
	if sz != sizeLong {
		c.writeBus(sz, addr, val)
		return
	}
	fc := c.fcData()
	c.write16(addr+2, uint16(val), fc)
	c.write16(addr, uint16(val>>16), fc)
}

// fetchPC takes the extension word from the prefetch queue and refills the
// queue with a program read.
func (c *CPU) fetchPC() uint16 {
	v := c.irc
	c.refill()
	return v
}

// fetchPCLong takes two extension words from the prefetch queue.
func (c *CPU) fetchPCLong() uint32 {
	hi := c.fetchPC()
	lo := c.fetchPC()
	return uint32(hi)<<16 | uint32(lo)
}

// refill reads the word at au into irc. Every instruction runs it, so the
// bus cycle is made here rather than through read16, which is left the odd
// address case.
func (c *CPU) refill() {
	au := c.au
	fc := c.fcProgram()
	if au&1 != 0 {
		c.read16(au, fc, true)
	}
	c.fc = fc
	c.irc = c.bus.Read16(au & 0xFFFFFF)
	c.cycles += busCycleClocks
	c.au = au + 2
	c.reg.PC = au
}

// prefetchNext is the final prefetch of an instruction: the next
// instruction word moves to ir and irc is refilled.
func (c *CPU) prefetchNext() {
	c.irq = c.irc
	c.refill()
	c.npDone = true
}

// jump starts a new instruction stream at addr: the first word is read
// into irc. The instruction's final prefetch then completes the queue. An
// odd addr faults at that read with I/N clear in the status word
// (branches, jumps and returns).
func (c *CPU) jump(addr uint32) {
	c.au = addr
	c.irc = c.read16(c.au, c.fcProgram(), false)
	c.au += 2
	c.reg.PC = c.au - 2
}

// loadQueue fills the prefetch queue for the instruction at pc from the
// bus without charging clocks (state set from outside an instruction).
func (c *CPU) loadQueue(pc uint32) {
	c.irq = c.bus.Read16(pc & 0xFFFFFF)
	c.irc = c.bus.Read16((pc + 2) & 0xFFFFFF)
	c.au = pc + 4
}

// recoverFault turns an address error raised during an instruction into
// the address error exception. Any other panic is passed on. done is set
// when the instruction completed, which leaves nothing to recover.
func (c *CPU) recoverFault(done *bool) {
	if *done {
		return
	}
	r := recover()
	if r == nil {
		return
	}
	ae, ok := r.(addressError)
	if !ok {
		panic(r)
	}
	c.addressErrorException(ae)
}

// addressErrorException stacks the group 0 frame (M68000 User's Manual Sec
// 6.3.10): PC, SR, IR, the access address and a status word holding the
// upper bits of IR, R/W, I/N and the function code. The PC is faultPC, set
// by the instruction as it executes. An address error while doing this
// halts the CPU (double fault).
func (c *CPU) addressErrorException(ae addressError) {
	defer func() {
		r := recover()
		if r == nil {
			return
		}
		if _, ok := r.(addressError); ok {
			c.halted = true
			return
		}
		panic(r)
	}()

	status := c.irq &^ addressErrorBits
	if ae.read {
		status |= 1 << 4
	}
	if ae.instr {
		status |= 1 << 3
	}
	status |= uint16(ae.fc)

	oldSR := c.reg.SR
	if c.reg.SR&flagS == 0 {
		c.reg.USP = c.reg.A[7]
		c.reg.A[7] = c.reg.SSP
	}
	c.reg.SR = (c.reg.SR | flagS) &^ flagT
	c.stopped = false

	pc := c.faultPC
	c.idle(8)
	sp := c.reg.A[7] - 14
	c.reg.A[7] = sp
	fc := fcSuperData
	c.write16(sp+12, uint16(pc), fc)
	c.write16(sp+8, oldSR, fc)
	c.write16(sp+10, uint16(pc>>16), fc)
	c.write16(sp+6, c.irq, fc)
	c.write16(sp+4, uint16(ae.addr), fc)
	c.write16(sp, status, fc)
	c.write16(sp+2, uint16(ae.addr>>16), fc)
	c.vectorJump(vecAddressError)
}

// vectorJump reads the handler address from the vector and starts the
// handler: two vector reads, the first prefetch, two idle clocks and the
// second prefetch.
func (c *CPU) vectorJump(vector int) {
	fc := fcSuperData
	addr := uint32(vector) * 4
	hi := c.read16(addr, fc, false)
	lo := c.read16(addr+2, fc, false)
	target := uint32(hi)<<16 | uint32(lo)
	c.faultPC = target
	c.jump(target)
	c.idle(2)
	c.prefetchNext()
	c.reg.PC = c.au - 4
}
