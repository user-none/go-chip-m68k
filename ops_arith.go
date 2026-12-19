package m68k

import "math/bits"

func init() {
	registerADD()
	registerADDA()
	registerADDI()
	registerADDQ()
	registerADDX()
	registerSUB()
	registerSUBA()
	registerSUBI()
	registerSUBQ()
	registerSUBX()
	registerCMP()
	registerCMPA()
	registerCMPI()
	registerCMPM()
	registerMULU()
	registerMULS()
	registerDIVU()
	registerDIVS()
	registerNEG()
	registerNEGX()
	registerCLR()
	registerEXT()
	registerCHK()
}

// sizeEncoding maps the standard 2-bit size field (bits 7-6) to Size.
func sizeEncoding(bits uint16) size {
	switch bits {
	case 0:
		return sizeByte
	case 1:
		return sizeWord
	case 2:
		return sizeLong
	}
	return 0
}

// eaRMWFunc reads a memory operand that is written back and returns its
// address and value.
type eaRMWFunc func(c *CPU, sz size) (addr, val uint32)

// makeEARMW returns a closure that computes a memory operand address and
// reads the operand, for instructions that write the result back to it.
// Internal clocks, extension words, increments and the PC stacked by an
// address error on the read follow makeEARead. Valid for the memory
// alterable modes.
func makeEARMW(mode, reg uint16) eaRMWFunc {
	switch mode {
	case 2:
		return func(c *CPU, sz size) (uint32, uint32) {
			a := c.reg.A[reg]
			return a, c.readBus(sz, a)
		}
	case 3:
		return func(c *CPU, sz size) (uint32, uint32) {
			a := c.reg.A[reg]
			if sz != sizeLong {
				c.reg.A[reg] += incSize(reg, sz)
				return a, c.readBus(sz, a)
			}
			v := c.readBus(sz, a)
			c.reg.A[reg] += 4
			return a, v
		}
	case 4:
		return func(c *CPU, sz size) (uint32, uint32) {
			c.idle(2)
			if sz != sizeLong {
				c.faultPC = c.au
			}
			c.reg.A[reg] -= incSize(reg, sz)
			a := c.reg.A[reg]
			return a, c.readBus(sz, a)
		}
	case 5:
		return func(c *CPU, sz size) (uint32, uint32) {
			disp := int16(c.fetchPC())
			a := uint32(int32(c.reg.A[reg]) + int32(disp))
			return a, c.readBus(sz, a)
		}
	case 6:
		return func(c *CPU, sz size) (uint32, uint32) {
			c.idle(2)
			ext := c.fetchPC()
			a := c.calcIndex(c.reg.A[reg], ext)
			return a, c.readBus(sz, a)
		}
	case 7:
		switch reg {
		case 0:
			return func(c *CPU, sz size) (uint32, uint32) {
				a := uint32(int32(int16(c.fetchPC())))
				c.faultPC = c.au - 2
				return a, c.readBus(sz, a)
			}
		case 1:
			return func(c *CPU, sz size) (uint32, uint32) {
				a := c.fetchPCLong()
				c.faultPC = c.au - 2
				return a, c.readBus(sz, a)
			}
		}
	}
	return nil
}

// --- ADD ---

// registerADD registers ADD <ea>,Dn and ADD Dn,<ea>.
// Encoding: 1101 DDD O SS eee eee
//
//	O=0: <ea>+Dn->Dn  O=1: Dn+<ea>-><ea>
func registerADD() {
	for dn := uint16(0); dn < 8; dn++ {
		for szBits := uint16(0); szBits < 3; szBits++ {
			// Direction 0: <ea>,Dn (all source EAs)
			for mode := uint16(0); mode < 8; mode++ {
				for reg := uint16(0); reg < 8; reg++ {
					if mode == 7 && reg > 4 {
						continue
					}
					// An direct only valid for Word/Long
					if mode == 1 && szBits == 0 {
						continue
					}
					opcode := 0xD000 | dn<<9 | szBits<<6 | mode<<3 | reg
					opcodeTable[opcode] = makeADDtoReg(dn, mode, reg)
				}
			}
			// Direction 1: Dn,<ea> (memory alterable only)
			for mode := uint16(2); mode < 8; mode++ {
				for reg := uint16(0); reg < 8; reg++ {
					if mode == 7 && reg > 1 {
						continue
					}
					opcode := 0xD000 | dn<<9 | (szBits+4)<<6 | mode<<3 | reg
					opcodeTable[opcode] = makeADDtoEA(dn, mode, reg)
				}
			}
		}
	}
}

// isMemSource reports whether a source mode reads memory (not a register
// or immediate).
func isMemSource(mode, reg uint16) bool {
	return mode >= 2 && !(mode == 7 && reg == 4)
}

// longIdle returns the internal clocks after the final prefetch of a long
// operation into a register: 2 with a memory source, 4 with a register or
// immediate source.
func longIdle(mode, reg uint16) uint64 {
	if isMemSource(mode, reg) {
		return 2
	}
	return 4
}

// finishIdle makes the final prefetch, then n internal clocks.
func (c *CPU) finishIdle(n uint64) {
	c.prefetchNext()
	c.idle(n)
}

// writeBackRMW makes the final prefetch, then writes a read-modify-write
// result back, a long low word first.
func (c *CPU) writeBackRMW(sz size, addr, val uint32) {
	c.prefetchNext()
	c.writeBusLowFirst(sz, addr, val)
}

