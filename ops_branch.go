package m68k

func init() {
	registerBcc()
	registerBRA()
	registerBSR()
	registerDBcc()
	registerJMP()
	registerJSR()
	registerRTS()
	registerRTE()
	registerRTR()
	registerScc()
}

// --- Bcc ---

func registerBcc() {
	// Encoding: 0110 CCCC DDDDDDDD
	// CC = condition (2-15; 0=BRA, 1=BSR handled separately)
	// DD = 8-bit displacement (0 = 16-bit extension, FF = 32-bit extension on 020+)
	for cc := uint16(2); cc < 16; cc++ {
		for disp := uint16(0); disp < 256; disp++ {
			opcode := 0x6000 | cc<<8 | disp
			opcodeTable[opcode] = opBcc
		}
	}
}

// branchTarget returns the target of BRA, BSR and Bcc: the instruction
// address + 2 plus the 8-bit displacement, or the 16-bit displacement in
// irc when the 8-bit one is 0.
func (c *CPU) branchTarget() uint32 {
	disp := int32(int8(c.ir & 0xFF))
	if disp == 0 {
		disp = int32(int16(c.irc))
	}
	return uint32(int32(c.reg.PC) + disp)
}

// opBcc: taken `2K p p` (the new stream at the target; a word displacement
// is used from irc without refilling); not taken `4K p`, with a word
// displacement `4K p p`. An odd target faults at the first read with the
// instruction address + 2 stacked.
func opBcc(c *CPU) {
	cc := (c.ir >> 8) & 0xF
	if c.testCondition(cc) {
		target := c.branchTarget()
		c.idle(2)
		c.jump(target)
		return
	}
	c.idle(4)
	if c.ir&0xFF == 0 {
		c.refill()
	}
}

// --- BRA ---

func registerBRA() {
	for disp := uint16(0); disp < 256; disp++ {
		opcode := 0x6000 | disp
		opcodeTable[opcode] = opBRA
	}
}

// opBRA: `2K p p`, as a taken Bcc.
func opBRA(c *CPU) {
	target := c.branchTarget()
	c.idle(2)
	c.jump(target)
}

// --- BSR ---

func registerBSR() {
	for disp := uint16(0); disp < 256; disp++ {
		opcode := 0x6100 | disp
		opcodeTable[opcode] = opBSR
	}
}

// opBSR: `2K w w p p`: the return address is pushed high word first, then
// the new stream at the target. An odd target faults at the first read
// with the target stacked.
func opBSR(c *CPU) {
	target := c.branchTarget()
	ret := c.reg.PC
	if c.ir&0xFF == 0 {
		ret += 2
	}
	c.idle(2)
	c.reg.A[7] -= 4
	c.writeBus(sizeLong, c.reg.A[7], ret)
	c.faultPC = target
	c.jump(target)
}

// --- DBcc ---

func registerDBcc() {
	// Encoding: 0101 CCCC 1100 1DDD
	for cc := uint16(0); cc < 16; cc++ {
		for dn := uint16(0); dn < 8; dn++ {
			opcode := 0x50C8 | cc<<8 | dn
			opcodeTable[opcode] = opDBcc
		}
	}
}

// opDBcc: condition true `4K p p` (the displacement word is skipped by a
// refill); branch `2K p p` with the new stream at the instruction address
// + 2 plus the displacement in irc. An odd branch target faults at the
// first read with the instruction address + 4 stacked and Dn not yet
// written. For the counter expired case Table 8-9 gives 14(3/0); the
// placement used (2 internal clocks, a read at the branch target, the
// refill past the displacement, the final prefetch) is not validated.
func opDBcc(c *CPU) {
	cc := (c.ir >> 8) & 0xF
	dn := c.ir & 7

	if c.testCondition(cc) {
		c.idle(4)
		c.refill()
		return
	}

	c.idle(2)
	target := uint32(int32(c.reg.PC) + int32(int16(c.irc)))
	val := uint16(c.reg.D[dn]) - 1
	if val != 0xFFFF {
		c.faultPC = c.reg.PC + 2
		c.jump(target)
		c.reg.D[dn] = (c.reg.D[dn] & 0xFFFF0000) | uint32(val)
		return
	}
	c.reg.D[dn] = (c.reg.D[dn] & 0xFFFF0000) | uint32(val)
	c.read16(target, c.fcProgram(), false)
	c.refill()
}

// --- JMP ---

func registerJMP() {
	// Encoding: 0100 1110 11ss ssss (control addressing modes)
	for mode := uint16(2); mode < 8; mode++ {
		if mode == 3 || mode == 4 {
			continue
		}
		for reg := uint16(0); reg < 8; reg++ {
			if mode == 7 && reg > 3 {
				continue
			}
			opcode := 0x4EC0 | mode<<3 | reg
			opcodeTable[opcode] = makeJMP(mode, reg)
		}
	}
}

