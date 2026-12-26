package m68k

func init() {
	registerAND()
	registerANDI()
	registerOR()
	registerORI()
	registerEOR()
	registerEORI()
	registerNOT()
	registerTST()
	registerTAS()
	registerShifts()
}

// --- AND ---

func registerAND() {
	for dn := uint16(0); dn < 8; dn++ {
		for szBits := uint16(0); szBits < 3; szBits++ {
			// <ea> AND Dn -> Dn
			for mode := uint16(0); mode < 8; mode++ {
				if mode == 1 {
					continue
				}
				for reg := uint16(0); reg < 8; reg++ {
					if mode == 7 && reg > 4 {
						continue
					}
					opcode := 0xC000 | dn<<9 | szBits<<6 | mode<<3 | reg
					opcodeTable[opcode] = makeANDtoReg(dn, mode, reg)
				}
			}
			// Dn AND <ea> -> <ea>
			for mode := uint16(2); mode < 8; mode++ {
				for reg := uint16(0); reg < 8; reg++ {
					if mode == 7 && reg > 1 {
						continue
					}
					opcode := 0xC000 | dn<<9 | (szBits+4)<<6 | mode<<3 | reg
					opcodeTable[opcode] = makeANDtoEA(dn, mode, reg)
				}
			}
		}
	}
}

// setDn stores the low sz bits of val in Dn.
func (c *CPU) setDn(dn uint16, sz size, val uint32) {
	mask := sz.Mask()
	c.reg.D[dn] = (c.reg.D[dn] & ^mask) | (val & mask)
}

// logicToDn finishes a logical <ea>,Dn operation: the result goes to Dn;
// a long takes the final prefetch then longIdle.
func (c *CPU) logicToDn(dn uint16, sz size, result uint32, li uint64) {
	c.setFlagsLogical(result, sz)
	c.setDn(dn, sz, result)
	if sz == sizeLong {
		c.finishIdle(li)
	}
}

// logicImmDn finishes a logical immediate operation on Dn: a long takes
// the final prefetch then 4 internal clocks.
func (c *CPU) logicImmDn(dn uint16, sz size, result uint32) {
	c.logicToDn(dn, sz, result, 4)
}

// logicWriteBack finishes a logical memory operation: final prefetch, then
// the write (as writeBackRMW).
func (c *CPU) logicWriteBack(sz size, addr, result uint32) {
	c.setFlagsLogical(result, sz)
	c.writeBackRMW(sz, addr, result)
}

func makeANDtoReg(dn, mode, reg uint16) opFunc {
	read := makeEARead(mode, reg)
	li := longIdle(mode, reg)
	return func(c *CPU) {
		sz := sizeEncoding((c.ir >> 6) & 3)
		c.logicToDn(dn, sz, read(c, sz)&c.reg.D[dn]&sz.Mask(), li)
	}
}

func makeANDtoEA(dn, mode, reg uint16) opFunc {
	rmw := makeEARMW(mode, reg)
	return func(c *CPU) {
		sz := sizeEncoding(((c.ir >> 6) & 7) - 4)
		a, d := rmw(c, sz)
		c.logicWriteBack(sz, a, d&c.reg.D[dn]&sz.Mask())
	}
}

// --- ANDI ---

func registerANDI() {
	for szBits := uint16(0); szBits < 3; szBits++ {
		for mode := uint16(0); mode < 8; mode++ {
			if mode == 1 {
				continue
			}
			for reg := uint16(0); reg < 8; reg++ {
				if mode == 7 && reg > 1 {
					continue
				}
				opcode := 0x0200 | szBits<<6 | mode<<3 | reg
				opcodeTable[opcode] = makeANDI(mode, reg)
			}
		}
	}
}

func makeANDI(mode, reg uint16) opFunc {
	if mode == 0 {
		return func(c *CPU) {
			sz := sizeEncoding((c.ir >> 6) & 3)
			imm := c.fetchImm(sz)
			c.logicImmDn(reg, sz, c.reg.D[reg]&imm)
		}
	}
	rmw := makeEARMW(mode, reg)
	return func(c *CPU) {
		sz := sizeEncoding((c.ir >> 6) & 3)
		imm := c.fetchImm(sz)
		a, d := rmw(c, sz)
		c.logicWriteBack(sz, a, d&imm)
	}
}