func makeADDtoReg(dn, mode, reg uint16) opFunc {
	read := makeEARead(mode, reg)
	li := longIdle(mode, reg)
	return func(c *CPU) {
		sz := sizeEncoding((c.ir >> 6) & 3)
		s := read(c, sz)
		d := c.reg.D[dn] & sz.Mask()
		result := s + d
		c.setFlagsAdd(s, d, result, sz)
		mask := sz.Mask()
		c.reg.D[dn] = (c.reg.D[dn] & ^mask) | (result & mask)
		if sz == sizeLong {
			c.finishIdle(li)
		}
	}
}

func makeADDtoEA(dn, mode, reg uint16) opFunc {
	rmw := makeEARMW(mode, reg)
	return func(c *CPU) {
		sz := sizeEncoding(((c.ir >> 6) & 7) - 4)
		a, d := rmw(c, sz)
		s := c.reg.D[dn] & sz.Mask()
		result := s + d
		c.setFlagsAdd(s, d, result, sz)
		c.writeBackRMW(sz, a, result)
	}
}

// --- ADDA ---

func registerADDA() {
	for an := uint16(0); an < 8; an++ {
		for _, szBit := range []uint16{3, 7} { // 3=Word, 7=Long
			for mode := uint16(0); mode < 8; mode++ {
				for reg := uint16(0); reg < 8; reg++ {
					if mode == 7 && reg > 4 {
						continue
					}
					opcode := 0xD000 | an<<9 | szBit<<6 | mode<<3 | reg
					opcodeTable[opcode] = makeADDA(an, mode, reg)
				}
			}
		}
	}
}

// addaIdle returns the internal clocks after the final prefetch of ADDA
// and SUBA: 4 for a word, as for a long from a register or immediate.
func addaIdle(sz size, mode, reg uint16) uint64 {
	if sz == sizeWord {
		return 4
	}
	return longIdle(mode, reg)
}

func makeADDA(an, mode, reg uint16) opFunc {
	read := makeEARead(mode, reg)
	return func(c *CPU) {
		sz := sizeWord
		if (c.ir>>6)&7 == 7 {
			sz = sizeLong
		}
		val := read(c, sz)
		if sz == sizeWord {
			val = uint32(int32(int16(val)))
		}
		c.reg.A[an] += val
		// ADDA does not affect condition codes
		c.finishIdle(addaIdle(sz, mode, reg))
	}
}

// --- ADDI ---

func registerADDI() {
	for szBits := uint16(0); szBits < 3; szBits++ {
		for mode := uint16(0); mode < 8; mode++ {
			if mode == 1 {
				continue
			}
			for reg := uint16(0); reg < 8; reg++ {
				if mode == 7 && reg > 1 {
					continue
				}
				opcode := 0x0600 | szBits<<6 | mode<<3 | reg
				opcodeTable[opcode] = makeADDI(mode, reg)
			}
		}
	}
}

// fetchImm takes the immediate operand of an immediate instruction from
// the instruction stream. An address error after it stacks the address
// past the immediate.
func (c *CPU) fetchImm(sz size) uint32 {
	var v uint32
	if sz == sizeLong {
		v = c.fetchPCLong()
	} else {
		v = uint32(c.fetchPC()) & sz.Mask()
	}
	c.faultPC = c.au - 2
	return v
}

func makeADDI(mode, reg uint16) opFunc {
	if mode == 0 {
		return func(c *CPU) {
			sz := sizeEncoding((c.ir >> 6) & 3)
			imm := c.fetchImm(sz)
			d := c.reg.D[reg] & sz.Mask()
			result := imm + d
			c.setFlagsAdd(imm, d, result, sz)
			mask := sz.Mask()
			c.reg.D[reg] = (c.reg.D[reg] & ^mask) | (result & mask)
			if sz == sizeLong {
				c.finishIdle(4)
			}
		}
	}
	rmw := makeEARMW(mode, reg)
	return func(c *CPU) {
		sz := sizeEncoding((c.ir >> 6) & 3)
		imm := c.fetchImm(sz)
		a, d := rmw(c, sz)
		result := imm + d
		c.setFlagsAdd(imm, d, result, sz)
		c.writeBackRMW(sz, a, result)
	}
}

// --- ADDQ ---

func registerADDQ() {
	for data := uint16(0); data < 8; data++ {
		for szBits := uint16(0); szBits < 3; szBits++ {
			for mode := uint16(0); mode < 8; mode++ {
				for reg := uint16(0); reg < 8; reg++ {
					if mode == 7 && reg > 1 {
						continue
					}
					// Byte size not valid for An
					if mode == 1 && szBits == 0 {
						continue
					}
					opcode := 0x5000 | data<<9 | szBits<<6 | mode<<3 | reg
					opcodeTable[opcode] = makeADDQ(data, mode, reg)
				}
			}
		}
	}
}

