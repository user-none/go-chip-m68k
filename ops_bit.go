package m68k

func init() {
	registerBTST()
	registerBCHG()
	registerBCLR()
	registerBSET()
}

// Bit operations have two forms:
// Dynamic: 0000 DDD1 00tt teee (Dn specifies bit number)
// Static:  0000 1000 00tt teee + immediate word (bit number in extension)
// tt = 00:BTST, 01:BCHG, 10:BCLR, 11:BSET
// For Dn destination: operates on long (bit mod 32)
// For memory: operates on byte (bit mod 8)
//
// Bus sequences, after the static form's bit number word:
// BTST Dn: p 2K. BTST memory: <ea read> p; with an immediate operand
// p p 2K. BCHG, BSET Dn: p 2K for a bit number below 16, p 4K otherwise;
// BCLR Dn: p 4K and p 6K. BCHG, BCLR, BSET memory: <ea read> p w.

// bitRegIdle returns the internal clocks after the final prefetch of
// BCHG, BCLR or BSET on a data register.
func bitRegIdle(bitNum uint32, clr bool) uint64 {
	n := uint64(2)
	if clr {
		n = 4
	}
	if bitNum >= 16 {
		n += 2
	}
	return n
}

// --- BTST ---

func registerBTST() {
	// Dynamic form: BTST Dn,<ea> (includes immediate as source)
	for dn := uint16(0); dn < 8; dn++ {
		for mode := uint16(0); mode < 8; mode++ {
			if mode == 1 {
				continue
			}
			for reg := uint16(0); reg < 8; reg++ {
				if mode == 7 && reg > 4 {
					continue
				}
				opcode := 0x0100 | dn<<9 | mode<<3 | reg
				opcodeTable[opcode] = makeBTSTdyn(dn, mode, reg)
			}
		}
	}
	// Static form: BTST #imm,<ea>
	for mode := uint16(0); mode < 8; mode++ {
		if mode == 1 {
			continue
		}
		for reg := uint16(0); reg < 8; reg++ {
			if mode == 7 && reg > 3 {
				continue
			}
			opcode := 0x0800 | mode<<3 | reg
			opcodeTable[opcode] = makeBTSTstatic(mode, reg)
		}
	}
}

func makeBTSTdyn(dn, mode, reg uint16) opFunc {
	if mode == 0 {
		return func(c *CPU) {
			bitNum := c.reg.D[dn] & 31
			if c.reg.D[reg]&(1<<bitNum) == 0 {
				c.reg.SR |= flagZ
			} else {
				c.reg.SR &^= flagZ
			}
			c.finishIdle(2)
		}
	}
	read := makeEARead(mode, reg)
	// BTST Dn,#imm takes 10 clocks (p p 2K); Table 8-8 gives 4 + EA (8).
	imm := mode == 7 && reg == 4
	return func(c *CPU) {
		bitNum := c.reg.D[dn] & 7
		val := read(c, sizeByte)
		if val&(1<<bitNum) == 0 {
			c.reg.SR |= flagZ
		} else {
			c.reg.SR &^= flagZ
		}
		if imm {
			c.finishIdle(2)
		}
	}
}

func makeBTSTstatic(mode, reg uint16) opFunc {
	if mode == 0 {
		return func(c *CPU) {
			bitNum := uint32(c.fetchPC()&0xFF) & 31
			if c.reg.D[reg]&(1<<bitNum) == 0 {
				c.reg.SR |= flagZ
			} else {
				c.reg.SR &^= flagZ
			}
			c.finishIdle(2)
		}
	}
	read := makeEARead(mode, reg)
	return func(c *CPU) {
		bitNum := uint32(c.fetchPC()&0xFF) & 7
		val := read(c, sizeByte)
		if val&(1<<bitNum) == 0 {
			c.reg.SR |= flagZ
		} else {
			c.reg.SR &^= flagZ
		}
	}
}

// --- BCHG ---