// --- OR ---

func registerOR() {
	for dn := uint16(0); dn < 8; dn++ {
		for szBits := uint16(0); szBits < 3; szBits++ {
			for mode := uint16(0); mode < 8; mode++ {
				if mode == 1 {
					continue
				}
				for reg := uint16(0); reg < 8; reg++ {
					if mode == 7 && reg > 4 {
						continue
					}
					opcode := 0x8000 | dn<<9 | szBits<<6 | mode<<3 | reg
					opcodeTable[opcode] = makeORtoReg(dn, mode, reg)
				}
			}
			for mode := uint16(2); mode < 8; mode++ {
				for reg := uint16(0); reg < 8; reg++ {
					if mode == 7 && reg > 1 {
						continue
					}
					opcode := 0x8000 | dn<<9 | (szBits+4)<<6 | mode<<3 | reg
					opcodeTable[opcode] = makeORtoEA(dn, mode, reg)
				}
			}
		}
	}
}

func makeORtoReg(dn, mode, reg uint16) opFunc {
	read := makeEARead(mode, reg)
	li := longIdle(mode, reg)
	return func(c *CPU) {
		sz := sizeEncoding((c.ir >> 6) & 3)
		c.logicToDn(dn, sz, read(c, sz)|(c.reg.D[dn]&sz.Mask()), li)
	}
}

func makeORtoEA(dn, mode, reg uint16) opFunc {
	rmw := makeEARMW(mode, reg)
	return func(c *CPU) {
		sz := sizeEncoding(((c.ir >> 6) & 7) - 4)
		a, d := rmw(c, sz)
		c.logicWriteBack(sz, a, d|(c.reg.D[dn]&sz.Mask()))
	}
}

// --- ORI ---

func registerORI() {
	for szBits := uint16(0); szBits < 3; szBits++ {
		for mode := uint16(0); mode < 8; mode++ {
			if mode == 1 {
				continue
			}
			for reg := uint16(0); reg < 8; reg++ {
				if mode == 7 && reg > 1 {
					continue
				}
				opcode := 0x0000 | szBits<<6 | mode<<3 | reg
				opcodeTable[opcode] = makeORI(mode, reg)
			}
		}
	}
}

func makeORI(mode, reg uint16) opFunc {
	if mode == 0 {
		return func(c *CPU) {
			sz := sizeEncoding((c.ir >> 6) & 3)
			imm := c.fetchImm(sz)
			c.logicImmDn(reg, sz, (c.reg.D[reg]&sz.Mask())|imm)
		}
	}
	rmw := makeEARMW(mode, reg)
	return func(c *CPU) {
		sz := sizeEncoding((c.ir >> 6) & 3)
		imm := c.fetchImm(sz)
		a, d := rmw(c, sz)
		c.logicWriteBack(sz, a, d|imm)
	}
}

// --- EOR ---

func registerEOR() {
	for dn := uint16(0); dn < 8; dn++ {
		for szBits := uint16(0); szBits < 3; szBits++ {
			for mode := uint16(0); mode < 8; mode++ {
				if mode == 1 {
					continue
				}
				for reg := uint16(0); reg < 8; reg++ {
					if mode == 7 && reg > 1 {
						continue
					}
					opcode := 0xB000 | dn<<9 | (szBits+4)<<6 | mode<<3 | reg
					opcodeTable[opcode] = makeEOR(dn, mode, reg)
				}
			}
		}
	}
}

func makeEOR(dn, mode, reg uint16) opFunc {
	if mode == 0 {
		return func(c *CPU) {
			sz := sizeEncoding(((c.ir >> 6) & 7) - 4)
			result := (c.reg.D[reg] ^ c.reg.D[dn]) & sz.Mask()
			c.logicToDn(reg, sz, result, 4)
		}
	}
	rmw := makeEARMW(mode, reg)
	return func(c *CPU) {
		sz := sizeEncoding(((c.ir >> 6) & 7) - 4)
		a, d := rmw(c, sz)
		c.logicWriteBack(sz, a, d^(c.reg.D[dn]&sz.Mask()))
	}
}