func makeADDQ(data, mode, reg uint16) opFunc {
	imm := uint32(data)
	if imm == 0 {
		imm = 8
	}
	if mode == 0 {
		return func(c *CPU) {
			sz := sizeEncoding((c.ir >> 6) & 3)
			d := c.reg.D[reg] & sz.Mask()
			result := imm + d
			c.setFlagsAdd(imm, d, result, sz)
			mask := sz.Mask()
			c.reg.D[reg] = (c.reg.D[reg] & ^mask) | (result & mask)
			if sz == sizeLong {
				c.finishIdle(4)
			}
		}
	}
	if mode == 1 {
		return func(c *CPU) {
			// ADDQ to An: always 32-bit, no flags
			c.reg.A[reg] += imm
			c.finishIdle(4)
		}
	}
	rmw := makeEARMW(mode, reg)
	return func(c *CPU) {
		sz := sizeEncoding((c.ir >> 6) & 3)
		a, d := rmw(c, sz)
		result := imm + d
		c.setFlagsAdd(imm, d, result, sz)
		c.writeBackRMW(sz, a, result)
	}
}

// --- ADDX ---

func registerADDX() {
	for rx := uint16(0); rx < 8; rx++ {
		for ry := uint16(0); ry < 8; ry++ {
			for szBits := uint16(0); szBits < 3; szBits++ {
				// Dn,Dn
				opcodeTable[0xD100|rx<<9|szBits<<6|ry] = opADDXreg
				// -(Ax),-(Ay)
				opcodeTable[0xD108|rx<<9|szBits<<6|ry] = opADDXmem
			}
		}
	}
}

func opADDXreg(c *CPU) {
	rx := (c.ir >> 9) & 7
	sz := sizeEncoding((c.ir >> 6) & 3)
	ry := c.ir & 7

	s := c.reg.D[ry] & sz.Mask()
	d := c.reg.D[rx] & sz.Mask()
	x := uint32(0)
	if c.reg.SR&flagX != 0 {
		x = 1
	}
	result := d + s + x

	oldZ := c.reg.SR & flagZ
	c.setFlagsAdd(s, d, result, sz)
	// ADDX: Z flag only cleared, never set (preserves Z across multi-precision)
	if result&sz.Mask() == 0 {
		c.reg.SR = (c.reg.SR &^ flagZ) | oldZ
	}

	mask := sz.Mask()
	c.reg.D[rx] = (c.reg.D[rx] & ^mask) | (result & mask)

	if sz == sizeLong {
		c.finishIdle(4)
	}
}

// readPredec reads a -(An) operand of ADDX, SUBX. A byte or word
// decrements An before the read. A long is read low word first and An is
// decremented after both words, so a faulting read leaves An.
func (c *CPU) readPredec(r uint16, sz size) uint32 {
	if sz != sizeLong {
		c.reg.A[r] -= incSize(r, sz)
		return c.readBus(sz, c.reg.A[r])
	}
	a := c.reg.A[r]
	fc := c.fcData()
	lo := c.read16(a-2, fc, false)
	hi := c.read16(a-4, fc, false)
	c.reg.A[r] = a - 4
	return uint32(hi)<<16 | uint32(lo)
}

// readXOperands reads the -(Ay) source and -(Ax) destination of the ADDX,
// SUBX memory form after 2 internal clocks. An address error stacks the
// prefetch address.
func (c *CPU) readXOperands(rx, ry uint16, sz size) (s, d uint32) {
	c.idle(2)
	c.faultPC = c.au
	s = c.readPredec(ry, sz)
	d = c.readPredec(rx, sz)
	return s, d
}

// writeXResult writes the ADDX, SUBX memory result to (Ax). A long writes
// the low word, makes the final prefetch, then writes the high word; a
// byte or word makes the final prefetch before the write.
func (c *CPU) writeXResult(rx uint16, sz size, val uint32) {
	a := c.reg.A[rx]
	if sz != sizeLong {
		c.prefetchNext()
		c.writeBus(sz, a, val)
		return
	}
	fc := c.fcData()
	c.write16(a+2, uint16(val), fc)
	c.prefetchNext()
	c.write16(a, uint16(val>>16), fc)
}

func opADDXmem(c *CPU) {
	rx := (c.ir >> 9) & 7
	sz := sizeEncoding((c.ir >> 6) & 3)
	ry := c.ir & 7

	s, d := c.readXOperands(rx, ry, sz)
	x := uint32(0)
	if c.reg.SR&flagX != 0 {
		x = 1
	}
	result := d + s + x

	oldZ := c.reg.SR & flagZ
	c.setFlagsAdd(s, d, result, sz)
	if result&sz.Mask() == 0 {
		c.reg.SR = (c.reg.SR &^ flagZ) | oldZ
	}

	c.writeXResult(rx, sz, result)
}

// --- SUB ---

func registerSUB() {
	for dn := uint16(0); dn < 8; dn++ {
		for szBits := uint16(0); szBits < 3; szBits++ {
			// <ea>,Dn
			for mode := uint16(0); mode < 8; mode++ {
				for reg := uint16(0); reg < 8; reg++ {
					if mode == 7 && reg > 4 {
						continue
					}
					if mode == 1 && szBits == 0 {
						continue
					}
					opcode := 0x9000 | dn<<9 | szBits<<6 | mode<<3 | reg
					opcodeTable[opcode] = makeSUBtoReg(dn, mode, reg)
				}
			}
			// Dn,<ea>
			for mode := uint16(2); mode < 8; mode++ {
				for reg := uint16(0); reg < 8; reg++ {
					if mode == 7 && reg > 1 {
						continue
					}
					opcode := 0x9000 | dn<<9 | (szBits+4)<<6 | mode<<3 | reg
					opcodeTable[opcode] = makeSUBtoEA(dn, mode, reg)
				}
			}
		}
	}
}