func registerBCHG() {
	for dn := uint16(0); dn < 8; dn++ {
		for mode := uint16(0); mode < 8; mode++ {
			if mode == 1 {
				continue
			}
			for reg := uint16(0); reg < 8; reg++ {
				if mode == 7 && reg > 1 {
					continue
				}
				opcode := 0x0140 | dn<<9 | mode<<3 | reg
				opcodeTable[opcode] = makeBCHGdyn(dn, mode, reg)
			}
		}
	}
	for mode := uint16(0); mode < 8; mode++ {
		if mode == 1 {
			continue
		}
		for reg := uint16(0); reg < 8; reg++ {
			if mode == 7 && reg > 1 {
				continue
			}
			opcode := 0x0840 | mode<<3 | reg
			opcodeTable[opcode] = makeBCHGstatic(mode, reg)
		}
	}
}

func makeBCHGdyn(dn, mode, reg uint16) opFunc {
	if mode == 0 {
		return func(c *CPU) {
			bitNum := c.reg.D[dn] & 31
			mask := uint32(1) << bitNum
			if c.reg.D[reg]&mask == 0 {
				c.reg.SR |= flagZ
			} else {
				c.reg.SR &^= flagZ
			}
			c.reg.D[reg] ^= mask
			c.finishIdle(bitRegIdle(bitNum, false))
		}
	}
	rmw := makeEARMW(mode, reg)
	return func(c *CPU) {
		bitNum := c.reg.D[dn] & 7
		a, val := rmw(c, sizeByte)
		mask := uint32(1) << bitNum
		if val&mask == 0 {
			c.reg.SR |= flagZ
		} else {
			c.reg.SR &^= flagZ
		}
		c.writeBackRMW(sizeByte, a, val^mask)
	}
}

func makeBCHGstatic(mode, reg uint16) opFunc {
	if mode == 0 {
		return func(c *CPU) {
			bitNum := uint32(c.fetchPC()&0xFF) & 31
			mask := uint32(1) << bitNum
			if c.reg.D[reg]&mask == 0 {
				c.reg.SR |= flagZ
			} else {
				c.reg.SR &^= flagZ
			}
			c.reg.D[reg] ^= mask
			// A bit number below 16 takes 10, as for the dynamic form
			// (Table 8-8 gives 12 as a maximum).
			c.finishIdle(bitRegIdle(bitNum, false))
		}
	}
	rmw := makeEARMW(mode, reg)
	return func(c *CPU) {
		bitNum := uint32(c.fetchPC()&0xFF) & 7
		a, val := rmw(c, sizeByte)
		mask := uint32(1) << bitNum
		if val&mask == 0 {
			c.reg.SR |= flagZ
		} else {
			c.reg.SR &^= flagZ
		}
		c.writeBackRMW(sizeByte, a, val^mask)
	}
}

// --- BCLR ---

func registerBCLR() {
	for dn := uint16(0); dn < 8; dn++ {
		for mode := uint16(0); mode < 8; mode++ {
			if mode == 1 {
				continue
			}
			for reg := uint16(0); reg < 8; reg++ {
				if mode == 7 && reg > 1 {
					continue
				}
				opcode := 0x0180 | dn<<9 | mode<<3 | reg
				opcodeTable[opcode] = makeBCLRdyn(dn, mode, reg)
			}
		}
	}
	for mode := uint16(0); mode < 8; mode++ {
		if mode == 1 {
			continue
		}
		for reg := uint16(0); reg < 8; reg++ {
			if mode == 7 && reg > 1 {
				continue
			}
			opcode := 0x0880 | mode<<3 | reg
			opcodeTable[opcode] = makeBCLRstatic(mode, reg)
		}
	}
}

func makeBCLRdyn(dn, mode, reg uint16) opFunc {
	if mode == 0 {
		return func(c *CPU) {
			bitNum := c.reg.D[dn] & 31
			mask := uint32(1) << bitNum
			if c.reg.D[reg]&mask == 0 {
				c.reg.SR |= flagZ
			} else {
				c.reg.SR &^= flagZ
			}
			c.reg.D[reg] &^= mask
			c.finishIdle(bitRegIdle(bitNum, true))
		}
	}
	rmw := makeEARMW(mode, reg)
	return func(c *CPU) {
		bitNum := c.reg.D[dn] & 7
		a, val := rmw(c, sizeByte)
		mask := uint32(1) << bitNum
		if val&mask == 0 {
			c.reg.SR |= flagZ
		} else {
			c.reg.SR &^= flagZ
		}
		c.writeBackRMW(sizeByte, a, val&^mask)
	}
}