// --- EORI ---

func registerEORI() {
	for szBits := uint16(0); szBits < 3; szBits++ {
		for mode := uint16(0); mode < 8; mode++ {
			if mode == 1 {
				continue
			}
			for reg := uint16(0); reg < 8; reg++ {
				if mode == 7 && reg > 1 {
					continue
				}
				opcode := 0x0A00 | szBits<<6 | mode<<3 | reg
				opcodeTable[opcode] = makeEORI(mode, reg)
			}
		}
	}
}

func makeEORI(mode, reg uint16) opFunc {
	if mode == 0 {
		return func(c *CPU) {
			sz := sizeEncoding((c.ir >> 6) & 3)
			imm := c.fetchImm(sz)
			c.logicImmDn(reg, sz, (c.reg.D[reg]&sz.Mask())^imm)
		}
	}
	rmw := makeEARMW(mode, reg)
	return func(c *CPU) {
		sz := sizeEncoding((c.ir >> 6) & 3)
		imm := c.fetchImm(sz)
		a, d := rmw(c, sz)
		c.logicWriteBack(sz, a, d^imm)
	}
}

// --- NOT ---

func registerNOT() {
	for szBits := uint16(0); szBits < 3; szBits++ {
		for mode := uint16(0); mode < 8; mode++ {
			if mode == 1 {
				continue
			}
			for reg := uint16(0); reg < 8; reg++ {
				if mode == 7 && reg > 1 {
					continue
				}
				opcode := 0x4600 | szBits<<6 | mode<<3 | reg
				opcodeTable[opcode] = makeNOT(mode, reg)
			}
		}
	}
}

func makeNOT(mode, reg uint16) opFunc {
	if mode == 0 {
		return func(c *CPU) {
			sz := sizeEncoding((c.ir >> 6) & 3)
			c.logicToDn(reg, sz, ^c.reg.D[reg]&sz.Mask(), 2)
		}
	}
	rmw := makeEARMW(mode, reg)
	return func(c *CPU) {
		sz := sizeEncoding((c.ir >> 6) & 3)
		a, d := rmw(c, sz)
		c.logicWriteBack(sz, a, ^d&sz.Mask())
	}
}

// --- TST ---

func registerTST() {
	for szBits := uint16(0); szBits < 3; szBits++ {
		for mode := uint16(0); mode < 8; mode++ {
			if mode == 1 {
				continue
			}
			for reg := uint16(0); reg < 8; reg++ {
				if mode == 7 && reg > 1 {
					continue
				}
				opcode := 0x4A00 | szBits<<6 | mode<<3 | reg
				opcodeTable[opcode] = makeTST(mode, reg)
			}
		}
	}
}

func makeTST(mode, reg uint16) opFunc {
	if mode == 0 {
		return func(c *CPU) {
			sz := sizeEncoding((c.ir >> 6) & 3)
			c.setFlagsLogical(c.reg.D[reg]&sz.Mask(), sz)
		}
	}
	read := makeEARead(mode, reg)
	return func(c *CPU) {
		sz := sizeEncoding((c.ir >> 6) & 3)
		c.setFlagsLogical(read(c, sz), sz)
	}
}

// --- TAS ---

// registerTAS registers TAS <ea>.
// Encoding: 0100 1010 11 MMM RRR
func registerTAS() {
	for mode := uint16(0); mode < 8; mode++ {
		if mode == 1 {
			continue
		}
		for reg := uint16(0); reg < 8; reg++ {
			if mode == 7 && reg > 1 {
				continue
			}
			opcode := 0x4AC0 | mode<<3 | reg
			opcodeTable[opcode] = makeTAS(mode, reg)
		}
	}
}