func makeSUBtoReg(dn, mode, reg uint16) opFunc {
	read := makeEARead(mode, reg)
	li := longIdle(mode, reg)
	return func(c *CPU) {
		sz := sizeEncoding((c.ir >> 6) & 3)
		s := read(c, sz)
		d := c.reg.D[dn] & sz.Mask()
		result := d - s
		c.setFlagsSub(s, d, result, sz)
		mask := sz.Mask()
		c.reg.D[dn] = (c.reg.D[dn] & ^mask) | (result & mask)
		if sz == sizeLong {
			c.finishIdle(li)
		}
	}
}

func makeSUBtoEA(dn, mode, reg uint16) opFunc {
	rmw := makeEARMW(mode, reg)
	return func(c *CPU) {
		sz := sizeEncoding(((c.ir >> 6) & 7) - 4)
		a, d := rmw(c, sz)
		s := c.reg.D[dn] & sz.Mask()
		result := d - s
		c.setFlagsSub(s, d, result, sz)
		c.writeBackRMW(sz, a, result)
	}
}

// --- SUBA ---

func registerSUBA() {
	for an := uint16(0); an < 8; an++ {
		for _, szBit := range []uint16{3, 7} {
			for mode := uint16(0); mode < 8; mode++ {
				for reg := uint16(0); reg < 8; reg++ {
					if mode == 7 && reg > 4 {
						continue
					}
					opcode := 0x9000 | an<<9 | szBit<<6 | mode<<3 | reg
					opcodeTable[opcode] = makeSUBA(an, mode, reg)
				}
			}
		}
	}
}

func makeSUBA(an, mode, reg uint16) opFunc {
	read := makeEARead(mode, reg)
	return func(c *CPU) {
		sz := sizeWord
		if (c.ir>>6)&7 == 7 {
			sz = sizeLong
		}
		val := read(c, sz)
		if sz == sizeWord {
			val = uint32(int32(int16(val)))
		}
		c.reg.A[an] -= val
		c.finishIdle(addaIdle(sz, mode, reg))
	}
}

// --- SUBI ---

func registerSUBI() {
	for szBits := uint16(0); szBits < 3; szBits++ {
		for mode := uint16(0); mode < 8; mode++ {
			if mode == 1 {
				continue
			}
			for reg := uint16(0); reg < 8; reg++ {
				if mode == 7 && reg > 1 {
					continue
				}
				opcode := 0x0400 | szBits<<6 | mode<<3 | reg
				opcodeTable[opcode] = makeSUBI(mode, reg)
			}
		}
	}
}

func makeSUBI(mode, reg uint16) opFunc {
	if mode == 0 {
		return func(c *CPU) {
			sz := sizeEncoding((c.ir >> 6) & 3)
			imm := c.fetchImm(sz)
			d := c.reg.D[reg] & sz.Mask()
			result := d - imm
			c.setFlagsSub(imm, d, result, sz)
			mask := sz.Mask()
			c.reg.D[reg] = (c.reg.D[reg] & ^mask) | (result & mask)
			if sz == sizeLong {
				c.finishIdle(4)
			}
		}
	}
	rmw := makeEARMW(mode, reg)
	return func(c *CPU) {
		sz := sizeEncoding((c.ir >> 6) & 3)
		imm := c.fetchImm(sz)
		a, d := rmw(c, sz)
		result := d - imm
		c.setFlagsSub(imm, d, result, sz)
		c.writeBackRMW(sz, a, result)
	}
}

// --- SUBQ ---

func registerSUBQ() {
	for data := uint16(0); data < 8; data++ {
		for szBits := uint16(0); szBits < 3; szBits++ {
			for mode := uint16(0); mode < 8; mode++ {
				for reg := uint16(0); reg < 8; reg++ {
					if mode == 7 && reg > 1 {
						continue
					}
					if mode == 1 && szBits == 0 {
						continue
					}
					opcode := 0x5100 | data<<9 | szBits<<6 | mode<<3 | reg
					opcodeTable[opcode] = makeSUBQ(data, mode, reg)
				}
			}
		}
	}
}

func makeSUBQ(data, mode, reg uint16) opFunc {
	imm := uint32(data)
	if imm == 0 {
		imm = 8
	}
	if mode == 0 {
		return func(c *CPU) {
			sz := sizeEncoding((c.ir >> 6) & 3)
			d := c.reg.D[reg] & sz.Mask()
			result := d - imm
			c.setFlagsSub(imm, d, result, sz)
			mask := sz.Mask()
			c.reg.D[reg] = (c.reg.D[reg] & ^mask) | (result & mask)
			if sz == sizeLong {
				c.finishIdle(4)
			}
		}
	}
	if mode == 1 {
		return func(c *CPU) {
			c.reg.A[reg] -= imm
			c.finishIdle(4)
		}
	}
	rmw := makeEARMW(mode, reg)
	return func(c *CPU) {
		sz := sizeEncoding((c.ir >> 6) & 3)
		a, d := rmw(c, sz)
		result := d - imm
		c.setFlagsSub(imm, d, result, sz)
		c.writeBackRMW(sz, a, result)
	}
}

// --- SUBX ---

func registerSUBX() {
	for rx := uint16(0); rx < 8; rx++ {
		for ry := uint16(0); ry < 8; ry++ {
			for szBits := uint16(0); szBits < 3; szBits++ {
				opcodeTable[0x9100|rx<<9|szBits<<6|ry] = opSUBXreg
				opcodeTable[0x9108|rx<<9|szBits<<6|ry] = opSUBXmem
			}
		}
	}
}