// makeCtrlTarget returns a closure computing the JMP / JSR target. The
// last extension word is used from irc without refilling; (xxx).L takes
// its high word with a refill. Internal clocks: (d16,An), (xxx).W and
// (d16,PC) 2, the index modes 6.
func makeCtrlTarget(mode, reg uint16) func(c *CPU) uint32 {
	switch mode {
	case 2:
		return func(c *CPU) uint32 { return c.reg.A[reg] }
	case 5:
		return func(c *CPU) uint32 {
			c.idle(2)
			return uint32(int32(c.reg.A[reg]) + int32(int16(c.irc)))
		}
	case 6:
		return func(c *CPU) uint32 {
			c.idle(6)
			return c.calcIndex(c.reg.A[reg], c.irc)
		}
	case 7:
		switch reg {
		case 0:
			return func(c *CPU) uint32 {
				c.idle(2)
				return uint32(int32(int16(c.irc)))
			}
		case 1:
			return func(c *CPU) uint32 {
				hi := c.fetchPC()
				return uint32(hi)<<16 | uint32(c.irc)
			}
		case 2:
			return func(c *CPU) uint32 {
				c.idle(2)
				return uint32(int32(c.reg.PC) + int32(int16(c.irc)))
			}
		case 3:
			return func(c *CPU) uint32 {
				c.idle(6)
				return c.calcIndex(c.reg.PC, c.irc)
			}
		}
	}
	return nil
}

// makeJMP: target, then the new stream `p p`. An odd target faults at the
// first read with the instruction address + 2 stacked.
func makeJMP(mode, reg uint16) opFunc {
	target := makeCtrlTarget(mode, reg)
	return func(c *CPU) {
		c.jump(target(c))
	}
}

// --- JSR ---

func registerJSR() {
	for mode := uint16(2); mode < 8; mode++ {
		if mode == 3 || mode == 4 {
			continue
		}
		for reg := uint16(0); reg < 8; reg++ {
			if mode == 7 && reg > 3 {
				continue
			}
			opcode := 0x4E80 | mode<<3 | reg
			opcodeTable[opcode] = makeJSR(mode, reg)
		}
	}
}

// makeJSR: target, the first read of the new stream, the return address
// pushed high word first, then the final prefetch (`p w w p`). An odd
// target faults at the first read with the return address stacked and
// nothing pushed.
func makeJSR(mode, reg uint16) opFunc {
	target := makeCtrlTarget(mode, reg)
	return func(c *CPU) {
		t := target(c)
		ret := c.reg.PC
		if mode != 2 {
			ret += 2
		}
		c.faultPC = ret
		c.jump(t)
		c.reg.A[7] -= 4
		c.writeBus(sizeLong, c.reg.A[7], ret)
	}
}

// --- RTS ---

func registerRTS() {
	opcodeTable[0x4E75] = opRTS
}

// opRTS: `r r p p`. An odd return address faults at the first read of the
// new stream, after the pop.
func opRTS(c *CPU) {
	c.jump(c.popLong())
}

// --- RTE ---

func registerRTE() {
	opcodeTable[0x4E73] = opRTE
}

func opRTE(c *CPU) {
	if !c.supervisor() {
		c.exception(vecPrivilegeViolation)
		return
	}

	// `r r r p p`: SR, PC high, PC low, then the new stream in the mode
	// of the new SR; a fault there stacks the new SR.
	sr := c.popWord()
	pc := c.popLong()
	c.setSR(sr)
	c.jump(pc)
}

// --- RTR ---

func registerRTR() {
	opcodeTable[0x4E77] = opRTR
}

func opRTR(c *CPU) {
	// `r r r p p`; a fault on the new stream stacks the new CCR.
	ccr := c.popWord()
	pc := c.popLong()
	c.setCCR(uint8(ccr))
	c.jump(pc)
}

// --- Scc ---

func registerScc() {
	// Encoding: 0101 CCCC 11ss ssss
	for cc := uint16(0); cc < 16; cc++ {
		for mode := uint16(0); mode < 8; mode++ {
			if mode == 1 {
				continue
			}
			for reg := uint16(0); reg < 8; reg++ {
				if mode == 7 && reg > 1 {
					continue
				}
				opcode := 0x50C0 | cc<<8 | mode<<3 | reg
				opcodeTable[opcode] = makeScc(mode, reg)
			}
		}
	}
}

func makeScc(mode, reg uint16) opFunc {
	if mode == 0 {
		return func(c *CPU) {
			cc := (c.ir >> 8) & 0xF
			// True: final prefetch then 2 internal clocks.
			if c.testCondition(cc) {
				c.reg.D[reg] = (c.reg.D[reg] & 0xFFFFFF00) | 0xFF
				c.finishIdle(2)
			} else {
				c.reg.D[reg] = c.reg.D[reg] & 0xFFFFFF00
			}
		}
	}
	// The memory form reads the operand before writing it.
	rmw := makeEARMW(mode, reg)
	return func(c *CPU) {
		cc := (c.ir >> 8) & 0xF
		a, _ := rmw(c, sizeByte)
		var v uint32
		if c.testCondition(cc) {
			v = 0xFF
		}
		c.writeBackRMW(sizeByte, a, v)
	}
}