func makeBCLRstatic(mode, reg uint16) opFunc {
	if mode == 0 {
		return func(c *CPU) {
			bitNum := uint32(c.fetchPC()&0xFF) & 31
			mask := uint32(1) << bitNum
			if c.reg.D[reg]&mask == 0 {
				c.reg.SR |= flagZ
			} else {
				c.reg.SR &^= flagZ
			}
			c.reg.D[reg] &^= mask
			// A bit number below 16 takes 12, as for the dynamic form
			// (Table 8-8 gives 14 as a maximum).
			c.finishIdle(bitRegIdle(bitNum, true))
		}
	}
	rmw := makeEARMW(mode, reg)
	return func(c *CPU) {
		bitNum := uint32(c.fetchPC()&0xFF) & 7
		a, val := rmw(c, sizeByte)
		mask := uint32(1) << bitNum
		if val&mask == 0 {
			c.reg.SR |= flagZ
		} else {
			c.reg.SR &^= flagZ
		}
		c.writeBackRMW(sizeByte, a, val&^mask)
	}
}

// --- BSET ---

func registerBSET() {
	for dn := uint16(0); dn < 8; dn++ {
		for mode := uint16(0); mode < 8; mode++ {
			if mode == 1 {
				continue
			}
			for reg := uint16(0); reg < 8; reg++ {
				if mode == 7 && reg > 1 {
					continue
				}
				opcode := 0x01C0 | dn<<9 | mode<<3 | reg
				opcodeTable[opcode] = makeBSETdyn(dn, mode, reg)
			}
		}
	}
	for mode := uint16(0); mode < 8; mode++ {
		if mode == 1 {
			continue
		}
		for reg := uint16(0); reg < 8; reg++ {
			if mode == 7 && reg > 1 {
				continue
			}
			opcode := 0x08C0 | mode<<3 | reg
			opcodeTable[opcode] = makeBSETstatic(mode, reg)
		}
	}
}

func makeBSETdyn(dn, mode, reg uint16) opFunc {
	if mode == 0 {
		return func(c *CPU) {
			bitNum := c.reg.D[dn] & 31
			mask := uint32(1) << bitNum
			if c.reg.D[reg]&mask == 0 {
				c.reg.SR |= flagZ
			} else {
				c.reg.SR &^= flagZ
			}
			c.reg.D[reg] |= mask
			c.finishIdle(bitRegIdle(bitNum, false))
		}
	}
	rmw := makeEARMW(mode, reg)
	return func(c *CPU) {
		bitNum := c.reg.D[dn] & 7
		a, val := rmw(c, sizeByte)
		mask := uint32(1) << bitNum
		if val&mask == 0 {
			c.reg.SR |= flagZ
		} else {
			c.reg.SR &^= flagZ
		}
		c.writeBackRMW(sizeByte, a, val|mask)
	}
}

func makeBSETstatic(mode, reg uint16) opFunc {
	if mode == 0 {
		return func(c *CPU) {
			bitNum := uint32(c.fetchPC()&0xFF) & 31
			mask := uint32(1) << bitNum
			if c.reg.D[reg]&mask == 0 {
				c.reg.SR |= flagZ
			} else {
				c.reg.SR &^= flagZ
			}
			c.reg.D[reg] |= mask
			// A bit number below 16 takes 10, as for the dynamic form
			// (Table 8-8 gives 12 as a maximum).
			c.finishIdle(bitRegIdle(bitNum, false))
		}
	}
	rmw := makeEARMW(mode, reg)
	return func(c *CPU) {
		bitNum := uint32(c.fetchPC()&0xFF) & 7
		a, val := rmw(c, sizeByte)
		mask := uint32(1) << bitNum
		if val&mask == 0 {
			c.reg.SR |= flagZ
		} else {
			c.reg.SR &^= flagZ
		}
		c.writeBackRMW(sizeByte, a, val|mask)
	}
}