func opSUBXreg(c *CPU) {
	rx := (c.ir >> 9) & 7
	sz := sizeEncoding((c.ir >> 6) & 3)
	ry := c.ir & 7

	s := c.reg.D[ry] & sz.Mask()
	d := c.reg.D[rx] & sz.Mask()
	x := uint32(0)
	if c.reg.SR&flagX != 0 {
		x = 1
	}
	result := d - s - x

	oldZ := c.reg.SR & flagZ
	c.setFlagsSub(s, d, result, sz)
	// SUBX: Z flag only cleared, never set (preserves Z across multi-precision)
	if result&sz.Mask() == 0 {
		c.reg.SR = (c.reg.SR &^ flagZ) | oldZ
	}

	mask := sz.Mask()
	c.reg.D[rx] = (c.reg.D[rx] & ^mask) | (result & mask)

	if sz == sizeLong {
		c.finishIdle(4)
	}
}

func opSUBXmem(c *CPU) {
	rx := (c.ir >> 9) & 7
	sz := sizeEncoding((c.ir >> 6) & 3)
	ry := c.ir & 7

	s, d := c.readXOperands(rx, ry, sz)
	x := uint32(0)
	if c.reg.SR&flagX != 0 {
		x = 1
	}
	result := d - s - x

	oldZ := c.reg.SR & flagZ
	c.setFlagsSub(s, d, result, sz)
	if result&sz.Mask() == 0 {
		c.reg.SR = (c.reg.SR &^ flagZ) | oldZ
	}

	c.writeXResult(rx, sz, result)
}

// --- CMP ---

func registerCMP() {
	for dn := uint16(0); dn < 8; dn++ {
		for szBits := uint16(0); szBits < 3; szBits++ {
			for mode := uint16(0); mode < 8; mode++ {
				for reg := uint16(0); reg < 8; reg++ {
					if mode == 7 && reg > 4 {
						continue
					}
					if mode == 1 && szBits == 0 {
						continue
					}
					opcode := 0xB000 | dn<<9 | szBits<<6 | mode<<3 | reg
					opcodeTable[opcode] = makeCMP(dn, mode, reg)
				}
			}
		}
	}
}

func makeCMP(dn, mode, reg uint16) opFunc {
	read := makeEARead(mode, reg)
	return func(c *CPU) {
		sz := sizeEncoding((c.ir >> 6) & 3)
		s := read(c, sz)
		d := c.reg.D[dn] & sz.Mask()
		result := d - s
		c.setFlagsCmp(s, d, result, sz)
		// A long compare takes 2 internal clocks after the final prefetch.
		if sz == sizeLong {
			c.finishIdle(2)
		}
	}
}

// --- CMPA ---

func registerCMPA() {
	for an := uint16(0); an < 8; an++ {
		for _, szBit := range []uint16{3, 7} {
			for mode := uint16(0); mode < 8; mode++ {
				for reg := uint16(0); reg < 8; reg++ {
					if mode == 7 && reg > 4 {
						continue
					}
					opcode := 0xB000 | an<<9 | szBit<<6 | mode<<3 | reg
					opcodeTable[opcode] = makeCMPA(an, mode, reg)
				}
			}
		}
	}
}

func makeCMPA(an, mode, reg uint16) opFunc {
	read := makeEARead(mode, reg)
	return func(c *CPU) {
		sz := sizeWord
		if (c.ir>>6)&7 == 7 {
			sz = sizeLong
		}
		val := read(c, sz)
		if sz == sizeWord {
			val = uint32(int32(int16(val)))
		}
		d := c.reg.A[an]
		result := d - val
		c.setFlagsCmp(val, d, result, sizeLong)
		// 2 internal clocks after the final prefetch.
		c.finishIdle(2)
	}
}

// --- CMPI ---

func registerCMPI() {
	for szBits := uint16(0); szBits < 3; szBits++ {
		for mode := uint16(0); mode < 8; mode++ {
			if mode == 1 {
				continue
			}
			for reg := uint16(0); reg < 8; reg++ {
				if mode == 7 && reg > 1 {
					continue
				}
				opcode := 0x0C00 | szBits<<6 | mode<<3 | reg
				opcodeTable[opcode] = makeCMPI(mode, reg)
			}
		}
	}
}

func makeCMPI(mode, reg uint16) opFunc {
	if mode == 0 {
		return func(c *CPU) {
			sz := sizeEncoding((c.ir >> 6) & 3)
			imm := c.fetchImm(sz)
			d := c.reg.D[reg] & sz.Mask()
			result := d - imm
			c.setFlagsCmp(imm, d, result, sz)
			if sz == sizeLong {
				c.finishIdle(2)
			}
		}
	}
	read := makeEARead(mode, reg)
	return func(c *CPU) {
		sz := sizeEncoding((c.ir >> 6) & 3)
		imm := c.fetchImm(sz)
		d := read(c, sz)
		result := d - imm
		c.setFlagsCmp(imm, d, result, sz)
	}
}

// --- CMPM ---

func registerCMPM() {
	for ax := uint16(0); ax < 8; ax++ {
		for ay := uint16(0); ay < 8; ay++ {
			for szBits := uint16(0); szBits < 3; szBits++ {
				opcode := 0xB108 | ax<<9 | szBits<<6 | ay
				opcodeTable[opcode] = opCMPM
			}
		}
	}
}