func makeTAS(mode, reg uint16) opFunc {
	if mode == 0 {
		return func(c *CPU) {
			val := c.reg.D[reg] & 0xFF
			c.setFlagsLogical(val, sizeByte)
			c.reg.D[reg] = (c.reg.D[reg] & 0xFFFFFF00) | (val | 0x80)
		}
	}
	rmw := makeEARMW(mode, reg)
	// Read, 2 internal clocks, write, then the final prefetch.
	return func(c *CPU) {
		a, val := rmw(c, sizeByte)
		c.setFlagsLogical(val, sizeByte)
		c.idle(2)
		c.writeBus(sizeByte, a, val|0x80)
	}
}

// --- Shifts and Rotates ---
// ASL, ASR, LSL, LSR, ROL, ROR, ROXL, ROXR
// Register form: 1110 CCC D SS i TT RRR
//   CCC = count/register, D = direction (0=right, 1=left)
//   SS = size, i = 0:immediate count 1:register count
//   TT = type (00=AS, 01=LS, 10=ROX, 11=RO)
//   RRR = data register
// Memory form: 1110 0TT D 11 eee eee (always word, count=1)

func registerShifts() {
	// Register/immediate forms
	for cnt := uint16(0); cnt < 8; cnt++ {
		for dir := uint16(0); dir < 2; dir++ {
			for szBits := uint16(0); szBits < 3; szBits++ {
				for ir := uint16(0); ir < 2; ir++ { // 0=immediate count, 1=register count
					for typ := uint16(0); typ < 4; typ++ {
						for dreg := uint16(0); dreg < 8; dreg++ {
							opcode := 0xE000 | cnt<<9 | dir<<8 | szBits<<6 | ir<<5 | typ<<3 | dreg
							opcodeTable[opcode] = makeShiftReg(cnt, sizeEncoding(szBits), ir, dreg, typ, dir)
						}
					}
				}
			}
		}
	}

	// Memory forms (word only, count=1)
	for dir := uint16(0); dir < 2; dir++ {
		for typ := uint16(0); typ < 4; typ++ {
			for mode := uint16(2); mode < 8; mode++ {
				for reg := uint16(0); reg < 8; reg++ {
					if mode == 7 && reg > 1 {
						continue
					}
					opcode := 0xE0C0 | typ<<9 | dir<<8 | mode<<3 | reg
					opcodeTable[opcode] = makeShiftMem(mode, reg, typ, dir)
				}
			}
		}
	}
}

// shiftFunc shifts or rotates val, which is bits wide with the bits above
// it clear, by count (0 to 63). It returns the result and sr with the
// condition codes updated. Except for the rotates through X, a count of 0
// is not valid.
type shiftFunc func(val, count, bits uint32, sr uint16) (uint32, uint16)

// shiftFuncs is indexed by the type and direction fields of the opcode.
var shiftFuncs = [4][2]shiftFunc{
	{shiftASR, shiftASL},
	{shiftLSR, shiftLSL},
	{shiftROXR, shiftROXL},
	{shiftROR, shiftROL},
}

func makeShiftReg(cnt uint16, sz size, ir, dreg, typ, dir uint16) opFunc {
	shift := shiftFuncs[typ][dir]
	bits := sz.Bits()
	mask := sz.Mask()

	// Final prefetch, then 2 internal clocks per bit shifted plus 2 (4 for
	// a long).
	idle := uint64(2)
	if sz == sizeLong {
		idle = 4
	}

	if ir == 0 {
		count := uint32(cnt)
		if count == 0 {
			count = 8
		}
		idle += 2 * uint64(count)
		return func(c *CPU) {
			d := c.reg.D[dreg]
			result, sr := shift(d&mask, count, bits, c.reg.SR)
			c.reg.SR = sr
			c.reg.D[dreg] = d&^mask | result
			c.finishIdle(idle)
		}
	}

	rox := typ == 2
	return func(c *CPU) {
		count := c.reg.D[cnt] & 63
		d := c.reg.D[dreg]
		if count == 0 && !rox {
			// X is not affected and C is cleared.
			c.setFlagsLogical(d, sz)
		} else {
			result, sr := shift(d&mask, count, bits, c.reg.SR)
			c.reg.SR = sr
			c.reg.D[dreg] = d&^mask | result
		}
		c.finishIdle(idle + 2*uint64(count))
	}
}