func opCMPM(c *CPU) {
	sz := sizeEncoding((c.ir >> 6) & 3)
	ay := c.ir & 7
	ax := (c.ir >> 9) & 7

	// An address error stacks the prefetch address. A fault on the (Ay)+
	// read leaves Ay advanced by the operand size (by 2 for a long); a
	// fault on the (Ax)+ read leaves Ax unchanged.
	c.faultPC = c.au
	a := c.reg.A[ay]
	var s uint32
	if sz == sizeLong {
		c.reg.A[ay] += 2
		s = c.readBus(sz, a)
		c.reg.A[ay] += 2
	} else {
		c.reg.A[ay] += incSize(ay, sz)
		s = c.readBus(sz, a)
	}
	d := c.readBus(sz, c.reg.A[ax])
	c.reg.A[ax] += incSize(ax, sz)
	result := d - s
	c.setFlagsCmp(s, d, result, sz)
}

// --- MULU ---

func registerMULU() {
	for dn := uint16(0); dn < 8; dn++ {
		for mode := uint16(0); mode < 8; mode++ {
			if mode == 1 {
				continue
			}
			for reg := uint16(0); reg < 8; reg++ {
				if mode == 7 && reg > 4 {
					continue
				}
				opcode := 0xC0C0 | dn<<9 | mode<<3 | reg
				opcodeTable[opcode] = makeMULU(dn, mode, reg)
			}
		}
	}
}

// mulCycles returns the MULU/MULS execution time, 38 + 2n clocks (M68000
// User's Manual Table 8-4 note). For MULU n is the number of 1 bits in
// the source; for MULS it is the number of 10 or 01 bit pairs in the
// source with a 0 appended below its LSB.
func mulCycles(src uint16, signed bool) uint64 {
	if signed {
		src ^= src << 1
	}
	return 38 + 2*uint64(bits.OnesCount16(src))
}

// makeMULU: <ea read>, final prefetch, then the rest of mulCycles as one
// idle run.
func makeMULU(dn, mode, reg uint16) opFunc {
	read := makeEARead(mode, reg)
	return func(c *CPU) {
		s := read(c, sizeWord)
		d := c.reg.D[dn] & 0xFFFF
		result := s * d
		c.reg.D[dn] = result
		c.setFlagsLogical(result, sizeLong)
		c.finishIdle(mulCycles(uint16(s), false) - busCycleClocks)
	}
}

// --- MULS ---

func registerMULS() {
	for dn := uint16(0); dn < 8; dn++ {
		for mode := uint16(0); mode < 8; mode++ {
			if mode == 1 {
				continue
			}
			for reg := uint16(0); reg < 8; reg++ {
				if mode == 7 && reg > 4 {
					continue
				}
				opcode := 0xC1C0 | dn<<9 | mode<<3 | reg
				opcodeTable[opcode] = makeMULS(dn, mode, reg)
			}
		}
	}
}

// makeMULS: same bus sequence as makeMULU.
func makeMULS(dn, mode, reg uint16) opFunc {
	read := makeEARead(mode, reg)
	return func(c *CPU) {
		src := uint16(read(c, sizeWord))
		s := int32(int16(src))
		d := int32(int16(c.reg.D[dn] & 0xFFFF))
		result := uint32(s * d)
		c.reg.D[dn] = result
		c.setFlagsLogical(result, sizeLong)
		c.finishIdle(mulCycles(src, true) - busCycleClocks)
	}
}

// --- DIVU ---

func registerDIVU() {
	for dn := uint16(0); dn < 8; dn++ {
		for mode := uint16(0); mode < 8; mode++ {
			if mode == 1 {
				continue
			}
			for reg := uint16(0); reg < 8; reg++ {
				if mode == 7 && reg > 4 {
					continue
				}
				opcode := 0x80C0 | dn<<9 | mode<<3 | reg
				opcodeTable[opcode] = makeDIVU(dn, mode, reg)
			}
		}
	}
}

// divuCycles returns the DIVU execution time. The manual gives only the
// maximum (Table 8-4). An overflow (dividend high word >= divisor) takes
// 10 clocks. Otherwise the time is 136 clocks less a cost per step of a
// 16-step restoring division: 4 when the remainder's top bit shifts out,
// 2 when the shifted remainder is >= the divisor. The last step costs
// nothing either way.
func divuCycles(dividend, divisor uint32) uint64 {
	if dividend>>16 >= divisor {
		return 10
	}
	r := dividend >> 16
	cycles := uint64(136)
	for i := 15; i > 0; i-- {
		carry := r&0x8000 != 0
		r = (r<<1 | (dividend>>uint(i))&1) & 0x1FFFF
		if carry {
			r -= divisor
			cycles -= 4
		} else if r >= divisor {
			r -= divisor
			cycles -= 2
		}
	}
	return cycles
}

// divsCycles returns the DIVS execution time. The manual gives only the
// maximum (Table 8-4). An overflow found before dividing (|dividend| high
// word >= |divisor|) takes 16 clocks, 18 with a negative dividend.
// Otherwise the time is 150 clocks, plus 2 for a negative divisor only, 6
// for a negative dividend only, 4 for both, less 2 for each 1 in bits 15-1
// of |dividend| / |divisor|. A quotient of -32768, the only case with bit
// 15 set and no overflow, is not verified.
func divsCycles(dividend, divisor int32) uint64 {
	ad, av := uint32(dividend), uint32(divisor)
	if dividend < 0 {
		ad = -ad
	}
	if divisor < 0 {
		av = -av
	}
	if ad>>16 >= av {
		if dividend < 0 {
			return 18
		}
		return 16
	}
	cycles := uint64(150)
	switch {
	case dividend < 0 && divisor < 0:
		cycles += 4
	case dividend < 0:
		cycles += 6
	case divisor < 0:
		cycles += 2
	}
	return cycles - 2*uint64(bits.OnesCount32((ad/av)&0xFFFE))
}

// divZeroIdle is the internal time of a divide by zero before the
// exception sequence: Table 8-14 gives 38 clocks plus EA, 34 of them taken
// by exception. The placement is not verified.
const divZeroIdle = 4

// makeDIVU: <ea read>, the rest of divuCycles as one idle run, then the
// final prefetch.
func makeDIVU(dn, mode, reg uint16) opFunc {
	read := makeEARead(mode, reg)
	return func(c *CPU) {
		divisor := read(c, sizeWord)
		if divisor == 0 {
			c.idle(divZeroIdle)
			c.exception(vecDivideByZero)
			return
		}
		dividend := c.reg.D[dn]
		quotient := dividend / divisor
		remainder := dividend % divisor
		if quotient > 0xFFFF {
			c.reg.SR |= flagV | flagN
			c.reg.SR &^= flagC | flagZ
		} else {
			c.reg.D[dn] = (remainder&0xFFFF)<<16 | (quotient & 0xFFFF)
			c.setFlagsLogical(quotient, sizeWord)
		}
		c.idle(divuCycles(dividend, divisor) - busCycleClocks)
	}
}

// --- DIVS ---

func registerDIVS() {
	for dn := uint16(0); dn < 8; dn++ {
		for mode := uint16(0); mode < 8; mode++ {
			if mode == 1 {
				continue
			}
			for reg := uint16(0); reg < 8; reg++ {
				if mode == 7 && reg > 4 {
					continue
				}
				opcode := 0x81C0 | dn<<9 | mode<<3 | reg
				opcodeTable[opcode] = makeDIVS(dn, mode, reg)
			}
		}
	}
}

// makeDIVS: same bus sequence as makeDIVU.
func makeDIVS(dn, mode, reg uint16) opFunc {
	read := makeEARead(mode, reg)
	return func(c *CPU) {
		divisor := int32(int16(read(c, sizeWord)))
		if divisor == 0 {
			c.idle(divZeroIdle)
			c.exception(vecDivideByZero)
			return
		}
		dividend := int32(c.reg.D[dn])
		quotient := dividend / divisor
		remainder := dividend % divisor
		if quotient > 32767 || quotient < -32768 {
			c.reg.SR |= flagV | flagN
			c.reg.SR &^= flagC | flagZ
		} else {
			c.reg.D[dn] = uint32(remainder&0xFFFF)<<16 | uint32(quotient)&0xFFFF
			c.setFlagsLogical(uint32(quotient), sizeWord)
		}
		c.idle(divsCycles(dividend, divisor) - busCycleClocks)
	}
}

// --- NEG ---

func registerNEG() {
	for szBits := uint16(0); szBits < 3; szBits++ {
		for mode := uint16(0); mode < 8; mode++ {
			if mode == 1 {
				continue
			}
			for reg := uint16(0); reg < 8; reg++ {
				if mode == 7 && reg > 1 {
					continue
				}
				opcode := 0x4400 | szBits<<6 | mode<<3 | reg
				opcodeTable[opcode] = makeNEG(mode, reg)
			}
		}
	}
}

func makeNEG(mode, reg uint16) opFunc {
	if mode == 0 {
		return func(c *CPU) {
			sz := sizeEncoding((c.ir >> 6) & 3)
			d := c.reg.D[reg] & sz.Mask()
			result := uint32(0) - d
			c.setFlagsSub(d, 0, result, sz)
			mask := sz.Mask()
			c.reg.D[reg] = (c.reg.D[reg] & ^mask) | (result & mask)
			if sz == sizeLong {
				c.finishIdle(2)
			}
		}
	}
	rmw := makeEARMW(mode, reg)
	return func(c *CPU) {
		sz := sizeEncoding((c.ir >> 6) & 3)
		a, d := rmw(c, sz)
		result := uint32(0) - d
		c.setFlagsSub(d, 0, result, sz)
		c.writeBackRMW(sz, a, result)
	}
}

// --- NEGX ---

func registerNEGX() {
	for szBits := uint16(0); szBits < 3; szBits++ {
		for mode := uint16(0); mode < 8; mode++ {
			if mode == 1 {
				continue
			}
			for reg := uint16(0); reg < 8; reg++ {
				if mode == 7 && reg > 1 {
					continue
				}
				opcode := 0x4000 | szBits<<6 | mode<<3 | reg
				opcodeTable[opcode] = makeNEGX(mode, reg)
			}
		}
	}
}