func makeShiftMem(mode, reg, typ, dir uint16) opFunc {
	rmw := makeEARMW(mode, reg)
	shift := shiftFuncs[typ][dir]
	return func(c *CPU) {
		a, val := rmw(c, sizeWord)
		result, sr := shift(val, 1, 16, c.reg.SR)
		c.reg.SR = sr
		c.writeBackRMW(sizeWord, a, result)
	}
}

// lowMask returns a mask of the low bits bits (1 to 32).
func lowMask(bits uint32) uint32 {
	return 0xFFFFFFFF >> ((32 - bits) & 31)
}

// shiftNZ returns sr with N and Z set from result, V and C clear.
func shiftNZ(result, bits uint32, sr uint16) uint16 {
	sr &^= flagN | flagZ | flagV | flagC
	if result == 0 {
		sr |= flagZ
	}
	if result>>((bits-1)&31) != 0 {
		sr |= flagN
	}
	return sr
}

// shiftNZXC is shiftNZ with X and C also set from carry, the last bit
// shifted out (0 or 1).
func shiftNZXC(result, bits, carry uint32, sr uint16) uint16 {
	return shiftNZ(result, bits, sr)&^flagX | uint16(carry)*(flagX|flagC)
}

func shiftASL(val, count, bits uint32, sr uint16) (uint32, uint16) {
	result, sr := shiftLSL(val, count, bits, sr)
	// V is set if the sign changed at any point: with the operand at the
	// top of 64 bits, shifting back then does not restore it.
	v := int64(uint64(val) << ((64 - bits) & 63))
	if v<<(count&63)>>(count&63) != v {
		sr |= flagV
	}
	return result, sr
}

func shiftASR(val, count, bits uint32, sr uint16) (uint32, uint16) {
	// Sign extend, leaving a bit below the operand for the last bit out.
	up := (64 - bits) & 63
	v := int64(uint64(val)<<up) >> (up - 1) >> (count & 63)
	result := uint32(v>>1) & lowMask(bits)
	return result, shiftNZXC(result, bits, uint32(v)&1, sr)
}

func shiftLSL(val, count, bits uint32, sr uint16) (uint32, uint16) {
	// The last bit out is the one above the operand.
	v := uint64(val) << (count & 63)
	result := uint32(v) & lowMask(bits)
	return result, shiftNZXC(result, bits, uint32(v>>(bits&63))&1, sr)
}

func shiftLSR(val, count, bits uint32, sr uint16) (uint32, uint16) {
	// Leave a bit below the operand for the last bit out.
	v := uint64(val) << 1 >> (count & 63)
	result := uint32(v >> 1)
	return result, shiftNZXC(result, bits, uint32(v)&1, sr)
}

// rotateX rotates the value formed by X above val, bits+1 wide, left by
// count (0 to bits+1). The new X is also copied to C.
func rotateX(val, count, bits uint32, sr uint16) (uint32, uint16) {
	v := uint64(val)
	if sr&flagX != 0 {
		v |= 1 << (bits & 63)
	}
	v = v<<(count&63) | v>>((bits+1-count)&63)
	result := uint32(v) & lowMask(bits)
	return result, shiftNZXC(result, bits, uint32(v>>(bits&63))&1, sr)
}

func shiftROXL(val, count, bits uint32, sr uint16) (uint32, uint16) {
	return rotateX(val, count%(bits+1), bits, sr)
}

func shiftROXR(val, count, bits uint32, sr uint16) (uint32, uint16) {
	return rotateX(val, bits+1-count%(bits+1), bits, sr)
}

func shiftROL(val, count, bits uint32, sr uint16) (uint32, uint16) {
	n := count & (bits - 1)
	v := uint64(val)
	result := uint32(v<<n|v>>(bits-n)) & lowMask(bits)
	return result, shiftNZ(result, bits, sr) | uint16(result&1)*flagC
}

func shiftROR(val, count, bits uint32, sr uint16) (uint32, uint16) {
	n := count & (bits - 1)
	v := uint64(val)
	result := uint32(v>>n|v<<(bits-n)) & lowMask(bits)
	return result, shiftNZ(result, bits, sr) | uint16(result>>((bits-1)&31))*flagC
}