func makeNEGX(mode, reg uint16) opFunc {
	if mode == 0 {
		return func(c *CPU) {
			sz := sizeEncoding((c.ir >> 6) & 3)
			d := c.reg.D[reg] & sz.Mask()
			x := uint32(0)
			if c.reg.SR&flagX != 0 {
				x = 1
			}
			result := uint32(0) - d - x
			oldZ := c.reg.SR & flagZ
			c.setFlagsSub(d, 0, result, sz)
			if result&sz.Mask() == 0 {
				c.reg.SR = (c.reg.SR &^ flagZ) | oldZ
			}
			mask := sz.Mask()
			c.reg.D[reg] = (c.reg.D[reg] & ^mask) | (result & mask)
			if sz == sizeLong {
				c.finishIdle(2)
			}
		}
	}
	rmw := makeEARMW(mode, reg)
	return func(c *CPU) {
		sz := sizeEncoding((c.ir >> 6) & 3)
		a, d := rmw(c, sz)
		x := uint32(0)
		if c.reg.SR&flagX != 0 {
			x = 1
		}
		result := uint32(0) - d - x
		oldZ := c.reg.SR & flagZ
		c.setFlagsSub(d, 0, result, sz)
		if result&sz.Mask() == 0 {
			c.reg.SR = (c.reg.SR &^ flagZ) | oldZ
		}
		c.writeBackRMW(sz, a, result)
	}
}

// --- CLR ---

func registerCLR() {
	for szBits := uint16(0); szBits < 3; szBits++ {
		for mode := uint16(0); mode < 8; mode++ {
			if mode == 1 {
				continue
			}
			for reg := uint16(0); reg < 8; reg++ {
				if mode == 7 && reg > 1 {
					continue
				}
				opcode := 0x4200 | szBits<<6 | mode<<3 | reg
				opcodeTable[opcode] = makeCLR(mode, reg)
			}
		}
	}
}

func makeCLR(mode, reg uint16) opFunc {
	if mode == 0 {
		return func(c *CPU) {
			sz := sizeEncoding((c.ir >> 6) & 3)
			mask := sz.Mask()
			c.reg.D[reg] = c.reg.D[reg] & ^mask
			c.reg.SR &^= flagN | flagV | flagC
			c.reg.SR |= flagZ
			if sz == sizeLong {
				c.prefetchNext()
				c.idle(2)
			}
		}
	}
	// The operand is read, then the final prefetch, then the write; a
	// long is written low word first.
	rmw := makeEARMW(mode, reg)
	return func(c *CPU) {
		sz := sizeEncoding((c.ir >> 6) & 3)
		a, _ := rmw(c, sz)
		c.prefetchNext()
		c.reg.SR &^= flagN | flagV | flagC
		c.reg.SR |= flagZ
		c.writeBusLowFirst(sz, a, 0)
	}
}

// --- EXT ---

func registerEXT() {
	for dn := uint16(0); dn < 8; dn++ {
		// EXT.W (byte->word): opmode 010
		opcodeTable[0x4880|dn] = opEXTW
		// EXT.L (word->long): opmode 011
		opcodeTable[0x48C0|dn] = opEXTL
	}
}

func opEXTW(c *CPU) {
	dn := c.ir & 7
	val := uint32(int16(int8(c.reg.D[dn])))
	c.reg.D[dn] = (c.reg.D[dn] & 0xFFFF0000) | (val & 0xFFFF)
	c.setFlagsLogical(val, sizeWord)
}

func opEXTL(c *CPU) {
	dn := c.ir & 7
	val := uint32(int32(int16(c.reg.D[dn])))
	c.reg.D[dn] = val
	c.setFlagsLogical(val, sizeLong)
}

// --- CHK ---

// registerCHK registers CHK <ea>,Dn (word only on 68000).
// Encoding: 0100 DDD 110 MMM RRR
func registerCHK() {
	for dn := uint16(0); dn < 8; dn++ {
		for mode := uint16(0); mode < 8; mode++ {
			if mode == 1 {
				continue
			}
			for reg := uint16(0); reg < 8; reg++ {
				if mode == 7 && reg > 4 {
					continue
				}
				opcode := 0x4180 | dn<<9 | mode<<3 | reg
				opcodeTable[opcode] = makeCHK(dn, mode, reg)
			}
		}
	}
}

// chkTrapCycles returns the clocks a CHK trap takes beyond the 34 that
// exception charges, without the EA time. A trap takes 40 in total only
// for a negative value that is not above the bound and where bound - value
// fits in a signed word, and 38 for every other trap (Table 8-14 gives 40
// for all).
func chkTrapCycles(val, bound int16) uint64 {
	if val < 0 && val <= bound && int32(bound)-int32(val) <= 0x7FFF {
		return 6
	}
	return 4
}

// makeCHK: <ea read>, then without a trap 6 internal clocks and the final
// prefetch; with a trap chkTrapCycles internal clocks and the exception
// sequence, with no final prefetch.
func makeCHK(dn, mode, reg uint16) opFunc {
	read := makeEARead(mode, reg)
	return func(c *CPU) {
		bound := int16(read(c, sizeWord))
		val := int16(c.reg.D[dn] & 0xFFFF)
		if val < 0 {
			c.reg.SR &^= flagN | flagZ | flagV | flagC
			c.reg.SR |= flagN
			c.idle(chkTrapCycles(val, bound))
			c.exception(vecCHK)
			return
		}
		if val > bound {
			c.reg.SR &^= flagN | flagZ | flagV | flagC
			c.idle(chkTrapCycles(val, bound))
			c.exception(vecCHK)
			return
		}
		// No trap: N, Z, V and C are clear and X is kept (the manual
		// leaves Z, V and C undefined). A value of 0 is not verified.
		c.reg.SR &^= flagN | flagZ | flagV | flagC
		c.idle(6)
	}
}
